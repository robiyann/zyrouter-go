package db

import (
	"path/filepath"
	"testing"
	"time"
)

func TestUsageHistoryNamesDeletedAccounts(t *testing.T) {
	database, err := OpenDatabase(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	repo := NewRepo(database)
	now := time.Now().UTC().Format(time.RFC3339)
	for _, q := range []string{
		`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt) VALUES ('live', 'p', 'apikey', 'new-name', 1, '{}', '` + now + `', '` + now + `')`,
		`INSERT INTO usageHistory (timestamp, provider, model, status, meta) VALUES ('` + now + `', 'p', 'm', '200', '{"connectionId":"gone-1","account":"cyber-82"}')`,
		`INSERT INTO usageHistory (timestamp, provider, model, status, meta) VALUES ('` + now + `', 'p', 'm', '200', '{"connectionId":"live","account":"old-name"}')`,
		`INSERT INTO usageHistory (timestamp, provider, model, status, meta) VALUES ('` + now + `', 'p', 'm', '200', '{"connectionId":"gone-3"}')`,
		`INSERT INTO requestDetails (id, timestamp, provider, model, connectionId, status, data) VALUES ('e', '` + now + `', 'p', 'm', 'gone-2', 'error', '{"statusCode":402,"account":"cyber-83"}')`,
	} {
		if _, err := database.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	page, err := repo.GetAdminUsageHistoryCursor(10, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[any]any{}
	for _, item := range page["items"].([]map[string]any) {
		got[item["connectionId"]] = item["account"]
	}
	for id, want := range map[string]string{"gone-1": "cyber-82", "gone-2": "cyber-83", "gone-3": "gone-3", "live": "new-name"} {
		if got[id] != want {
			t.Errorf("%s shown as %v, want %s", id, got[id], want)
		}
	}
}
