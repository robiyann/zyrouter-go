package middleware

import (
	"net/http"
	"strings"
	"time"

	"zyrouter/backend/internal/handlerutil"
)

const maxRefusedIPs = 20_000

// Refusal is how often an address was refused lately, and when it last was.
type Refusal struct {
	Count  int
	LastAt time.Time
}

type refusals struct {
	hours  map[int64]int // Unix hour -> refused requests
	lastAt time.Time
}

// SetBans replaces the banned addresses. A zero time means forever.
func (l *BansosLimiter) SetBans(bans map[string]time.Time) {
	l.mu.Lock()
	l.bans = bans
	l.mu.Unlock()
}

func (l *BansosLimiter) banned(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock()
	until, ok := l.bans[ip]
	if !ok || (!until.IsZero() && !now.Before(until)) {
		return false
	}
	l.countRefused(ip, now)
	return true
}

// countRefused needs the lock.
func (l *BansosLimiter) countRefused(ip string, now time.Time) {
	r := l.refused[ip]
	if r == nil {
		if len(l.refused) >= maxRefusedIPs {
			return
		}
		r = &refusals{hours: map[int64]int{}}
		l.refused[ip] = r
	}
	r.hours[now.Unix()/3600]++
	r.lastAt = now
}

// dropOldRefusals needs the lock.
func (l *BansosLimiter) dropOldRefusals(now time.Time) {
	for ip, r := range l.refused {
		for hour := range r.hours {
			if hour <= now.Unix()/3600-24 {
				delete(r.hours, hour)
			}
		}
		if len(r.hours) == 0 {
			delete(l.refused, ip)
		}
	}
}

// Refused returns the refused requests of the last 24 hours per address, and
// since when they are counted: a restart starts over.
func (l *BansosLimiter) Refused() (map[string]Refusal, time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock()
	l.dropOldRefusals(now)
	out := make(map[string]Refusal, len(l.refused))
	for ip, r := range l.refused {
		sum := Refusal{LastAt: r.lastAt}
		for _, n := range r.hours {
			sum.Count += n
		}
		out[ip] = sum
	}
	since := now.Add(-24 * time.Hour)
	if l.began.After(since) {
		since = l.began
	}
	return out, since
}

func writeBanned(w http.ResponseWriter, r *http.Request) {
	write := handlerutil.WriteJSONError
	if strings.HasSuffix(r.URL.Path, "/messages") {
		write = handlerutil.WriteAnthropicJSONError
	}
	// 403, not 429: trying again cannot help.
	write(w, http.StatusForbidden, "Your IP address is banned from this bansos.")
}
