package chat

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlers/shared"
	"zyrouter/backend/internal/providers"
)

func TestFreePi_AccountFallbackOnSilentFallback(t *testing.T) {
	badUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"bad","model":"deepseek-v4-flash-0731","choices":[{"message":{"role":"assistant","content":"wrong"}}]}`))
	}))
	defer badUpstream.Close()

	goodUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-session-id") != "" {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"already got 4 FreePi sessions"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","model":"qwen/qwen3.7-flash","choices":[{"message":{"role":"assistant","content":"verified"}}]}`))
	}))
	defer goodUpstream.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()

	seedConnDB(t, database, "freepi", "conn-fp-1", "jwt-1", badUpstream.URL)
	seedConnDB(t, database, "freepi", "conn-fp-2", "jwt-2", goodUpstream.URL)
	_, err := database.Exec(`INSERT OR REPLACE INTO modelAliases (id, alias, provider, upstreamModel, isActive, capabilities, createdAt, updatedAt)
		VALUES ('alias-fp-qwen', 'fp-qwen3.7-flash', 'freepi', 'qwen3.7-flash', 1, '[]', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatalf("insert alias: %v", err)
	}

	h := NewChatHandler(db.NewRepo(database))
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader([]byte(`{"model":"fp-qwen3.7-flash","messages":[{"role":"user","content":"hi"}]}`)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	h.HandleChatCompletions(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after fallback to good FreePi account, got %d: %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out["model"] != "fp-qwen3.7-flash" {
		t.Errorf("expected response model fp-qwen3.7-flash, got %v", out["model"])
	}
}

func TestFreePi_StreamFallbackReturns503WithoutPartialSSE(t *testing.T) {
	badUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"1\",\"model\":\"deepseek-v4-flash-0731\",\"choices\":[{\"delta\":{\"content\":\"wrong\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer badUpstream.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()

	seedConnDB(t, database, "freepi", "conn-fp-stream", "jwt-1", badUpstream.URL)
	_, err := database.Exec(`INSERT OR REPLACE INTO modelAliases (id, alias, provider, upstreamModel, isActive, capabilities, createdAt, updatedAt)
		VALUES ('alias-fp-qwen-s', 'fp-qwen3.7-flash', 'freepi', 'qwen3.7-flash', 1, '[]', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatalf("insert alias: %v", err)
	}

	h := NewChatHandler(db.NewRepo(database))
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader([]byte(`{"model":"fp-qwen3.7-flash","messages":[{"role":"user","content":"hi"}],"stream":true}`)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	h.HandleChatCompletions(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on silent fallback stream, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "wrong") {
		t.Errorf("expected zero leaked fallback content, got %s", rec.Body.String())
	}
}

func TestGetClientForConnection_StrictSocks5ProxyRejectsDirectFallback(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()

	_, err := database.Exec(`INSERT INTO proxyPools (id, isActive, testStatus, data, createdAt, updatedAt)
		VALUES ('pool-socks', 1, 'ok', '{"name":"SocksPool","type":"socks5","urls":["http://invalid-scheme-for-socks5"],"strictProxy":true}', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatalf("insert proxy pool: %v", err)
	}

	h := NewChatHandler(db.NewRepo(database))
	client := h.GetClientForConnection(&shared.ConnectionData{ProxyPoolID: "pool-socks"})
	_, doErr := client.Get("https://api.freepi.ai/me")
	if doErr == nil {
		t.Fatal("expected strict socks5 error when proxy configuration is invalid")
	}
	_ = providers.KnownProviders["freepi"]
}
