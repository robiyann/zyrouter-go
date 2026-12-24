package chat

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/models"
)

func connList(ids ...string) []*models.ProviderConnection {
	out := make([]*models.ProviderConnection, len(ids))
	for i, id := range ids {
		out[i] = &models.ProviderConnection{ID: id}
	}
	return out
}

func connOrder(conns []*models.ProviderConnection) string {
	ids := make([]string, len(conns))
	for i, c := range conns {
		ids[i] = c.ID
	}
	return strings.Join(ids, "")
}

func TestOrderByLoad(t *testing.T) {
	h := &ChatHandler{}
	for range 3 {
		h.slots.tryAcquire("a", 0)
	}
	h.slots.tryAcquire("b", 0)
	for _, tc := range []struct {
		name      string
		limit     int
		leastBusy bool
		want      string
	}{
		{"no limit keeps priority order", 0, false, "abcd"},
		{"least busy first, ties keep order", 0, true, "cdba"},
		{"full account goes last", 3, false, "bcda"},
	} {
		if got := connOrder(h.orderByLoad(connList("a", "b", "c", "d"), tc.limit, tc.leastBusy)); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

// limitedHandler has two accounts that may each serve one request at a time.
func limitedHandler(t *testing.T, limit int, upstream http.HandlerFunc) (*ChatHandler, *db.Repo) {
	t.Helper()
	database, cleanup := setupChatTestDB(t)
	mock := httptest.NewServer(upstream)
	t.Cleanup(func() { mock.Close(); cleanup() })
	seedConnDB(t, database, "bn", "slot-1", "sk-1", mock.URL)
	seedConnDB(t, database, "bn", "slot-2", "sk-2", mock.URL)
	repo := db.NewRepo(database)
	settings, _ := repo.GetSettings()
	settings.ProviderStrategies = map[string]db.ProviderStrategy{"bn": {MaxConcurrentPerAccount: limit}}
	if err := repo.UpdateSettingsData(settings); err != nil {
		t.Fatal(err)
	}
	return NewChatHandler(repo), repo
}

func ask(h *ChatHandler, model string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.HandleChatCompletions(rec, httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi there"}]}`, model))))
	return rec
}

func TestAccountLimitQueuesThenRejects(t *testing.T) {
	defer func(d time.Duration) { accountQueueWait = d }(accountQueueWait)
	release := make(chan struct{})
	var mu sync.Mutex
	perKey, peak := map[string]int{}, 0
	h, repo := limitedHandler(t, 1, func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Authorization")
		mu.Lock()
		perKey[key]++
		peak = max(peak, perKey[key])
		mu.Unlock()
		<-release
		mu.Lock()
		perKey[key]--
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	})
	if err := repo.CreateCompositeAlias("busy-combo", &models.Combo{ID: "cb", Name: "cb", Models: `["fast-node"]`, Strategy: "fallback"}, 1); err != nil {
		t.Fatal(err)
	}

	codes := make(chan int, 3)
	run := func() { codes <- ask(h, "fast-node").Code }
	go run()
	go run()
	full := func() bool {
		h.slots.mu.Lock()
		defer h.slots.mu.Unlock()
		return h.slots.active["slot-1"] == 1 && h.slots.active["slot-2"] == 1
	}
	for deadline := time.Now().Add(3 * time.Second); !full(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the second request must use the second account")
		}
	}

	accountQueueWait = 50 * time.Millisecond
	for _, model := range []string{"fast-node", "busy-combo"} {
		rec := ask(h, model)
		if rec.Code != 429 || !strings.Contains(rec.Body.String(), `"code":"accounts_busy"`) || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("%s: expected 429 accounts_busy, got %d %s", model, rec.Code, rec.Body)
		}
	}
	for _, id := range []string{"slot-1", "slot-2"} {
		c, err := repo.GetProviderConnectionByID(id)
		if err != nil || strings.Contains(c.Data, "modelLock") {
			t.Fatalf("a busy account must not get a cooldown: %s %v", c.Data, err)
		}
	}

	accountQueueWait = 5 * time.Second
	go run()
	time.Sleep(50 * time.Millisecond)
	close(release)
	for range 3 {
		if code := <-codes; code != 200 {
			t.Fatalf("queued requests must finish, got %d", code)
		}
	}
	if peak != 1 {
		t.Fatalf("an account served %d requests at once", peak)
	}
	h.slots.mu.Lock()
	defer h.slots.mu.Unlock()
	if len(h.slots.active) != 0 {
		t.Fatalf("slots leaked: %v", h.slots.active)
	}
}

func TestMimoFreeUsageIsRecorded(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	h := NewChatHandler(db.NewRepo(database))
	mimoJWTMu.Lock()
	mimoJWT, mimoJWTExp = "test", time.Now().Add(time.Hour)
	mimoJWTMu.Unlock()
	h.Client = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(
			`{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":7,"completion_tokens":3}}`))}, nil
	})}
	if err := h.MimoFreeChat(t.Context(), httptest.NewRecorder(), []byte(`{"model":"mimo","messages":[]}`), false, &streamMetrics{}); err != nil {
		t.Fatal(err)
	}
	var total int
	if err := database.QueryRow(`SELECT promptTokens + completionTokens FROM usageHistory WHERE provider = 'mimo-free'`).Scan(&total); err != nil || total != 10 {
		t.Fatalf("expected 10 recorded tokens, got %d %v", total, err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
