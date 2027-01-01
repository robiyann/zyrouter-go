package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBannedVisitorWaitsForTheRefusal(t *testing.T) {
	l := newLimitRig(0, 0)
	l.hold = 50 * time.Millisecond
	l.SetBans(map[string]time.Time{"1.1.1.1": {}})
	start := time.Now()
	if rec := l.send(t, l.request(t, "/v1/messages", "1.1.1.1")); rec.Code != 403 || time.Since(start) < l.hold {
		t.Fatalf("%d after %v", rec.Code, time.Since(start))
	}
	start = time.Now()
	l.send(t, l.request(t, "/v1/messages", "2.2.2.2"))
	if time.Since(start) >= l.hold {
		t.Error("another visitor waits too")
	}

	l.hold = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	for range maxHeldPerIP {
		r := l.request(t, "/v1/messages", "1.1.1.1")
		r = r.WithContext(context.WithValue(ctx, ApiKeyContextKey, l.key))
		go func() { l.Limit(l.next).ServeHTTP(httptest.NewRecorder(), r); done <- struct{}{} }()
	}
	waiting := func() int { l.mu.Lock(); defer l.mu.Unlock(); return l.held["1.1.1.1"] }
	for end := time.Now().Add(5 * time.Second); waiting() < maxHeldPerIP && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	start = time.Now()
	if rec := l.send(t, l.request(t, "/v1/messages", "1.1.1.1")); rec.Code != 403 || time.Since(start) > 5*time.Second {
		t.Errorf("over the cap: %d after %v", rec.Code, time.Since(start))
	}
	cancel() // visitors who hang up free their place
	for range maxHeldPerIP {
		<-done
	}
	if waiting() != 0 || l.heldTotal != 0 {
		t.Errorf("places not given back: %d, %d", waiting(), l.heldTotal)
	}
}

func TestShutOutVisitorsStayOutOfTheLog(t *testing.T) {
	l := newLimitRig(0, 0)
	l.hold = 0
	l.SetBans(map[string]time.Time{"1.1.1.1": {}})
	quiet := func(ip string) bool {
		r := l.request(t, "/v1/messages", ip)
		ctx, q := withQuiet(r.Context())
		l.Limit(http.HandlerFunc(l.next)).ServeHTTP(httptest.NewRecorder(), r.WithContext(ctx))
		return *q
	}
	if !quiet("1.1.1.1") || quiet("2.2.2.2") {
		t.Error("only the banned visitor must stay out of the log")
	}
}
