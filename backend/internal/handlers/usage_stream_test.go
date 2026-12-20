package handlers

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"zyrouter/backend/internal/auth"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/models"
	"zyrouter/backend/internal/usagetracker"
)

func TestHandleUsageStream(t *testing.T) {
	tracker := usagetracker.GetTracker()

	handler := HandleUsageStream(nil)
	server := httptest.NewServer(handler)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/usage/stream", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("expected text/event-stream, got %s", resp.Header.Get("Content-Type"))
	}

	reader := bufio.NewReader(resp.Body)

	// 1. Read initial state
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read line: %v", err)
	}
	if !strings.HasPrefix(line, "data: ") {
		t.Fatalf("expected data: prefix, got %s", line)
	}

	var initPayload usagetracker.StreamPayload
	dataBytes := strings.TrimPrefix(strings.TrimSpace(line), "data: ")
	if err := json.Unmarshal([]byte(dataBytes), &initPayload); err != nil {
		t.Fatalf("unmarshal init payload: %v", err)
	}

	// 2. Trigger pending request in tracker
	tracker.TrackPending("gemini-2.5-flash", "antigravity", "conn_test", true, false)

	// Read empty line
	_, _ = reader.ReadString('\n')

	// Read next data event
	line2, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read line2: %v", err)
	}
	if !strings.HasPrefix(line2, "data: ") {
		t.Fatalf("expected data: prefix on line2, got %s", line2)
	}

	var updatePayload usagetracker.StreamPayload
	dataBytes2 := strings.TrimPrefix(strings.TrimSpace(line2), "data: ")
	if err := json.Unmarshal([]byte(dataBytes2), &updatePayload); err != nil {
		t.Fatalf("unmarshal update payload: %v", err)
	}

	if len(updatePayload.ActiveRequests) == 0 {
		t.Fatalf("expected at least 1 active request in update payload")
	}

	tracker.TrackPending("gemini-2.5-flash", "antigravity", "conn_test", false, false)
}

func TestHandleUsageStatsOrdersRecentByTimestamp(t *testing.T) {
	tmpFile, err := os.CreateTemp("", "usage-order-*.sqlite")
	if err != nil {
		t.Fatalf("create temp database: %v", err)
	}
	path := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(path)

	database, err := db.OpenDatabase(path)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer database.Close()
	repo := db.NewRepo(database)
	if _, err := database.Exec(`INSERT INTO usageHistory (timestamp, provider, model, connectionId, promptTokens, completionTokens, status, meta) VALUES (?, ?, ?, ?, 1, 1, '200', ?), (?, ?, ?, ?, 1, 1, '200', ?)`,
		"2026-09-28T23:25:22+07:00", "provider", "older", "conn-older", `{"proxy":"older-relay","strategy":"fallback"}`,
		"2026-09-28T16:32:46Z", "provider", "newer", "conn-newer", `{"proxy":"newer-relay","strategy":"round-robin"}`); err != nil {
		t.Fatalf("insert usage history: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/usage/stats?days=all", nil)
	rec := httptest.NewRecorder()
	HandleUsageStats(repo)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		RecentRequests []struct {
			Model    string `json:"model"`
			Account  string `json:"account"`
			Proxy    string `json:"proxy"`
			Strategy string `json:"strategy"`
		} `json:"recentRequests"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode usage payload: %v", err)
	}
	if len(payload.RecentRequests) < 2 || payload.RecentRequests[0].Model != "provider/newer" {
		t.Fatalf("expected newest request first, got %+v", payload.RecentRequests)
	}
	if payload.RecentRequests[0].Proxy != "newer-relay" || payload.RecentRequests[0].Strategy != "round-robin" || payload.RecentRequests[0].Account != "conn-newer" {
		t.Fatalf("expected persisted request labels, got %+v", payload.RecentRequests[0])
	}
}

func TestHandleUsageStatsIncludesPersistedErrorRequests(t *testing.T) {
	tmpFile, err := os.CreateTemp("", "usage-errors-*.sqlite")
	if err != nil {
		t.Fatalf("create temp database: %v", err)
	}
	path := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(path)

	database, err := db.OpenDatabase(path)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer database.Close()
	repo := db.NewRepo(database)

	if _, err := database.Exec(`INSERT INTO usageHistory (timestamp, provider, model, connectionId, promptTokens, completionTokens, status, meta) VALUES (?, ?, ?, ?, 1, 1, '200', ?)`,
		"2026-09-28T16:30:00Z", "provider", "ok-model", "conn-ok", `{"requestId":"ok-1","proxy":"Direct","strategy":"fallback"}`); err != nil {
		t.Fatalf("insert usage history: %v", err)
	}
	errData := `{"id":"err-1","status":"error","statusCode":502,"account":"conn-err","proxy":"Direct","strategy":"fallback","latency":{"total":123},"errorMessage":"upstream 502 bad gateway"}`
	if _, err := database.Exec(`INSERT INTO requestDetails (id, timestamp, provider, model, connectionId, status, data) VALUES (?, ?, ?, ?, ?, 'error', ?)`,
		"err-1", "2026-09-28T16:35:00.000Z", "provider", "err-model", "conn-err", errData); err != nil {
		t.Fatalf("insert requestDetails: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/usage/stats?days=all", nil)
	rec := httptest.NewRecorder()
	HandleUsageStats(repo)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		RecentRequests []usagetracker.RecentRequest `json:"recentRequests"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode usage payload: %v", err)
	}
	var foundErr bool
	for _, r := range payload.RecentRequests {
		if r.ID == "err-1" {
			foundErr = true
			if r.Status != "502" || r.ErrorMessage != "upstream 502 bad gateway" || r.DurationMs != 123 {
				t.Fatalf("unexpected error request fields: %+v", r)
			}
		}
	}
	if !foundErr {
		t.Fatalf("expected persisted error request err-1 in recentRequests, got %+v", payload.RecentRequests)
	}
}

func TestHandleUsageStats24hUsesCoveringIndex(t *testing.T) {
	tmpFile, err := os.CreateTemp("", "usage-24h-index-*.sqlite")
	if err != nil {
		t.Fatalf("create temp database: %v", err)
	}
	path := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(path)

	database, err := db.OpenDatabase(path)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer database.Close()

	// Seed 20,000 rows: 19,800 old rows + 200 rows in the last 24h
	tx, err := database.Begin()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	stmt, err := tx.Prepare(`INSERT INTO usageHistory (timestamp, provider, model, promptTokens, completionTokens, cost, status) VALUES (?, 'mistral', 'devstral', 1000, 500, 0.01, '200')`)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	now := time.Now().UTC()
	for i := 0; i < 19800; i++ {
		ts := now.Add(-time.Duration(48+(i%720)) * time.Hour).Format(time.RFC3339)
		if _, err := stmt.Exec(ts); err != nil {
			t.Fatalf("insert old: %v", err)
		}
	}
	for i := 0; i < 200; i++ {
		ts := now.Add(-time.Duration(i) * time.Minute).Format(time.RFC3339)
		if _, err := stmt.Exec(ts); err != nil {
			t.Fatalf("insert recent: %v", err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	since := now.Add(-24 * time.Hour).Format(time.RFC3339Nano)
	// Verify SQLite uses a range SEARCH on idx_uh_datetime_stats instead of scanning all history
	var id, parent, notused int
	var detail string
	if err := database.QueryRow(`EXPLAIN QUERY PLAN SELECT substr(datetime(timestamp), 1, 10), COUNT(*), COALESCE(SUM(promptTokens), 0), COALESCE(SUM(completionTokens), 0), COALESCE(SUM(cost), 0) FROM usageHistory WHERE datetime(timestamp) >= datetime(?) GROUP BY substr(datetime(timestamp), 1, 10) ORDER BY 1 DESC LIMIT 90`, since).Scan(&id, &parent, &notused, &detail); err != nil {
		t.Fatalf("explain plan: %v", err)
	}
	if !strings.Contains(detail, "SEARCH") || !strings.Contains(detail, "idx_uh_datetime_stats") {
		t.Fatalf("expected SEARCH on idx_uh_datetime_stats, got plan: %s", detail)
	}

	repo := db.NewRepo(database)
	start := time.Now()
	req := httptest.NewRequest(http.MethodGet, "/api/usage/stats?days=all&strict=1&includeRecent=0&since="+since, nil)
	rec := httptest.NewRecorder()
	HandleUsageStats(repo)(rec, req)
	elapsed := time.Since(start)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		TotalRequests    int `json:"totalRequests"`
		PromptTokens     int `json:"promptTokens"`
		CompletionTokens int `json:"completionTokens"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.TotalRequests != 200 || payload.PromptTokens != 200000 || payload.CompletionTokens != 100000 {
		t.Fatalf("unexpected 24h totals: %+v", payload)
	}
	t.Logf("24h window over 20,000 rows answered via %s in %v", detail, elapsed)
}

func TestHandleUsageStreamTerminatesWhenSessionRevoked(t *testing.T) {
	tracker := usagetracker.GetTracker()
	token := auth.CreateSession()
	if token == "" {
		t.Fatal("failed to create dashboard session")
	}
	defer auth.InvalidateSession(token)

	adminTier := "administrator"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), middleware.ApiKeyContextKey, &models.APIKey{
			ID:            "session-admin",
			Key:           token,
			IsActive:      1,
			AccountTypeID: &adminTier,
		})
		HandleUsageStream(nil)(w, r.WithContext(ctx))
	})
	server := httptest.NewServer(handler)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/usage/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect stream: %v", err)
	}
	defer resp.Body.Close()

	reader := bufio.NewReader(resp.Body)
	if _, err := reader.ReadString('\n'); err != nil {
		t.Fatalf("read initial data: %v", err)
	}
	_, _ = reader.ReadString('\n')

	// Revoke session mid-stream, then trigger a tracker event.
	auth.InvalidateSession(token)
	tracker.TrackPending("test-model", "mistral", "conn-revoke", true, false)
	defer tracker.TrackPending("test-model", "mistral", "conn-revoke", false, false)

	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read auth.expired event: %v", err)
	}
	if !strings.Contains(line, "event: auth.expired") {
		t.Fatalf("expected event: auth.expired after session revocation, got %q", line)
	}
}

func TestHandleUsageStatsExposesWindow24hDailyCountsAndTokens(t *testing.T) {
	tmpFile, err := os.CreateTemp("", "usage-window24h-*.sqlite")
	if err != nil {
		t.Fatalf("create temp database: %v", err)
	}
	path := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(path)

	database, err := db.OpenDatabase(path)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer database.Close()
	repo := db.NewRepo(database)

	now := time.Now().UTC()
	oldTS := now.Add(-72 * time.Hour).Format(time.RFC3339)
	recentOK1 := now.Add(-2 * time.Hour).Format(time.RFC3339)
	recentOK2 := now.Add(-30 * time.Minute).Format(time.RFC3339)
	recentErr := now.Add(-15 * time.Minute).Format(time.RFC3339)

	// 1 old huge request (1,000,000 tokens) + 2 today requests (1,000 + 2,000 prompt, 200 + 300 completion)
	if _, err := database.Exec(
		`INSERT INTO usageHistory (timestamp, provider, model, promptTokens, completionTokens, status) VALUES (?, 'openai', 'gpt-4o', 900000, 100000, '200'), (?, 'openai', 'gpt-4o', 1000, 200, '200'), (?, 'mistral', 'devstral', 2000, 300, '200')`,
		oldTS, recentOK1, recentOK2,
	); err != nil {
		t.Fatalf("insert usageHistory: %v", err)
	}
	// 1 old error + 1 today error
	if _, err := database.Exec(
		`INSERT INTO requestDetails (id, timestamp, provider, model, status, data) VALUES ('err-old', ?, 'openai', 'gpt-4o', 'error', '{"status":"error"}'), ('err-today', ?, 'mistral', 'devstral', 'error', '{"status":"error"}')`,
		oldTS, recentErr,
	); err != nil {
		t.Fatalf("insert requestDetails: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/usage/stats?days=30&includeRecent=0", nil)
	rec := httptest.NewRecorder()
	HandleUsageStats(repo)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		Window24h *struct {
			SuccessfulRequests int `json:"successfulRequests"`
			ErrorRequests      int `json:"errorRequests"`
			TotalRequests      int `json:"totalRequests"`
			PromptTokens       int `json:"promptTokens"`
			CompletionTokens   int `json:"completionTokens"`
			TotalTokens        int `json:"totalTokens"`
		} `json:"window24h"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.Window24h == nil {
		t.Fatalf("missing window24h in /api/usage/stats response: %s", rec.Body.String())
	}
	w24 := payload.Window24h
	if w24.SuccessfulRequests != 2 || w24.ErrorRequests != 1 || w24.TotalRequests != 3 {
		t.Fatalf("unexpected 24h request counts: %+v", *w24)
	}
	if w24.PromptTokens != 3000 || w24.CompletionTokens != 500 || w24.TotalTokens != 3500 {
		t.Fatalf("unexpected 24h token totals (old 1M tokens leaked): %+v", *w24)
	}
}
