// Package bansos keeps the recent activity shown on public bansos pages.
// It lives in memory only: after a restart the page hides these figures until
// new requests arrive.
package bansos

import (
	"sync"
	"time"
)

const (
	recentLimit = 6
	hourMinutes = 60
	rateMinutes = 10
)

type Use struct {
	Model  string
	Tokens int64
	At     time.Time
}

// Snapshot describes the recent activity of one key.
type Snapshot struct {
	// TokensPerMinute is averaged over the last ten minutes.
	TokensPerMinute int64
	// LastHour is valid only when HasLastHour is set.
	LastHour    int64
	HasLastHour bool
	Recent      []Use
}

type keyStats struct {
	minutes [hourMinutes]struct{ minute, tokens int64 }
	recent  []Use
}

var (
	mu      sync.Mutex
	byKey   = map[string]*keyStats{}
	started = time.Now()
)

// Record adds one finished request.
func Record(keyID, model string, tokens int64, now time.Time) {
	mu.Lock()
	defer mu.Unlock()
	s := byKey[keyID]
	if s == nil {
		s = &keyStats{}
		byKey[keyID] = s
	}
	minute := now.Unix() / 60
	slot := &s.minutes[minute%hourMinutes]
	if slot.minute != minute {
		slot.minute, slot.tokens = minute, 0
	}
	slot.tokens += tokens
	s.recent = append([]Use{{Model: model, Tokens: tokens, At: now}}, s.recent...)
	if len(s.recent) > recentLimit {
		s.recent = s.recent[:recentLimit]
	}
}

// Read returns the activity of a key created at createdAt.
func Read(keyID string, createdAt, now time.Time) Snapshot {
	mu.Lock()
	defer mu.Unlock()
	hourAgo := now.Add(-time.Hour)
	out := Snapshot{HasLastHour: started.Before(hourAgo) && createdAt.Before(hourAgo)}
	s := byKey[keyID]
	if s == nil {
		return out
	}
	current := now.Unix() / 60
	var rate int64
	for _, slot := range s.minutes {
		age := current - slot.minute
		if age < 0 || age >= hourMinutes {
			continue
		}
		out.LastHour += slot.tokens
		if age < rateMinutes {
			rate += slot.tokens
		}
	}
	out.TokensPerMinute = rate / rateMinutes
	out.Recent = append([]Use(nil), s.recent...)
	return out
}

// Forget drops the activity of a deleted key.
func Forget(keyID string) {
	mu.Lock()
	defer mu.Unlock()
	delete(byKey, keyID)
}
