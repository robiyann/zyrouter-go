package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"zyrouter/backend/internal/auth"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/models"
)

func TestHandleModels_IncludesTokenLimits(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()

	if _, err := database.Exec(`INSERT INTO providerConnections
		(id, provider, authType, name, isActive, data, createdAt, updatedAt)
		VALUES ('limits-antigravity', 'antigravity', 'oauth', 'Limits Test', 1, '{}', '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`); err != nil {
		t.Fatalf("insert provider connection: %v", err)
	}

	repo := db.NewRepo(database)
	if _, err := database.Exec(`INSERT INTO kv (scope, key, value) VALUES ('modelAliases', 'claude-sonnet-4-6', '"anthropic/claude-sonnet-4-6"')`); err != nil {
		t.Fatalf("insert model alias: %v", err)
	}

	h := NewChatHandler(repo)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/v1/models", nil)

	h.HandleModels(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var resp struct {
		Object string `json:"object"`
		Data   []struct {
			ID                  string `json:"id"`
			ContextLength       *int   `json:"context_length"`
			MaxCompletionTokens *int   `json:"max_completion_tokens"`
		} `json:"data"`
	}

	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if len(resp.Data) == 0 {
		t.Fatal("expected at least 1 model in /v1/models")
	}

	found := false
	for _, m := range resp.Data {
		if m.ID == "claude-sonnet-4-6" || strings.HasSuffix(m.ID, "/claude-sonnet-4-6") {
			found = true
			if m.ContextLength == nil || *m.ContextLength <= 0 {
				t.Errorf("expected positive context_length for claude-sonnet-4-6, got %v", m.ContextLength)
			}
		}
	}
	if !found {
		t.Error("claude-sonnet-4-6 not found in /v1/models response")
	}
}

func TestPublishedModelLimitsUseResolvedProviderAndModel(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	cases := []struct {
		alias, provider, model string
		context, output        int
	}{
		{"coding-main", "zcode-pass", "glm-5.4", 1_000_000, 131_072},
		{"coding-default", "zcode-pass", "glm-5.3", 1_000_000, 131_072},
		{"coding-quick", "zcode-pass", "glm-5.3-flash", 1_000_000, 131_072},
		{"coding-oauth", "zcode", "glm-5.3-flash", 131_072, 8192},
	}
	for _, tc := range cases {
		if err := repo.SetModelAliasRecord(tc.alias, tc.provider, tc.model, nil, nil, 1); err != nil {
			t.Fatal(err)
		}
	}

	type limits struct {
		ID         string `json:"id"`
		Context    int    `json:"context_length"`
		Completion int    `json:"max_completion_tokens"`
		Input      int    `json:"max_input_tokens"`
		Output     int    `json:"max_output_tokens"`
	}
	handler := NewChatHandler(repo)
	rec := httptest.NewRecorder()
	handler.HandleModels(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	var list struct{ Data []limits }
	if err := json.Unmarshal(rec.Body.Bytes(), &list); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("decode model list: %d %v %s", rec.Code, err, rec.Body)
	}
	listed := make(map[string]limits, len(list.Data))
	for _, model := range list.Data {
		listed[model.ID] = model
	}

	for _, tc := range cases {
		t.Run(tc.alias, func(t *testing.T) {
			item := listed[tc.alias]
			if item.Context != tc.context || item.Completion != tc.output {
				t.Errorf("unexpected list limits: %+v", item)
			}
			rec := httptest.NewRecorder()
			handler.HandleModelsInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/models/info?id="+tc.alias, nil))
			var info limits
			if err := json.Unmarshal(rec.Body.Bytes(), &info); rec.Code != http.StatusOK || err != nil {
				t.Fatalf("decode model info: %d %v %s", rec.Code, err, rec.Body)
			}
			want := limits{ID: tc.alias, Context: tc.context, Completion: tc.output, Input: tc.context - tc.output, Output: tc.output}
			if info != want {
				t.Errorf("model info limits = %+v, want %+v", info, want)
			}
		})
	}
}

func TestHandleModels_AllowsModelsForAllowedConnectionID(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	restrictions := `{"allowedProviders":["deepseek"]}`
	if _, err := database.Exec(`INSERT INTO apiKeys (id, key, name, isActive, restrictions, createdAt) VALUES ('model-key', 'sk-model-key', 'Model Key', 1, ?, '2026-07-18T00:00:00Z')`, restrictions); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES ('conn-allowed', 'deepseek', 'apikey', 'Allowed', 1, 1, '{"apiKey":"test"}', '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	key := &models.APIKey{ID: "model-key", Key: "sk-model-key", IsActive: 1, Restrictions: &restrictions, AccountTypeID: testAdminType()}
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.ApiKeyContextKey, key))
	rec := httptest.NewRecorder()
	NewChatHandler(db.NewRepo(database)).HandleModels(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"fast-model"`) {
		t.Fatalf("allowed connection model missing: %d %s", rec.Code, rec.Body.String())
	}
}

func TestHandleModels_AllowsProviderPolicyForConnectionModel(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	restrictions := `{"allowedProviders":["deepseek"]}`
	if _, err := database.Exec(`INSERT INTO apiKeys (id, key, name, isActive, restrictions, createdAt) VALUES ('provider-key', 'sk-provider-key', 'Provider Key', 1, ?, '2026-07-18T00:00:00Z')`, restrictions); err != nil {
		t.Fatal(err)
	}
	key := &models.APIKey{ID: "provider-key", Key: "sk-provider-key", IsActive: 1, Restrictions: &restrictions, AccountTypeID: testAdminType()}
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.ApiKeyContextKey, key))
	rec := httptest.NewRecorder()
	NewChatHandler(db.NewRepo(database)).HandleModels(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"fast-model"`) {
		t.Fatalf("provider allowlist should include connection model: %d %s", rec.Code, rec.Body.String())
	}
}

func TestHandleModels_IncludesActiveNoAuthProviderWithoutConnection(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`INSERT INTO kv (scope, key, value) VALUES ('modelAliases', 'free-model', '"oc/mimo-v2.5-free"')`); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	NewChatHandler(db.NewRepo(database)).HandleModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"id":"free-model"`) {
		t.Fatalf("expected published OpenCode alias, got %s", rec.Body.String())
	}
}

func TestValidateRequestPolicy_AllowsProviderAliasForCanonicalModel(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`INSERT INTO kv (scope, key, value) VALUES ('modelAliases', 'free-model', '"oc/mimo-v2.5-free"')`); err != nil {
		t.Fatal(err)
	}
	restrictions := `{"allowedModels":["free-model"],"allowedProviders":["opencode"]}`
	key := &models.APIKey{ID: "alias-key", Key: "sk-alias-key", IsActive: 1, Restrictions: &restrictions, AccountTypeID: testAdminType()}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.ApiKeyContextKey, key))
	h := NewChatHandler(db.NewRepo(database))
	info := &ModelInfo{Provider: "opencode", Model: "mimo-v2.5-free"}
	if err := h.validateRequestPolicy(req, "free-model", info); err != nil {
		t.Fatalf("published alias should be allowed: %v", err)
	}
}

func TestValidateRequestPolicyRejectsCanonicalProviderPrefix(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	restrictions := `{"allowedModels":["opencode/mimo-v2.5-free"],"allowedProviders":["opencode"]}`
	key := &models.APIKey{ID: "strict-prefix-key", Key: "sk-strict-prefix-key", IsActive: 1, Restrictions: &restrictions, AccountTypeID: testAdminType()}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.ApiKeyContextKey, key))
	h := NewChatHandler(db.NewRepo(database))
	info := &ModelInfo{Provider: "opencode", Model: "mimo-v2.5-free"}
	if err := h.validateRequestPolicy(req, "opencode/mimo-v2.5-free", info); !errors.Is(err, auth.ErrProviderPrefixForbidden) {
		t.Fatalf("provider prefix must always be rejected, got %v", err)
	}
}

func testAdminType() *string { v := "administrator"; return &v }

// A key with no account type (NULL) must never be promoted to administrator.
func TestValidateRequestPolicy_FailsClosedWithoutAccountType(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`INSERT INTO kv (scope, key, value) VALUES ('modelAliases', 'free-model', '"oc/mimo-v2.5-free"')`); err != nil {
		t.Fatal(err)
	}
	key := &models.APIKey{ID: "untyped", Key: "sk-untyped", IsActive: 1}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.ApiKeyContextKey, key))
	h := NewChatHandler(db.NewRepo(database))
	info := &ModelInfo{Provider: "opencode", Model: "mimo-v2.5-free"}
	if err := h.validateRequestPolicy(req, "free-model", info); !errors.Is(err, auth.ErrModelNotAllowed) {
		t.Fatalf("untyped key must be denied, got %v", err)
	}
}

// A non-admin tier only reaches the aliases enabled for it.
func TestValidateRequestPolicy_UserTierOnlyAllowedAliases(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	for _, a := range []string{"ok-model", "other-model"} {
		if _, err := database.Exec(`INSERT INTO kv (scope, key, value) VALUES ('modelAliases', ?, '"oc/mimo-v2.5-free"')`, a); err != nil {
			t.Fatal(err)
		}
	}
	repo := db.NewRepo(database)
	if err := repo.SetAccountTypeModels("user", []string{"ok-model"}); err != nil {
		t.Fatal(err)
	}
	tier := "user"
	key := &models.APIKey{ID: "u1", Key: "sk-u1", IsActive: 1, AccountTypeID: &tier}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.ApiKeyContextKey, key))
	h := NewChatHandler(repo)
	info := &ModelInfo{Provider: "opencode", Model: "mimo-v2.5-free"}
	if err := h.validateRequestPolicy(req, "ok-model", info); err != nil {
		t.Fatalf("enabled alias must pass: %v", err)
	}
	if err := h.validateRequestPolicy(req, "other-model", info); !errors.Is(err, auth.ErrModelNotAllowed) {
		t.Fatalf("non-enabled alias must be denied, got %v", err)
	}
}
