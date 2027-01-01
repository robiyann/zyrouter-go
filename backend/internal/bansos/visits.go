package bansos

import (
	"context"
	"hash/maphash"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/middleware"
)

const (
	flushEvery = time.Minute
	day        = 24 * time.Hour
	// A burst shorter than this says nothing about the speed of a model.
	minGenMs = 200
	// RecentRequests is how many requests the success rate covers.
	RecentRequests = 100
)

// Stats collects what visitors of bansos keys got. Counts are saved once a
// minute, so a crash loses at most that.
type Stats struct {
	repo *db.Repo
	seed maphash.Seed

	// OnResult learns how each request ended. Set it before requests arrive.
	OnResult func(bansosID, ip, model string, ok bool)

	mu       sync.Mutex
	pending  map[db.BansosStatKey]db.BansosStat
	waiting  bool // a save is planned
	visitors map[string]map[uint64]time.Time
	recent   map[string]string // latest results per bansos, oldest first: 1 worked, 0 failed
}

func NewStats(repo *db.Repo) *Stats {
	s := &Stats{repo: repo, seed: maphash.MakeSeed(), pending: map[db.BansosStatKey]db.BansosStat{}, visitors: map[string]map[uint64]time.Time{}, recent: map[string]string{}}
	if err := repo.SeedBansosTotals(); err != nil {
		log.Warn("bansos", "could not read earlier totals", "error", err)
	}
	if recent, err := repo.BansosRecent(); err != nil {
		log.Warn("bansos", "could not read earlier results", "error", err)
	} else {
		s.recent = recent
	}
	return s
}

// Recent returns how many of the latest requests worked, and how many there are.
func (s *Stats) Recent(id string) (ok, requests int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Count(s.recent[id], "1"), len(s.recent[id])
}

// Visit is one request of a visitor. A nil Visit ignores everything, so callers
// need not know whether a request belongs to a bansos.
type Visit struct {
	mu      sync.Mutex
	started time.Time
	model   string
	tried   bool
	stat    db.BansosStat
}

type visitKey struct{}

// VisitFrom returns the visit of a request, or nil.
func VisitFrom(ctx context.Context) *Visit {
	v, _ := ctx.Value(visitKey{}).(*Visit)
	return v
}

// Tried marks that the router took the request on. Refused requests, such as
// those over a limit, never get here.
func (v *Visit) Tried(model string) {
	if v == nil {
		return
	}
	v.mu.Lock()
	v.tried, v.model = true, model
	v.mu.Unlock()
}

// Answer is what one upstream call delivered.
type Answer struct {
	Model                string
	OK                   bool
	Input, Output, Cache int
	FirstMs, TotalMs     int64 // FirstMs is 0 when the answer was not streamed
}

func (v *Visit) Answered(a Answer) {
	if v == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.tried, v.model = true, a.Model
	v.stat.Input += int64(a.Input)
	v.stat.Output += int64(a.Output)
	v.stat.Cache += int64(a.Cache)
	if !a.OK {
		return
	}
	v.stat.OK = 1
	if a.FirstMs > 0 {
		gen := max(0, a.TotalMs-a.FirstMs)
		// The visitor also waited while earlier accounts failed.
		v.stat.Streams, v.stat.FirstMs = 1, max(a.FirstMs, time.Since(v.started).Milliseconds()-gen)
		if gen >= minGenMs {
			v.stat.GenTokens, v.stat.GenMs = int64(a.Output), gen
		}
	}
}

// Track counts each request of a bansos key once, when it is over.
func (s *Stats) Track(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := middleware.GetAuthenticatedApiKey(r)
		if key == nil || key.BansosID == "" || r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		v := &Visit{started: time.Now()}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), visitKey{}, v)))
		v.mu.Lock()
		defer v.mu.Unlock()
		if !v.tried {
			return
		}
		// A visitor who hung up is neither a success nor a failure.
		if v.stat.OK == 1 || r.Context().Err() == nil {
			v.stat.Requests = 1
		}
		if s.OnResult != nil && v.stat.Requests == 1 {
			s.OnResult(key.BansosID, middleware.VisitorIP(r), v.model, v.stat.OK == 1)
		}
		s.add(key.BansosID, v.model, PublicIP(middleware.VisitorIP(r)), v.stat, time.Now())
	})
}

func (s *Stats) add(id, model, ip string, stat db.BansosStat, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := db.BansosStatKey{BansosID: id, Model: model, Slot: now.Unix() / int64(db.BansosSlot.Seconds())}
	sum := s.pending[key]
	sum.Add(stat)
	s.pending[key] = sum
	if stat.Requests > 0 {
		results := s.recent[id] + strconv.FormatInt(stat.OK, 10)
		s.recent[id] = results[max(0, len(results)-RecentRequests):]
	}
	if seen := s.visitors[id]; seen != nil {
		seen[maphash.String(s.seed, ip)] = now
	}
	if !s.waiting {
		s.waiting = true
		time.AfterFunc(flushEvery, s.Flush)
	}
}

// Flush saves what has been counted so far.
func (s *Stats) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waiting = false
	if len(s.pending) == 0 {
		return
	}
	recent := map[string]string{}
	for key := range s.pending {
		if results := s.recent[key.BansosID]; results != "" {
			recent[key.BansosID] = results
		}
	}
	if err := s.repo.AddBansosStats(s.pending, recent, time.Now()); err != nil {
		log.Warn("bansos", "save stats failed, trying again later", "error", err)
		return
	}
	s.pending = map[db.BansosStatKey]db.BansosStat{}
}

// Day returns the slots of the last 24 hours, the totals, and the number of
// visitor addresses. The number is -1 when the addresses are not known.
func (s *Stats) Day(b *db.Bansos, now time.Time) (map[db.BansosStatKey]db.BansosStat, db.BansosStat, int, error) {
	s.Flush()
	slots, total, err := s.repo.GetBansosStats(b.ID, now.Add(-day))
	if err != nil {
		return nil, total, 0, err
	}
	s.mu.Lock()
	known := s.visitors[b.ID] != nil
	s.mu.Unlock()
	if !known {
		if err := s.loadVisitors(b, now); err != nil {
			return nil, total, 0, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	people := 0
	for hash, at := range s.visitors[b.ID] {
		if now.Sub(at) > day {
			delete(s.visitors[b.ID], hash)
		} else if hash == maphash.String(s.seed, "") {
			return slots, total, -1, nil
		} else {
			people++
		}
	}
	return slots, total, people, nil
}

// loadVisitors reads the visitors from before the last restart, once.
func (s *Stats) loadVisitors(b *db.Bansos, now time.Time) error {
	// Count new ones from here on, so none are missed while reading.
	s.mu.Lock()
	if s.visitors[b.ID] != nil {
		s.mu.Unlock()
		return nil
	}
	seen := map[uint64]time.Time{}
	s.visitors[b.ID] = seen
	s.mu.Unlock()
	earlier, err := s.repo.BansosVisitors(b.APIKeyID, now.Add(-day))
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		delete(s.visitors, b.ID)
		return err
	}
	for ip, at := range earlier {
		hash := maphash.String(s.seed, PublicIP(ip))
		if at.After(seen[hash]) {
			seen[hash] = at
		}
	}
	return nil
}

// PublicIP groups an address like the limits do. It is empty for the address of
// a proxy in our own network, which says nothing about the visitor.
func PublicIP(address string) string {
	ip := net.ParseIP(address)
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() {
		return ""
	}
	return middleware.IPGroup(address)
}
