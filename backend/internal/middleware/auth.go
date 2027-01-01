package middleware

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"zyrouter/backend/internal/auth"
	"zyrouter/backend/internal/authlog"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/models"
)

// ContextKey is a custom type for context keys to avoid collisions.
type ContextKey string

// ApiKeyContextKey is the context key for the authenticated API key object.
const ApiKeyContextKey ContextKey = "apiKey"

// ClientIPContextKey stores the client address captured at the authentication
// boundary. Downstream handlers often only receive a context, so keeping the
// normalized address here prevents them from guessing which proxy header to
// trust again.
const ClientIPContextKey ContextKey = "clientIP"

// ClientSourceContextKey stores the detected client runtime/app label (e.g.
// Hermes, Node.js, Cursor, OpenAI Python, curl) captured at the auth boundary.
const ClientSourceContextKey ContextKey = "clientSource"

// ClientUserContextKey stores the human-readable user owner (display name / @username)
// when an API key belongs to a registered portal user.
const ClientUserContextKey ContextKey = "clientUser"

func isLoopbackHost(hostOrIP string) bool {
	if hostOrIP == "" {
		return false
	}
	host, _, err := net.SplitHostPort(hostOrIP)
	if err != nil {
		host = hostOrIP
	}
	host = strings.Trim(host, "[]")
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isLocalRequest(r *http.Request) bool {
	if r.Header.Get("X-9r-Via-Proxy") != "" {
		return false
	}
	// The immediate socket connection MUST originate from a loopback address.
	// If the connection is from a remote IP, it is NEVER a local request,
	// regardless of what Host header or spoofed headers were sent.
	if !isLoopbackHost(r.RemoteAddr) {
		return false
	}

	// Cloudflare edge markers: requests routed through Cloudflare Tunnel (cloudflared)
	// connect to Zyrouter from 127.0.0.1, but represent external internet traffic.
	if r.Header.Get("CF-Ray") != "" || r.Header.Get("CF-Connecting-IP") != "" {
		return false
	}

	// Check ALL common reverse-proxy client IP headers (Cloudflare, Nginx, Caddy, AWS, GCP, HAProxy).
	// If ANY of these headers are present with a non-loopback IP, this request was forwarded
	// from an external client through a local reverse proxy or tunnel.
	for _, h := range []string{
		"CF-Connecting-IP",
		"True-Client-IP",
		"X-Real-IP",
		"X-9r-Real-IP",
		"X-Forwarded-For",
		"Forwarded",
	} {
		if raw := strings.TrimSpace(r.Header.Get(h)); raw != "" {
			for _, part := range strings.Split(raw, ",") {
				part = strings.TrimSpace(part)
				if part != "" && !isLoopbackHost(part) {
					return false
				}
			}
		}
	}

	// A public hostname must never receive a local grant, even when RemoteAddr is 127.0.0.1.
	if !isLoopbackHost(r.Host) {
		return false
	}
	return true
}

type administratorKey struct{}

// WithAdministrator marks a request the server makes itself on behalf of an
// administrator. A client cannot set this, because it is not part of HTTP.
func WithAdministrator(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, administratorKey{}, name)
}

// RequireApiKey creates a middleware handler that authenticates requests using either
// a Dashboard Session Token, a local loopback grant (100% 9router parity), or an API Key from SQLite.
func RequireApiKey(repo *db.Repo) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if name, ok := r.Context().Value(administratorKey{}).(string); ok {
				tier := "administrator"
				key := &models.APIKey{ID: "session-admin", Name: &name, IsActive: 1, AccountTypeID: &tier}
				ctx := context.WithValue(r.Context(), ApiKeyContextKey, key)
				ctx = context.WithValue(ctx, ClientIPContextKey, requestClientIP(r))
				ctx = context.WithValue(ctx, ClientSourceContextKey, "MCP")
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			tokenString := ExtractAuthToken(r)

			// 1. If no token provided, check if request is local loopback (100% 9router parity)
			if tokenString == "" {
				if isLocalRequest(r) {
					localName := "Local Loopback Client"
					adminTier := "administrator"
					localKey := &models.APIKey{
						ID:            "local-loopback",
						Name:          &localName,
						Key:           "sk-local-loopback",
						IsActive:      1,
						AccountTypeID: &adminTier,
					}
					ctx := context.WithValue(r.Context(), ApiKeyContextKey, localKey)
					ctx = context.WithValue(ctx, ClientIPContextKey, requestClientIP(r))
					ctx = context.WithValue(ctx, ClientSourceContextKey, detectClientSource(r, "Local"))
					next.ServeHTTP(w, r.WithContext(ctx))
					return
				}
				handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Unauthorized")
				return
			}

			// 2. Check if token is a valid Dashboard Session Token
			if auth.ValidateSession(tokenString) {
				adminName := "Dashboard Admin"
				adminTier := "administrator"
				adminKey := &models.APIKey{
					ID:            "session-admin",
					Name:          &adminName,
					Key:           tokenString,
					IsActive:      1,
					AccountTypeID: &adminTier,
				}
				ctx := context.WithValue(r.Context(), ApiKeyContextKey, adminKey)
				ctx = context.WithValue(ctx, ClientIPContextKey, requestClientIP(r))
				ctx = context.WithValue(ctx, ClientSourceContextKey, detectClientSource(r, "Dashboard"))
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}

			if auth.ValidateAIToken(tokenString, time.Now()) {
				// Not an administrator credential: it opens the model routes only.
				name, tier := "Dashboard Labs", "administrator"
				key := &models.APIKey{ID: "session-labs", Name: &name, Key: "dashboard-labs", IsActive: 1, AccountTypeID: &tier}
				ctx := context.WithValue(r.Context(), ApiKeyContextKey, key)
				ctx = context.WithValue(ctx, ClientIPContextKey, requestClientIP(r))
				ctx = context.WithValue(ctx, ClientSourceContextKey, "Dashboard")
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}

			// 3. Validate as an API Key from SQLite repository
			apiKeyObj, err := repo.GetApiKeyByKey(tokenString)
			if err != nil {
				log.Error("auth", "DB lookup error", "error", err)
				handlerutil.WriteJSONError(w, http.StatusInternalServerError, "Internal server error")
				return
			}
			if apiKeyObj == nil {
				// A loopback request may omit authentication, but an explicitly
				// supplied unknown token must never become an unrestricted local key.
				// Otherwise a typo or revoked client key bypasses its policy on localhost.
				handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Invalid authentication credentials.")
				return
			}
			// Hashed user keys keep only a display prefix in SQLite. Preserve the
			// presented secret in request memory for downstream rate/usage context.
			if apiKeyObj.KeyHash != nil {
				apiKeyObj.Key = tokenString
			}

			if apiKeyObj.IsActive != 1 {
				handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Invalid or inactive API key.")
				return
			}
			if err := auth.ValidateKeyPolicy(apiKeyObj, "", ""); err != nil {
				if errors.Is(err, auth.ErrKeyExpired) || errors.Is(err, auth.ErrKeyPaused) {
					// 403 instead of 401 or 429: signing in again or retrying cannot help.
					write := handlerutil.WriteJSONError
					if strings.HasSuffix(r.URL.Path, "/messages") {
						write = handlerutil.WriteAnthropicJSONError
					}
					write(w, http.StatusForbidden, err.Error())
					return
				}
				handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Invalid API key policy.")
				return
			}

			// Inject API Key info into the request context for downstream handlers/logging
			ctx := context.WithValue(r.Context(), ApiKeyContextKey, apiKeyObj)
			ctx = context.WithValue(ctx, ClientIPContextKey, requestClientIP(r))
			ctx = context.WithValue(ctx, ClientSourceContextKey, detectClientSource(r, ""))
			if apiKeyObj.ID != "" {
				var disp, uname string
				if qErr := repo.RawDB().QueryRow(`SELECT COALESCE(u.displayName, ''), COALESCE(u.telegramUsername, '') FROM apiKeys k JOIN users u ON k.userId = u.id WHERE k.id = ? LIMIT 1`, apiKeyObj.ID).Scan(&disp, &uname); qErr == nil {
					if label := formatClientUserLabel(disp, uname); label != "" {
						ctx = context.WithValue(ctx, ClientUserContextKey, label)
					}
				}
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireAdminAccess protects control-plane routes mounted alongside inference
// routes. The only credentials accepted for an admin path are a server-issued
// dashboard session or the explicit local loopback grant. Inference/API keys
// are deliberately never promoted to administrators, regardless of their
// owner metadata or legacy database shape.
func RequireAdminAccess(repo *db.Repo) func(http.Handler) http.Handler {
	base := RequireApiKey(repo)
	return func(next http.Handler) http.Handler {
		protected := base(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := GetAuthenticatedApiKey(r)
			if isAdminRoute(r.URL.Path) && !isAdministratorCredential(key) {
				handlerutil.WriteJSONError(w, http.StatusForbidden, "administrator access required")
				return
			}
			next.ServeHTTP(w, r)
		}))
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ww := &statusWriter{ResponseWriter: w, status: http.StatusOK}
			protected.ServeHTTP(ww, r)
			if isAdminRoute(r.URL.Path) && (ww.status == http.StatusUnauthorized || ww.status == http.StatusForbidden) {
				authlog.Record(db.AuthLogEntry{Event: "admin_access_denied", IP: requestClientIP(r), Method: r.Method, Path: r.URL.Path, Status: ww.status, RequestID: GetRequestID(r), UserAgent: r.UserAgent(), Referer: r.Referer(), Detail: "admin route rejected"})
			}
		})
	}
}

// isAdministratorCredential enforces the control-plane trust boundary. A
// dashboard session and the local loopback grant are administrator credentials;
// client- and user-owned API keys are never allowed to reach admin routes.
func isAdministratorCredential(key *models.APIKey) bool {
	if key == nil {
		return false
	}
	return key.ID == "session-admin" || key.ID == "local-loopback"
}

// IsTrustedProxy reports whether the remote socket host is a trusted reverse proxy
// authorized to supply client identity forwarding headers (e.g. CF-Connecting-IP, X-Real-IP).
func IsTrustedProxy(remoteHostOrIP string) bool {
	clean := strings.TrimSpace(remoteHostOrIP)
	if clean == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(clean); err == nil {
		clean = h
	}
	clean = strings.Trim(clean, "[]")
	clean = strings.ToLower(strings.TrimSpace(clean))

	// 1. Check explicit TRUSTED_PROXIES configuration
	if env := strings.TrimSpace(os.Getenv("TRUSTED_PROXIES")); env != "" {
		if env == "*" || strings.EqualFold(env, "all") {
			return true
		}
		for _, item := range strings.Split(env, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if strings.EqualFold(item, clean) {
				return true
			}
			if _, cidr, err := net.ParseCIDR(item); err == nil {
				ip := net.ParseIP(clean)
				if ip != nil && cidr.Contains(ip) {
					return true
				}
			}
		}
		return false
	}

	// 2. Default: Loopback and Private IP ranges (Nginx/Caddy/Cloudflare Tunnel on 127.0.0.1, Docker/VPC)
	if isLoopbackHost(clean) {
		return true
	}
	parsed := net.ParseIP(clean)
	if parsed != nil && (parsed.IsLoopback() || parsed.IsPrivate() || parsed.IsLinkLocalUnicast()) {
		return true
	}
	return false
}

// RequestClientIP returns the authoritative client IP address for the request.
// Proxy forwarding headers (CF-Connecting-IP, True-Client-IP, X-Real-IP, X-9r-Real-IP,
// X-Forwarded-For) are only honored if the socket connection originates from a
// trusted reverse proxy (loopback, private network, or configured TRUSTED_PROXIES).
// Direct external connections always resolve to the underlying socket remote address,
// neutralizing header-spoofing attacks against anti-bruteforce and rate limiting.
func RequestClientIP(r *http.Request) string {
	remoteHost, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		remoteHost = strings.TrimSpace(r.RemoteAddr)
	}
	remoteHost = strings.Trim(remoteHost, "[]")

	if IsTrustedProxy(remoteHost) {
		for _, h := range []string{"CF-Connecting-IP", "True-Client-IP", "X-Real-IP", "X-9r-Real-IP"} {
			if val := strings.TrimSpace(r.Header.Get(h)); val != "" {
				cand := val
				if host, _, err := net.SplitHostPort(cand); err == nil {
					cand = host
				}
				cand = strings.Trim(cand, "[]")
				if net.ParseIP(cand) != nil {
					return cand
				}
			}
		}
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			for _, part := range strings.Split(xff, ",") {
				cand := strings.TrimSpace(part)
				if cand != "" {
					if host, _, err := net.SplitHostPort(cand); err == nil {
						cand = host
					}
					cand = strings.Trim(cand, "[]")
					if net.ParseIP(cand) != nil {
						return cand
					}
				}
			}
		}
	}

	if remoteHost != "" {
		return remoteHost
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func requestClientIP(r *http.Request) string {
	return RequestClientIP(r)
}

func isAdminRoute(path string) bool {
	for _, prefix := range []string{
		"/api/keys", "/api/providers", "/api/combos", "/api/settings", "/api/proxy-pools",
		"/proxy-pools/", "/api/model-aliases", "/api/custom-models", "/api/models/custom",
		"/api/provider-nodes", "/api/provider-prefixes", "/api/oauth", "/api/admin/",
		"/api/auth-logs", "/admin/", "/translator/",
		"/usage/", "/api/usage/", "/api/system", "/api/topology", "/debug/", "/api/version",
	} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return path == "/api/auth/change-password" || path == "/version"
}

// GetAuthenticatedApiKey retrieves the authenticated APIKey object from the request context.
func GetAuthenticatedApiKey(r *http.Request) *models.APIKey {
	return GetAuthenticatedApiKeyFromContext(r.Context())
}

// GetAuthenticatedApiKeyFromContext retrieves the authenticated key for
// downstream routing code that only receives a request context.
func GetAuthenticatedApiKeyFromContext(ctx context.Context) *models.APIKey {
	val := ctx.Value(ApiKeyContextKey)
	if val == nil {
		return nil
	}
	keyObj, ok := val.(*models.APIKey)
	if !ok {
		return nil
	}
	return keyObj
}

// GetClientIPFromContext returns the client address captured by RequireApiKey.
// It intentionally does not inspect arbitrary context values or headers after
// authentication, keeping the audit source consistent for every request.
func GetClientIPFromContext(ctx context.Context) string {
	value, _ := ctx.Value(ClientIPContextKey).(string)
	return strings.TrimSpace(value)
}

// GetClientSourceFromContext returns the normalized client app/runtime label captured by RequireApiKey.
func GetClientSourceFromContext(ctx context.Context) string {
	value, _ := ctx.Value(ClientSourceContextKey).(string)
	return strings.TrimSpace(value)
}

// GetClientUserFromContext returns the portal user owner label when available.
func GetClientUserFromContext(ctx context.Context) string {
	value, _ := ctx.Value(ClientUserContextKey).(string)
	return strings.TrimSpace(value)
}

func formatClientUserLabel(displayName, username string) string {
	displayName = strings.TrimSpace(displayName)
	username = strings.TrimSpace(strings.TrimPrefix(username, "@"))
	switch {
	case displayName != "" && username != "":
		return displayName + " (@" + username + ")"
	case username != "":
		return "@" + username
	default:
		return displayName
	}
}

func detectClientSource(r *http.Request, fallback string) string {
	if r == nil {
		return fallback
	}
	for _, hdr := range []string{"X-Title", "X-Client-Name", "X-App-Name"} {
		if v := strings.TrimSpace(r.Header.Get(hdr)); v != "" {
			if len(v) > 36 {
				v = v[:36]
			}
			return v
		}
	}
	ua := strings.TrimSpace(r.UserAgent())
	if ua == "" {
		return fallback
	}
	lower := strings.ToLower(ua)
	switch {
	case strings.Contains(lower, "hermes"):
		return "Hermes"
	case strings.Contains(lower, "cursor"):
		return "Cursor"
	case strings.Contains(lower, "claude-cli") || strings.Contains(lower, "claude-code"):
		return "Claude Code"
	case strings.Contains(lower, "opencode"):
		return "OpenCode"
	case strings.Contains(lower, "cline"):
		return "Cline"
	case strings.Contains(lower, "roo-code") || strings.Contains(lower, "roocode"):
		return "Roo Code"
	case strings.Contains(lower, "windsurf") || strings.Contains(lower, "codeium"):
		return "Windsurf"
	case strings.Contains(lower, "codex"):
		return "Codex CLI"
	case strings.Contains(lower, "aider"):
		return "Aider"
	case strings.Contains(lower, "cherry-studio") || strings.Contains(lower, "cherrystudio"):
		return "Cherry Studio"
	case strings.Contains(lower, "openwebui") || strings.Contains(lower, "open-webui"):
		return "Open WebUI"
	case strings.Contains(lower, "openai/js") || strings.Contains(lower, "openai-node"):
		return "Node.js (OpenAI)"
	case strings.Contains(lower, "openai/python") || strings.Contains(lower, "openai-python"):
		return "Python (OpenAI)"
	case strings.Contains(lower, "anthropic-sdk-typescript") || strings.Contains(lower, "anthropic-js"):
		return "Node.js (Anthropic)"
	case strings.Contains(lower, "anthropic-sdk-python") || strings.Contains(lower, "anthropic-python"):
		return "Python (Anthropic)"
	case strings.Contains(lower, "ai-sdk/") || strings.Contains(lower, "vercel-ai"):
		return "Node.js (AI SDK)"
	case strings.Contains(lower, "bun/"):
		return "Bun"
	case strings.Contains(lower, "deno/"):
		return "Deno"
	case strings.Contains(lower, "node") || strings.Contains(lower, "undici") || strings.Contains(lower, "axios") || strings.Contains(lower, "got/"):
		return "Node.js"
	case strings.Contains(lower, "python") || strings.Contains(lower, "httpx") || strings.Contains(lower, "aiohttp") || strings.Contains(lower, "urllib"):
		return "Python"
	case strings.Contains(lower, "go-http-client"):
		return "Go"
	case strings.Contains(lower, "curl/"):
		return "curl"
	case strings.Contains(lower, "postman"):
		return "Postman"
	case strings.Contains(lower, "insomnia"):
		return "Insomnia"
	case strings.Contains(lower, "mozilla/"):
		if fallback != "" {
			return fallback
		}
		return "Browser"
	}
	token := strings.Fields(ua)[0]
	if idx := strings.IndexByte(token, '/'); idx > 0 {
		token = token[:idx]
	}
	token = strings.TrimSpace(token)
	if len(token) > 32 {
		token = token[:32]
	}
	if token != "" {
		return token
	}
	return fallback
}
func ExtractAuthToken(r *http.Request) string {
	// 1. Try Authorization header
	authHeader := r.Header.Get("Authorization")
	if authHeader != "" {
		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) == 2 && strings.ToLower(parts[0]) == "bearer" {
			return strings.TrimSpace(parts[1])
		}
		return ""
	}

	// 2. Try cookie "auth_token" or "user_session"
	if cookie, err := r.Cookie("auth_token"); err == nil && cookie.Value != "" {
		return strings.TrimSpace(cookie.Value)
	}
	if cookie, err := r.Cookie("user_session"); err == nil && cookie.Value != "" {
		return strings.TrimSpace(cookie.Value)
	}

	// 3. Try custom X-API-Key or X-Auth-Token header as fallback
	if xApiKey := r.Header.Get("X-API-Key"); xApiKey != "" {
		return strings.TrimSpace(xApiKey)
	}
	if xAuthToken := r.Header.Get("X-Auth-Token"); xAuthToken != "" {
		return strings.TrimSpace(xAuthToken)
	}

	return ""
}

// ExtractApiKey extracts the client API key from the request (alias to ExtractAuthToken).
func ExtractApiKey(r *http.Request) string {
	return ExtractAuthToken(r)
}
