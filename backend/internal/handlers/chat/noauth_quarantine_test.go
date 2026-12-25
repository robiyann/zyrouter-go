package chat

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"zyrouter/backend/internal/db"
)

func TestNoAuthProvider429DoesNotQuarantineRelay(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	for _, name := range []string{"relay-a", "relay-b"} {
		if _, err := repo.InsertProxyPool(db.ProxyPoolData{
			Name: name, ProxyURL: "https://" + name + ".vercel.app", Type: "vercel",
		}); err != nil {
			t.Fatalf("insert pool %s: %v", name, err)
		}
	}

	h := NewChatHandler(repo)
	h.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"FreeUsageLimitError","message":"free usage limit reached"}}`)),
			Request:    r,
		}, nil
	})}

	body := []byte(`{"model":"big-pickle","messages":[{"role":"user","content":"hi"}]}`)
	_ = h.tryAccounts(context.Background(), httptest.NewRecorder(), "opencode", "big-pickle", "", body, false, false, "/v1/chat/completions")

	// RecordProxyFailure is asynchronous; give the worker time to process any
	// events the no-auth retry loop emitted.
	time.Sleep(150 * time.Millisecond)
	quarantined, err := repo.QuarantinedProxyPoolIDs(time.Now())
	if err != nil {
		t.Fatalf("query quarantine: %v", err)
	}
	if len(quarantined) != 0 {
		t.Fatalf("provider 429 must not quarantine relays, got %v", quarantined)
	}
}
