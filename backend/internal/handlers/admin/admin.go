package admin

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"zyrouter/backend/internal/auth"
	"zyrouter/backend/internal/authlog"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlers/chat"
	"zyrouter/backend/internal/handlers/shared"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/models"
	"zyrouter/backend/internal/providers"
	"zyrouter/backend/internal/proxy/oauth"
)

type ChatTester interface {
	TestProviderModel(ctx context.Context, provider, pinnedConnID, model, prompt string) (*chat.UpstreamTestResult, error)
}

func decodeJSON(r *http.Request, dst any) error {
	return handlerutil.DecodeJSON(r, dst)
}

// maxSystemPromptBytes matches MAX_SYSTEM_PROMPT_BYTES in frontend/app.js.
const maxSystemPromptBytes = 1024 * 1024

type AdminHandler struct {
	repo       *db.Repo
	chatTester ChatTester
	tokenSaver *shared.TokenSaverConfig
}

func NewAdminHandler(repo *db.Repo) *AdminHandler {
	return &AdminHandler{repo: repo}
}

func (h *AdminHandler) SetChatTester(tester ChatTester) {
	h.chatTester = tester
}

// SetTokenSaver attaches the live runtime TokenSaverConfig so settings updates
// take effect immediately without requiring a server restart.
func (h *AdminHandler) SetTokenSaver(ts *shared.TokenSaverConfig) {
	h.tokenSaver = ts
}

// GenerateRandomKey generates a secure random API key starting with "zy_".
func GenerateRandomKey() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return "zy_" + hex.EncodeToString(bytes), nil
}

// API Keys Management Handlers

func (h *AdminHandler) HandleGetKeys(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
	scope := r.URL.Query().Get("scope")
	accountType := r.URL.Query().Get("accountTypeId")
	createdFrom := r.URL.Query().Get("createdFrom")
	createdTo := r.URL.Query().Get("createdTo")
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 25
	}
	if pageSize > 100 {
		pageSize = 100
	}
	keys, total, err := h.repo.GetApiKeysPageFiltered(page, pageSize, scope, accountType, createdFrom, createdTo)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if keys == nil {
		keys = []*models.APIKey{}
	}
	masked := make([]*models.APIKey, 0, len(keys))
	for _, key := range keys {
		copy := *key
		copy.Key = maskAPIKey(key.Key)
		masked = append(masked, &copy)
	}
	totalPages := 0
	if total > 0 {
		totalPages = (total + pageSize - 1) / pageSize
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"keys": masked, "page": page, "pageSize": pageSize, "total": total, "totalPages": totalPages,
	})
}

const (
	secretActionWindow = time.Minute
	secretActionLimit  = 30
)

var secretRevealLimiter = struct {
	mu      sync.Mutex
	buckets map[string][]time.Time
}{buckets: make(map[string][]time.Time)}

func allowSecretReveal(ip string, now time.Time) bool {
	secretRevealLimiter.mu.Lock()
	defer secretRevealLimiter.mu.Unlock()
	cutoff := now.Add(-secretActionWindow)
	if len(secretRevealLimiter.buckets) > 2048 {
		for k, stamps := range secretRevealLimiter.buckets {
			if len(stamps) == 0 || stamps[len(stamps)-1].Before(cutoff) {
				delete(secretRevealLimiter.buckets, k)
			}
		}
	}
	existing := secretRevealLimiter.buckets[ip]
	kept := existing[:0]
	for _, ts := range existing {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= secretActionLimit {
		secretRevealLimiter.buckets[ip] = kept
		return false
	}
	kept = append(kept, now)
	secretRevealLimiter.buckets[ip] = kept
	return true
}

func setSecretNoStoreHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, private")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func requireVerifiedAdminSession(w http.ResponseWriter, r *http.Request) bool {
	setSecretNoStoreHeaders(w)
	ip := middleware.RequestClientIP(r)
	recordDenied := func(status int, detail string) {
		authlog.Record(db.AuthLogEntry{
			Event:     "api_key_reveal_denied",
			IP:        ip,
			Method:    r.Method,
			Path:      r.URL.Path,
			Status:    status,
			RequestID: middleware.GetRequestID(r),
			UserAgent: r.UserAgent(),
			Referer:   r.Referer(),
			Detail:    detail,
		})
	}

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		recordDenied(http.StatusMethodNotAllowed, "non-POST request rejected")
		handlerutil.WriteJSONError(w, http.StatusMethodNotAllowed, "POST method required")
		return false
	}
	if fetchSite := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); fetchSite != "" && strings.EqualFold(fetchSite, "cross-site") {
		recordDenied(http.StatusForbidden, "cross-site secret reveal rejected")
		handlerutil.WriteJSONError(w, http.StatusForbidden, "cross-site requests cannot reveal API keys")
		return false
	}
	if !middleware.BrowserOriginAllowed(r) {
		recordDenied(http.StatusForbidden, "untrusted browser origin rejected")
		handlerutil.WriteJSONError(w, http.StatusForbidden, "csrf_origin_forbidden")
		return false
	}

	cred := middleware.GetAuthenticatedApiKey(r)
	if cred != nil && cred.ID != "session-admin" {
		if cred.ID == "local-loopback" {
			recordDenied(http.StatusUnauthorized, "loopback without dashboard login rejected")
			handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Authenticated dashboard login session required to reveal or rotate API keys")
			return false
		}
		recordDenied(http.StatusForbidden, "non-admin key attempted secret reveal")
		handlerutil.WriteJSONError(w, http.StatusForbidden, "administrator dashboard session required")
		return false
	}

	token := middleware.ExtractAuthToken(r)
	if token == "" || !auth.ValidateSession(token) {
		recordDenied(http.StatusUnauthorized, "missing or invalid dashboard session token")
		handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Authenticated dashboard login session required to reveal or rotate API keys")
		return false
	}

	if !allowSecretReveal(ip, time.Now()) {
		recordDenied(http.StatusTooManyRequests, "secret reveal rate limit exceeded")
		w.Header().Set("Retry-After", "60")
		handlerutil.WriteJSONError(w, http.StatusTooManyRequests, "Too many key reveal requests. Please wait a minute.")
		return false
	}
	return true
}

// HandleRevealKey decrypts and returns a single API key exclusively for a verified
// authenticated dashboard login session over POST with anti-CSRF & no-store headers.
func (h *AdminHandler) HandleRevealKey(w http.ResponseWriter, r *http.Request) {
	if !requireVerifiedAdminSession(w, r) {
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing key id")
		return
	}
	secret, keyMeta, err := h.repo.RevealApiKeySecret(id)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrAPIKeyNotFound):
			handlerutil.WriteJSONError(w, http.StatusNotFound, "API key not found")
		case errors.Is(err, db.ErrLegacyKeyNotRecoverable):
			handlerutil.WriteJSONError(w, http.StatusGone, "Legacy hash-only key cannot be recovered; rotate this key to generate a copyable encrypted secret")
		default:
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to decrypt API key")
		}
		return
	}
	name := ""
	if keyMeta != nil && keyMeta.Name != nil {
		name = *keyMeta.Name
	}
	authlog.Record(db.AuthLogEntry{
		Event:     "api_key_revealed",
		IP:        middleware.RequestClientIP(r),
		Method:    r.Method,
		Path:      r.URL.Path,
		Status:    http.StatusOK,
		RequestID: middleware.GetRequestID(r),
		UserAgent: r.UserAgent(),
		Referer:   r.Referer(),
		Detail:    fmt.Sprintf("keyId=%s name=%s", id, name),
	})
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"id":  id,
		"key": secret,
	})
}

// HandleRotateKey generates a fresh secret for an existing API key while keeping its
// ID, name, active state, tier, and policy restrictions intact.
func (h *AdminHandler) HandleRotateKey(w http.ResponseWriter, r *http.Request) {
	if !requireVerifiedAdminSession(w, r) {
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing key id")
		return
	}
	if h.rejectBansosKey(w, id) {
		return
	}
	newSecret, err := GenerateRandomKey()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to generate rotated api key")
		return
	}
	updated, err := h.repo.RotateApiKey(id, newSecret)
	if err != nil {
		if errors.Is(err, db.ErrAPIKeyNotFound) {
			handlerutil.WriteJSONError(w, http.StatusNotFound, "API key not found")
			return
		}
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to rotate API key")
		return
	}
	name := ""
	if updated.Name != nil {
		name = *updated.Name
	}
	authlog.Record(db.AuthLogEntry{
		Event:     "api_key_rotated",
		IP:        middleware.RequestClientIP(r),
		Method:    r.Method,
		Path:      r.URL.Path,
		Status:    http.StatusOK,
		RequestID: middleware.GetRequestID(r),
		UserAgent: r.UserAgent(),
		Referer:   r.Referer(),
		Detail:    fmt.Sprintf("keyId=%s name=%s", id, name),
	})
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"id":          updated.ID,
		"name":        updated.Name,
		"key":         newSecret,
		"recoverable": true,
	})
}

func maskAPIKey(value string) string {
	if len(value) <= 10 {
		return "***"
	}
	return value[:7] + "..." + value[len(value)-4:]
}

// checkKeyLimits validates the expiry and budget of a key and normalizes the
// expiry to UTC. An empty expiry means the key never expires.
func checkKeyLimits(policy *models.KeyRestrictions, budget *int64) error {
	if budget != nil && *budget < 0 {
		return errors.New("token budget cannot be negative")
	}
	if policy == nil || policy.ExpiresAt == nil {
		return nil
	}
	if strings.TrimSpace(*policy.ExpiresAt) == "" {
		policy.ExpiresAt = nil
		return nil
	}
	expires, err := time.Parse(time.RFC3339, strings.TrimSpace(*policy.ExpiresAt))
	if err != nil {
		return errors.New("expiry is not a valid date")
	}
	normalized := expires.UTC().Format(time.RFC3339)
	policy.ExpiresAt = &normalized
	return nil
}

func (h *AdminHandler) HandleCreateKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name          string                  `json:"name"`
		MachineID     string                  `json:"machineId,omitempty"`
		AccountTypeID string                  `json:"accountTypeId,omitempty"`
		Restrictions  *models.KeyRestrictions `json:"restrictions,omitempty"`
		TokenBudget   *int64                  `json:"tokenBudget,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := checkKeyLimits(body.Restrictions, body.TokenBudget); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	keyStr, err := GenerateRandomKey()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to generate api key")
		return
	}

	id := "key_" + strings.ReplaceAll(uuid.NewString(), "-", "")

	var restrictionsStr *string
	if body.Restrictions != nil {
		b, _ := json.Marshal(body.Restrictions)
		s := string(b)
		restrictionsStr = &s
	}

	accountTypeID := strings.TrimSpace(body.AccountTypeID)
	if accountTypeID == "" {
		accountTypeID = "administrator"
	}
	if typ, err := h.repo.GetAccountType(accountTypeID); err != nil || typ == nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid accountTypeId: "+accountTypeID)
		return
	}

	apiKey, err := h.repo.CreateApiKey(id, keyStr, body.Name, body.MachineID, accountTypeID, restrictionsStr)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if body.TokenBudget != nil && *body.TokenBudget > 0 {
		if err := h.repo.SetKeyBudget(id, *body.TokenBudget, time.Now()); err != nil {
			// Never leave behind a key without the limit that was asked for.
			_ = h.repo.DeleteApiKey(id)
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to set the token budget")
			return
		}
		apiKey.TokenBudget = *body.TokenBudget
	}

	accountTypeVal := "administrator"
	if apiKey.AccountTypeID != nil && *apiKey.AccountTypeID != "" {
		accountTypeVal = *apiKey.AccountTypeID
	}

	handlerutil.WriteJSON(w, http.StatusCreated, map[string]any{
		"id": apiKey.ID, "name": apiKey.Name, "key": keyStr,
		"accountTypeId": accountTypeVal, "isActive": apiKey.IsActive,
		"restrictions": apiKey.Restrictions, "createdAt": apiKey.CreatedAt,
		"tokenBudget": apiKey.TokenBudget,
		"recoverable": true,
		"warning":     "Key encrypted at rest. Only authenticated dashboard sessions can reveal or copy it.",
	})
}

func (h *AdminHandler) HandleUpdateKey(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing key id")
		return
	}

	var body struct {
		Name          *string                 `json:"name,omitempty"`
		IsActive      *int                    `json:"isActive,omitempty"`
		AccountTypeID *string                 `json:"accountTypeId,omitempty"`
		Restrictions  *models.KeyRestrictions `json:"restrictions,omitempty"`
		TokenBudget   *int64                  `json:"tokenBudget,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if body.AccountTypeID != nil && strings.TrimSpace(*body.AccountTypeID) != "" {
		trimmed := strings.TrimSpace(*body.AccountTypeID)
		if typ, err := h.repo.GetAccountType(trimmed); err != nil || typ == nil {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid accountTypeId: "+trimmed)
			return
		}
		body.AccountTypeID = &trimmed
	}

	if h.rejectBansosKey(w, id) {
		return
	}
	if body.Restrictions != nil && body.Restrictions.ExpiresAt == nil {
		// A client that does not know about expiry must not remove it. An empty
		// string clears it on purpose.
		current, err := h.repo.GetApiKeyByID(id)
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to read API key")
			return
		}
		if current != nil {
			if policy, err := current.ParseRestrictions(); err == nil && policy != nil {
				body.Restrictions.ExpiresAt = policy.ExpiresAt
			}
		}
	}
	if err := checkKeyLimits(body.Restrictions, body.TokenBudget); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	var restrictionsStr *string
	if body.Restrictions != nil {
		b, _ := json.Marshal(body.Restrictions)
		s := string(b)
		restrictionsStr = &s
	}

	if err := h.repo.UpdateApiKey(id, body.Name, body.IsActive, body.AccountTypeID, restrictionsStr); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if body.TokenBudget != nil {
		if err := h.repo.SetKeyBudget(id, *body.TokenBudget, time.Now()); err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to set the token budget")
			return
		}
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *AdminHandler) HandleDeleteKey(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing key id")
		return
	}
	if h.rejectBansosKey(w, id) {
		return
	}
	if err := h.repo.DeleteApiKey(id); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Provider Connections Handlers

func (h *AdminHandler) HandleGetProviders(w http.ResponseWriter, r *http.Request) {
	provider := r.URL.Query().Get("provider")
	enabledBuiltIn, disabledBuiltIn := providers.BuiltInAvailability()
	summary := r.URL.Query().Get("summary") == "1" || r.URL.Query().Get("summary") == "true"
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if limit < 1 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	if summary {
		providerStats, statsErr := h.repo.GetProviderConnectionStats(provider, false, disabledBuiltIn...)
		if statsErr != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, statsErr.Error())
			return
		}
		nodes, nodesErr := h.repo.GetProviderNodes()
		if nodesErr != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, nodesErr.Error())
			return
		}
		includeConns := r.URL.Query().Get("includeConnections") != "0" && r.URL.Query().Get("includeConnections") != "false"
		connections := []*models.ProviderConnection{}
		total := 0
		if includeConns {
			connLimit := 0
			connOffset := 0
			if strings.TrimSpace(r.URL.Query().Get("limit")) != "" {
				connLimit = limit
				connOffset = offset
			}
			var err error
			connections, total, err = h.repo.GetProviderConnectionsPaginated(provider, false, true, connLimit, connOffset, disabledBuiltIn...)
			if err != nil {
				handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
			if connections == nil {
				connections = []*models.ProviderConnection{}
			}
		} else {
			for _, st := range providerStats {
				total += st["total"]
			}
		}
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"enabledBuiltInProviders": enabledBuiltIn,
			"connections":             connections,
			"total":                   total,
			"providerStats":           providerStats,
			"stats":                   providerStats,
			"nodes":                   nodes,
		})
		return
	}

	connections, total, err := h.repo.GetProviderConnectionsPaginated(provider, false, summary, limit, offset, disabledBuiltIn...)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if connections == nil {
		connections = []*models.ProviderConnection{}
	}
	providerStats, _ := h.repo.GetProviderConnectionStats(provider, false, disabledBuiltIn...)

	res := map[string]any{
		"enabledBuiltInProviders": enabledBuiltIn,
		"connections":             connections,
		"total":                   total,
		"providerStats":           providerStats,
		"page":                    (offset / limit) + 1,
		"pageSize":                limit,
		"totalPages":              (total + limit - 1) / limit,
	}
	res["limit"] = limit
	res["offset"] = offset
	res["hasMore"] = (offset + len(connections)) < total

	handlerutil.WriteJSON(w, http.StatusOK, res)
}

func (h *AdminHandler) HandleCreateProvider(w http.ResponseWriter, r *http.Request) {
	var conn models.ProviderConnection
	if err := decodeJSON(r, &conn); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !providers.IsProviderEnabled(conn.Provider) {
		handlerutil.WriteJSONError(w, http.StatusForbidden, "provider is disabled by ENABLED_PROVIDERS")
		return
	}
	if err := prepareProviderConnection(&conn, func() int { return h.nextProviderPriority(conn.Provider) }); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := h.repo.CreateProviderConnectionFull(&conn); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusCreated, conn)
}

// prepareProviderConnection validates a new connection and fills in defaults.
func prepareProviderConnection(conn *models.ProviderConnection, nextPriority func() int) error {
	if conn.ID == "" {
		bytes := make([]byte, 8)
		rand.Read(bytes)
		conn.ID = "conn-" + hex.EncodeToString(bytes)
	}
	if conn.AuthType == "" {
		conn.AuthType = "apikey"
	}
	if err := validateProviderConnectionCredentials(conn.AuthType, conn.Data); err != nil {
		return err
	}
	if conn.Name == nil || strings.TrimSpace(*conn.Name) == "" {
		name := generatedConnectionName(conn.Provider, conn.Email, conn.Data)
		conn.Name = &name
	}
	if conn.Priority == nil || *conn.Priority <= 0 {
		priority := nextPriority()
		conn.Priority = &priority
	}
	conn.IsActive = 1
	return nil
}

// validateProviderConnectionCredentials prevents a misleading successful
// create response when an OAuth modal is submitted before its exchange flow
// has produced an access token.
func validateProviderConnectionCredentials(authType, rawData string) error {
	if !strings.EqualFold(strings.TrimSpace(authType), "oauth") {
		return nil
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(rawData), &data); err != nil {
		return fmt.Errorf("invalid OAuth connection data")
	}
	for _, key := range []string{"accessToken", "apiKey", "token"} {
		if value, ok := data[key].(string); ok && strings.TrimSpace(value) != "" {
			return nil
		}
	}
	return fmt.Errorf("OAuth connection requires a non-empty accessToken")
}

func generatedConnectionName(provider string, email *string, rawData string) string {
	if email != nil && strings.TrimSpace(*email) != "" {
		return strings.TrimSpace(*email)
	}
	var data map[string]any
	_ = json.Unmarshal([]byte(rawData), &data)
	for _, field := range []string{"apiKey", "accessToken", "token", "sessionCookie"} {
		if value, ok := data[field].(string); ok && strings.TrimSpace(value) != "" {
			value = strings.TrimSpace(value)
			suffix := value
			if len(suffix) > 6 {
				suffix = suffix[len(suffix)-6:]
			}
			return fmt.Sprintf("%s account (%s)", provider, suffix)
		}
	}
	if strings.TrimSpace(provider) != "" {
		return fmt.Sprintf("%s account", provider)
	}
	return "provider account"
}

func (h *AdminHandler) nextProviderPriority(provider string) int {
	connections, err := h.repo.GetProviderConnections(provider, false)
	if err != nil {
		return 1
	}
	next := 1
	for _, connection := range connections {
		if connection.Priority != nil && *connection.Priority >= next {
			next = *connection.Priority + 1
		}
	}
	return next
}

func (h *AdminHandler) HandleGetProvider(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	conn, err := h.repo.GetProviderConnectionByID(id)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if conn == nil {
		handlerutil.WriteJSONError(w, http.StatusNotFound, "provider connection not found")
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, conn)
}

func (h *AdminHandler) HandleUpdateProvider(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing provider connection id")
		return
	}

	existing, err := h.repo.GetProviderConnectionByID(id)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		handlerutil.WriteJSONError(w, http.StatusNotFound, "provider connection not found")
		return
	}

	var raw map[string]any
	if err := decodeJSON(r, &raw); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if v, ok := raw["provider"].(string); ok && v != "" {
		existing.Provider = v
	}
	if v, ok := raw["authType"].(string); ok && v != "" {
		existing.AuthType = v
	}
	if v, ok := raw["name"].(string); ok {
		existing.Name = &v
	}
	if v, ok := raw["email"].(string); ok {
		existing.Email = &v
	}
	if v, ok := raw["priority"].(float64); ok {
		p := int(v)
		existing.Priority = &p
	}
	if v, ok := raw["isActive"].(float64); ok {
		existing.IsActive = int(v)
	} else if v, ok := raw["isActive"].(bool); ok {
		if v {
			existing.IsActive = 1
		} else {
			existing.IsActive = 0
		}
	}
	if v, ok := raw["data"].(string); ok {
		existing.Data = v
	} else if proxyPoolId, ok := raw["proxyPoolId"]; ok {
		var d map[string]any
		_ = json.Unmarshal([]byte(existing.Data), &d)
		if d == nil {
			d = make(map[string]any)
		}
		if proxyPoolId == nil || proxyPoolId == "__none__" {
			delete(d, "proxyPoolId")
		} else if ps, ok := proxyPoolId.(string); ok {
			d["proxyPoolId"] = ps
		}
		nb, _ := json.Marshal(d)
		existing.Data = string(nb)
	}

	if err := h.repo.UpdateProviderConnection(existing); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, existing)
}

// HandleFetchProviderConnectionModels fetches available models from the provider upstream endpoint,
// merging with official catalog models and custom models so admins always have a complete list.
func (h *AdminHandler) HandleFetchProviderConnectionModels(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "connection id or provider id is required")
		return
	}

	var conn *models.ProviderConnection
	conn, _ = h.repo.GetProviderConnectionByID(id)
	if conn == nil {
		if conns, err := h.repo.GetProviderConnections(id, true); err == nil && len(conns) > 0 {
			conn = conns[0]
		}
	}

	var connData map[string]any
	if conn != nil && conn.Data != "" {
		_ = json.Unmarshal([]byte(conn.Data), &connData)
	}
	if connData == nil {
		connData = make(map[string]any)
	}

	apiKey, _ := connData["apiKey"].(string)
	if accessToken, _ := connData["accessToken"].(string); accessToken != "" {
		apiKey = accessToken
	}
	baseUrl, _ := connData["baseUrl"].(string)
	provider := id
	if conn != nil {
		provider = conn.Provider
	}

	canonical := strings.ToLower(provider)
	if mapped, ok := providers.ProviderAliasMap[canonical]; ok {
		canonical = mapped
	}
	if canonical == "google" {
		canonical = "gemini"
	}

	if !providers.IsProviderEnabled(canonical) {
		handlerutil.WriteJSONError(w, http.StatusForbidden, "provider is disabled by ENABLED_PROVIDERS")
		return
	}

	// If provider is a custom node, get baseUrl from node if empty
	if baseUrl == "" {
		if node, nodeData, err := h.repo.GetProviderNodeByID(provider); err == nil && node != nil && nodeData != nil && nodeData.BaseURL != "" {
			baseUrl = nodeData.BaseURL
		}
	}
	if baseUrl == "" {
		if node, nodeData, err := h.repo.GetProviderNodeByID(id); err == nil && node != nil && nodeData != nil && nodeData.BaseURL != "" {
			baseUrl = nodeData.BaseURL
		}
	}
	if baseUrl == "" {
		if node, nodeData, err := h.repo.GetProviderNodeByPrefix(id); err == nil && node != nil && nodeData != nil && nodeData.BaseURL != "" {
			baseUrl = nodeData.BaseURL
		}
	}

	// Fallback to KnownProviders endpoint if baseUrl is still empty
	if baseUrl == "" {
		if known, ok := providers.KnownProviders[canonical]; ok {
			if strings.Contains(known.BaseURL, "/chat/completions") {
				baseUrl = strings.TrimSuffix(known.BaseURL, "/chat/completions")
			} else if strings.Contains(known.BaseURL, "/messages") {
				baseUrl = strings.TrimSuffix(known.BaseURL, "/messages")
			} else {
				baseUrl = known.BaseURL
			}
			if apiKey == "" && (known.NoAuth || known.DefaultAPIKey != "") {
				apiKey = known.DefaultAPIKey
			}
		}
	}

	seen := make(map[string]int)
	var result []map[string]any
	sourcePriority := map[string]int{"catalog": 1, "custom": 2, "upstream": 3}

	addModel := func(mID, source string) {
		mID = strings.TrimSpace(mID)
		if mID == "" {
			return
		}
		priority := sourcePriority[source]
		if existingPriority, ok := seen[mID]; ok {
			if priority <= existingPriority {
				return
			}
			for _, item := range result {
				if item["id"] == mID {
					item["source"] = source
					break
				}
			}
			seen[mID] = priority
			return
		}
		seen[mID] = priority
		result = append(result, map[string]any{
			"id":     mID,
			"name":   mID,
			"source": source,
		})
	}
	liveFetchAttempted := false
	liveFetchSucceeded := false
	liveFetchStatus := 0
	cachedOnly := r.URL.Query().Get("cached") == "1"

	// 1. Load persisted upstream inventory or fetch live from upstream
	if cachedOnly {
		if saved, ok, err := h.repo.GetProviderFetchedInventory(canonical); err == nil && ok {
			liveFetchSucceeded = true
			for _, mID := range saved {
				addModel(mID, "upstream")
			}
		} else if canonical != provider {
			if saved, ok, err := h.repo.GetProviderFetchedInventory(provider); err == nil && ok {
				liveFetchSucceeded = true
				for _, mID := range saved {
					addModel(mID, "upstream")
				}
			}
		}
	} else if canonical == "antigravity" && conn != nil {
		liveFetchAttempted = true
		agModels, status, ok := fetchAntigravityAvailableModels(r.Context(), h.repo, conn, connData)
		liveFetchStatus = status
		if ok {
			liveFetchSucceeded = true
			for _, mID := range agModels {
				addModel(mID, "upstream")
			}
		}
	} else if canonical == "freepi" {
		// FreePi does not expose GET /v1/models (returns 404); use local catalog + custom models.
		liveFetchAttempted = false
	} else if baseUrl != "" && (canonical != "zcode-pass" || conn != nil) {
		liveFetchAttempted = true
		client := http.DefaultClient
		modelsURL := strings.TrimRight(baseUrl, "/") + "/models"
		var staticHeaders map[string]string
		var err error
		if canonical == "zcode-pass" {
			client, modelsURL, staticHeaders, err = h.zcodePassInventoryRoute(conn, baseUrl)
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		var req *http.Request
		if err == nil {
			req, err = http.NewRequestWithContext(ctx, http.MethodGet, modelsURL, nil)
		}
		if err == nil {
			for key, value := range staticHeaders {
				req.Header.Set(key, value)
			}
			if apiKey != "" {
				req.Header.Set("Authorization", "Bearer "+apiKey)
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err == nil {
				defer resp.Body.Close()
				liveFetchStatus = resp.StatusCode
				if resp.StatusCode < 400 {
					var respObj struct {
						Data   []map[string]any `json:"data"`
						Models []map[string]any `json:"models"`
					}
					if err := json.NewDecoder(resp.Body).Decode(&respObj); err == nil {
						modelsList := respObj.Data
						if len(modelsList) == 0 {
							modelsList = respObj.Models
						}
						liveFetchSucceeded = true
						for _, m := range modelsList {
							mID, _ := m["id"].(string)
							if mID == "" {
								mID, _ = m["name"].(string)
							}
							addModel(mID, "upstream")
						}
					}
				}
			}
		}
	}

	if !cachedOnly && liveFetchSucceeded {
		upstreamIDs := make([]string, 0, len(result))
		for _, item := range result {
			if item["source"] == "upstream" {
				if mID, ok := item["id"].(string); ok && mID != "" {
					upstreamIDs = append(upstreamIDs, mID)
				}
			}
		}
		_ = h.repo.SetProviderFetchedInventory(canonical, upstreamIDs)
	}

	// 2. Add catalog models as fallback when no persisted/live upstream models exist
	if !(liveFetchSucceeded && (cachedOnly || canonical == "antigravity")) {
		for _, catModel := range providers.OfficialProviderModels[canonical] {
			addModel(catModel, "catalog")
		}
		if canonical != provider {
			for _, catModel := range providers.OfficialProviderModels[provider] {
				addModel(catModel, "catalog")
			}
		}
	}

	// 3. Add custom models from database
	if customList, err := h.repo.GetCustomModelsByProvider(provider); err == nil {
		for _, cm := range customList {
			addModel(cm, "custom")
		}
	}
	if canonical != provider {
		if customList, err := h.repo.GetCustomModelsByProvider(canonical); err == nil {
			for _, cm := range customList {
				addModel(cm, "custom")
			}
		}
	}

	sourceCounts := map[string]int{"upstream": 0, "catalog": 0, "custom": 0}
	for _, item := range result {
		if source, ok := item["source"].(string); ok {
			sourceCounts[source]++
		}
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"provider": provider,
		"models":   result,
		"inventory": map[string]any{
			"liveFetchAttempted": liveFetchAttempted,
			"liveFetchSucceeded": liveFetchSucceeded,
			"liveFetchStatus":    liveFetchStatus,
			"sourceCounts":       sourceCounts,
		},
	})
}

// zcodePassInventoryRoute uses the same account and proxy settings as chat,
// with the read-only model inventory as the upstream target.
func (h *AdminHandler) zcodePassInventoryRoute(conn *models.ProviderConnection, baseURL string) (*http.Client, string, map[string]string, error) {
	router, ok := h.chatTester.(*chat.ChatHandler)
	if !ok {
		router = chat.NewChatHandler(h.repo)
	}
	_, connData, err := router.GetBestConnection(conn.Provider, conn.ID, nil, "")
	if err != nil {
		return nil, "", nil, err
	}
	connData.BaseURL = strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/chat/completions") + "/models"
	cfg, err := router.GetProviderConfig(conn.Provider, connData)
	if err != nil {
		return nil, "", nil, err
	}
	return router.GetClientForConnection(connData), cfg.BaseURL, cfg.StaticHeaders, nil
}

func fetchAntigravityAvailableModels(ctx context.Context, repo *db.Repo, conn *models.ProviderConnection, connData map[string]any) ([]string, int, bool) {
	oauthData := providers.ParseOAuthConnection(connData)
	if oauthData == nil {
		return nil, 0, false
	}
	token := oauthData.AccessToken
	if token == "" {
		token, _ = connData["apiKey"].(string)
	}
	projectID := oauthData.ProjectID
	client := &http.Client{Timeout: 12 * time.Second}

	refreshToken := func() bool {
		if oauthData.RefreshToken == "" {
			return false
		}
		refresher := oauth.Get("antigravity")
		if refresher == nil {
			return false
		}
		res, err := refresher(ctx, &oauth.Params{
			Client:       client,
			Provider:     "antigravity",
			RefreshToken: oauthData.RefreshToken,
			AccessToken:  token,
		})
		if err != nil || res == nil || res.AccessToken == "" {
			return false
		}
		token = res.AccessToken
		if res.ProjectID != "" {
			projectID = res.ProjectID
		}
		if repo != nil && conn != nil && repo.RawDB() != nil {
			update := oauth.BuildConnectionUpdate(res)
			for k, v := range update {
				connData[k] = v
			}
			if res.ProjectID != "" {
				connData["projectId"] = res.ProjectID
			}
			if raw, err := json.Marshal(connData); err == nil {
				_, _ = repo.RawDB().Exec("UPDATE providerConnections SET data = ?, updatedAt = ? WHERE id = ?",
					string(raw), time.Now().UTC().Format(time.RFC3339), conn.ID)
			}
		}
		return true
	}

	if (token == "" || oauthData.IsExpired()) && !refreshToken() && token == "" {
		return nil, http.StatusUnauthorized, false
	}

	endpoints := []string{
		"https://daily-cloudcode-pa.googleapis.com/v1internal:fetchAvailableModels",
		"https://cloudcode-pa.googleapis.com/v1internal:fetchAvailableModels",
	}
	reqBody := []byte("{}")
	if projectID != "" {
		if b, err := json.Marshal(map[string]string{"project": projectID}); err == nil {
			reqBody = b
		}
	}

	lastStatus := 0
	refreshedAfterUnauthorized := false
	for _, endpoint := range endpoints {
		for attempt := 0; attempt < 2; attempt++ {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
			if err != nil {
				break
			}
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("User-Agent", "antigravity/hub/2.33.0 darwin/arm64")
			req.Header.Set("X-Client-Name", "antigravity")

			resp, err := client.Do(req)
			if err != nil {
				break
			}
			lastStatus = resp.StatusCode
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
			resp.Body.Close()

			if (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) && !refreshedAfterUnauthorized && refreshToken() {
				refreshedAfterUnauthorized = true
				continue
			}
			if resp.StatusCode >= 400 || readErr != nil {
				break
			}

			var decoded struct {
				Models map[string]struct {
					IsInternal bool `json:"isInternal"`
				} `json:"models"`
			}
			if err := json.Unmarshal(body, &decoded); err != nil || len(decoded.Models) == 0 {
				break
			}

			ids := make([]string, 0, len(decoded.Models))
			for id, info := range decoded.Models {
				if info.IsInternal || strings.HasPrefix(id, "chat_") || strings.HasPrefix(id, "tab_") {
					continue
				}
				ids = append(ids, id)
			}
			sort.Strings(ids)
			return ids, resp.StatusCode, true
		}
	}
	return nil, lastStatus, false
}

// ProviderTestResult represents the outcome of an upstream model ping test.
type ProviderTestResult struct {
	Status     string `json:"status"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	LatencyMs  int64  `json:"latencyMs"`
	StatusCode int    `json:"statusCode,omitempty"`
	Reply      string `json:"reply,omitempty"`
	Message    string `json:"message"`
	Error      string `json:"error,omitempty"`
}

func (h *AdminHandler) testProviderModel(ctx context.Context, id, model, prompt string) (*ProviderTestResult, error) {
	var conn *models.ProviderConnection
	conn, _ = h.repo.GetProviderConnectionByID(id)
	if conn == nil {
		if conns, err := h.repo.GetProviderConnections(id, true); err == nil && len(conns) > 0 {
			conn = conns[0]
		}
	}

	canonicalLookup := strings.ToLower(id)
	if mapped, ok := providers.ProviderAliasMap[canonicalLookup]; ok {
		canonicalLookup = mapped
	}
	if canonicalLookup == "google" {
		canonicalLookup = "gemini"
	}
	if conn == nil && canonicalLookup != id {
		if conns, err := h.repo.GetProviderConnections(canonicalLookup, true); err == nil && len(conns) > 0 {
			conn = conns[0]
		}
	}

	provider := id
	var pinnedConnID string
	if conn != nil {
		provider = conn.Provider
		pinnedConnID = conn.ID
	}

	if !providers.IsProviderEnabled(provider) {
		return &ProviderTestResult{Status: "error", Provider: provider, Model: model, StatusCode: http.StatusForbidden, Message: "provider is disabled by ENABLED_PROVIDERS"}, nil
	}

	if h.chatTester != nil {
		res, err := h.chatTester.TestProviderModel(ctx, provider, pinnedConnID, model, prompt)
		if err == nil && res != nil {
			return &ProviderTestResult{
				Status:     res.Status,
				Provider:   res.Provider,
				Model:      res.Model,
				LatencyMs:  res.LatencyMs,
				StatusCode: res.StatusCode,
				Reply:      res.Reply,
				Message:    res.Message,
				Error:      res.Error,
			}, nil
		}
	}

	canonical := strings.ToLower(provider)
	if mapped, ok := providers.ProviderAliasMap[canonical]; ok {
		canonical = mapped
	}
	if canonical == "google" {
		canonical = "gemini"
	}

	var connData map[string]any
	if conn != nil && conn.Data != "" {
		_ = json.Unmarshal([]byte(conn.Data), &connData)
	}
	if connData == nil {
		connData = make(map[string]any)
	}

	apiKey, _ := connData["apiKey"].(string)
	if accessToken, _ := connData["accessToken"].(string); accessToken != "" {
		apiKey = accessToken
	}
	baseUrl, _ := connData["baseUrl"].(string)
	proxyPoolId, _ := connData["proxyPoolId"].(string)

	if baseUrl == "" {
		if node, nodeData, err := h.repo.GetProviderNodeByID(provider); err == nil && node != nil && nodeData != nil && nodeData.BaseURL != "" {
			baseUrl = nodeData.BaseURL
		}
	}
	if baseUrl == "" {
		if node, nodeData, err := h.repo.GetProviderNodeByID(id); err == nil && node != nil && nodeData != nil && nodeData.BaseURL != "" {
			baseUrl = nodeData.BaseURL
		}
	}

	var cfg providers.ProviderConfig
	if known, ok := providers.KnownProviders[canonical]; ok {
		cfg = known
		if baseUrl != "" {
			cfg.BaseURL = baseUrl
		}
		if apiKey == "" && (known.NoAuth || known.DefaultAPIKey != "") {
			apiKey = known.DefaultAPIKey
			if apiKey == "" {
				apiKey = "public"
			}
		}
	} else if baseUrl != "" {
		cfg = providers.ProviderConfig{
			BaseURL:    baseUrl,
			AuthHeader: "Authorization",
			AuthScheme: "bearer",
		}
	} else {
		return &ProviderTestResult{
			Status:   "error",
			Provider: provider,
			Model:    model,
			Error:    fmt.Sprintf("no endpoint configuration found for provider '%s'", provider),
			Message:  fmt.Sprintf("Provider '%s' has no known upstream endpoint", provider),
		}, nil
	}

	if !strings.HasSuffix(cfg.BaseURL, "/chat/completions") && !strings.HasSuffix(cfg.BaseURL, "/messages") {
		cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/") + "/chat/completions"
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	if proxyPoolId != "" && proxyPoolId != "__none__" {
		if pool, err := h.repo.GetProxyPool(proxyPoolId); err == nil && pool != nil && len(pool.URLs) > 0 {
			if parsedProxy, err := url.Parse(pool.URLs[0]); err == nil {
				transport.Proxy = http.ProxyURL(parsedProxy)
			}
		}
	}

	client := &http.Client{
		Timeout:   15 * time.Second,
		Transport: transport,
	}

	reqPayload := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "user", "content": prompt},
		},
		"max_tokens": 16,
		"stream":     false,
	}
	bodyBytes, _ := json.Marshal(reqPayload)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.BaseURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return &ProviderTestResult{
			Status:   "error",
			Provider: provider,
			Model:    model,
			Error:    err.Error(),
			Message:  "Failed to create request: " + err.Error(),
		}, nil
	}

	req.Header.Set("Content-Type", "application/json")
	if !cfg.NoAuth && apiKey != "" {
		switch cfg.AuthScheme {
		case "raw":
			req.Header.Set(cfg.AuthHeader, apiKey)
		default:
			header := cfg.AuthHeader
			if header == "" {
				header = "Authorization"
			}
			req.Header.Set(header, "Bearer "+apiKey)
		}
	}
	if canonical == "anthropic" {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	for k, v := range cfg.StaticHeaders {
		req.Header.Set(k, v)
	}

	start := time.Now()
	resp, err := client.Do(req)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		return &ProviderTestResult{
			Status:    "error",
			Provider:  provider,
			Model:     model,
			LatencyMs: latencyMs,
			Error:     err.Error(),
			Message:   fmt.Sprintf("Connection failed: %v", err),
		}, nil
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 400 {
		errMsg := fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
		return &ProviderTestResult{
			Status:     "error",
			Provider:   provider,
			Model:      model,
			StatusCode: resp.StatusCode,
			LatencyMs:  latencyMs,
			Error:      errMsg,
			Message:    errMsg,
		}, nil
	}

	var respObj struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	_ = json.Unmarshal(respBody, &respObj)
	reply := ""
	if len(respObj.Choices) > 0 {
		reply = strings.TrimSpace(respObj.Choices[0].Message.Content)
	} else if len(respObj.Content) > 0 {
		reply = strings.TrimSpace(respObj.Content[0].Text)
	}
	if reply == "" {
		reply = "OK"
	}

	return &ProviderTestResult{
		Status:     "ok",
		Provider:   provider,
		Model:      model,
		StatusCode: resp.StatusCode,
		LatencyMs:  latencyMs,
		Reply:      reply,
		Message:    fmt.Sprintf("Model responded in %dms", latencyMs),
	}, nil
}

// HandleTestProviderModel handles POST /api/providers/{id}/test-model.
func (h *AdminHandler) HandleTestProviderModel(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if strings.TrimSpace(id) == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "provider or connection id is required")
		return
	}

	var reqBody struct {
		Model  string `json:"model"`
		Prompt string `json:"prompt"`
	}
	if err := decodeJSON(r, &reqBody); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	reqBody.Model = strings.TrimSpace(reqBody.Model)
	if reqBody.Model == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "model is required")
		return
	}
	prompt := strings.TrimSpace(reqBody.Prompt)
	if prompt == "" {
		prompt = "hi"
	}

	res, _ := h.testProviderModel(r.Context(), id, reqBody.Model, prompt)
	handlerutil.WriteJSON(w, http.StatusOK, res)
}

func (h *AdminHandler) HandleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := h.repo.DeleteProviderConnection(id); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Combos Handlers

func (h *AdminHandler) HandleGetCombos(w http.ResponseWriter, r *http.Request) {
	combos, err := h.repo.GetCombos()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if combos == nil {
		combos = []*models.Combo{}
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"combos": combos,
	})
}

func (h *AdminHandler) HandleCreateCombo(w http.ResponseWriter, r *http.Request) {
	var combo models.Combo
	if err := decodeJSON(r, &combo); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if combo.ID == "" {
		bytes := make([]byte, 8)
		rand.Read(bytes)
		combo.ID = "combo-" + hex.EncodeToString(bytes)
	}
	if combo.Strategy == "" {
		combo.Strategy = "fallback"
	}
	if err := h.validateComboAliases(combo.Models); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.repo.CreateCombo(&combo); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusCreated, combo)
}

func (h *AdminHandler) HandleUpdateCombo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var combo models.Combo
	if err := decodeJSON(r, &combo); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	combo.ID = id
	if err := h.validateComboAliases(combo.Models); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.repo.UpdateCombo(&combo); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, combo)
}

func (h *AdminHandler) validateComboAliases(raw string) error {
	var members []string
	if err := json.Unmarshal([]byte(raw), &members); err != nil || len(members) == 0 {
		return fmt.Errorf("combo must contain a non-empty JSON array of model aliases or provider/model targets")
	}
	for _, member := range members {
		member = strings.TrimSpace(member)
		if member == "" {
			return fmt.Errorf("combo members cannot be empty")
		}
		if strings.Contains(member, "/") {
			parts := strings.SplitN(member, "/", 2)
			if strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" || strings.ContainsAny(member, " \t\r\n") {
				return fmt.Errorf("combo member %q must be a valid provider/model target", member)
			}
			continue
		}
		target, err := h.repo.GetModelAlias(member)
		if err != nil || strings.TrimSpace(target) == "" || strings.HasPrefix(strings.ToLower(strings.TrimSpace(target)), "combo:") {
			return fmt.Errorf("combo member %q is not a direct published alias or provider/model target", member)
		}
	}
	return nil
}

func (h *AdminHandler) HandleDeleteCombo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := h.repo.DeleteCombo(id); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Settings Handlers

func (h *AdminHandler) HandleGetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := h.repo.GetSettings()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if settings != nil {
		copySettings := *settings
		copySettings.Password = nil
		handlerutil.WriteJSON(w, http.StatusOK, &copySettings)
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, settings)
}

func (h *AdminHandler) HandleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 6<<20)
	var body map[string]any
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if days, ok := body["usageRetentionDays"]; ok {
		if v, isNumber := days.(float64); !isNumber || v != float64(int(v)) || !db.ValidUsageRetention(int(v)) {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, fmt.Sprintf("usage history must be kept forever (0) or for at least %d days", db.MinUsageRetentionDays))
			return
		}
	}
	// Preserve the stored password hash so settings updates cannot wipe or overwrite it raw.
	delete(body, "password")
	if existing, err := h.repo.GetSettings(); err == nil && existing != nil && existing.Password != nil && *existing.Password != "" {
		body["password"] = *existing.Password
	}
	b, err := json.Marshal(body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to encode settings")
		return
	}
	if err := h.repo.SaveSettings(&models.Setting{ID: 1, Data: string(b)}); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if h.tokenSaver != nil {
		if saved, err := h.repo.GetSettings(); err == nil && saved != nil {
			h.tokenSaver.SetRTK(saved.RTKEnabled)
			h.tokenSaver.SetCaveman(saved.CavemanEnabled, saved.CavemanLevel)
			h.tokenSaver.SetPonytail(saved.PonytailEnabled, saved.PonytailLevel)
		}
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Proxy Pools Handlers

func (h *AdminHandler) HandleGetProxyPools(w http.ResponseWriter, r *http.Request) {
	pools, err := h.repo.GetProxyPools()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var out []map[string]any
	for _, p := range pools {
		item := map[string]any{
			"id":         p.ID,
			"isActive":   p.IsActive == 1,
			"testStatus": p.TestStatus,
			"createdAt":  p.CreatedAt,
			"updatedAt":  p.UpdatedAt,
		}
		var extra map[string]any
		if json.Unmarshal([]byte(p.Data), &extra) == nil {
			for k, v := range extra {
				item[k] = v
			}
		}
		if item["name"] == nil || item["name"] == "" {
			item["name"] = p.ID
		}
		out = append(out, item)
	}
	if out == nil {
		out = []map[string]any{}
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"proxyPools": out,
	})
}

func (h *AdminHandler) HandleCreateProxyPool(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	id, _ := body["id"].(string)
	if id == "" {
		bytes := make([]byte, 8)
		rand.Read(bytes)
		id = "pool-" + hex.EncodeToString(bytes)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	dataBytes, _ := json.Marshal(body)
	testStatus := "unknown"
	pool := models.ProxyPool{
		ID:         id,
		IsActive:   1,
		TestStatus: &testStatus,
		Data:       string(dataBytes),
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := h.repo.CreateProxyPool(&pool); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusCreated, pool)
}

func (h *AdminHandler) HandleDeleteProxyPool(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := h.repo.DeleteProxyPool(id); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// HandleTestProxyPool tests a proxy pool (HTTP/SOCKS5 proxy or Vercel/Cloudflare/Deno relay).
// POST /api/proxy-pools/{id}/test
func (h *AdminHandler) HandleTestProxyPool(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "proxy pool id is required")
		return
	}

	var pool *models.ProxyPool
	pools, err := h.repo.GetProxyPools()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, p := range pools {
		if p.ID == id {
			pool = p
			break
		}
	}
	if pool == nil {
		handlerutil.WriteJSONError(w, http.StatusNotFound, "proxy pool not found")
		return
	}

	result, err := h.testProxyPool(r.Context(), pool)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, result)
}

// testProxyPool tests one pool and stores the result.
func (h *AdminHandler) testProxyPool(ctx context.Context, pool *models.ProxyPool) (map[string]any, error) {
	var extra map[string]any
	if json.Unmarshal([]byte(pool.Data), &extra) == nil && extra != nil {
		// parsed
	} else {
		extra = make(map[string]any)
	}

	proxyUrl, _ := extra["proxyUrl"].(string)
	if proxyUrl == "" {
		proxyUrl, _ = extra["url"].(string)
	}
	if proxyUrl == "" {
		if urls, ok := extra["urls"].([]any); ok {
			for _, u := range urls {
				if s, ok := u.(string); ok && strings.TrimSpace(s) != "" {
					proxyUrl = strings.TrimSpace(s)
					break
				}
			}
		}
	}
	pType, _ := extra["type"].(string)
	if pType == "" {
		pType = "http"
	}

	client := &http.Client{Timeout: 10 * time.Second}
	start := time.Now()
	var testOk bool
	var testStatusStr string
	var errStr string
	var httpStatus int

	if pType == "vercel" || pType == "cloudflare" || pType == "deno" {
		// Test Serverless Relay
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, proxyUrl, nil)
		if err != nil {
			errStr = err.Error()
		} else {
			req.Header.Set("x-relay-target", "https://httpbin.org")
			req.Header.Set("x-relay-path", "/get")
			resp, doErr := client.Do(req)
			if doErr != nil {
				errStr = doErr.Error()
			} else {
				defer resp.Body.Close()
				httpStatus = resp.StatusCode
				testOk = resp.StatusCode < 400
				if !testOk {
					errStr = fmt.Sprintf("Relay returned HTTP %d", resp.StatusCode)
				}
			}
		}
	} else {
		// Test standard HTTP / SOCKS proxy
		if proxyUrl != "" {
			if proxyURLParsed, err := url.Parse(proxyUrl); err == nil {
				transport := &http.Transport{
					Proxy:             http.ProxyURL(proxyURLParsed),
					DisableKeepAlives: true,
				}
				proxyClient := &http.Client{
					Transport: transport,
					Timeout:   10 * time.Second,
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://google.com", nil)
				if err != nil {
					errStr = err.Error()
				} else {
					resp, doErr := proxyClient.Do(req)
					if doErr != nil {
						errStr = doErr.Error()
					} else {
						defer resp.Body.Close()
						httpStatus = resp.StatusCode
						testOk = resp.StatusCode < 400
					}
				}
			} else {
				errStr = "Invalid proxy URL: " + err.Error()
			}
		} else {
			errStr = "No proxy URL configured"
		}
	}

	// The browser went away, so a failure here says nothing about the proxy.
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	elapsedMs := time.Since(start).Milliseconds()
	now := time.Now().UTC().Format(time.RFC3339)

	if testOk {
		testStatusStr = "active"
		extra["lastError"] = nil
	} else {
		testStatusStr = "error"
		if errStr == "" {
			errStr = "Proxy connection test failed"
		}
		extra["lastError"] = errStr
	}
	extra["lastTestedAt"] = now

	// Update record in SQLite
	dataBytes, _ := json.Marshal(extra)
	pool.Data = string(dataBytes)
	pool.TestStatus = &testStatusStr
	if testOk {
		pool.IsActive = 1
	}
	pool.UpdatedAt = now

	if _, err := h.repo.RawDB().Exec(
		`UPDATE proxyPools SET isActive = ?, testStatus = ?, data = ?, updatedAt = ? WHERE id = ?`,
		pool.IsActive, testStatusStr, pool.Data, pool.UpdatedAt, pool.ID,
	); err != nil {
		return nil, err
	}

	return map[string]any{
		"ok":         testOk,
		"status":     httpStatus,
		"error":      errStr,
		"elapsedMs":  elapsedMs,
		"testedAt":   now,
		"testStatus": testStatusStr,
	}, nil
}

// Model Aliases Handlers

func (h *AdminHandler) HandleGetModelAliases(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("page") != "" {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		pageSize, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
		records, total, err := h.repo.GetModelAliasRecordsPage(page, pageSize, r.URL.Query().Get("q"), r.URL.Query().Get("provider"))
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to load model aliases")
			return
		}
		aliases := make(map[string]string, len(records))
		for _, record := range records {
			if record.IsActive != 1 {
				continue
			}
			if record.Provider == "__combo__" {
				aliases[record.Alias] = "combo:" + record.UpstreamModel
			} else {
				aliases[record.Alias] = record.Provider + "/" + record.UpstreamModel
			}
		}
		if page < 1 {
			page = 1
		}
		if pageSize < 1 || pageSize > 100 {
			pageSize = 25
		}
		totalPages := (total + pageSize - 1) / pageSize
		if totalPages < 1 {
			totalPages = 1
		}
		providerCounts, totalAll, _ := h.repo.GetModelAliasProviderCounts()
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"aliases":        aliases,
			"records":        records,
			"page":           page,
			"pageSize":       pageSize,
			"total":          total,
			"totalAll":       totalAll,
			"totalPages":     totalPages,
			"providerCounts": providerCounts,
			"q":              r.URL.Query().Get("q"),
			"provider":       r.URL.Query().Get("provider"),
		})
		return
	}
	aliases, err := h.repo.GetModelAliases()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	records, recordsErr := h.repo.GetModelAliasRecords()
	if recordsErr != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, recordsErr.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"aliases": aliases, "records": records})
}

func (h *AdminHandler) HandleSetModelAlias(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Alias            string   `json:"alias"`
		Target           string   `json:"target"`
		Provider         string   `json:"provider"`
		UpstreamModel    string   `json:"upstreamModel"`
		ConnectionID     *string  `json:"connectionId,omitempty"`
		Capabilities     []string `json:"capabilities,omitempty"`
		IsActive         *int     `json:"isActive,omitempty"`
		Kind             string   `json:"kind,omitempty"`
		ComboName        string   `json:"comboName,omitempty"`
		Strategy         string   `json:"strategy,omitempty"`
		Members          []string `json:"members,omitempty"`
		SystemPrompt     *string  `json:"systemPrompt,omitempty"`
		SystemPromptMode string   `json:"systemPromptMode,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(body.Alias) == "" {
		body.Alias = chi.URLParam(r, "alias")
	}
	body.Alias = strings.TrimSpace(body.Alias)
	body.Target = strings.TrimSpace(body.Target)
	if body.Alias == "" || strings.Contains(body.Alias, "/") {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "alias must be a non-empty bare client model ID")
		return
	}
	var conflictingAlias string
	err := h.repo.RawDB().QueryRow(`
		SELECT alias FROM (
			SELECT alias FROM modelAliases
			UNION ALL
			SELECT key AS alias FROM kv WHERE scope = 'modelAliases'
		) WHERE lower(alias) = lower(?) LIMIT 1`, body.Alias).Scan(&conflictingAlias)
	if err != nil && err != sql.ErrNoRows {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to validate model alias uniqueness")
		return
	}
	if err == nil && conflictingAlias != body.Alias {
		handlerutil.WriteJSONError(w, http.StatusConflict, "model_alias_conflict: alias IDs are case-insensitive")
		return
	}
	if !strings.EqualFold(strings.TrimSpace(body.Kind), "composite") {
		if strings.TrimSpace(body.Target) == "" && strings.TrimSpace(body.Provider) != "" && strings.TrimSpace(body.UpstreamModel) != "" {
			body.Target = strings.TrimSpace(body.Provider) + "/" + strings.TrimSpace(body.UpstreamModel)
		}
		if strings.HasPrefix(strings.ToLower(body.Target), "combo:") {
			if strings.TrimSpace(body.Target[len("combo:"):]) == "" {
				handlerutil.WriteJSONError(w, http.StatusBadRequest, "combo alias target must name a combo")
				return
			}
		} else if parts := strings.SplitN(body.Target, "/", 2); len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "target must contain exactly one provider mapping and an upstream model ID")
			return
		}
	}
	if r.Method == http.MethodPost {
		if existing, err := h.repo.GetModelAlias(body.Alias); err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		} else if existing != "" {
			handlerutil.WriteJSONError(w, http.StatusConflict, "model_alias_conflict: alias already exists; use PUT to update it")
			return
		}
	}
	if strings.EqualFold(strings.TrimSpace(body.Kind), "composite") {
		if r.Method != http.MethodPost {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "composite aliases must be created with POST")
			return
		}
		membersJSON, err := json.Marshal(body.Members)
		if err != nil || len(body.Members) == 0 {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "composite alias requires at least one member")
			return
		}
		if err := h.validateComboAliases(string(membersJSON)); err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		comboName := strings.TrimSpace(body.ComboName)
		if comboName == "" {
			comboName = body.Alias
		}
		strategy := strings.TrimSpace(body.Strategy)
		if strategy == "" {
			strategy = "fallback"
		}
		comboIDBytes := make([]byte, 8)
		_, _ = rand.Read(comboIDBytes)
		combo := &models.Combo{
			ID:       "combo-" + hex.EncodeToString(comboIDBytes),
			Name:     comboName,
			Models:   string(membersJSON),
			Strategy: strategy,
		}
		active := 1
		if body.IsActive != nil {
			active = *body.IsActive
		}
		if err := h.repo.CreateCompositeAlias(body.Alias, combo, active); err != nil {
			handlerutil.WriteJSONError(w, http.StatusConflict, err.Error())
			return
		}
		if body.SystemPrompt != nil {
			if len(*body.SystemPrompt) > maxSystemPromptBytes {
				handlerutil.WriteJSONError(w, http.StatusBadRequest, "systemPrompt exceeds 1MB limit")
				return
			}
			_ = h.repo.UpdateModelAliasSystemPrompt(body.Alias, *body.SystemPrompt, body.SystemPromptMode)
		}
		handlerutil.WriteJSON(w, http.StatusCreated, map[string]any{"status": "created", "alias": body.Alias, "kind": "composite", "combo": combo})
		return
	}
	if body.SystemPrompt != nil && len(*body.SystemPrompt) > maxSystemPromptBytes {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "systemPrompt exceeds 1MB limit")
		return
	}
	var setErr error
	if strings.TrimSpace(body.Provider) != "" && strings.TrimSpace(body.UpstreamModel) != "" {
		active := 1
		if body.IsActive != nil {
			active = *body.IsActive
		}
		setErr = h.repo.SetModelAliasRecord(body.Alias, body.Provider, body.UpstreamModel, body.ConnectionID, body.Capabilities, active)
	} else {
		setErr = h.repo.SetModelAlias(body.Alias, body.Target)
	}
	if err := setErr; err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if body.SystemPrompt != nil {
		if err := h.repo.UpdateModelAliasSystemPrompt(body.Alias, *body.SystemPrompt, body.SystemPromptMode); err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *AdminHandler) HandleDeleteModelAlias(w http.ResponseWriter, r *http.Request) {
	alias := chi.URLParam(r, "alias")
	if err := h.repo.DeleteModelAlias(alias); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *AdminHandler) HandleBulkDeleteModelAliases(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Aliases   []string `json:"aliases"`
		DeleteAll bool     `json:"deleteAll"`
	}
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if body.DeleteAll {
		deleted, err := h.repo.DeleteAllModelAliases()
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "deleted": deleted})
		return
	}
	if len(body.Aliases) == 0 {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "aliases list must not be empty")
		return
	}
	deleted, err := h.repo.BulkDeleteModelAliases(body.Aliases)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "deleted": deleted})
}

func (h *AdminHandler) HandleDeleteProviderInventoryModel(w http.ResponseWriter, r *http.Request) {
	provider := strings.TrimSpace(chi.URLParam(r, "id"))
	modelID := strings.TrimSpace(r.URL.Query().Get("model"))
	if modelID == "" {
		var body struct {
			Model string `json:"model"`
			ID    string `json:"id"`
		}
		if err := decodeJSON(r, &body); err == nil {
			modelID = strings.TrimSpace(body.Model)
			if modelID == "" {
				modelID = strings.TrimSpace(body.ID)
			}
		}
	}
	if provider == "" || modelID == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "provider and model are required")
		return
	}
	if err := h.deleteInventoryModels(provider, []string{modelID}); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *AdminHandler) deleteInventoryModels(provider string, modelIDs []string) error {
	canonical := strings.ToLower(provider)
	if mapped, ok := providers.ProviderAliasMap[canonical]; ok {
		canonical = mapped
	}
	if canonical == "google" {
		canonical = "gemini"
	}
	names := []string{canonical}
	if canonical != provider {
		names = append(names, provider)
	}
	for _, name := range names {
		for _, modelID := range modelIDs {
			if err := h.repo.DeleteCustomModel(name, strings.TrimSpace(modelID), "llm"); err != nil {
				return err
			}
		}
		if err := h.repo.DeleteProviderFetchedInventoryModels(name, modelIDs); err != nil {
			return err
		}
	}
	return nil
}

func (h *AdminHandler) HandleTestModelAlias(w http.ResponseWriter, r *http.Request) {
	alias := chi.URLParam(r, "alias")
	if strings.TrimSpace(alias) == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing alias parameter")
		return
	}
	target, err := h.repo.GetModelAlias(alias)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if strings.TrimSpace(target) == "" {
		handlerutil.WriteJSONError(w, http.StatusNotFound, "model alias not found: "+alias)
		return
	}
	rec, _ := h.repo.GetModelAliasRecord(alias)
	provider := ""
	upstreamModel := ""
	if rec != nil {
		provider = rec.Provider
		upstreamModel = rec.UpstreamModel
	} else if parts := strings.SplitN(target, "/", 2); len(parts) == 2 {
		provider = parts[0]
		upstreamModel = parts[1]
	} else if strings.HasPrefix(strings.ToLower(target), "combo:") {
		provider = "__combo__"
		upstreamModel = strings.TrimPrefix(target, "combo:")
	}

	if r.URL.Query().Get("live") == "true" {
		if provider != "" && upstreamModel != "" && provider != "__combo__" {
			testRes, _ := h.testProviderModel(r.Context(), provider, upstreamModel, "ping")
			if testRes != nil {
				handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
					"status":        testRes.Status,
					"alias":         alias,
					"target":        target,
					"provider":      provider,
					"upstreamModel": upstreamModel,
					"resolved":      true,
					"latencyMs":     testRes.LatencyMs,
					"statusCode":    testRes.StatusCode,
					"reply":         testRes.Reply,
					"error":         testRes.Error,
					"message":       testRes.Message,
				})
				return
			}
		}
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"status":        "ok",
		"alias":         alias,
		"target":        target,
		"provider":      provider,
		"upstreamModel": upstreamModel,
		"resolved":      true,
		"message":       fmt.Sprintf("Alias '%s' resolves to %s / %s", alias, provider, upstreamModel),
	})
}

// HandlePreviewModelPolicy evaluates a draft API-key policy against published
// aliases without creating or mutating a key.
func (h *AdminHandler) HandlePreviewModelPolicy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AccountTypeID string                 `json:"accountTypeId,omitempty"`
		Models        []string               `json:"models"`
		Restrictions  models.KeyRestrictions `json:"restrictions"`
	}
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(body.Models) == 0 {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "models must contain at least one published alias")
		return
	}
	restrictionsJSON, _ := json.Marshal(body.Restrictions)
	restrictionsText := string(restrictionsJSON)
	typeID := strings.TrimSpace(body.AccountTypeID)
	key := &models.APIKey{IsActive: 1, Restrictions: &restrictionsText, AccountTypeID: &typeID}
	results := make([]map[string]any, 0, len(body.Models))
	for _, alias := range body.Models {
		alias = strings.TrimSpace(alias)
		result := map[string]any{"alias": alias, "allowed": false}
		if alias == "" || strings.Contains(alias, "/") {
			result["reason"] = "provider_prefix_forbidden_or_invalid_alias"
			results = append(results, result)
			continue
		}
		target, err := h.repo.GetModelAlias(alias)
		if err != nil || target == "" {
			result["reason"] = "model_alias_required"
			results = append(results, result)
			continue
		}
		provider := target
		if parts := strings.SplitN(target, "/", 2); len(parts) == 2 {
			provider = parts[0]
		}
		if typeID != "" && typeID != "administrator" {
			allowed, err := h.repo.IsAliasAllowedForAccountType(typeID, alias)
			if err != nil || !allowed {
				result["reason"] = "unauthorized_model_for_tier"
				results = append(results, result)
				continue
			}
		}
		if err := auth.ValidateKeyPolicy(key, alias, provider); err != nil {
			result["reason"] = err.Error()
		} else {
			result["allowed"] = true
			result["reason"] = "allowed"
		}
		results = append(results, result)
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"results": results})
}

// HandleSecuritySummary returns aggregate security state without returning
// secrets, hashes, credentials, or raw log payloads.
func (h *AdminHandler) HandleSecuritySummary(w http.ResponseWriter, r *http.Request) {
	var totalKeys, hashedKeys, encryptedKeys, legacyPlain, legacyHashed, clientKeys, userKeys, inactiveKeys int
	if err := h.repo.RawDB().QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN keyHash IS NOT NULL AND trim(keyHash)<>'' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN encryptedKey IS NOT NULL AND trim(encryptedKey)<>'' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN userId IS NULL AND (clientId IS NULL OR trim(clientId)='') AND keyHash IS NULL AND key IS NOT NULL THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN userId IS NULL AND (clientId IS NULL OR trim(clientId)='') AND keyHash IS NOT NULL THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN clientId IS NOT NULL AND trim(clientId)<>'' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN userId IS NOT NULL THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN isActive=0 THEN 1 ELSE 0 END), 0)
		FROM apiKeys`).Scan(&totalKeys, &hashedKeys, &encryptedKeys, &legacyPlain, &legacyHashed, &clientKeys, &userKeys, &inactiveKeys); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to load security summary")
		return
	}
	result := map[string]any{
		"totalKeys":              totalKeys,
		"hashedKeys":             hashedKeys,
		"encryptedKeys":          encryptedKeys,
		"legacyGatewayPlaintext": legacyPlain,
		"legacyGatewayHashed":    legacyHashed,
		"clientKeys":             clientKeys,
		"userKeys":               userKeys,
		"inactiveKeys":           inactiveKeys,
	}
	var marker string
	if err := h.repo.RawDB().QueryRow(`SELECT COALESCE(value,'') FROM _meta WHERE key = 'migration.api_keys_hash.v1'`).Scan(&marker); err != nil {
		marker = ""
	}
	result["migrationMarker"] = marker
	handlerutil.WriteJSON(w, http.StatusOK, result)
}

// Custom Models Handlers

func (h *AdminHandler) HandleGetCustomModels(w http.ResponseWriter, r *http.Request) {
	provider := r.URL.Query().Get("provider")
	if provider != "" {
		models, err := h.repo.GetCustomModelsByProvider(provider)
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"customModels": models})
		return
	}

	entries, err := h.repo.GetCustomModels()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"customModels": entries})
}

func (h *AdminHandler) HandleAddCustomModel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider      string `json:"provider"`
		ProviderAlias string `json:"providerAlias"`
		ID            string `json:"id"`
		Model         string `json:"model"`
		Type          string `json:"type"`
		Kind          string `json:"kind"`
		Name          string `json:"name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	provider := body.Provider
	if provider == "" {
		provider = body.ProviderAlias
	}
	modelID := body.ID
	if modelID == "" {
		modelID = body.Model
	}
	if modelID == "" {
		modelID = body.Name
	}
	mType := body.Type
	if mType == "" {
		mType = body.Kind
	}
	if mType == "" {
		mType = "llm"
	}
	name := body.Name
	if name == "" {
		name = modelID
	}

	if provider == "" || modelID == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "provider/providerAlias and id/model are required")
		return
	}
	exists, err := h.repo.CustomModelExists(provider, modelID, mType)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if exists {
		handlerutil.WriteJSONError(w, http.StatusConflict, "model id sudah ada pada provider ini; gunakan model id yang berbeda")
		return
	}
	if err := h.repo.AddCustomModel(provider, modelID, mType, name); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusCreated, map[string]any{
		"status":        "created",
		"id":            modelID,
		"providerAlias": provider,
		"type":          mType,
		"name":          name,
	})
}

func (h *AdminHandler) HandleDeleteCustomModel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider      string `json:"provider"`
		ProviderAlias string `json:"providerAlias"`
		ID            string `json:"id"`
		Model         string `json:"model"`
		Type          string `json:"type"`
	}
	if err := decodeJSON(r, &body); err == nil {
		provider := body.Provider
		if provider == "" {
			provider = body.ProviderAlias
		}
		modelID := body.ID
		if modelID == "" {
			modelID = body.Model
		}
		if provider != "" && modelID != "" {
			mType := body.Type
			if mType == "" {
				mType = "llm"
			}
			if err := h.repo.DeleteCustomModel(provider, modelID, mType); err != nil {
				handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
			handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
			return
		}
	}

	// Query params support (e.g. ?providerAlias=...&id=...&type=...)
	qProv := r.URL.Query().Get("providerAlias")
	if qProv == "" {
		qProv = r.URL.Query().Get("provider")
	}
	qID := r.URL.Query().Get("id")
	if qID == "" {
		qID = r.URL.Query().Get("model")
	}
	if qProv != "" && qID != "" {
		mType := r.URL.Query().Get("type")
		if mType == "" {
			mType = "llm"
		}
		_ = h.repo.DeleteCustomModel(qProv, qID, mType)
		handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}

	key := r.URL.Query().Get("key")
	if key == "" {
		key = chi.URLParam(r, "key")
	}
	if key != "" {
		parts := strings.Split(key, "|")
		if len(parts) >= 2 {
			mType := "llm"
			if len(parts) >= 3 {
				mType = parts[2]
			}
			_ = h.repo.DeleteCustomModel(parts[0], parts[1], mType)
			handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
			return
		}
	}

	handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing provider and id")
}

// Provider Nodes (OpenAI & Anthropic Compatible)

func (h *AdminHandler) HandleGetProviderNodes(w http.ResponseWriter, r *http.Request) {
	nodes, err := h.repo.GetProviderNodes()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var out []map[string]any
	for _, n := range nodes {
		item := map[string]any{
			"id":        n.ID,
			"type":      n.Type,
			"name":      n.Name,
			"createdAt": n.CreatedAt,
			"updatedAt": n.UpdatedAt,
		}
		var data map[string]any
		if json.Unmarshal([]byte(n.Data), &data) == nil {
			for k, v := range data {
				item[k] = v
			}
		}
		out = append(out, item)
	}
	if out == nil {
		out = []map[string]any{}
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"nodes": out})
}

func (h *AdminHandler) HandleCreateProviderNode(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	id, _ := body["id"].(string)
	nodeType, _ := body["type"].(string)
	name, _ := body["name"].(string)
	if nodeType == "" {
		nodeType = "openai-compatible"
	}
	if name == "" {
		name = "Custom Node"
	}
	if id == "" {
		prefix, _ := body["prefix"].(string)
		if prefix == "" {
			prefix = "custom"
		}
		id = fmt.Sprintf("%s-%s-%d", nodeType, prefix, time.Now().UnixNano()%100000)
	}

	data := make(map[string]any)
	for k, v := range body {
		if k != "id" && k != "type" && k != "name" {
			data[k] = v
		}
	}

	node, err := h.repo.CreateProviderNode(id, nodeType, name, data)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusCreated, node)
}

func (h *AdminHandler) HandleUpdateProviderNode(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing node id")
		return
	}
	var body map[string]any
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name, _ := body["name"].(string)
	data := make(map[string]any)
	for k, v := range body {
		if k != "id" && k != "type" && k != "name" {
			data[k] = v
		}
	}
	if err := h.repo.UpdateProviderNode(id, name, data); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *AdminHandler) HandleDeleteProviderNode(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing node id")
		return
	}
	if err := h.repo.DeleteProviderNode(id); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *AdminHandler) HandleValidateProviderNode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseURL string `json:"baseUrl"`
		APIKey  string `json:"apiKey"`
		Type    string `json:"type"`
		ModelID string `json:"modelId"`
	}
	if err := decodeJSON(r, &body); err != nil || body.BaseURL == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "baseUrl is required")
		return
	}

	client := &http.Client{Timeout: 10 * time.Second}
	normalizedBase := strings.TrimRight(strings.TrimSpace(body.BaseURL), "/")

	// 1. Anthropic Compatible Validation
	if body.Type == "anthropic-compatible" {
		if strings.HasSuffix(normalizedBase, "/messages") {
			normalizedBase = strings.TrimSuffix(normalizedBase, "/messages")
		}
		modelsUrl := normalizedBase + "/models"
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, modelsUrl, nil)
		if err != nil {
			handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"valid": false, "error": "invalid endpoint URL"})
			return
		}
		if body.APIKey != "" {
			req.Header.Set("x-api-key", body.APIKey)
			req.Header.Set("anthropic-version", "2023-06-01")
			req.Header.Set("Authorization", "Bearer "+body.APIKey)
		}
		resp, err := client.Do(req)
		if err == nil {
			defer resp.Body.Close()
			if resp.StatusCode < 400 {
				handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"valid": true, "status": resp.StatusCode})
				return
			}
			if resp.StatusCode == 401 || resp.StatusCode == 403 {
				handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"valid": false, "error": "API key unauthorized (HTTP " + fmt.Sprint(resp.StatusCode) + ")"})
				return
			}
		}

		// Fallback: test inference via /messages or /chat/completions
		testModel := body.ModelID
		if testModel == "" {
			testModel = "claude-3-5-sonnet-20241022"
		}
		msgBody := map[string]any{
			"model":      testModel,
			"max_tokens": 1,
			"messages":   []map[string]string{{"role": "user", "content": "ping"}},
		}
		b, _ := json.Marshal(msgBody)
		reqPost, err := http.NewRequestWithContext(r.Context(), http.MethodPost, normalizedBase+"/messages", bytes.NewReader(b))
		if err == nil {
			reqPost.Header.Set("Content-Type", "application/json")
			if body.APIKey != "" {
				reqPost.Header.Set("x-api-key", body.APIKey)
				reqPost.Header.Set("anthropic-version", "2023-06-01")
				reqPost.Header.Set("Authorization", "Bearer "+body.APIKey)
			}
			respPost, errPost := client.Do(reqPost)
			if errPost == nil {
				defer respPost.Body.Close()
				if respPost.StatusCode < 400 {
					handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"valid": true, "status": respPost.StatusCode, "method": "messages"})
					return
				}
				handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"valid": false, "error": fmt.Sprintf("Inference check returned HTTP %d", respPost.StatusCode)})
				return
			}
		}

		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"valid": false, "error": "Could not connect to Anthropic compatible endpoint"})
		return
	}

	// 2. OpenAI Compatible Validation (Default)
	modelsUrl := normalizedBase + "/models"
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, modelsUrl, nil)
	if err != nil {
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"valid": false, "error": "invalid endpoint URL"})
		return
	}
	if body.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+body.APIKey)
	}
	resp, err := client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode < 400 {
			handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"valid": true, "status": resp.StatusCode})
			return
		}
		if resp.StatusCode == 401 || resp.StatusCode == 403 {
			handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"valid": false, "error": "API key unauthorized (HTTP " + fmt.Sprint(resp.StatusCode) + ")"})
			return
		}
	}

	// Fallback: test inference via /chat/completions
	testModel := body.ModelID
	if testModel == "" {
		testModel = "gpt-4o-mini"
	}
	chatBody := map[string]any{
		"model":      testModel,
		"max_tokens": 1,
		"messages":   []map[string]string{{"role": "user", "content": "ping"}},
	}
	b, _ := json.Marshal(chatBody)
	reqPost, err := http.NewRequestWithContext(r.Context(), http.MethodPost, normalizedBase+"/chat/completions", bytes.NewReader(b))
	if err == nil {
		reqPost.Header.Set("Content-Type", "application/json")
		if body.APIKey != "" {
			reqPost.Header.Set("Authorization", "Bearer "+body.APIKey)
		}
		respPost, errPost := client.Do(reqPost)
		if errPost == nil {
			defer respPost.Body.Close()
			if respPost.StatusCode < 400 {
				handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"valid": true, "status": respPost.StatusCode, "method": "chat"})
				return
			}
			handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"valid": false, "error": fmt.Sprintf("Chat check returned HTTP %d", respPost.StatusCode)})
			return
		}
	}

	if err != nil {
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"valid": false, "error": "endpoint validation failed"})
		return
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"valid": false, "error": "Endpoint unreachable or invalid response"})
}

// Provider Prefixes Handlers

func (h *AdminHandler) HandleGetProviderPrefixes(w http.ResponseWriter, r *http.Request) {
	prefixes, err := h.repo.GetProviderPrefixes()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"prefixes": prefixes})
}

func (h *AdminHandler) HandleSetProviderPrefix(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider string `json:"provider"`
		Prefix   string `json:"prefix"`
	}
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if body.Provider == "" || body.Prefix == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "provider and prefix are required")
		return
	}
	if err := h.repo.SetProviderPrefix(body.Provider, body.Prefix); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok", "provider": body.Provider, "prefix": body.Prefix})
}

func (h *AdminHandler) HandleDeleteProviderPrefix(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	if provider == "" {
		var body struct {
			Provider string `json:"provider"`
		}
		if err := decodeJSON(r, &body); err == nil && body.Provider != "" {
			provider = body.Provider
		}
	}
	if provider == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing provider")
		return
	}
	if err := h.repo.DeleteProviderPrefix(provider); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Full Database Backup & Migration Handlers

func (h *AdminHandler) HandleExportDatabase(w http.ResponseWriter, r *http.Request) {
	backup, err := h.repo.ExportDB()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to export database: "+err.Error())
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="zyrouter-backup-%s.json"`, time.Now().Format("2006-01-02")))
	handlerutil.WriteJSON(w, http.StatusOK, backup)
}

func (h *AdminHandler) HandleImportDatabase(w http.ResponseWriter, r *http.Request) {
	var backup db.DatabaseBackup
	if err := decodeJSON(r, &backup); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid backup JSON payload: "+err.Error())
		return
	}
	summary, err := h.repo.ImportDB(&backup)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to restore database: "+err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"success": true, "message": "Database restored successfully", "summary": summary})
}
