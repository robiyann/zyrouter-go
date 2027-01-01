package middleware

import (
	"context"
	"net/http"
	"time"
)

const (
	// bansosHold is how long a shut-out visitor waits for the refusal. A client
	// that retries at once gets slow instead of costing traffic.
	bansosHold = 10 * time.Second
	// Waiting requests cost a connection each, so only some may wait.
	maxHeld      = 300
	maxHeldPerIP = 10
)

// stall keeps a refused request waiting. Over the caps it returns at once.
func (l *BansosLimiter) stall(r *http.Request, ip string) {
	l.mu.Lock()
	wait := l.hold > 0 && r.Method == http.MethodPost && l.heldTotal < maxHeld && l.held[ip] < maxHeldPerIP
	if wait {
		l.heldTotal++
		l.held[ip]++
	}
	l.mu.Unlock()
	if !wait {
		return
	}
	defer func() {
		l.mu.Lock()
		l.heldTotal--
		if l.held[ip]--; l.held[ip] == 0 {
			delete(l.held, ip)
		}
		l.mu.Unlock()
	}()
	timer := time.NewTimer(l.hold)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-r.Context().Done():
	}
}

type quietKey struct{}

func withQuiet(ctx context.Context) (context.Context, *bool) {
	quiet := new(bool)
	return context.WithValue(ctx, quietKey{}, quiet), quiet
}

// keepOutOfLog stops the request from being logged, so a shut-out visitor
// cannot push useful lines out of the log.
func keepOutOfLog(r *http.Request) {
	if quiet, ok := r.Context().Value(quietKey{}).(*bool); ok {
		*quiet = true
	}
}
