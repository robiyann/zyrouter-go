package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"zyrouter/backend/internal/auth"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/usagetracker"
)

const usagePingInterval = 25 * time.Second

func streamSessionStillValid(r *http.Request) bool {
	key := middleware.GetAuthenticatedApiKey(r)
	if key == nil || key.ID != "session-admin" {
		return true
	}
	return auth.ValidateSession(key.Key)
}

func emitAuthExpiredEvent(w http.ResponseWriter, flusher http.Flusher) {
	_, _ = w.Write([]byte("event: auth.expired\ndata: {\"type\":\"auth.expired\"}\n\n"))
	if flusher != nil {
		flusher.Flush()
	}
}

// HandleUsageStream serves real-time active requests and usage stats over SSE for the dashboard.
func HandleUsageStream(repo *db.Repo) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, "streaming unsupported")
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache, no-transform")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)

		tracker := usagetracker.GetTracker()

		send := func(b []byte) bool {
			if _, err := w.Write([]byte("data: " + string(b) + "\n\n")); err != nil {
				return false
			}
			flusher.Flush()
			return true
		}

		// Send initial state immediately
		initialState := tracker.GetActiveState(repo)
		initBytes, err := json.Marshal(initialState)
		if err == nil {
			if !send(initBytes) {
				return
			}
		}

		ch, unsubscribe := tracker.Subscribe()
		defer unsubscribe()

		ping := time.NewTicker(usagePingInterval)
		defer ping.Stop()

		ctx := r.Context()
		for {
			select {
			case <-ctx.Done():
				return
			case b, ok := <-ch:
				if !ok {
					return
				}
				if !streamSessionStillValid(r) {
					emitAuthExpiredEvent(w, flusher)
					return
				}
				if !send(b) {
					return
				}
			case <-ping.C:
				if !streamSessionStillValid(r) {
					emitAuthExpiredEvent(w, flusher)
					return
				}
				if _, err := w.Write([]byte(": ping\n\n")); err != nil {
					return
				}
				flusher.Flush()
			}
		}
	}
}

// HandleUsageStats returns current active and pending stats as JSON.
func HandleUsageStats(repo *db.Repo) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		includeRecent := r.URL.Query().Get("includeRecent") != "0" && r.URL.Query().Get("includeRecent") != "false"
		tracker := usagetracker.GetTracker()
		var state usagetracker.StreamPayload
		if includeRecent {
			state = tracker.GetActiveState(repo)
		}
		if _, err := usageWindowStart(r); err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid usage window")
			return
		}
		stats, recentReqs, err := readUsageStats(repo, r, includeRecent)
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}

		recent := []usagetracker.RecentRequest{}
		if includeRecent {
			seen := make(map[string]bool)
			var combinedRecent []usagetracker.RecentRequest
			for _, req := range state.RecentRequests {
				k := recentRequestKey(req)
				if !seen[k] {
					seen[k] = true
					combinedRecent = append(combinedRecent, req)
				}
			}
			for _, req := range recentReqs {
				k := recentRequestKey(req)
				if !seen[k] {
					seen[k] = true
					combinedRecent = append(combinedRecent, req)
				}
			}
			sort.SliceStable(combinedRecent, func(i, j int) bool {
				return recentTimestampAfter(combinedRecent[i].Timestamp, combinedRecent[j].Timestamp, combinedRecent[i].ID, combinedRecent[j].ID)
			})
			if len(combinedRecent) > 50 {
				combinedRecent = combinedRecent[:50]
			}
			recent = combinedRecent
		}
		response := map[string]any{
			"activeRequests":   state.ActiveRequests,
			"recentRequests":   recent,
			"errorProvider":    state.ErrorProvider,
			"pending":          state.Pending,
			"liveTokPerSec":    state.LiveTokPerSec,
			"totalRequests":    stats.TotalRequests,
			"promptTokens":     stats.PromptTokens,
			"completionTokens": stats.CompletionTokens,
			"totalTokens":      stats.PromptTokens + stats.CompletionTokens,
			"totalCost":        stats.TotalCost,
			"daily":            stats.Daily,
			"window24h":        readWindow24hSummary(repo),
		}
		handlerutil.WriteJSON(w, http.StatusOK, response)
	}
}

type window24hSummary struct {
	SuccessfulRequests int `json:"successfulRequests"`
	ErrorRequests      int `json:"errorRequests"`
	TotalRequests      int `json:"totalRequests"`
	PromptTokens       int `json:"promptTokens"`
	CompletionTokens   int `json:"completionTokens"`
	TotalTokens        int `json:"totalTokens"`
}

func readWindow24hSummary(repo *db.Repo) window24hSummary {
	var out window24hSummary
	if repo == nil || repo.RawDB() == nil {
		return out
	}
	since := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339Nano)
	_ = repo.RawDB().QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(promptTokens), 0), COALESCE(SUM(completionTokens), 0) FROM usageHistory WHERE datetime(timestamp) >= datetime(?)`,
		since,
	).Scan(&out.SuccessfulRequests, &out.PromptTokens, &out.CompletionTokens)
	_ = repo.RawDB().QueryRow(
		`SELECT COUNT(*) FROM requestDetails WHERE status = 'error' AND datetime(timestamp) >= datetime(?)`,
		since,
	).Scan(&out.ErrorRequests)
	out.TotalRequests = out.SuccessfulRequests + out.ErrorRequests
	out.TotalTokens = out.PromptTokens + out.CompletionTokens
	return out
}

func usageWindowStart(r *http.Request) (time.Time, error) {
	since := strings.TrimSpace(r.URL.Query().Get("since"))
	if since == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, since)
}

// HandleUsageHistory serves a bounded admin keyset page over the usage ledger.
func HandleUsageHistory(repo *db.Repo) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		since, err := usageWindowStart(r)
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid usage window")
			return
		}
		items, err := repo.GetAdminUsageHistoryCursor(limit, r.URL.Query().Get("cursor"), r.URL.Query().Get("provider"), r.URL.Query().Get("model"), since)
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid usage cursor")
			return
		}
		handlerutil.WriteJSON(w, http.StatusOK, items)
	}
}

func recentRequestKey(req usagetracker.RecentRequest) string {
	if req.ID != "" {
		return req.ID
	}
	return fmt.Sprintf("%s|%s|%s|%s", req.Timestamp, req.Provider, req.Model, req.Account)
}

func recentTimestampAfter(left, right, leftID, rightID string) bool {
	return usagetracker.RecentTimestampAfter(left, right, leftID, rightID)
}

type fastResolver struct {
	repo         *db.Repo
	prefixes     map[string]string
	nodeNames    map[string]string
	nodePrefixes map[string]string
}

func newFastResolver(repo *db.Repo) *fastResolver {
	fr := &fastResolver{
		repo:         repo,
		nodeNames:    make(map[string]string),
		nodePrefixes: make(map[string]string),
	}
	if repo != nil {
		fr.prefixes, _ = repo.GetProviderPrefixes()
	}
	return fr
}

func (fr *fastResolver) ProviderNodeName(provider string) (string, error) {
	if name, ok := fr.nodeNames[provider]; ok {
		return name, nil
	}
	if fr.repo == nil {
		return "", nil
	}
	name, err := fr.repo.ProviderNodeName(provider)
	if err == nil {
		fr.nodeNames[provider] = name
	}
	return name, err
}

func (fr *fastResolver) ProviderNodePrefix(provider string) (string, error) {
	if p, ok := fr.nodePrefixes[provider]; ok {
		return p, nil
	}
	if fr.repo == nil {
		return "", nil
	}
	p, err := fr.repo.ProviderNodePrefix(provider)
	if err == nil {
		fr.nodePrefixes[provider] = p
	}
	return p, err
}

func (fr *fastResolver) GetProviderPrefixes() (map[string]string, error) {
	return fr.prefixes, nil
}

var (
	allTimeStatsCacheMu   sync.RWMutex
	allTimeStatsCacheVal  usageStats
	allTimeStatsCacheTime time.Time
)

const allTimeStatsTTL = 30 * time.Second

type usageStats struct {
	TotalRequests    int
	PromptTokens     int
	CompletionTokens int
	TotalCost        float64
	Daily            []map[string]any
}

func readUsageStats(repo *db.Repo, r *http.Request, includeRecent bool) (usageStats, []usagetracker.RecentRequest, error) {
	var result usageStats
	var recent []usagetracker.RecentRequest

	if repo == nil || repo.RawDB() == nil {
		result.Daily = []map[string]any{}
		return result, recent, nil
	}

	days := 30
	rawDays := strings.TrimSpace(r.URL.Query().Get("days"))
	if rawDays == "all" || rawDays == "0" {
		days = 0
	} else if rawDays != "" {
		if parsed, err := strconv.Atoi(rawDays); err == nil && parsed >= 0 && parsed <= 3650 {
			days = parsed
		}
	}

	since, _ := usageWindowStart(r)
	strict := r.URL.Query().Get("strict") == "1" || !since.IsZero()
	buildQuery := func(daysLimit int) (usageStats, error) {
		var stats usageStats
		where := []string{"1=1"}
		var args []any

		if !since.IsZero() {
			where = append(where, "datetime(timestamp) >= datetime(?)")
			args = append(args, since.UTC().Format(time.RFC3339Nano))
		} else if daysLimit > 0 {
			cutoff := time.Now().UTC().AddDate(0, 0, -daysLimit).Format("2006-01-02")
			where = append(where, "substr(timestamp, 1, 10) >= ?")
			args = append(args, cutoff)
		}
		if provider := r.URL.Query().Get("provider"); provider != "" {
			if strict {
				where = append(where, "provider LIKE ?")
				args = append(args, "%"+provider+"%")
			} else {
				where = append(where, "provider = ?")
				args = append(args, provider)
			}
		}
		if model := r.URL.Query().Get("model"); model != "" {
			if strict {
				where = append(where, "(model LIKE ? OR COALESCE(json_extract(meta, '$.publicModel'), '') LIKE ?)")
				args = append(args, "%"+model+"%", "%"+model+"%")
			} else {
				where = append(where, "model = ?")
				args = append(args, model)
			}
		}
		clause := strings.Join(where, " AND ")

		// Sum tokens directly from indexed numeric columns.
		// When the requested window fits inside the 90-day daily grouping (e.g. 24h, 7d, 30d),
		// derive grand totals from the daily query so we only scan the index ONCE.
		promptSql := "COALESCE(SUM(promptTokens), 0)"
		compSql := "COALESCE(SUM(completionTokens), 0)"
		fitsInDailyWindow := (!since.IsZero() && time.Since(since) <= 89*24*time.Hour) || (since.IsZero() && daysLimit > 0 && daysLimit <= 89)
		if !fitsInDailyWindow {
			query := fmt.Sprintf("SELECT COUNT(*), %s, %s, COALESCE(SUM(cost), 0) FROM usageHistory WHERE %s", promptSql, compSql, clause)
			if err := repo.RawDB().QueryRow(query, args...).Scan(&stats.TotalRequests, &stats.PromptTokens, &stats.CompletionTokens, &stats.TotalCost); err != nil {
				return stats, fmt.Errorf("read usage totals: %w", err)
			}
		}

		dayExpr := "substr(timestamp, 1, 10)"
		if !since.IsZero() {
			// Using substr(datetime(timestamp), 1, 10) keeps SQLite on the
			// idx_uh_datetime_stats range SEARCH instead of scanning all history via idx_uh_date_stats.
			dayExpr = "substr(datetime(timestamp), 1, 10)"
		}
		dailyQuery := fmt.Sprintf("SELECT %s, COUNT(*), %s, %s, COALESCE(SUM(cost), 0) FROM usageHistory WHERE %s GROUP BY %s ORDER BY 1 DESC LIMIT 90", dayExpr, promptSql, compSql, clause, dayExpr)
		rows, err := repo.RawDB().Query(dailyQuery, args...)
		if err != nil {
			return stats, fmt.Errorf("read daily usage: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var date string
			var requests, prompt, completion int
			var cost float64
			if err := rows.Scan(&date, &requests, &prompt, &completion, &cost); err == nil {
				if fitsInDailyWindow {
					stats.TotalRequests += requests
					stats.PromptTokens += prompt
					stats.CompletionTokens += completion
					stats.TotalCost += cost
				}
				stats.Daily = append(stats.Daily, map[string]any{
					"date":             date,
					"requests":         requests,
					"promptTokens":     prompt,
					"completionTokens": completion,
					"tokens":           prompt + completion,
					"cost":             cost,
				})
			}
		}
		if stats.Daily == nil {
			stats.Daily = []map[string]any{}
		}
		return stats, nil
	}

	var err error
	isUnfilteredAllTime := since.IsZero() && days == 0 && r.URL.Query().Get("provider") == "" && r.URL.Query().Get("model") == ""

	if isUnfilteredAllTime {
		allTimeStatsCacheMu.RLock()
		if time.Since(allTimeStatsCacheTime) < allTimeStatsTTL && allTimeStatsCacheVal.TotalRequests > 0 {
			result = allTimeStatsCacheVal
			allTimeStatsCacheMu.RUnlock()
		} else {
			allTimeStatsCacheMu.RUnlock()
			result, err = buildQuery(0)
			if err != nil {
				return result, recent, err
			}
			allTimeStatsCacheMu.Lock()
			allTimeStatsCacheVal = result
			allTimeStatsCacheTime = time.Now()
			allTimeStatsCacheMu.Unlock()
		}
	} else {
		result, err = buildQuery(days)
		if err != nil {
			return result, recent, err
		}
		// If 7/30-day window returned 0 but historical data exists in table, fallback to all-time query
		if !strict && result.TotalRequests == 0 && days > 0 {
			allTimeStatsCacheMu.RLock()
			if time.Since(allTimeStatsCacheTime) < allTimeStatsTTL && allTimeStatsCacheVal.TotalRequests > 0 {
				result = allTimeStatsCacheVal
				allTimeStatsCacheMu.RUnlock()
			} else {
				allTimeStatsCacheMu.RUnlock()
				if allStats, err := buildQuery(0); err == nil && allStats.TotalRequests > 0 {
					result = allStats
					allTimeStatsCacheMu.Lock()
					allTimeStatsCacheVal = allStats
					allTimeStatsCacheTime = time.Now()
					allTimeStatsCacheMu.Unlock()
				}
			}
		}
	}

	if includeRecent {
		// Read recent requests from SQLite history and persisted error details (last 50 requests)
		recent = usagetracker.QueryPersistedRecentRequests(repo, newFastResolver(repo), 50)
	}

	return result, recent, nil
}
