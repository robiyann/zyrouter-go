package bansos

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/db"
)

const (
	statsTTL = 30 * time.Second
	// Percentages and speeds of fewer requests would only be noise.
	minRequests      = 20
	minModelRequests = 5
	slotsPerHour     = int64(time.Hour / db.BansosSlot)
)

type modelStats struct {
	ID string `json:"id"`
	// State is good, shaky, bad, or empty while there are too few requests.
	State  string `json:"state,omitempty"`
	Speed  int64  `json:"speed,omitempty"` // tokens per second
	Tokens int64  `json:"tokens"`
}

type statsPayload struct {
	Hours     []int64      `json:"hours"` // finished requests per hour; the last hour is still running
	HourAt    string       `json:"hourAt"`
	Requests  int64        `json:"requests"`
	Success   *int         `json:"success,omitempty"` // percent of the last SuccessOf requests
	SuccessOf int          `json:"successOf,omitempty"`
	FirstMs   int64        `json:"firstMs,omitempty"`
	Speed     int64        `json:"speed,omitempty"`
	People    int          `json:"people,omitempty"`
	Models    []modelStats `json:"models"`
	Input     int64        `json:"input"`
	Output    int64        `json:"output"`
	Cache     int64        `json:"cache"`
}

func (h *Handler) statsPayload(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	// load checks the ID and keeps the model list fresh.
	if _, _, err := h.load(id); err != nil {
		writeError(w, err)
		return
	}
	h.mu.Lock()
	e := h.entries[id]
	h.mu.Unlock()
	if e == nil {
		writeError(w, db.ErrBansosNotFound)
		return
	}
	e.statsMu.Lock()
	defer e.statsMu.Unlock()
	if now := time.Now(); e.stats == nil || now.Sub(e.statsAt) >= statsTTL {
		b, err := h.repo.GetBansos(id, now)
		if err != nil {
			writeError(w, err)
			return
		}
		e.mu.Lock()
		list := e.models
		e.mu.Unlock()
		raw := []byte("{}") // a closed bansos shows no figures
		if b.Status == db.BansosActive {
			slots, total, people, err := h.stats.Day(b, now)
			if err != nil {
				writeError(w, err)
				return
			}
			out := summarize(slots, total, people, list, now)
			if ok, requests := h.stats.Recent(id); requests >= minRequests {
				// Rounded down, so one failure never shows as 100%.
				success := ok * 100 / requests
				out.Success, out.SuccessOf = &success, requests
			}
			if raw, err = json.Marshal(out); err != nil {
				writeError(w, err)
				return
			}
		}
		e.stats, e.statsAt = newBody("application/json; charset=utf-8", raw), now
	}
	e.stats.write(w, r, http.StatusOK, "no-store")
}

func summarize(slots map[db.BansosStatKey]db.BansosStat, total db.BansosStat, people int, list []Model, now time.Time) statsPayload {
	hour := now.Unix() / 3600
	out := statsPayload{
		Hours: make([]int64, 24), HourAt: time.Unix(hour*3600, 0).UTC().Format(time.RFC3339), People: max(0, people),
		Models: make([]modelStats, len(list)), Input: total.Input, Output: total.Output, Cache: total.Cache,
	}
	var all db.BansosStat
	days, lastHour := map[string]*db.BansosStat{}, map[string]*db.BansosStat{}
	for _, m := range list {
		days[m.ID], lastHour[m.ID] = &db.BansosStat{}, &db.BansosStat{}
	}
	current := now.Unix() / int64(db.BansosSlot.Seconds())
	for key, s := range slots {
		at := 23 - (hour - key.Slot/slotsPerHour)
		if at < 0 || at > 23 {
			continue
		}
		out.Hours[at] += s.Requests
		all.Add(s)
		if sum := days[key.Model]; sum != nil {
			sum.Add(s)
			if current-key.Slot < slotsPerHour {
				lastHour[key.Model].Add(s)
			}
		}
	}
	out.Requests = all.Requests
	if all.Streams >= minRequests {
		out.FirstMs, out.Speed = all.FirstMs/all.Streams, speed(all)
	}
	for i, m := range list {
		sum := days[m.ID]
		out.Models[i] = modelStats{ID: m.ID, State: state(*lastHour[m.ID]), Tokens: sum.Input + sum.Output}
		if sum.Streams >= minModelRequests {
			out.Models[i].Speed = speed(*sum)
		}
	}
	return out
}

func speed(s db.BansosStat) int64 {
	if s.GenMs == 0 {
		return 0
	}
	return s.GenTokens * 1000 / s.GenMs
}

func state(s db.BansosStat) string {
	switch {
	case s.Requests < minModelRequests:
		return ""
	case s.OK*100 >= s.Requests*95:
		return "good"
	case s.OK*100 >= s.Requests*70:
		return "shaky"
	}
	return "bad"
}
