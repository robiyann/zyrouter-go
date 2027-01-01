package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestEveryConnectionGetsThePragmas(t *testing.T) {
	database, err := OpenDatabase(filepath.Join(t.TempDir(), "data.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for i := range 4 { // held open together, so each one is a new connection
		conn, err := database.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		for pragma, want := range map[string]string{"synchronous": "1", "temp_store": "2", "cache_size": "-8000", "foreign_keys": "1", "busy_timeout": "5000", "journal_mode": "wal", "mmap_size": "30000000"} {
			var got string
			if err := conn.QueryRowContext(context.Background(), "PRAGMA "+pragma).Scan(&got); err != nil || got != want {
				t.Errorf("connection %d: %s = %s (%v), want %s", i, pragma, got, err, want)
			}
		}
	}
}

// An upgrade adds the new columns and replaces indexes without touching rows.
func TestUpgradeKeepsRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.sqlite")
	old, err := OpenDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO usageHistory (timestamp, provider) VALUES ('2026-01-01T00:00:00Z', 'p')`,
		`INSERT INTO usageDaily (dateKey, data) VALUES ('2026-01-01', '{}')`,
		`INSERT INTO apiKeys (id, key, name, createdAt) VALUES ('k', 'zy_old', 'n', 'x')`,
		`INSERT INTO bansos (id, apiKeyId, title, publicBaseUrl, createdAt, updatedAt) VALUES ('b', 'k', 'Old', 'https://x.y', 'x', 'x')`,
		`ALTER TABLE bansos DROP COLUMN ipPerMinute`, `ALTER TABLE bansos DROP COLUMN ipConcurrent`,
		`ALTER TABLE bansos DROP COLUMN autoBan`, `ALTER TABLE bansos DROP COLUMN autoBanPercent`, `ALTER TABLE bansos DROP COLUMN autoBanHours`,
		`CREATE INDEX idx_uh_ts ON usageHistory(timestamp)`,
		`CREATE INDEX idx_pc_order ON providerConnections(provider, updatedAt)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old.Close()
	for range 2 {
		database, err := OpenDatabase(path)
		if err != nil {
			t.Fatal(err)
		}
		check := func(query, want string) {
			t.Helper()
			var got string
			if err := database.QueryRow(query).Scan(&got); err != nil && err != sql.ErrNoRows {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%s = %s, want %s", query, got, want)
			}
		}
		check(`SELECT title || ipPerMinute || ipConcurrent || autoBan || autoBanPercent || autoBanHours FROM bansos`, "Old0005024")
		check(`SELECT (SELECT COUNT(*) FROM usageHistory) || (SELECT COUNT(*) FROM usageDaily)`, "11")
		check(`SELECT group_concat(name) FROM (SELECT name FROM sqlite_master WHERE name IN ('idx_uh_ts', 'idx_uh_timestamp', 'idx_pc_order', 'idx_pc_route') ORDER BY name)`, strings.Join([]string{"idx_pc_route", "idx_uh_timestamp"}, ","))
		database.Close()
	}
}
