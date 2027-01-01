package chat

import (
	"errors"
	"testing"
	"time"

	"zyrouter/backend/internal/models"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) add(d time.Duration) { c.t = c.t.Add(d) }

func newTestPool() (*accountPool, *fakeClock) {
	c := &fakeClock{t: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	return &accountPool{clock: func() time.Time { return c.t }}, c
}

func mustAdmit(t *testing.T, p *accountPool) func() {
	t.Helper()
	release, err := p.admit("p", "m")
	if err != nil {
		t.Fatalf("request refused: %v", err)
	}
	return release
}

func wantPaused(t *testing.T, p *accountPool, status int, left time.Duration) {
	t.Helper()
	_, err := p.admit("p", "m")
	var pe *pausedError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v, want a pause", err)
	}
	if got := pe.Until.Sub(p.now()); got != left || pe.Status != status {
		t.Fatalf("pause of %v with status %d, want %v with %d", got, pe.Status, left, status)
	}
}

func TestPoolPausesAfterThreeAccounts(t *testing.T) {
	p, c := newTestPool()
	for _, id := range []string{"a", "a", "b"} {
		p.routeFailed("p", "m", id, 100, 503, c.t)
	}
	mustAdmit(t, p)()
	p.routeFailed("p", "m", "c", 100, 503, c.t)
	wantPaused(t, p, 503, 5*time.Second)
	if _, err := p.admit("p", "other"); err != nil {
		t.Error("another model must keep working")
	}
}

func TestPoolPausesSmallProviderWhenAllFail(t *testing.T) {
	p, c := newTestPool()
	p.routeFailed("p", "m", "a", 2, 500, c.t)
	mustAdmit(t, p)()
	p.routeFailed("p", "m", "b", 2, 500, c.t)
	wantPaused(t, p, 503, 5*time.Second)
}

func TestPoolDoesNotPauseWhileRequestsSucceed(t *testing.T) {
	p, c := newTestPool()
	p.succeeded("p", "m", "ok", c.t)
	c.add(29 * time.Second)
	for _, id := range []string{"a", "b", "c", "d"} {
		p.routeFailed("p", "m", id, 100, 503, c.t)
	}
	mustAdmit(t, p)()
	// Failures older than the window do not add up.
	c.add(31 * time.Second)
	p.routeFailed("p", "m", "e", 100, 503, c.t)
	mustAdmit(t, p)()
}

func TestPoolPauseGrowsAndRecovers(t *testing.T) {
	p, c := newTestPool()
	p.routeFailed("p", "m", "a", 1, 503, c.t)
	for _, step := range []time.Duration{5, 10, 20, 40, 60, 60} {
		wantPaused(t, p, 503, step*time.Second)
		c.add(step * time.Second)
		release := mustAdmit(t, p)
		wantPaused(t, p, 503, time.Second) // only one probe at a time
		p.routeFailed("p", "m", "a", 1, 503, c.t)
		release()
	}
	c.add(time.Minute)
	release := mustAdmit(t, p)
	p.succeeded("p", "m", "a", c.t)
	mustAdmit(t, p)() // everyone may go before the probe has finished
	// The probe is a stream that still runs when the provider fails again.
	c.add(31 * time.Second)
	p.routeFailed("p", "m", "a", 1, 503, c.t)
	c.add(5 * time.Second)
	next := mustAdmit(t, p)
	release()
	wantPaused(t, p, 503, time.Second)
	next()
}

func TestPoolProbeThatLeavesDoesNotBlockTheNext(t *testing.T) {
	p, c := newTestPool()
	p.routeFailed("p", "m", "a", 1, 503, c.t)
	c.add(5 * time.Second)
	mustAdmit(t, p)() // the client disconnected: no result
	mustAdmit(t, p)()
}

func TestPoolIgnoresResultsFromBeforeThePause(t *testing.T) {
	p, c := newTestPool()
	before := c.t
	c.add(time.Second)
	p.routeFailed("p", "m", "a", 1, 503, c.t)
	c.add(time.Second)
	p.succeeded("p", "m", "a", before)
	wantPaused(t, p, 503, 4*time.Second)
	c.add(5 * time.Second)
	p.routeFailed("p", "m", "a", 1, 503, before)
	mustAdmit(t, p)()
}

func TestPoolTrial(t *testing.T) {
	p, c := newTestPool()
	for range 2 {
		if _, ok := p.startTrial("a", "m"); !ok {
			t.Error("a new account takes parallel requests")
		}
	}
	before := c.t
	c.add(time.Second)
	p.rested("p", "m", "a", 429)
	endOld, ok := p.startTrial("a", "m")
	if !ok {
		t.Error("the first request after a rest is a trial")
	}
	if _, ok := p.startTrial("a", "m"); ok {
		t.Error("only one trial at a time")
	}
	if _, ok := p.startTrial("a", "other"); !ok {
		t.Error("trials are per model")
	}
	if p.succeeded("p", "m", "a", before) {
		t.Error("a request from before the rest must not clear it")
	}
	c.add(time.Second)
	if !p.succeeded("p", "m", "a", c.t) {
		t.Error("a successful trial clears the stored cooldown")
	}
	if p.succeeded("p", "m", "a", c.t) {
		t.Error("later successes must not write")
	}
	for range 2 {
		if _, ok := p.startTrial("a", "m"); !ok {
			t.Error("a healthy account takes parallel requests")
		}
	}
	// The first trial is a stream that still runs while the account rests again.
	c.add(time.Second)
	p.rested("p", "m", "a", 429)
	if _, ok := p.startTrial("a", "m"); !ok {
		t.Error("an old stream must not block the next trial")
	}
	endOld()
	if _, ok := p.startTrial("a", "m"); ok {
		t.Error("the end of an old stream must not end the next trial")
	}
}

func TestPoolPreferRecentAndReset(t *testing.T) {
	p, c := newTestPool()
	p.succeeded("p", "m", "old", c.t)
	c.add(time.Second)
	p.succeeded("p", "m", "recent", c.t)
	p.succeeded("p", "m", "doubtful", c.t)
	p.doubt("doubtful", "m")
	order := func() (ids string) {
		conns := []*models.ProviderConnection{{ID: "doubtful"}, {ID: "new1"}, {ID: "old"}, {ID: "new2"}, {ID: "recent"}}
		p.preferRecent("m", conns)
		for _, conn := range conns {
			ids += conn.ID + " "
		}
		return ids
	}
	if got := order(); got != "recent old new1 new2 doubtful " {
		t.Errorf("order = %s", got)
	}
	p.reset("p", "", []string{"doubtful", "old", "recent"})
	if got := order(); got != "doubtful new1 old new2 recent " {
		t.Errorf("order after reset = %s", got)
	}
}
