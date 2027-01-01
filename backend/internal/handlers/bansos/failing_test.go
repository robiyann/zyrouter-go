package bansos_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestVisitorWhoKeepsFailingNoLongerReachesTheProvider(t *testing.T) {
	var bad atomic.Int32
	env := newBansosEnv(t, func(w http.ResponseWriter, r *http.Request) {
		if body, _ := io.ReadAll(r.Body); strings.Contains(string(body), "REFUSE-ME") {
			bad.Add(1)
			w.WriteHeader(400)
			return
		}
		answer(w, r)
	})
	in := env.bansos.BansosInput
	in.TokenBudget = 1e6
	if _, err := env.repo.UpdateBansos(env.bansos.ID, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	post := func(ip, text string) {
		// A paused visitor waits 10 seconds for the refusal; do not wait along.
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "POST", env.server.URL+"/v1/chat/completions", strings.NewReader(strings.Replace(chatBody, "PERTANYAAN-RAHASIA", text, 1)))
		req.Header.Set("Authorization", "Bearer "+bansosTestKey)
		req.Header.Set("X-9r-Via-Proxy", "1")
		req.Header.Set("X-Real-IP", ip)
		if res, err := http.DefaultClient.Do(req); err == nil {
			res.Body.Close()
		}
	}
	post("1.1.1.1", "REFUSE-ME")
	post("2.2.2.2", "fine")
	post("1.1.1.1", "REFUSE-ME")
	post("1.1.1.1", "REFUSE-ME")
	before := bad.Load()
	post("1.1.1.1", "REFUSE-ME")
	if before != 3 || bad.Load() != before {
		t.Fatalf("the provider got %d requests, then %d", before, bad.Load())
	}
}
