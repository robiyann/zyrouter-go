package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/models"
	"zyrouter/backend/internal/providers"
)

func TestZCodePassAccountAndProxyRotation(t *testing.T) {
	const (
		provider     = "zcode-pass"
		model        = "glm-5.3-flash"
		upstreamPath = "/api/coding/paas/v4/chat/completions"
	)
	cfg := providers.KnownProviders[provider]
	if cfg.BaseURL != "https://api.z.ai"+upstreamPath || cfg.AuthHeader != "Authorization" || cfg.AuthScheme != "bearer" {
		t.Fatal("ZCode Pass must use the Z.ai Coding Plan chat endpoint with bearer authentication")
	}

	type attempt struct {
		proxy, authorization string
	}
	attempts := make(chan attempt, 10)
	newProxy := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Host != "coding-plan.invalid" || r.URL.Path != upstreamPath {
				t.Errorf("unexpected proxied request: %s %s", r.Method, r.URL)
				http.Error(w, "unexpected upstream", http.StatusBadRequest)
				return
			}
			var request struct {
				Model    string
				Stream   bool
				Messages []struct{ Content string }
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Model != model || len(request.Messages) != 1 {
				t.Errorf("unexpected chat body: %+v, %v", request, err)
				http.Error(w, "unexpected chat request", http.StatusBadRequest)
				return
			}
			authorization := r.Header.Get("Authorization")
			attempts <- attempt{proxy: name, authorization: authorization}
			if authorization == "Bearer account-a" && request.Messages[0].Content == "rate-limit" {
				w.WriteHeader(http.StatusTooManyRequests)
				fmt.Fprint(w, `{"error":{"code":"1302","message":"Too many requests"}}`)
				return
			}
			if request.Stream {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"proxied-stream\"}}]}\n\ndata: [DONE]\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"model":%q,"choices":[{"message":{"role":"assistant","content":"proxied-json"}}]}`, model)
		}))
	}

	firstProxy, secondProxy := newProxy("first"), newProxy("second")
	defer firstProxy.Close()
	defer secondProxy.Close()
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	for name, srv := range map[string]*httptest.Server{"first": firstProxy, "second": secondProxy} {
		if _, err := repo.InsertProxyPool(db.ProxyPoolData{Name: name, Type: "http", ProxyURL: srv.URL, StrictProxy: true}); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"account-a", "account-b"} {
		seedConnDB(t, database, provider, key, key, "http://coding-plan.invalid"+upstreamPath)
	}
	if _, err := database.Exec(`UPDATE providerConnections SET priority = 2 WHERE id = 'account-b'`); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveSettings(&models.Setting{ID: 1, Data: `{"providerStrategies":{"zcode-pass":{"fallbackStrategy":"round-robin","stickyRoundRobinLimit":2,"rotateStrategy":"round-robin"}}}`}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetModelAliasRecord("coding-flash", provider, model, nil, nil, 1); err != nil {
		t.Fatal(err)
	}
	handler := NewChatHandler(repo)
	send := func(message string, stream bool) {
		t.Helper()
		body := fmt.Sprintf(`{"model":"coding-flash","messages":[{"role":"user","content":%q}],"stream":%t}`, message, stream)
		rec := httptest.NewRecorder()
		handler.HandleChatCompletions(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)))
		want := "proxied-json"
		if stream {
			want = "data: [DONE]"
		}
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("ZCode Pass request failed: %d %s", rec.Code, rec.Body)
		}
	}
	nextAttempt := func() attempt {
		t.Helper()
		select {
		case got := <-attempts:
			return got
		default:
			t.Fatal("request did not reach either proxy")
			return attempt{}
		}
	}
	var previousProxy string
	for i, want := range []string{"Bearer account-a", "Bearer account-a", "Bearer account-b", "Bearer account-b"} {
		send("hello", i%2 == 1)
		got := nextAttempt()
		if got.authorization != want || got.proxy == previousProxy {
			t.Fatalf("request %d did not rotate as configured: %+v", i+1, got)
		}
		previousProxy = got.proxy
	}
	send("rate-limit", false)
	if first, second := nextAttempt(), nextAttempt(); first.authorization != "Bearer account-a" || second.authorization != "Bearer account-b" || first.proxy == second.proxy {
		t.Fatalf("rate-limited request did not fall back through the other account and proxy: %+v, %+v", first, second)
	}
}
