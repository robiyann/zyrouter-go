package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestPruneUsageKeepsRecentRowsAndDailyTotals(t *testing.T) {
	repo := newLimitsRepo(t)
	now := time.Now().UTC()
	tx, _ := repo.db.Begin()
	for i := range 2300 {
		at := now.AddDate(0, 0, -40)
		if i >= 2200 {
			at = now.AddDate(0, 0, -20)
		}
		if _, err := tx.Exec(`INSERT INTO usageHistory (timestamp, promptTokens) VALUES (?, 1)`, at.Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO requestDetails (id, timestamp, data) VALUES (?, ?, '{}')`, fmt.Sprint(i), at.Format("2006-01-02T15:04:05.000Z")); err != nil {
			t.Fatal(err)
		}
	}
	tx.Exec(`INSERT INTO usageDaily (dateKey, data) VALUES ('2020-01-01', '{}')`)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	deleted, err := repo.PruneUsage(context.Background(), now.AddDate(0, 0, -32))
	if err != nil || deleted != 4400 {
		t.Fatalf("expected 4400 old rows deleted, got %d %v", deleted, err)
	}
	var usage, details, daily int
	repo.db.QueryRow(`SELECT (SELECT COUNT(*) FROM usageHistory), (SELECT COUNT(*) FROM requestDetails), (SELECT COUNT(*) FROM usageDaily)`).Scan(&usage, &details, &daily)
	if usage != 100 || details != 100 || daily != 1 {
		t.Fatalf("unexpected rows left: usage=%d details=%d daily=%d", usage, details, daily)
	}
}

func TestUsageRetentionDefaultsToKeepingEverything(t *testing.T) {
	repo := newLimitsRepo(t)
	if s, _ := repo.GetSettings(); s.UsageRetentionDays != 0 {
		t.Fatalf("default must be 0, got %d", s.UsageRetentionDays)
	}
	for days, want := range map[int]bool{0: true, 1: false, 31: false, 32: true, 90: true, -5: false} {
		if ValidUsageRetention(days) != want {
			t.Errorf("ValidUsageRetention(%d) should be %v", days, want)
		}
	}
}
