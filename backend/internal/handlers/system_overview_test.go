package handlers

import (
	"os"
	"testing"
	"time"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/tracing"
)

func TestSummarizeLatency(t *testing.T) {
	result := summarizeLatency([]tracing.Span{
		{DurationMs: 100, Status: "200"},
		{DurationMs: 200, Status: "200"},
		{DurationMs: 900, Status: "502"},
		{DurationMs: 400, Status: "200"},
	})
	if result.Count != 4 || result.Errors != 1 {
		t.Fatalf("unexpected latency counts: %+v", result)
	}
	if result.AverageMs != 400 || result.P50Ms != 200 || result.P95Ms != 900 || result.P99Ms != 900 {
		t.Fatalf("unexpected latency summary: %+v", result)
	}
}

func TestSummarizeOverviewLatency24h_ExcludesStaleSpansAndFallsBackToSQLite(t *testing.T) {
	now := time.Now().UTC()
	staleAt := now.Add(-48 * time.Hour).UnixMilli()
	freshAt := now.Add(-1 * time.Hour).UnixMilli()

	// 1. In-memory spans older than 24h must be excluded.
	got := summarizeOverviewLatency24h([]tracing.Span{
		{DurationMs: 99000, Status: "200", At: staleAt},
		{DurationMs: 250, Status: "200", At: freshAt},
		{DurationMs: 450, Status: "200", At: freshAt},
	}, nil, now)
	if got.Count != 2 || got.P95Ms != 450 {
		t.Fatalf("expected only 24h spans (count=2, p95=450), got %+v", got)
	}

	// 2. When in-memory 24h spans are empty (e.g. after process restart), fall back to SQLite 24h latencies.
	tmpFile, err := os.CreateTemp("", "sys-overview-24h-*.sqlite")
	if err != nil {
		t.Fatalf("temp db: %v", err)
	}
	path := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(path)

	database, err := db.OpenDatabase(path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()
	repo := db.NewRepo(database)

	if _, err := database.Exec(
		`INSERT INTO usageHistory (timestamp, provider, model, status, meta) VALUES (?, 'openai', 'gpt-4o', '200', '{"latencyMs":88000}'), (?, 'openai', 'gpt-4o', '200', '{"latencyMs":320}')`,
		now.Add(-72*time.Hour).Format(time.RFC3339),
		now.Add(-20*time.Minute).Format(time.RFC3339),
	); err != nil {
		t.Fatalf("insert usageHistory: %v", err)
	}
	if _, err := database.Exec(
		`INSERT INTO requestDetails (id, timestamp, provider, model, status, data) VALUES ('e1', ?, 'openai', 'gpt-4o', 'error', '{"latency":{"total":640}}')`,
		now.Add(-10*time.Minute).Format(time.RFC3339),
	); err != nil {
		t.Fatalf("insert requestDetails: %v", err)
	}

	fromDB := summarizeOverviewLatency24h([]tracing.Span{
		{DurationMs: 99000, Status: "200", At: staleAt},
	}, repo, now)
	if fromDB.Count != 2 || fromDB.Errors != 1 || fromDB.P95Ms != 640 {
		t.Fatalf("expected SQLite 24h fallback (count=2, errors=1, p95=640), got %+v", fromDB)
	}
}

func TestProxyPoolEndpointCount(t *testing.T) {
	count, poolType := proxyPoolEndpointCount(`{"type":"socks5","urls":["http://one","http://two"]}`)
	if count != 2 || poolType != "socks5" {
		t.Fatalf("unexpected multi-endpoint pool: count=%d type=%q", count, poolType)
	}

	count, poolType = proxyPoolEndpointCount(`{"proxyUrl":"https://relay.example","type":"vercel"}`)
	if count != 1 || poolType != "vercel" {
		t.Fatalf("unexpected single-endpoint pool: count=%d type=%q", count, poolType)
	}
}
