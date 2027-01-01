package middleware

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/models"
)

const (
	bansosRejectLimit = 30
	bansosBlockTime   = 10 * time.Minute
)

// BansosLimiter limits each visitor of a public bansos key by IP address.
// Counters live in memory and start empty after a restart.
type BansosLimiter struct {
	mu       sync.Mutex
	clock    func() time.Time
	visitors map[visitorKey]*visitor
	swept    time.Time
	began    time.Time
	bans     map[string]time.Time
	refused  map[string]*refusals

	onAutoBan func(AutoBan)
	worked    map[workedKey]time.Time // last answer per bansos and model

	hold      time.Duration
	held      map[string]int // waiting requests per address
	heldTotal int
}

type visitorKey struct{ bansos, ip string }

type visitor struct {
	started  []time.Time // accepted requests of the last minute
	rejected []time.Time // refused requests of the last minute
	active   int
	blocked  time.Time
	recent   record
	seen     time.Time
	failing  failures
}

func NewBansosLimiter() *BansosLimiter {
	return &BansosLimiter{clock: time.Now, visitors: make(map[visitorKey]*visitor), began: time.Now(), refused: map[string]*refusals{}, worked: map[workedKey]time.Time{},
		hold: bansosHold, held: map[string]int{}}
}

// Limit refuses a request before its body is read. Other keys pass untouched.
func (l *BansosLimiter) Limit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := GetAuthenticatedApiKey(r)
		if key != nil && key.BansosID != "" && l.banned(VisitorIP(r)) {
			keepOutOfLog(r)
			l.stall(r, VisitorIP(r))
			writeBanned(w, r)
			return
		}
		if key == nil || key.BansosID == "" || r.Method != http.MethodPost || strings.HasSuffix(r.URL.Path, "/count_tokens") {
			next.ServeHTTP(w, r)
			return
		}
		release, wait, blocked, message := l.enter(key, VisitorIP(r))
		if release == nil {
			if blocked {
				keepOutOfLog(r)
				l.stall(r, VisitorIP(r))
				wait = max(time.Second, wait-l.hold)
			}
			seconds := max(1, int((wait+time.Second-1)/time.Second))
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			write := handlerutil.WriteJSONError
			if strings.HasSuffix(r.URL.Path, "/messages") {
				write = handlerutil.WriteAnthropicJSONError
			}
			write(w, http.StatusTooManyRequests, fmt.Sprintf("%s Try again in %d seconds.", message, seconds))
			return
		}
		defer release()
		next.ServeHTTP(w, r)
	})
}

// enter counts a request, or says why not and how long to wait.
func (l *BansosLimiter) enter(key *models.APIKey, ip string) (release func(), wait time.Duration, blocked bool, message string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock()
	l.sweep(now)
	id := visitorKey{key.BansosID, ip}
	v := l.visitors[id]
	if v == nil {
		v = &visitor{}
		l.visitors[id] = v
	}
	v.seen = now
	if now.Before(v.blocked) {
		l.countRefused(ip, WhileBlocked, now)
		l.judge(key, ip, v, false, now)
		return nil, v.blocked.Sub(now), true, "Your IP address sent too many requests over the limit and is blocked for a while."
	}
	if now.Before(v.failing.restUntil) {
		l.countRefused(ip, WhileResting, now)
		l.judge(key, ip, v, false, now)
		return nil, v.failing.restUntil.Sub(now), true, "Your last requests all failed while those of others worked, so your IP address has to wait. Start a new chat or change the request."
	}
	v.started, v.rejected = lastMinute(v.started, now), lastMinute(v.rejected, now)
	why := TooFast
	switch {
	case key.BansosIPPerMinute > 0 && len(v.started) >= key.BansosIPPerMinute:
		// The newest requests over the limit decide when a place is free, also
		// after the limit was lowered.
		oldest := v.started[len(v.started)-key.BansosIPPerMinute]
		wait = oldest.Add(time.Minute).Sub(now)
		message = fmt.Sprintf("Your IP address reached the limit of %d requests per minute.", key.BansosIPPerMinute)
	case key.BansosIPConcurrent > 0 && v.active >= key.BansosIPConcurrent:
		why, wait = TooManyAtOnce, 5*time.Second
		message = fmt.Sprintf("Your IP address already has %d requests running, which is the limit.", v.active)
	default:
		v.started = append(v.started, now)
		v.active++
		l.judge(key, ip, v, true, now)
		return func() {
			l.mu.Lock()
			v.active--
			l.mu.Unlock()
		}, 0, false, ""
	}
	l.countRefused(ip, why, now)
	if v.rejected = append(v.rejected, now); len(v.rejected) >= bansosRejectLimit {
		v.blocked, v.rejected = now.Add(bansosBlockTime), nil
	}
	l.judge(key, ip, v, false, now)
	return nil, wait, false, message
}

func lastMinute(times []time.Time, now time.Time) []time.Time {
	i := 0
	for i < len(times) && now.Sub(times[i]) >= time.Minute {
		i++
	}
	return times[i:]
}

// sweep forgets visitors that have nothing left to count.
func (l *BansosLimiter) sweep(now time.Time) {
	if now.Sub(l.swept) < time.Minute {
		return
	}
	l.swept = now
	l.dropOldRefusals(now)
	for id, v := range l.visitors {
		if (v.recent.total > 0 || v.failing.count > 0) && now.Sub(v.seen) < 24*time.Hour && len(l.visitors) <= maxRefusedIPs {
			continue // its record still matters
		}
		if v.active == 0 && !now.Before(v.blocked) && len(lastMinute(v.started, now)) == 0 && len(lastMinute(v.rejected, now)) == 0 {
			delete(l.visitors, id)
		}
	}
}

// VisitorIP is the address a limit counts against. Our nginx always writes
// X-Real-IP itself, while it passes on a CF-Connecting-IP that the client may
// have made up.
func VisitorIP(r *http.Request) string {
	address := RequestClientIP(r)
	if r.Header.Get("X-9r-Via-Proxy") != "" && IsTrustedProxy(r.RemoteAddr) {
		if real := strings.TrimSpace(r.Header.Get("X-Real-IP")); net.ParseIP(real) != nil {
			address = real
		}
	}
	return IPGroup(address)
}

// IPGroup returns an address in its shortest form. An IPv6 user owns a whole
// /64, so that counts as one address.
func IPGroup(address string) string {
	ip := net.ParseIP(address)
	if ip == nil {
		return address
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.Mask(net.CIDRMask(64, 128)).String()
}
