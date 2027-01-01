package mcp

import (
	"sync"
	"time"

	"zyrouter/backend/internal/middleware"
)

const (
	failureLimit  = 10
	failureWindow = 15 * time.Minute
	maxGuardedIPs = 10_000
)

// guard shuts out addresses that keep sending wrong keys. Keys have 256 random
// bits, so guessing is hopeless anyway; this keeps attempts from costing
// database reads and from pushing real entries out of the security log.
type guard struct {
	mu       sync.Mutex
	failures map[string]*failure
}

type failure struct {
	count int
	until time.Time
}

// blocked returns how long an address still has to wait.
func (g *guard) blocked(ip string, now time.Time) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	f := g.failures[middleware.IPGroup(ip)]
	if f == nil || f.count < failureLimit {
		return 0
	}
	return max(0, f.until.Sub(now))
}

// fail counts a wrong key and reports whether it is worth a log entry: the
// first one of an address and the one that blocks it.
func (g *guard) fail(ip string, now time.Time) (worthLogging, blocks bool) {
	ip = middleware.IPGroup(ip)
	g.mu.Lock()
	defer g.mu.Unlock()
	f := g.failures[ip]
	if f == nil && len(g.failures) >= maxGuardedIPs {
		for other, old := range g.failures {
			if !now.Before(old.until) {
				delete(g.failures, other)
			}
		}
		if len(g.failures) >= maxGuardedIPs {
			return false, false
		}
	}
	if f == nil || !now.Before(f.until) {
		f = &failure{until: now.Add(failureWindow)}
		g.failures[ip] = f
	}
	f.count++
	if f.count == failureLimit {
		f.until = now.Add(failureWindow)
		return true, true
	}
	return f.count == 1, false
}
