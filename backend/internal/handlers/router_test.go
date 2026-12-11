package handlers

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/auth"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/providers"
)

func setupTestDB(t *testing.T) (*sql.DB, func()) {
	tmpFile, err := os.CreateTemp("", "test_router_*.sqlite")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	tmpFile.Close()

	database, err := db.OpenDatabase(tmpFile.Name())
	if err != nil {
		os.Remove(tmpFile.Name())
		t.Fatalf("OpenDatabase failed: %v", err)
	}

	cleanup := func() {
		database.Close()
		os.Remove(tmpFile.Name())
	}
	return database, cleanup
}

func TestSetupRoutes(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()

	repo := db.NewRepo(database)
	r := chi.NewRouter()
	SetupRoutes(r, repo, nil)

	for _, route := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/chat/completions"}, {http.MethodPost, "/v1/chat/completions"},
		{http.MethodPost, "/messages"}, {http.MethodPost, "/v1/messages"},
		{http.MethodGet, "/models"}, {http.MethodGet, "/v1/models"},
		{http.MethodGet, "/models/info"}, {http.MethodGet, "/v1/models/info"},
	} {
		req := httptest.NewRequest(route.method, route.path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code == http.StatusMethodNotAllowed || w.Code == http.StatusNotFound {
			t.Errorf("expected %s %s route to be registered, got status %d", route.method, route.path, w.Code)
		}
	}

	for _, path := range []string{"/images/generations", "/headroom/status", "/api/mitm/status", "/cli-tools/all-statuses"} {
		req := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
			t.Errorf("expected retired route %s to be unavailable, got status %d", path, w.Code)
		}
	}
	for _, path := range []string{"/models/image", "/v1/models/embedding", "/models/video"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Errorf("expected retired model kind %s to be unavailable, got status %d", path, w.Code)
		}
	}
}

func TestBuiltInProviderAllowlistPreservesCustomNodes(t *testing.T) {
	providers.ConfigureEnabled([]string{"ag", "mistral", "zcode"})
	t.Cleanup(func() { providers.ConfigureEnabled(nil) })
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	for _, nodeType := range []string{"openai-compatible", "anthropic-compatible"} {
		if _, err := repo.CreateProviderNode(nodeType+"-test", nodeType, nodeType, map[string]any{"prefix": nodeType}); err != nil {
			t.Fatal(err)
		}
	}
	for _, provider := range []string{"mistral", "openai", "oa", "openai-compatible-test", "anthropic-compatible-test"} {
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, isActive, data, createdAt, updatedAt)
			VALUES (?, ?, 'apikey', 1, '{}', '2026-01-01', '2026-01-01')`, provider, provider); err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec(`INSERT INTO modelAliases (id, alias, provider, upstreamModel, isActive, createdAt, updatedAt)
			VALUES (?, ?, ?, 'example', 1, '2026-01-01', '2026-01-01')`, provider, "model-"+provider, provider); err != nil {
			t.Fatal(err)
		}
	}

	router := chi.NewRouter()
	SetupRoutes(router, repo, nil)
	for _, query := range []string{"?summary=1", "?limit=1"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/providers"+query, nil))
		var payload struct {
			EnabledBuiltInProviders []string
			Total                   int
			ProviderStats           map[string]map[string]int
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || strings.Join(payload.EnabledBuiltInProviders, ",") != "antigravity,mistral,zcode" || payload.Total != 3 {
			t.Fatalf("unexpected provider catalog: %d %s", rec.Code, rec.Body)
		}
		for _, id := range []string{"mistral", "openai-compatible-test", "anthropic-compatible-test"} {
			if payload.ProviderStats[id]["active"] != 1 {
				t.Errorf("missing active provider %s: %v", id, payload.ProviderStats)
			}
		}
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	for _, alias := range []string{"model-anthropic-compatible-test", "model-mistral", "model-openai-compatible-test"} {
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"`+alias+`"`) {
			t.Errorf("missing published alias %s: %d %s", alias, rec.Code, rec.Body)
		}
	}
	for _, alias := range []string{"model-oa", "model-openai"} {
		if strings.Contains(rec.Body.String(), `"`+alias+`"`) {
			t.Errorf("disabled model is still published: %s", alias)
		}
	}

	for _, path := range []string{"/api/providers/openai/models?cached=1", "/api/oauth/codex/authorize", "/v1/models/info?id=model-openai"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusForbidden {
			t.Errorf("expected disabled provider on %s to return 403, got %d: %s", path, rec.Code, rec.Body)
		}
	}
}

func TestZCodePassInventoryUsesConfiguredProxy(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target, path := r.Header.Get("X-Relay-Target"), r.Header.Get("X-Relay-Path")
		if r.Method != http.MethodGet || target != "https://api.z.ai" || path != "/api/coding/paas/v4/models" {
			t.Errorf("unexpected upstream inventory route: %s %s%s", r.Method, target, path)
		}
		if r.Header.Get("Authorization") != "Bearer mock-coding-plan-key" {
			t.Error("model inventory request is missing the account's bearer credential")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"id":"mock-live-inventory-model"}]}`)
	}))
	defer proxy.Close()
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	pool, err := repo.InsertProxyPool(db.ProxyPoolData{Name: "Coding Plan test proxy", Type: "vercel", ProxyURL: proxy.URL})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{"apiKey": "mock-coding-plan-key", "proxyPoolId": pool["id"]})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, isActive, data, createdAt, updatedAt)
		VALUES ('coding-plan-test', 'zcode-pass', 'apikey', 1, ?, '2026-01-01', '2026-01-01')`, string(data)); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	SetupRoutes(router, repo, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/providers/zcode-pass/models", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "mock-live-inventory-model") {
		t.Fatalf("proxied live model was not returned: %d %s", rec.Code, rec.Body)
	}
}

func TestAuthLogoutRejectsCrossOriginBrowserRequest(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	r := chi.NewRouter()
	SetupServerRouter(r, db.NewRepo(database), nil)
	req := httptest.NewRequest(http.MethodPost, "http://panel.example.invalid/api/auth/logout", nil)
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected cross-origin logout to be rejected, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestApiKeyWithAdministratorTierCannotAccessAdminOrAuditRoutes(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	// Create an API key with accountTypeId: "administrator" (e.g. zy_fe004beb...)
	keyStr := "zy_fe004beb071ff1b5853fe6695b282c06"
	if _, err := repo.CreateApiKey("key-admin-tier", keyStr, "Admin Tier Test Key", "mac-1", "administrator", nil); err != nil {
		t.Fatal(err)
	}

	r := chi.NewRouter()
	SetupServerRouter(r, repo, nil)

	for _, route := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/keys"},
		{http.MethodGet, "/api/settings/database"},
		{http.MethodGet, "/api/auth-logs"},
		{http.MethodGet, "/api/system/overview"},
		{http.MethodGet, "/api/topology/map"},
		{http.MethodPost, "/proxy-pools/vercel-deploy"},
	} {
		req := httptest.NewRequest(route.method, "http://example.invalid"+route.path, nil)
		req.Header.Set("Authorization", "Bearer "+keyStr)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected admin-tier API key to be denied %s %s, got %d: %s", route.method, route.path, rec.Code, rec.Body.String())
		}
	}
}

func TestLoginRequiresExplicitDashboardPassword(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"123456"}`))
	rec := httptest.NewRecorder()
	HandleAuthLogin(db.NewRepo(database))(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected default password to be rejected, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "123456") {
		t.Fatalf("login error should not disclose a default password: %s", rec.Body.String())
	}
}

func TestLoginRejectsNonObjectOrMissingPasswordBody(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	handler := HandleAuthLogin(db.NewRepo(database))
	for _, body := range []string{"null", `"string"`, "[]", `{"wrong":""}`} {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s: expected 400, got %d", body, rec.Code)
		}
	}
}

func TestLoginReportsRemainingAttemptsAndLockout(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	settings, err := repo.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	hash := auth.HashPassword("correct-password")
	settings.Password = &hash
	if err := repo.UpdateSettingsData(settings); err != nil {
		t.Fatal(err)
	}
	handler := HandleAuthLogin(repo)
	ip := "198.51.100.77"
	for want := 4; want >= 1; want-- {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"wrong-password"}`))
		req.RemoteAddr = ip + ":1234"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("X-Login-Attempts-Remaining") != strconv.Itoa(want) {
			t.Fatalf("attempt %d: status=%d remaining=%q", 5-want, rec.Code, rec.Header().Get("X-Login-Attempts-Remaining"))
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"wrong-password"}`))
	req.RemoteAddr = ip + ":5678"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("X-Login-Attempts-Remaining") != "0" || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("lockout response missing metadata: status=%d remaining=%q retry=%q", rec.Code, rec.Header().Get("X-Login-Attempts-Remaining"), rec.Header().Get("Retry-After"))
	}
}

func TestAuthLogin_ExternalSpoofedHeadersCannotBypassLockout(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	settings, err := repo.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	hash := auth.HashPassword("secure-master-password")
	settings.Password = &hash
	if err := repo.UpdateSettingsData(settings); err != nil {
		t.Fatal(err)
	}
	handler := HandleAuthLogin(repo)

	// An external attacker attempting to brute-force while rotating X-Real-IP headers
	externalIP := "203.0.113.88"
	for attempt := 1; attempt <= 4; attempt++ {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"bad-password"}`))
		req.RemoteAddr = externalIP + ":45678"
		req.Header.Set("X-Real-IP", fmt.Sprintf("10.0.0.%d", attempt))
		req.Header.Set("CF-Connecting-IP", fmt.Sprintf("1.1.1.%d", attempt))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		wantRemaining := strconv.Itoa(5 - attempt)
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("X-Login-Attempts-Remaining") != wantRemaining {
			t.Fatalf("attempt %d: status=%d remaining=%q (expected %s)", attempt, rec.Code, rec.Header().Get("X-Login-Attempts-Remaining"), wantRemaining)
		}
	}

	// 5th attempt from same socket IP with yet another spoofed IP must trigger lockout
	lockoutReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"bad-password"}`))
	lockoutReq.RemoteAddr = externalIP + ":45678"
	lockoutReq.Header.Set("X-Real-IP", "10.0.0.99")
	lockoutReq.Header.Set("CF-Connecting-IP", "1.1.1.99")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, lockoutReq)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("attacker bypassed lockout via spoofed headers; status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Login-Attempts-Remaining") != "0" {
		t.Fatalf("expected 0 attempts remaining, got %q", rec.Header().Get("X-Login-Attempts-Remaining"))
	}
}

func TestAuthLogin_ProxyPreservesClientLockoutSeparation(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	settings, err := repo.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	hash := auth.HashPassword("secure-master-password")
	settings.Password = &hash
	if err := repo.UpdateSettingsData(settings); err != nil {
		t.Fatal(err)
	}
	handler := HandleAuthLogin(repo)

	// Legitimate requests arriving through Cloudflare Tunnel (127.0.0.1)
	proxyAddr := "127.0.0.1:8080"
	client1 := "198.51.100.91"
	client2 := "198.51.100.92"

	// Lock out Client 1
	for attempt := 1; attempt <= 5; attempt++ {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"wrong"}`))
		req.RemoteAddr = proxyAddr
		req.Header.Set("CF-Connecting-IP", client1)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
	}

	// Client 1 should now be locked
	reqBlocked := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"wrong"}`))
	reqBlocked.RemoteAddr = proxyAddr
	reqBlocked.Header.Set("CF-Connecting-IP", client1)
	recBlocked := httptest.NewRecorder()
	handler.ServeHTTP(recBlocked, reqBlocked)
	if recBlocked.Code != http.StatusTooManyRequests {
		t.Fatalf("client1 should be locked out, got status=%d", recBlocked.Code)
	}

	// Client 2 arriving through the same reverse proxy must NOT be locked out
	reqClean := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"wrong"}`))
	reqClean.RemoteAddr = proxyAddr
	reqClean.Header.Set("CF-Connecting-IP", client2)
	recClean := httptest.NewRecorder()
	handler.ServeHTTP(recClean, reqClean)
	if recClean.Code != http.StatusUnauthorized || recClean.Header().Get("X-Login-Attempts-Remaining") != "4" {
		t.Fatalf("client2 should have 4 attempts remaining, got code=%d remaining=%q", recClean.Code, recClean.Header().Get("X-Login-Attempts-Remaining"))
	}
}

func TestAPIKeyRevealAndRotateRequireVerifiedDashboardSession(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	rawKey := "zy_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if _, err := repo.CreateApiKey("key-reveal-guard", rawKey, "Reveal Guard Key", "", "administrator", nil); err != nil {
		t.Fatal(err)
	}

	r := chi.NewRouter()
	SetupServerRouter(r, repo, nil)

	// 1. Local loopback WITHOUT dashboard login session must NOT be able to reveal or rotate keys!
	for _, path := range []string{"/api/keys/key-reveal-guard/reveal", "/api/keys/key-reveal-guard/rotate"} {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:20128"+path, nil)
		req.RemoteAddr = "127.0.0.1:54321"
		req.Host = "127.0.0.1:20128"
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), rawKey) {
			t.Fatalf("loopback %s without session must be denied with 401, got %d: %s", path, rec.Code, rec.Body.String())
		}
	}

	// 2. Administrator-tier gateway API key must NOT reveal or rotate keys!
	apiReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:20128/api/keys/key-reveal-guard/reveal", nil)
	apiReq.RemoteAddr = "127.0.0.1:54321"
	apiReq.Host = "127.0.0.1:20128"
	apiReq.Header.Set("Authorization", "Bearer "+rawKey)
	apiRec := httptest.NewRecorder()
	r.ServeHTTP(apiRec, apiReq)
	if apiRec.Code != http.StatusForbidden {
		t.Fatalf("API key reveal must be denied with 403, got %d: %s", apiRec.Code, apiRec.Body.String())
	}

	// 3. Valid dashboard session with untrusted cross-origin must fail CSRF check.
	sessionToken := auth.CreateSession()
	defer auth.InvalidateSession(sessionToken)

	csrfReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:20128/api/keys/key-reveal-guard/reveal", nil)
	csrfReq.Host = "127.0.0.1:20128"
	csrfReq.AddCookie(&http.Cookie{Name: "auth_token", Value: sessionToken})
	csrfReq.Header.Set("Origin", "https://attacker.invalid")
	csrfRec := httptest.NewRecorder()
	r.ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusForbidden || strings.Contains(csrfRec.Body.String(), rawKey) {
		t.Fatalf("cross-origin reveal must be denied with 403, got %d: %s", csrfRec.Code, csrfRec.Body.String())
	}

	// 4. Valid same-origin authenticated dashboard session succeeds and returns exact secret.
	okReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:20128/api/keys/key-reveal-guard/reveal", nil)
	okReq.Host = "127.0.0.1:20128"
	okReq.AddCookie(&http.Cookie{Name: "auth_token", Value: sessionToken})
	okRec := httptest.NewRecorder()
	r.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK || !strings.Contains(okRec.Body.String(), rawKey) {
		t.Fatalf("authenticated same-origin reveal failed: status=%d body=%s", okRec.Code, okRec.Body.String())
	}
}
