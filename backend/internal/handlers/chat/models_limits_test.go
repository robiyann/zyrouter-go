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
	"zyrouter/backend/internal/modellimits"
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
		{"coding-oauth", "zcode", "glm-5.3-flash", 0, 0}, // unknown until a provider or catalog reports it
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

func TestHandleModelsInfoEnforcesAccountTypePolicy(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	for _, a := range []string{"ok-model", "secret-model"} {
		if _, err := database.Exec(`INSERT INTO kv (scope, key, value) VALUES ('modelAliases', ?, '"oc/mimo-v2.5-free"')`, a); err != nil {
			t.Fatal(err)
		}
	}
	repo := db.NewRepo(database)
	if err := repo.SetAccountTypeModels("user", []string{"ok-model"}); err != nil {
		t.Fatal(err)
	}
	tier := "user"
	key := &models.APIKey{ID: "u-info", Key: "sk-u-info", IsActive: 1, AccountTypeID: &tier}
	h := NewChatHandler(repo)

	allowedReq := httptest.NewRequest(http.MethodGet, "/v1/models/info?id=ok-model", nil)
	allowedReq = allowedReq.WithContext(context.WithValue(allowedReq.Context(), middleware.ApiKeyContextKey, key))
	allowedRec := httptest.NewRecorder()
	h.HandleModelsInfo(allowedRec, allowedReq)
	if allowedRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for allowed alias info, got %d: %s", allowedRec.Code, allowedRec.Body.String())
	}

	deniedReq := httptest.NewRequest(http.MethodGet, "/v1/models/info?id=secret-model", nil)
	deniedReq = deniedReq.WithContext(context.WithValue(deniedReq.Context(), middleware.ApiKeyContextKey, key))
	deniedRec := httptest.NewRecorder()
	h.HandleModelsInfo(deniedRec, deniedReq)
	if deniedRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed alias info, got %d: %s", deniedRec.Code, deniedRec.Body.String())
	}
	if !strings.Contains(deniedRec.Body.String(), `"code":"model_not_allowed"`) {
		t.Fatalf("expected model_not_allowed error code, got: %s", deniedRec.Body.String())
	}
}

func TestValidateRequestPolicyDoesNotLeakInternalProviderOrConnectionID(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	restrictions := `{"allowedModels":["fast-model"],"allowedProviders":["conn-allowed"]}`
	key := &models.APIKey{ID: "k-prov", Key: "sk-k-prov", IsActive: 1, Restrictions: &restrictions, AccountTypeID: testAdminType()}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.ApiKeyContextKey, key))
	h := NewChatHandler(db.NewRepo(database))
	err := h.validateRequestPolicy(req, "fast-model", &ModelInfo{Provider: "mistral", ConnectionID: "conn-secret-999", Model: "devstral-2505"})
	if !errors.Is(err, auth.ErrProviderNotAllowed) {
		t.Fatalf("expected ErrProviderNotAllowed, got %v", err)
	}
	if strings.Contains(err.Error(), "conn-secret-999") || strings.Contains(err.Error(), "mistral") {
		t.Fatalf("policy error must not leak internal provider/connection ID: %v", err)
	}
}

func TestHandleMessagesErrorUsesAnthropicEnvelope(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`INSERT INTO kv (scope, key, value) VALUES ('modelAliases', 'vip-model', '"oc/mimo-v2.5-free"')`); err != nil {
		t.Fatal(err)
	}
	tier := "user"
	key := &models.APIKey{ID: "u-msg", Key: "sk-u-msg", IsActive: 1, AccountTypeID: &tier}
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"vip-model","messages":[{"role":"user","content":"hi"}]}`))
	req = req.WithContext(context.WithValue(req.Context(), middleware.ApiKeyContextKey, key))
	rec := httptest.NewRecorder()
	NewChatHandler(db.NewRepo(database)).HandleMessages(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Type  string `json:"type"`
		Error struct {
			Type string `json:"type"`
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode anthropic error: %v", err)
	}
	if payload.Type != "error" || payload.Error.Type != "permission_error" || payload.Error.Code != "model_not_allowed" {
		t.Fatalf("expected Anthropic error envelope with model_not_allowed, got %s", rec.Body.String())
	}
}

func TestResponsesStreamEmitsFullSpecAndPublicAlias(t *testing.T) {
	upstreamJSON := []byte(`{"id":"chatcmpl-xyz","model":"mistral-large-2411","choices":[{"message":{"content":"hello world"}}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`)
	respBytes, err := chatToResponsesResponse(upstreamJSON, "public-alias")
	if err != nil {
		t.Fatalf("chatToResponsesResponse: %v", err)
	}
	if strings.Contains(string(respBytes), "mistral-large-2411") {
		t.Fatalf("responses payload leaked upstream model name: %s", string(respBytes))
	}
	if !strings.Contains(string(respBytes), `"model":"public-alias"`) {
		t.Fatalf("responses payload must echo public alias: %s", string(respBytes))
	}

	rec := httptest.NewRecorder()
	writeResponsesStream(rec, respBytes)
	stream := rec.Body.String()
	for _, ev := range []string{
		"event: response.created",
		"event: response.in_progress",
		"event: response.output_item.added",
		"event: response.content_part.added",
		"event: response.output_text.delta",
		"event: response.output_text.done",
		"event: response.content_part.done",
		"event: response.output_item.done",
		"event: response.completed",
	} {
		if !strings.Contains(stream, ev) {
			t.Fatalf("missing Responses SSE event %q in:\n%s", ev, stream)
		}
	}
	if !strings.Contains(stream, `"item_id":"msg_xyz"`) {
		t.Fatalf("expected delta item_id to reference msg_xyz, got:\n%s", stream)
	}
	if !strings.Contains(stream, `"total_tokens":12`) {
		t.Fatalf("expected response.completed to include usage, got:\n%s", stream)
	}
}

func TestHandleModels_SupportsPrivateETag304NotModified(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`INSERT INTO kv (scope, key, value) VALUES ('modelAliases', 'demo-model', '"oc/mimo-v2.5-free"')`); err != nil {
		t.Fatal(err)
	}
	h := NewChatHandler(db.NewRepo(database))

	req1 := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	rec1 := httptest.NewRecorder()
	h.HandleModels(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first GET /v1/models status = %d, want 200", rec1.Code)
	}
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected non-empty ETag header on /v1/models")
	}
	if cc := rec1.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Fatalf("Cache-Control = %q, want %q", cc, "private, no-cache")
	}
	if vary := rec1.Header().Get("Vary"); !strings.Contains(vary, "Authorization") {
		t.Fatalf("Vary = %q, want Authorization", vary)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req2.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	h.HandleModels(rec2, req2)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("conditional GET /v1/models status = %d, want 304", rec2.Code)
	}
	if rec2.Body.Len() != 0 {
		t.Fatalf("304 response must have 0-byte body, got %d bytes", rec2.Body.Len())
	}
}

// A custom model is an alias with a system prompt, so account types must gate
// it exactly like any other alias, in both discovery and inference.
func TestCustomModelWithSystemPromptFollowsAccountType(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	if err := repo.SetModelAliasRecord("custom-cs", "oc", "mimo-v2.5-free", nil, nil, 1); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateModelAliasSystemPrompt("custom-cs", "Answer as support.", "append"); err != nil {
		t.Fatal(err)
	}
	h := NewChatHandler(repo)
	check := func(tier string, want bool) {
		t.Helper()
		key := &models.APIKey{ID: "k-" + tier, Key: "sk-" + tier, IsActive: 1, AccountTypeID: &tier}
		req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
		req = req.WithContext(context.WithValue(req.Context(), middleware.ApiKeyContextKey, key))
		rec := httptest.NewRecorder()
		h.handlePublishedAliasModels(rec, req)
		if listed := strings.Contains(rec.Body.String(), `"custom-cs"`); listed != want {
			t.Fatalf("tier %s: listed=%v, want %v: %s", tier, listed, want, rec.Body.String())
		}
		info, err := h.resolveEnabledModel("custom-cs")
		if err != nil {
			t.Fatal(err)
		}
		if info.SystemPrompt != "Answer as support." {
			t.Fatalf("system prompt not attached: %q", info.SystemPrompt)
		}
		if err := h.validateRequestPolicy(req, "custom-cs", info); (err == nil) != want {
			t.Fatalf("tier %s: request error %v, want allowed=%v", tier, err, want)
		}
	}
	check("administrator", true)
	check("user", false)
	if err := repo.SetAccountTypeModels("user", []string{"custom-cs"}); err != nil {
		t.Fatal(err)
	}
	check("user", true)
	check("paid_user", false)
}

func TestComboLimitIsTheSmallestMember(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	h := NewChatHandler(db.NewRepo(database))
	if err := h.Limits.SaveProviderList("deepseek", []map[string]any{
		{"id": "big", "context_length": 1000000.0, "max_output_tokens": 64000.0},
		{"id": "small", "context_length": 32000.0},
	}); err != nil {
		t.Fatal(err)
	}
	combo := func(members ...string) modellimits.Limit {
		return h.limitFor(&ModelInfo{Provider: "__combo__", Model: "claude-opus-5.5", ComboModels: members})
	}
	if got := combo("deepseek/big", "deepseek/small"); got.Context != 32000 || got.Output != 0 {
		t.Errorf("combo limit = %+v, want the smallest member", got)
	}
	if got := combo("deepseek/big"); got.Context != 1000000 || got.Output != 64000 {
		t.Errorf("single member combo = %+v", got)
	}
	if got := combo("deepseek/big", "deepseek/mystery"); got.Context != 0 {
		t.Errorf("a member of unknown size must leave the combo unknown, got %+v", got)
	}
}
