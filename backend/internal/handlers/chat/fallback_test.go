package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/models"
	"zyrouter/backend/internal/tokensaver"
)

// seedConnDB inserts a single active connection for the given provider pointing at upstream.
func seedConnDB(t *testing.T, database *sql.DB, provider, connID, apiKey, baseURL string) {
	t.Helper()
	data, _ := json.Marshal(map[string]interface{}{"apiKey": apiKey, "baseUrl": baseURL})
	q := `INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES (?, ?, 'apikey', 'Test', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`
	if _, err := database.Exec(q, connID, provider, string(data)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
}

func TestApplyTokenSavers_AllOff(t *testing.T) {
	h, cleanup := setupHandlerForForward(t)
	defer cleanup()

	body := []byte(`{"messages":[{"role":"user","content":"hello"}]}`)
	got := h.applyTokenSavers(body)
	if string(got) != string(body) {
		t.Errorf("expected unchanged body when all token savers off")
	}
}

func TestIsRetryableConnectionError_DoesNotRetryCanceledContext(t *testing.T) {
	if isRetryableConnectionError(context.Canceled) {
		t.Fatal("context.Canceled must not be treated as a retryable connection failure")
	}
	if isRetryableConnectionError(&url.Error{Op: "POST", URL: "https://example.invalid", Err: context.Canceled}) {
		t.Fatal("url.Error wrapping context.Canceled must not be retryable")
	}
	if !isRetryableConnectionError(context.DeadlineExceeded) {
		t.Fatal("context.DeadlineExceeded should remain retryable when the request context is still alive")
	}
}

func TestApplyTokenSavers_RTKOnly(t *testing.T) {
	h, cleanup := setupHandlerForForward(t)
	defer cleanup()
	h.TokenSaver.SetRTK(true)

	// RTK compresses tool messages with large content. Build via json.Marshal
	// so newlines are properly escaped (raw newlines are invalid JSON).
	var sb strings.Builder
	for i := 0; i < 300; i++ {
		sb.WriteString("unique log line number ")
		sb.WriteString(strconv.Itoa(i))
		sb.WriteString("\n")
	}
	body, err := json.Marshal(map[string]any{
		"messages": []any{
			map[string]any{"role": "tool", "content": sb.String()},
		},
	})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	got := h.applyTokenSavers(body)
	if string(got) == string(body) {
		t.Errorf("expected RTK to modify body")
	}
}

func TestApplyTokenSavers_CavemanInjects(t *testing.T) {
	h, cleanup := setupHandlerForForward(t)
	defer cleanup()
	h.TokenSaver.SetCaveman(true)

	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	got := h.applyTokenSavers(body)
	// Caveman prompt text should now appear in the system message.
	if !strings.Contains(string(got), "terse") && !strings.Contains(string(got), "caveman") {
		t.Errorf("expected caveman prompt injected, got %s", got)
	}
}

func TestApplyTokenSavers_PonytailInjects(t *testing.T) {
	h, cleanup := setupHandlerForForward(t)
	defer cleanup()
	h.TokenSaver.SetPonytail(true)

	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	got := h.applyTokenSavers(body)
	if !strings.Contains(string(got), tokensaver.PonytailPrompt[:20]) {
		t.Errorf("expected ponytail prompt injected, got %s", got)
	}
}

func TestApplyTokenSavers_PonytailLevels(t *testing.T) {
	h, cleanup := setupHandlerForForward(t)
	defer cleanup()

	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	for _, tc := range []struct {
		level string
		want  string
	}{
		{"lite", tokensaver.PonytailLite},
		{"full", tokensaver.PonytailFull},
		{"ultra", tokensaver.PonytailUltra},
	} {
		h.TokenSaver.SetPonytail(true, tc.level)
		got := h.applyTokenSavers(body)
		var parsed struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(got, &parsed); err != nil {
			t.Fatalf("level %s: unmarshal failed: %v", tc.level, err)
		}
		if len(parsed.Messages) == 0 || parsed.Messages[0].Role != "system" || parsed.Messages[0].Content != tc.want {
			t.Errorf("level %s: expected system content %q, got %+v", tc.level, tc.want, parsed.Messages)
		}
	}
}

func TestApplyTokenSaversForContextWithFormat_ClaudeUsesSystemField(t *testing.T) {
	h, cleanup := setupHandlerForForward(t)
	defer cleanup()
	h.TokenSaver.SetPonytail(true, "ultra")

	body := []byte(`{"model":"claude-opus-5","messages":[{"role":"user","content":"write a helper"}]}`)
	format := detectTokenSaverFormat("claude", "/v1/messages", body)
	if format != "claude" {
		t.Fatalf("expected claude format, got %q", format)
	}
	got := h.applyTokenSaversForContextWithFormat(context.Background(), body, format)
	var parsed map[string]any
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["system"] != tokensaver.PonytailUltra {
		t.Fatalf("expected top-level system=%q, got %v", tokensaver.PonytailUltra, parsed["system"])
	}
	msgs := parsed["messages"].([]any)
	if len(msgs) != 1 || msgs[0].(map[string]any)["role"] != "user" {
		t.Fatalf("claude messages[] must not contain role=system: %v", msgs)
	}
}

func TestApplyTokenSaversForContext_AccountTypeAllowPonytail(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	h := NewChatHandler(repo)
	h.TokenSaver.SetPonytail(true, "full")

	if err := repo.UpsertAccountType(&models.AccountType{
		ID:            "no-ponytail-tier",
		Name:          "No Ponytail",
		IsActive:      1,
		QuotaMode:     "unlimited",
		AllowPonytail: false,
	}); err != nil {
		t.Fatalf("upsert no-ponytail tier: %v", err)
	}
	if err := repo.UpsertAccountType(&models.AccountType{
		ID:            "ponytail-tier",
		Name:          "Ponytail Tier",
		IsActive:      1,
		QuotaMode:     "unlimited",
		AllowPonytail: true,
	}); err != nil {
		t.Fatalf("upsert ponytail tier: %v", err)
	}

	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	noTierID := "no-ponytail-tier"
	ctxDenied := context.WithValue(context.Background(), middleware.ApiKeyContextKey, &models.APIKey{ID: "k1", AccountTypeID: &noTierID})
	if got := h.applyTokenSaversForContext(ctxDenied, body); string(got) != string(body) {
		t.Errorf("expected AllowPonytail=false to skip ponytail injection, got %s", got)
	}

	yesTierID := "ponytail-tier"
	ctxAllowed := context.WithValue(context.Background(), middleware.ApiKeyContextKey, &models.APIKey{ID: "k2", AccountTypeID: &yesTierID})
	gotAllowed := h.applyTokenSaversForContext(ctxAllowed, body)
	var parsedAllowed struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(gotAllowed, &parsedAllowed); err != nil {
		t.Fatalf("unmarshal allowed: %v", err)
	}
	if len(parsedAllowed.Messages) == 0 || parsedAllowed.Messages[0].Content != tokensaver.PonytailFull {
		t.Errorf("expected AllowPonytail=true to inject ponytail prompt, got %s", gotAllowed)
	}
}

func TestHandleAccountFallback_RoundRobinRotatesSuccessfulRequests(t *testing.T) {
	var seenMu sync.Mutex
	seen := make(map[string]int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiKey := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		seenMu.Lock()
		seen[apiKey]++
		seenMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"ok","choices":[{"message":{"content":"done"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`))
	}))
	defer srv.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`DELETE FROM providerConnections WHERE provider = 'deepseek'`); err != nil {
		t.Fatalf("clear deepseek connections: %v", err)
	}
	seedConnDB(t, database, "deepseek", "rr-1", "key-1", srv.URL)
	seedConnDB(t, database, "deepseek", "rr-2", "key-2", srv.URL)
	settings, _ := json.Marshal(map[string]any{"providerStrategies": map[string]any{
		"deepseek": map[string]any{"fallbackStrategy": "round-robin", "stickyRoundRobinLimit": 1},
	}})
	if err := db.NewRepo(database).SaveSettings(&models.Setting{ID: 1, Data: string(settings)}); err != nil {
		t.Fatalf("save settings: %v", err)
	}

	h := NewChatHandler(db.NewRepo(database))
	body := []byte(`{"model":"deepseek-chat","messages":[{"role":"user","content":"hi"}]}`)
	for i := 0; i < 4; i++ {
		rec := httptest.NewRecorder()
		if err := h.handleAccountFallback(context.Background(), rec, "deepseek", "deepseek-chat", "", body, false, false, "/v1/chat/completions"); err != nil {
			t.Fatalf("request %d failed: %v", i+1, err)
		}
	}

	seenMu.Lock()
	defer seenMu.Unlock()
	if len(seen) != 2 {
		t.Fatalf("expected round-robin to use both accounts, saw %v", seen)
	}
}

func TestGetBestConnection_RoundRobinHonorsStickyLimit(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`DELETE FROM providerConnections WHERE provider = 'deepseek'`); err != nil {
		t.Fatalf("clear deepseek connections: %v", err)
	}
	seedConnDB(t, database, "deepseek", "sticky-1", "key-1", "https://upstream.example.com")
	seedConnDB(t, database, "deepseek", "sticky-2", "key-2", "https://upstream.example.com")
	settings, _ := json.Marshal(map[string]any{"providerStrategies": map[string]any{
		"deepseek": map[string]any{"fallbackStrategy": "round-robin", "stickyRoundRobinLimit": 2},
	}})
	repo := db.NewRepo(database)
	if err := repo.SaveSettings(&models.Setting{ID: 1, Data: string(settings)}); err != nil {
		t.Fatalf("save settings: %v", err)
	}

	h := NewChatHandler(repo)
	selected := make([]string, 0, 4)
	for i := 0; i < 4; i++ {
		conn, _, err := h.GetBestConnection("deepseek", "", nil, "deepseek-chat")
		if err != nil {
			t.Fatalf("select account %d: %v", i+1, err)
		}
		selected = append(selected, conn.ID)
	}
	if selected[0] != selected[1] || selected[2] != selected[3] || selected[1] == selected[2] {
		t.Fatalf("sticky limit 2 was not honored, selected sequence: %v", selected)
	}
}

func TestTryForwardWithConnection_Success(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"id":"ok","choices":[{"message":{"content":"done"}}],"usage":{"prompt_tokens":2,"completion_tokens":2}}`))
	}))
	defer srv.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedConnDB(t, database, "deepseek", "conn-try", "sk-try", srv.URL)

	repo := db.NewRepo(database)
	h := NewChatHandler(repo)

	body := []byte(`{"model":"deepseek-chat","messages":[{"role":"user","content":"hi"}]}`)
	rec := httptest.NewRecorder()
	err := h.tryForwardWithConnection(context.Background(), rec, "deepseek", "deepseek-chat", "conn-try", &ConnectionData{APIKey: "sk-try", BaseURL: srv.URL}, body, false, false, "/v1/chat/completions")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
}

func TestTryForwardWithConnection_NoAPIKey(t *testing.T) {
	h, cleanup := setupHandlerForForward(t)
	defer cleanup()

	rec := httptest.NewRecorder()
	err := h.tryForwardWithConnection(context.Background(), rec, "deepseek", "deepseek-chat", "conn-x", &ConnectionData{}, []byte(`{}`), false, false, "/v1/chat/completions")
	if err == nil {
		t.Fatal("expected error when API key missing")
	}
	var ue *upstreamError
	if !errors.As(err, &ue) {
		t.Fatalf("expected *upstreamError, got %T", err)
	}
	if ue.StatusCode != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", ue.StatusCode)
	}
}

func TestHandleAccountFallback_RetryableLocksModel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":"rate limited"}`))
	}))
	defer srv.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedConnDB(t, database, "deepseek", "conn-429", "sk-429", srv.URL)

	repo := db.NewRepo(database)
	h := NewChatHandler(repo)

	body := []byte(`{"model":"deepseek-chat","messages":[{"role":"user","content":"hi"}]}`)
	rec := httptest.NewRecorder()
	err := h.handleAccountFallback(context.Background(), rec, "deepseek", "deepseek-chat", "", body, false, false, "/v1/chat/completions")
	if err == nil {
		t.Fatal("expected error after exhausting connections")
	}

	locked, lerr := repo.IsConnectionModelLocked("conn-429", "deepseek-chat")
	if lerr != nil {
		t.Fatalf("IsConnectionModelLocked failed: %v", lerr)
	}
	if !locked {
		t.Error("expected conn-429 per-connection lock after 429 on all connections")
	}
}

func TestHandleMessagesComboFallback_429LocksAndExcludesConnection(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":"rate limited"}`))
	}))
	defer srv.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	// Remove the helper's pre-seeded deepseek/groq connections so conn-combo is
	// the only deepseek connection (they're priority 1 and would shadow it).
	if _, err := database.Exec(`DELETE FROM providerConnections WHERE id IN ('conn-1', 'conn-2')`); err != nil {
		t.Fatalf("clear seeded connections: %v", err)
	}
	seedConnDB(t, database, "deepseek", "conn-combo", "sk-combo", srv.URL)

	repo := db.NewRepo(database)
	h := NewChatHandler(repo)

	// Two models on the SAME provider+connection: after the first 429, the
	// connection is locked AND excluded so the second model must not re-hit it.
	comboModels := []string{"deepseek/deepseek-chat", "deepseek/deepseek-reasoner"}
	modelsJSON, _ := json.Marshal(comboModels)
	if _, err := database.Exec(`INSERT INTO combos (id, name, kind, models, createdAt, updatedAt) VALUES ('combo-1', 'combo-test', 'fallback', ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(modelsJSON)); err != nil {
		t.Fatalf("seed combo: %v", err)
	}

	translatedReq := map[string]any{
		"model":      "deepseek-chat",
		"max_tokens": 100,
		"messages":   []map[string]any{{"role": "user", "content": "hi"}},
	}
	rec := httptest.NewRecorder()
	h.handleMessagesComboFallback(context.Background(), rec, translatedReq, comboModels, "fallback", false, "combo-test", 0)

	if got := hits.Load(); got != 1 {
		t.Errorf("expected 1 upstream hit (second combo model excluded), got %d", got)
	}

	locked, lerr := repo.IsConnectionModelLocked("conn-combo", "deepseek-chat")
	if lerr != nil {
		t.Fatalf("IsConnectionModelLocked failed: %v", lerr)
	}
	if !locked {
		t.Error("expected conn-combo locked for deepseek-chat after 429")
	}
}

func TestHandleMessagesComboFallback_RetriesOnceOnBoundedRetryAfter(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 {
			// Upstream says "wait ~4s" (RFC3339). The 429 connection lock is ~2s,
			// so the retry pass after the wait finds it unlocked again.
			ra := time.Now().Add(4 * time.Second).Format(time.RFC3339)
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"error":{"retryAfter":"` + ra + `"}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","created":0,"model":"deepseek-chat","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`DELETE FROM providerConnections WHERE id IN ('conn-1', 'conn-2')`); err != nil {
		t.Fatalf("clear seeded connections: %v", err)
	}
	seedConnDB(t, database, "deepseek", "conn-combo", "sk-combo", srv.URL)

	repo := db.NewRepo(database)
	h := NewChatHandler(repo)

	comboModels := []string{"deepseek/deepseek-chat"}
	modelsJSON, _ := json.Marshal(comboModels)
	if _, err := database.Exec(`INSERT INTO combos (id, name, kind, models, createdAt, updatedAt) VALUES ('combo-r', 'combo-retry', 'fallback', ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(modelsJSON)); err != nil {
		t.Fatalf("seed combo: %v", err)
	}

	translatedReq := map[string]any{
		"model":      "deepseek-chat",
		"max_tokens": 100,
		"messages":   []map[string]any{{"role": "user", "content": "hi"}},
	}
	rec := httptest.NewRecorder()
	h.handleMessagesComboFallback(context.Background(), rec, translatedReq, comboModels, "fallback", false, "combo-retry", 0)

	if got := hits.Load(); got != 2 {
		t.Errorf("expected 2 upstream hits (1 failure + 1 retry), got %d", got)
	}
}

func TestHandleAccountFallback_NoConnections(t *testing.T) {
	h, cleanup := setupHandlerForForward(t)
	defer cleanup()

	body := []byte(`{"model":"deepseek-chat","messages":[]}`)
	rec := httptest.NewRecorder()
	err := h.handleAccountFallback(context.Background(), rec, "nonexistent-provider", "model", "", body, false, false, "/v1/chat/completions")
	if err == nil {
		t.Fatal("expected error when provider has no connections")
	}
}

func TestHandleAccountFallback_TransportFailureDoesNotPanic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	baseURL := srv.URL
	srv.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedConnDB(t, database, "deepseek", "conn-transport-failure", "sk-transport", baseURL)

	h := NewChatHandler(db.NewRepo(database))
	rec := httptest.NewRecorder()
	err := h.handleAccountFallback(
		context.Background(), rec, "deepseek", "deepseek-chat", "", []byte(`{"model":"deepseek-chat","messages":[]}`), false, false, "/v1/chat/completions",
	)
	if err == nil {
		t.Fatal("expected transport failure")
	}
}

func TestHandleAccountFallback_CircuitBreakerOnConsecutive429(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":{"message":"Resource has been exhausted (e.g. check quota)."}}`))
	}))
	defer srv.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	// Clear default seeded connections
	if _, err := database.Exec(`DELETE FROM providerConnections WHERE id IN ('conn-1', 'conn-2')`); err != nil {
		t.Fatalf("clear seeded connections: %v", err)
	}
	seedConnDB(t, database, "deepseek", "conn-cb1", "sk-cb1", srv.URL)
	seedConnDB(t, database, "deepseek", "conn-cb2", "sk-cb2", srv.URL)
	seedConnDB(t, database, "deepseek", "conn-cb3", "sk-cb3", srv.URL)

	repo := db.NewRepo(database)
	h := NewChatHandler(repo)

	body := []byte(`{"model":"deepseek-chat","messages":[{"role":"user","content":"hi"}]}`)
	rec := httptest.NewRecorder()
	err := h.handleAccountFallback(context.Background(), rec, "deepseek", "deepseek-chat", "", body, false, false, "/v1/chat/completions")
	if err == nil {
		t.Fatal("expected error from circuit breaker")
	}

	// Hits should be exactly 2 because circuit breaker aborted failover before hitting conn-cb3
	if got := hits.Load(); got != 2 {
		t.Errorf("expected 2 hits before circuit breaker tripped, got %d", got)
	}

	// handleAccountFallback returns error, caller handles HTTP response
	if err == nil {
		t.Error("expected non-nil error from handleAccountFallback")
	}

	// conn-cb1 should have been UNLOCKED by the circuit breaker
	locked1, _ := repo.IsConnectionModelLocked("conn-cb1", "deepseek-chat")
	if locked1 {
		t.Error("expected conn-cb1 to be unlocked by circuit breaker, but it is locked")
	}

	// conn-cb2 should NOT be locked
	locked2, _ := repo.IsConnectionModelLocked("conn-cb2", "deepseek-chat")
	if locked2 {
		t.Error("expected conn-cb2 to not be locked, but it is locked")
	}

	// conn-cb3 should NOT be locked
	locked3, _ := repo.IsConnectionModelLocked("conn-cb3", "deepseek-chat")
	if locked3 {
		t.Error("expected conn-cb3 to not be locked, but it is locked")
	}
}

func TestHandleAccountFallback_SkipsLockedConnectionsWithoutFalseCircuitBreaker(t *testing.T) {
	var seenMu sync.Mutex
	var seenKeys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		seenMu.Lock()
		seenKeys = append(seenKeys, key)
		seenMu.Unlock()
		if key == "sk-healthy-ok" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"ok","choices":[{"message":{"content":"recovered"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limit exceeded"}}`))
	}))
	defer srv.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`DELETE FROM providerConnections WHERE provider = 'deepseek'`); err != nil {
		t.Fatalf("clear deepseek connections: %v", err)
	}
	seedConnDB(t, database, "deepseek", "conn-locked-1", "sk-already-locked", srv.URL)
	seedConnDB(t, database, "deepseek", "conn-429-2", "sk-429", srv.URL)
	seedConnDB(t, database, "deepseek", "conn-ok-3", "sk-healthy-ok", srv.URL)

	repo := db.NewRepo(database)
	// Lock conn-locked-1 before the request starts (simulating an account already in cooldown).
	if err := repo.LockConnectionModel("conn-locked-1", "deepseek-chat", 300, 1); err != nil {
		t.Fatalf("lock conn-locked-1: %v", err)
	}

	h := NewChatHandler(repo)
	body := []byte(`{"model":"deepseek-chat","messages":[{"role":"user","content":"hi"}]}`)
	rec := httptest.NewRecorder()
	if err := h.handleAccountFallback(context.Background(), rec, "deepseek", "deepseek-chat", "", body, false, false, "/v1/chat/completions"); err != nil {
		t.Fatalf("expected failover to succeed on conn-ok-3 without hitting locked conn-locked-1, got error: %v", err)
	}

	seenMu.Lock()
	defer seenMu.Unlock()
	for _, k := range seenKeys {
		if k == "sk-already-locked" {
			t.Fatalf("locked connection must never be contacted during failover, saw %v", seenKeys)
		}
	}
	if len(seenKeys) != 2 || seenKeys[0] != "sk-429" || seenKeys[1] != "sk-healthy-ok" {
		t.Fatalf("expected failover sequence [sk-429 sk-healthy-ok], got %v", seenKeys)
	}
}

func TestGetBestConnection_RoundRobinNoModuloSkewWhenLocked(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`DELETE FROM providerConnections WHERE provider = 'deepseek'`); err != nil {
		t.Fatalf("clear deepseek connections: %v", err)
	}
	seedConnDB(t, database, "deepseek", "acc-a", "sk-a", "https://upstream.example.com")
	seedConnDB(t, database, "deepseek", "acc-b", "sk-b", "https://upstream.example.com")
	seedConnDB(t, database, "deepseek", "acc-c", "sk-c", "https://upstream.example.com")

	repo := db.NewRepo(database)
	settings, _ := json.Marshal(map[string]any{"providerStrategies": map[string]any{
		"deepseek": map[string]any{"fallbackStrategy": "round-robin", "stickyRoundRobinLimit": 1},
	}})
	if err := repo.SaveSettings(&models.Setting{ID: 1, Data: string(settings)}); err != nil {
		t.Fatalf("save settings: %v", err)
	}

	h := NewChatHandler(repo)
	// First pick selects acc-a, then acc-a is locked on 429.
	first, _, err := h.GetBestConnection("deepseek", "", nil, "deepseek-chat")
	if err != nil || first.ID != "acc-a" {
		t.Fatalf("expected first pick acc-a, got %v (err=%v)", first, err)
	}
	if err := repo.LockConnectionModel("acc-a", "deepseek-chat", 300, 1); err != nil {
		t.Fatalf("lock acc-a: %v", err)
	}

	// Next 4 picks must alternate evenly [acc-b, acc-c, acc-b, acc-c] without skipping acc-b or double-hitting acc-b.
	var got []string
	for i := 0; i < 4; i++ {
		c, _, err := h.GetBestConnection("deepseek", "", nil, "deepseek-chat")
		if err != nil {
			t.Fatalf("pick %d failed: %v", i+1, err)
		}
		got = append(got, c.ID)
	}
	want := []string{"acc-b", "acc-c", "acc-b", "acc-c"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("round-robin skewed while acc-a locked: got %v, want %v", got, want)
		}
	}
}
