package admin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/providers"
)

func TestHealthCheckMultiProbeAndRecommendDelete(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	h := NewAdminHandler(repo)

	var flakeyCount int32
	mockFreePi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/me" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("User-Agent") != "node" {
			t.Errorf("expected authentic User-Agent 'node', got %q", r.Header.Get("User-Agent"))
		}
		if r.Header.Get("x-client-version") != "0.6.28" {
			t.Errorf("expected x-client-version 0.6.28, got %q", r.Header.Get("x-client-version"))
		}
		auth := r.Header.Get("Authorization")
		switch auth {
		case "Bearer jwt-healthy":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"email":"ok@example.com","remaining_credits":4000}`))
		case "Bearer jwt-flakey":
			if atomic.AddInt32(&flakeyCount, 1) == 1 {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"error":{"message":"temporary 502"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"email":"recovered@example.com"}`))
		case "Bearer jwt-ratelimit":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"one request at a time, 4,000 credits left today"}}`))
		case "Bearer jwt-dead":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid token"}}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer mockFreePi.Close()

	insertConn := func(id, name, jwt string) {
		dataBytes, _ := json.Marshal(map[string]any{
			"apiKey":  jwt,
			"baseUrl": mockFreePi.URL,
		})
		_, err := repo.RawDB().Exec(
			`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt) VALUES (?, 'freepi', 'apikey', ?, 1, ?, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
			id, name, string(dataBytes),
		)
		if err != nil {
			t.Fatalf("insert conn %s: %v", id, err)
		}
	}

	insertConn("c-healthy", "Healthy", "jwt-healthy")
	insertConn("c-flakey", "Flakey", "jwt-flakey")
	insertConn("c-rl", "RateLimited", "jwt-ratelimit")
	insertConn("c-dead", "Dead", "jwt-dead")

	r := chi.NewRouter()
	r.Post("/api/providers/{id}/health-check", h.HandleHealthCheckProviderConnections)
	r.Post("/api/providers/{id}/connections/bulk-delete", h.HandleBulkDeleteProviderConnections)

	reqBody := []byte(`{"probes":2,"delayMs":200}`)
	req := httptest.NewRequest(http.MethodPost, "/api/providers/freepi/health-check", bytes.NewReader(reqBody))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Summary map[string]int           `json:"summary"`
		Results []connectionHealthResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Summary["total"] != 4 || resp.Summary["healthy"] != 2 || resp.Summary["rateLimited"] != 1 || resp.Summary["unhealthy"] != 1 || resp.Summary["recommendDelete"] != 1 {
		t.Fatalf("unexpected summary: %+v", resp.Summary)
	}

	byID := map[string]connectionHealthResult{}
	for _, res := range resp.Results {
		byID[res.ConnectionID] = res
	}
	if byID["c-healthy"].ProbesRun != 1 || byID["c-healthy"].RecommendDelete {
		t.Fatalf("unexpected c-healthy result: %+v", byID["c-healthy"])
	}
	if byID["c-flakey"].Status != "healthy" || byID["c-flakey"].ProbesRun != 2 {
		t.Fatalf("expected c-flakey to recover on probe #2, got: %+v", byID["c-flakey"])
	}
	if byID["c-rl"].Status != "rate_limited" || byID["c-rl"].RecommendDelete {
		t.Fatalf("expected c-rl rate_limited and NOT recommendDelete, got: %+v", byID["c-rl"])
	}
	if byID["c-dead"].Status != "unhealthy" || !byID["c-dead"].RecommendDelete || byID["c-dead"].ProbesRun != 2 {
		t.Fatalf("expected c-dead unhealthy with 2 probes and recommendDelete=true, got: %+v", byID["c-dead"])
	}

	// Verify dead connection was NOT auto-deleted during health check
	var countBefore int
	_ = repo.RawDB().QueryRow(`SELECT COUNT(*) FROM providerConnections WHERE id = 'c-dead'`).Scan(&countBefore)
	if countBefore != 1 {
		t.Fatalf("health check must not auto-delete c-dead")
	}

	// Test bulk-delete endpoint for user-confirmed removal
	delReq := httptest.NewRequest(http.MethodPost, "/api/providers/freepi/connections/bulk-delete", bytes.NewReader([]byte(`{"connectionIds":["c-dead"]}`)))
	delRec := httptest.NewRecorder()
	r.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on bulk-delete, got %d: %s", delRec.Code, delRec.Body.String())
	}
	var countAfter int
	_ = repo.RawDB().QueryRow(`SELECT COUNT(*) FROM providerConnections WHERE id = 'c-dead'`).Scan(&countAfter)
	if countAfter != 0 {
		t.Fatalf("expected c-dead deleted after bulk-delete")
	}
}

func TestProviderErrorRulesCRUDAndClassification(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	h := NewAdminHandler(repo)

	r := chi.NewRouter()
	r.Get("/api/providers/{id}/error-rules", h.HandleGetProviderErrorRules)
	r.Put("/api/providers/{id}/error-rules", h.HandleUpdateProviderErrorRules)

	// Default FreePi rules
	getRec := httptest.NewRecorder()
	r.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/api/providers/freepi/error-rules", nil))
	if getRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", getRec.Code)
	}
	var getResp struct {
		IsCustom bool                          `json:"isCustom"`
		Rules    []providers.ProviderErrorRule `json:"rules"`
	}
	_ = json.Unmarshal(getRec.Body.Bytes(), &getResp)
	if getResp.IsCustom || len(getResp.Rules) < 2 {
		t.Fatalf("expected default freepi rules, got %+v", getResp)
	}

	// Verify FreePi concurrency 429 vs 0 credits left classification
	c1 := providers.ClassifyErrorWithRules(429, "one request at a time, 4,000 credits left today", 0, getResp.Rules)
	if c1.Action != providers.ActionCooldown || c1.CooldownMs != 3000 {
		t.Fatalf("expected 3s cooldown for one request at a time, got %+v", c1)
	}
	c2 := providers.ClassifyErrorWithRules(429, "0 credits left today", 0, getResp.Rules)
	if c2.Action != providers.ActionCooldown || c2.CooldownMs != 3600000 {
		t.Fatalf("expected 3600s cooldown for 0 credits left, got %+v", c2)
	}

	// Save custom delete rule for 401
	putBody := []byte(`{"rules":[{"status":401,"text":"invalid token","action":"delete","enabled":true,"description":"Auto-delete bad key"}]}`)
	putRec := httptest.NewRecorder()
	r.ServeHTTP(putRec, httptest.NewRequest(http.MethodPut, "/api/providers/freepi/error-rules", bytes.NewReader(putBody)))
	if putRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PUT error-rules, got %d: %s", putRec.Code, putRec.Body.String())
	}

	settings, _ := repo.GetSettings()
	c3 := providers.ClassifyErrorWithRules(401, "invalid token", 0, settings.ProviderErrorRules["freepi"])
	if c3.Action != providers.ActionDelete {
		t.Fatalf("expected ActionDelete from custom rule, got %+v", c3)
	}
}

func TestHealthCheckCustomNodeProbesUpstreamModels(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	h := NewAdminHandler(repo)

	mockUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.Header.Get("Authorization") {
		case "Bearer sk-valid":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"model-1"}]}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid_api_key"}}`))
		}
	}))
	defer mockUpstream.Close()

	nodeID := "openai-compatible-mar"
	nodeData, _ := json.Marshal(map[string]any{"prefix": "mar", "apiType": "chat", "baseUrl": mockUpstream.URL})
	if _, err := repo.RawDB().Exec(
		`INSERT INTO providerNodes (id, type, name, data, createdAt, updatedAt) VALUES (?, 'openai-compatible', 'MAR', ?, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		nodeID, string(nodeData),
	); err != nil {
		t.Fatalf("insert node: %v", err)
	}
	for _, tc := range []struct {
		id, key string
	}{
		{"c-ok", "sk-valid"},
		{"c-bad", "sk-dead"},
	} {
		dataBytes, _ := json.Marshal(map[string]any{"apiKey": tc.key})
		if _, err := repo.RawDB().Exec(
			`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt) VALUES (?, ?, 'apikey', ?, 1, ?, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
			tc.id, nodeID, tc.id, string(dataBytes),
		); err != nil {
			t.Fatalf("insert conn %s: %v", tc.id, err)
		}
	}

	r := chi.NewRouter()
	r.Post("/api/providers/{id}/health-check", h.HandleHealthCheckProviderConnections)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/providers/"+nodeID+"/health-check", bytes.NewReader([]byte(`{"probes":2,"delayMs":200}`))))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Summary map[string]int           `json:"summary"`
		Results []connectionHealthResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Summary["healthy"] != 1 || resp.Summary["unhealthy"] != 1 || resp.Summary["recommendDelete"] != 1 {
		t.Fatalf("expected 1 healthy and 1 unhealthy from upstream probe, got summary=%+v results=%+v", resp.Summary, resp.Results)
	}
}
