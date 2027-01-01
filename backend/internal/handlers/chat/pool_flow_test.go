package chat

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/providers"
)

const okAnswer = `{"choices":[{"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`

// poolRig is a router with n accounts on provider "bn" and a mock upstream
// that answers per account.
type poolRig struct {
	*ChatHandler
	repo  *db.Repo
	raw   *sql.DB
	clock *fakeClock
	mu    sync.Mutex
	reply func(account string) (int, string)
	calls []string
}

func newPoolRig(t *testing.T, n int) *poolRig {
	t.Helper()
	rig := &poolRig{clock: &fakeClock{t: time.Now()}}
	rig.reply = func(string) (int, string) { return 200, okAnswer }
	database, cleanup := setupChatTestDB(t)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer sk-")
		rig.mu.Lock()
		rig.calls = append(rig.calls, id)
		code, body := rig.reply(id)
		rig.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		io.WriteString(w, body)
	}))
	t.Cleanup(func() { mock.Close(); cleanup() })
	for i := 1; i <= n; i++ {
		seedConnDB(t, database, "bn", fmt.Sprintf("a%d", i), fmt.Sprintf("sk-a%d", i), mock.URL)
	}
	rig.raw, rig.repo = database, db.NewRepo(database)
	rig.ChatHandler = NewChatHandler(rig.repo)
	rig.pool.clock = func() time.Time { rig.mu.Lock(); defer rig.mu.Unlock(); return rig.clock.t }
	return rig
}

func (r *poolRig) configure(t *testing.T, strategy string, rules ...providers.ProviderErrorRule) {
	t.Helper()
	settings, _ := r.repo.GetSettings()
	settings.ProviderStrategies = map[string]db.ProviderStrategy{"bn": {FallbackStrategy: &strategy}}
	settings.ProviderErrorRules = map[string][]providers.ProviderErrorRule{"bn": rules}
	if err := r.repo.UpdateSettingsData(settings); err != nil {
		t.Fatal(err)
	}
}

func (r *poolRig) send() *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	r.handleSingleModel(context.Background(), rec, []byte(`{"model":"m","messages":[]}`), &ModelInfo{Provider: "bn", Model: "m"}, false, false)
	return rec
}

func (r *poolRig) sendCombo(claude bool, models ...string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	if claude {
		r.handleMessagesComboFallback(context.Background(), rec, map[string]any{"messages": []any{}}, models, "fallback", false, "c", 1)
	} else {
		r.handleComboFallback(context.Background(), rec, []byte(`{"messages":[]}`), models, "fallback", false, false, "c", 1)
	}
	return rec
}

func (r *poolRig) took() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := strings.Join(r.calls, " ")
	r.calls = nil
	return out
}

func (r *poolRig) answer(f func(string) (int, string)) {
	r.mu.Lock()
	r.reply = f
	r.mu.Unlock()
}

func (r *poolRig) wait(d time.Duration) {
	r.mu.Lock()
	r.clock.add(d)
	r.mu.Unlock()
}

// endCooldowns makes every stored cooldown run out.
func (r *poolRig) endCooldowns(t *testing.T) {
	t.Helper()
	past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	if _, err := r.raw.Exec(`UPDATE providerConnections SET data = json_set(data, '$."modelLock_m"', ?) WHERE provider = 'bn' AND json_extract(data, '$."modelLock_m"') IS NOT NULL`, past); err != nil {
		t.Fatal(err)
	}
}

func (r *poolRig) state(t *testing.T, id string) string {
	t.Helper()
	if locked, _ := r.repo.IsConnectionModelLocked(id, "m"); locked {
		return "resting"
	}
	if r.pool.onTrial(id, "m") {
		return "trial"
	}
	return "ok"
}

func wantRetry(t *testing.T, rec *httptest.ResponseRecorder, code int) int {
	t.Helper()
	seconds, _ := strconv.Atoi(rec.Header().Get("Retry-After"))
	if rec.Code != code || seconds < 1 {
		t.Fatalf("got %d, Retry-After %q, body %s; want %d with a wait", rec.Code, rec.Header().Get("Retry-After"), rec.Body, code)
	}
	if !strings.Contains(rec.Body.String(), "try again in") {
		t.Errorf("the message must say when to come back: %s", rec.Body)
	}
	return seconds
}

func fails(code int, ids ...string) func(string) (int, string) {
	return func(id string) (int, string) {
		for _, bad := range ids {
			if bad == id || bad == "*" {
				return code, `{"error":{"message":"nope"}}`
			}
		}
		return 200, okAnswer
	}
}

func TestPoolAccountFaultsRestAndMoveOn(t *testing.T) {
	for _, code := range []int{401, 402, 403, 404, 429} {
		rig := newPoolRig(t, 2)
		rig.answer(fails(code, "a1"))
		if rec := rig.send(); rec.Code != 200 || rig.took() != "a1 a2" || rig.state(t, "a1") != "resting" {
			t.Errorf("%d: code %d, a1 is %s", code, rec.Code, rig.state(t, "a1"))
		}
		rig.send()
		if got := rig.took(); got != "a2" {
			t.Errorf("%d: a resting account was used: %s", code, got)
		}
		// After its rest the account takes its normal turn and recovers.
		rig.endCooldowns(t)
		rig.wait(time.Second)
		rig.answer(fails(0))
		rig.send()
		if got := rig.took(); got != "a1" || rig.state(t, "a1") != "ok" {
			t.Errorf("%d: trial went to %s, a1 is %s", code, got, rig.state(t, "a1"))
		}
	}
}

func TestPoolRequestFaultStopsAtOnce(t *testing.T) {
	rig := newPoolRig(t, 3)
	rig.answer(fails(400, "*"))
	rig.send()
	if got := rig.took(); got != "a1" || rig.state(t, "a1") != "ok" {
		t.Errorf("calls %q, a1 is %s", got, rig.state(t, "a1"))
	}
}

func TestPoolTwo429sMakeBothAccountsDoubtful(t *testing.T) {
	rig := newPoolRig(t, 4)
	rig.answer(fails(429, "*"))
	wantRetry(t, rig.send(), 429)
	if got := rig.took(); got != "a1 a2" || rig.state(t, "a1") != "trial" || rig.state(t, "a2") != "trial" || rig.state(t, "a3") != "ok" {
		t.Fatalf("calls %q: %s %s %s", got, rig.state(t, "a1"), rig.state(t, "a2"), rig.state(t, "a3"))
	}
	// A second 429 in a row on a doubtful account is a real limit.
	wantRetry(t, rig.send(), 429)
	if rig.state(t, "a1") != "resting" {
		t.Errorf("a1 is %s, want resting", rig.state(t, "a1"))
	}
}

func TestPoolOwnerRuleMovesOn(t *testing.T) {
	for name, rule := range map[string]providers.ProviderErrorRule{
		"with text":       {ID: "r", Status: 429, Text: "nope", Action: providers.ActionCooldown, CooldownSec: 60, Enabled: true},
		"without text":    {ID: "r", Status: 429, Action: providers.ActionCooldown, CooldownSec: 60, Enabled: true},
		"growing backoff": {ID: "r", Status: 429, Action: providers.ActionBackoff, Enabled: true},
	} {
		rig := newPoolRig(t, 4)
		rig.configure(t, "fallback", rule)
		rig.answer(fails(429, "a1", "a2", "a3"))
		if rec := rig.send(); rec.Code != 200 || rig.took() != "a1 a2 a3 a4" {
			t.Errorf("%s: a rule must move on to the next account, got %d", name, rec.Code)
		}
	}
}

func TestPoolOutagePausesAndRecovers(t *testing.T) {
	rig := newPoolRig(t, 5)
	rig.answer(fails(503, "*"))
	wantRetry(t, rig.send(), 503)
	if got := rig.took(); got != "a1 a2 a3" {
		t.Fatalf("an outage must stop after 3 accounts, got %q", got)
	}
	for range 20 {
		wantRetry(t, rig.send(), 503)
	}
	if got := rig.took(); got != "" {
		t.Fatalf("no request may leave during a pause, got %q", got)
	}
	rig.wait(5 * time.Second)
	wantRetry(t, rig.send(), 503)
	if got := rig.took(); len(strings.Fields(got)) != 1 {
		t.Fatalf("the check after a pause uses one account, got %q", got)
	}
	rig.wait(9 * time.Second)
	rig.send()
	if rig.took() != "" {
		t.Fatal("the second pause lasts 10 seconds")
	}
	rig.wait(time.Second)
	rig.answer(fails(0))
	if rec := rig.send(); rec.Code != 200 {
		t.Fatalf("recovery: %d", rec.Code)
	}
	if rec := rig.send(); rec.Code != 200 {
		t.Fatalf("after recovery: %d", rec.Code)
	}
}

func TestPoolIgnoreRuleCountsForThePause(t *testing.T) {
	rig := newPoolRig(t, 5)
	rig.configure(t, "fallback", providers.ProviderErrorRule{ID: "r", Status: 400, Action: providers.ActionIgnore, Enabled: true})
	rig.answer(fails(400, "*"))
	rig.send()
	if got := rig.took(); got != "a1 a2 a3" || rig.state(t, "a1") != "ok" {
		t.Errorf("calls %q, a1 is %s", got, rig.state(t, "a1"))
	}
	rig.send()
	if got := rig.took(); got != "" {
		t.Errorf("calls during the pause: %q", got)
	}
}

func TestPoolAllRestingAnswersWithoutUpstream(t *testing.T) {
	rig := newPoolRig(t, 2)
	rig.answer(fails(429, "*"))
	rig.configure(t, "fallback", providers.ProviderErrorRule{ID: "r", Status: 429, Action: providers.ActionCooldown, CooldownSec: 90, Enabled: true})
	rig.send()
	rig.took()
	if s := wantRetry(t, rig.send(), 429); s < 80 || s > 90 {
		t.Errorf("Retry-After = %d, want the end of the first cooldown", s)
	}
	for _, claude := range []bool{false, true} {
		rec := rig.sendCombo(claude, "bn/m")
		wantRetry(t, rec, 429)
		if got := strings.Contains(rec.Body.String(), `"type":"error"`); got != claude {
			t.Errorf("claude=%v: wrong error format: %s", claude, rec.Body)
		}
	}
	if got := rig.took(); got != "" {
		t.Errorf("calls while everything rests: %q", got)
	}
}

func TestPoolComboSkipsAPausedModel(t *testing.T) {
	rig := newPoolRig(t, 3)
	rig.answer(fails(500, "*"))
	rig.send()
	rig.took()
	rig.answer(fails(0))
	for _, claude := range []bool{false, true} {
		if rec := rig.sendCombo(claude, "bn/m", "bn/n"); rec.Code != 200 || len(strings.Fields(rig.took())) != 1 {
			t.Errorf("claude=%v: a combo must go on with the next model, got %d", claude, rec.Code)
		}
	}
}

func TestPoolComboFollowsTheSameRules(t *testing.T) {
	rig := newPoolRig(t, 5)
	rig.answer(fails(429, "*"))
	wantRetry(t, rig.sendCombo(false, "bn/m"), 429)
	if got := rig.took(); got != "a1 a2" {
		t.Errorf("two 429s stop a combo model, got %q", got)
	}
	rig = newPoolRig(t, 5)
	rig.answer(fails(502, "*"))
	start := time.Now()
	wantRetry(t, rig.sendCombo(true, "bn/m"), 503)
	if got := rig.took(); got != "a1 a2 a3" || time.Since(start) > 2*time.Second {
		t.Errorf("calls %q in %v", got, time.Since(start))
	}
}

func TestPoolRetryPrefersTheLatestSuccess(t *testing.T) {
	for _, combo := range []bool{false, true} {
		rig := newPoolRig(t, 4)
		rig.pool.succeeded("bn", "m", "a3", rig.pool.now())
		rig.answer(fails(401, "a1"))
		if combo {
			rig.sendCombo(false, "bn/m")
		} else {
			rig.send()
		}
		if got := rig.took(); got != "a1 a3" {
			t.Errorf("combo=%v: calls %q, want the account that worked last", combo, got)
		}
	}
}

func TestPoolRoundRobinIsStable(t *testing.T) {
	rig := newPoolRig(t, 3)
	rig.configure(t, "round-robin")
	for range 6 {
		rig.send()
	}
	if got := rig.took(); got != "a1 a2 a3 a1 a2 a3" {
		t.Errorf("rotation = %q", got)
	}
}

func TestPoolSuccessDoesNotWriteTheAccount(t *testing.T) {
	rig := newPoolRig(t, 1)
	stamp := func() (s string) {
		_ = rig.raw.QueryRow(`SELECT updatedAt FROM providerConnections WHERE id = 'a1'`).Scan(&s)
		return s
	}
	before := stamp()
	rig.send()
	if got := stamp(); got != before {
		t.Errorf("a clean success changed the account row: %s to %s", before, got)
	}
	// A cooldown left by an earlier run is cleared by the first success.
	_ = rig.repo.LockConnectionModel("a1", "m", -60, 4)
	rig.ChatHandler = NewChatHandler(rig.repo)
	rig.send()
	if rig.repo.GetConnectionBackoffLevel("a1") != 0 || rig.took() == "" {
		t.Error("the old cooldown must be cleared")
	}
}

func TestPoolProxyFailureSparesTheAccount(t *testing.T) {
	rig := newPoolRig(t, 3)
	// Plain proxies are only used by providers with their own executor.
	if _, err := rig.raw.Exec(`DELETE FROM providerConnections WHERE provider = 'deepseek'`); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.raw.Exec(`UPDATE providerConnections SET provider = 'deepseek'`); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.raw.Exec(`UPDATE providerConnections SET data = json_set(data, '$.connectionProxyEnabled', json('true'), '$.connectionProxyUrl', 'http://127.0.0.1:1') WHERE id = 'a1'`); err != nil {
		t.Fatal(err)
	}
	err := rig.handleAccountFallback(context.Background(), httptest.NewRecorder(), "deepseek", "m", "", []byte(`{"model":"m","messages":[]}`), false, false, "/v1/chat/completions")
	if got := rig.took(); err != nil || got != "a2" || rig.state(t, "a1") != "ok" {
		t.Errorf("err %v, calls %q, a1 is %s", err, got, rig.state(t, "a1"))
	}
}

func TestPoolDisconnectChangesNothing(t *testing.T) {
	rig := newPoolRig(t, 2)
	ctx, cancel := context.WithCancel(context.Background())
	rig.answer(func(string) (int, string) { cancel(); return 503, "{}" })
	_ = rig.handleAccountFallback(ctx, httptest.NewRecorder(), "bn", "m", "", []byte(`{}`), false, false, "/v1/chat/completions")
	if got := rig.took(); got != "a1" || rig.state(t, "a1") != "ok" {
		t.Errorf("calls %q, a1 is %s", got, rig.state(t, "a1"))
	}
}

// A streaming check must reopen the route at its first byte, not at its end.
func TestPoolStreamReopensAtTheFirstByte(t *testing.T) {
	h, _ := limitedHandler(t, 0, nil)
	finish, arrived := make(chan struct{}), make(chan struct{})
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
		w.(http.Flusher).Flush()
		close(arrived)
		<-finish
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer mock.Close()
	if _, err := h.Repo.RawDB().Exec(`UPDATE providerConnections SET data = json_set(data, '$.baseUrl', ?) WHERE provider = 'bn'`, mock.URL); err != nil {
		t.Fatal(err)
	}
	h.pool.routeFailed("bn", "m", "slot-1", 1, 503, time.Now())
	_ = h.RetryRoute("bn", "m")
	done := make(chan error)
	go func() {
		done <- h.handleAccountFallback(context.Background(), httptest.NewRecorder(), "bn", "m", "", []byte(`{"model":"m","stream":true,"messages":[]}`), true, false, "/v1/chat/completions")
	}()
	<-arrived
	deadline := time.Now().Add(3 * time.Second)
	for {
		if release, err := h.pool.admit("bn", "m"); err == nil && len(h.pool.pauses("bn")) == 0 {
			release()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the route stayed closed while the stream was running")
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPoolDashboardControls(t *testing.T) {
	rig := newPoolRig(t, 2)
	rig.configure(t, "fallback", providers.ProviderErrorRule{ID: "r", Status: 429, Action: providers.ActionCooldown, CooldownSec: 90, Enabled: true})
	rig.answer(fails(429, "*"))
	rig.send()
	rig.send()
	if p := rig.RoutePauses("bn"); len(p) != 1 || p[0].Model != "m" || p[0].Cause != "limit" {
		t.Fatalf("pauses = %+v", p)
	}
	if h := rig.AccountHealth([]string{"a1"})["a1"]; !h.Trial || !h.LastSuccess.IsZero() {
		t.Errorf("health of a1 = %+v", h)
	}
	rig.took()
	rig.answer(fails(0))
	if err := rig.RetryRoute("bn", "m"); err != nil {
		t.Fatal(err)
	}
	if rec := rig.send(); rec.Code != 200 || rig.took() != "a1" || len(rig.RoutePauses("bn")) != 0 {
		t.Errorf("after Try now: %d, %+v", rec.Code, rig.RoutePauses("bn"))
	}
	if h := rig.AccountHealth([]string{"a1"})["a1"]; h.Trial || h.LastSuccess.IsZero() {
		t.Errorf("health of a1 = %+v", h)
	}
	rig.ResetPool("bn", "")
	if h := rig.AccountHealth([]string{"a1"}); len(h) != 0 {
		t.Errorf("a reset makes accounts new: %+v", h)
	}
}

func TestPoolPinnedAccountOnlyPausesItself(t *testing.T) {
	rig := newPoolRig(t, 3)
	pinned := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		rig.handleSingleModel(context.Background(), rec, []byte(`{"model":"m","messages":[]}`), &ModelInfo{Provider: "bn", Model: "m", ConnectionID: "a2"}, false, false)
		return rec
	}
	rig.answer(fails(503, "a2"))
	wantRetry(t, pinned(), 503)
	wantRetry(t, pinned(), 503)
	if got := rig.took(); got != "a2" {
		t.Errorf("calls %q, want one until the pause ends", got)
	}
	if rec := rig.send(); rec.Code != 200 || rig.took() != "a1" {
		t.Errorf("other accounts must keep working: %d", rec.Code)
	}
	rig.wait(5 * time.Second)
	rig.answer(fails(429, "a2"))
	pinned()
	rig.took()
	if wantRetry(t, pinned(), 429); rig.took() != "" {
		t.Error("a resting account must not be used")
	}
	rig.endCooldowns(t)
	rig.answer(fails(0))
	if rec := pinned(); rec.Code != 200 {
		t.Errorf("recovery: %d %s", rec.Code, rec.Body)
	}
}

func TestPoolCustomProviderUsesPlainProxy(t *testing.T) {
	rig := newPoolRig(t, 2)
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		r.RequestURI = ""
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}))
	defer proxy.Close()
	if _, err := rig.raw.Exec(`UPDATE providerConnections SET data = json_set(data, '$.connectionProxyEnabled', json('true'), '$.connectionProxyUrl', ?) WHERE id = 'a1'`, proxy.URL); err != nil {
		t.Fatal(err)
	}
	if rec := rig.send(); rec.Code != 200 || rig.took() != "a1" || proxied.Load() != 1 {
		t.Fatalf("status %d, requests through the proxy %d, want 1", rec.Code, proxied.Load())
	}
	proxy.Close()
	if rec := rig.send(); rec.Code != 200 || rig.took() != "a2" {
		t.Errorf("a dead proxy must move on to the next account: %d", rec.Code)
	}
	if _, free := rig.repo.ProviderReadyAt("bn", "m"); !free {
		t.Error("a dead proxy must not put accounts on a cooldown")
	}
}

// While others get answers, several accounts that refuse one request say something
// about the request, also when the owner's rule handles 429.
func TestPoolStopsARefusedRequestWhileOthersWork(t *testing.T) {
	for text, want := range map[string]string{"": "a1 a2 a3 a4", "nope": "a1 a2 a3 a4 a5 a6"} {
		rig := newPoolRig(t, 6)
		rig.configure(t, "fallback", providers.ProviderErrorRule{ID: "r", Status: 429, Text: text, Action: providers.ActionCooldown, CooldownSec: 60, Enabled: true})
		rig.send()
		rig.took()
		rig.answer(fails(429, "*"))
		rig.send()
		if got := rig.took(); got != want {
			t.Errorf("rule text %q: tried %q, want %q", text, got, want)
		}
	}
}
