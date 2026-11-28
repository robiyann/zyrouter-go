package db

import (
	"path/filepath"
	"testing"
)

func TestUsageHistoryCursorIsBoundedAndStable(t *testing.T) {
	database, err := OpenDatabase(filepath.Join(t.TempDir(), "usage-cursor.sqlite"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer database.Close()
	for i, ts := range []string{"2026-09-29T12:03:00Z", "2026-09-29T12:02:00Z", "2026-09-29T12:01:00Z"} {
		_, err := database.Exec(`INSERT INTO usageHistory (timestamp, provider, model, promptTokens, completionTokens, status, meta) VALUES (?, 'provider', 'model', 1, 1, '200', ?)`, ts, `{"requestId":"cursor-`+string(rune('a'+i))+`","publicModel":"alias"}`)
		if err != nil {
			t.Fatalf("insert usage: %v", err)
		}
	}
	repo := NewRepo(database)
	first, err := repo.GetAdminUsageHistoryCursor(2, "", "", "")
	if err != nil {
		t.Fatalf("first cursor page: %v", err)
	}
	if first["hasMore"] != true || first["nextCursor"] == "" || len(first["items"].([]map[string]any)) != 2 {
		t.Fatalf("expected bounded first page with cursor, got %#v", first)
	}
	second, err := repo.GetAdminUsageHistoryCursor(2, first["nextCursor"].(string), "", "")
	if err != nil {
		t.Fatalf("second cursor page: %v", err)
	}
	items := second["items"].([]map[string]any)
	if second["hasMore"] != false || len(items) != 1 || items[0]["timestamp"] != "2026-09-29T12:01:00Z" {
		t.Fatalf("expected oldest item on second page, got %#v", second)
	}
}

func TestAdminUsageHistoryCursorUsesFriendlyMetadata(t *testing.T) {
	database, err := OpenDatabase(filepath.Join(t.TempDir(), "usage-admin-cursor.sqlite"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer database.Close()

	if _, err := database.Exec(`INSERT INTO providerNodes (id, type, name, data, createdAt, updatedAt) VALUES ('bai', 'custom', 'B.ai', '{}', '2026-09-29T00:00:00Z', '2026-09-29T00:00:00Z')`); err != nil {
		t.Fatalf("insert provider node: %v", err)
	}
	if _, err := database.Exec(`INSERT OR REPLACE INTO kv (scope, key, value) VALUES ('providerPrefixes', 'bai', '"bai"')`); err != nil {
		t.Fatalf("insert provider prefix: %v", err)
	}
	meta := `{"publicModel":"","latencyMs":42,"clientIdentity":"cli","clientIp":"127.0.0.1","apiKeyId":"key-1","connectionId":"conn-1","proxy":"Proxy A","strategy":"round-robin"}`
	if _, err := database.Exec(`INSERT INTO usageHistory (timestamp, provider, model, promptTokens, completionTokens, status, meta) VALUES ('2026-09-29T12:00:00Z', 'bai', 'deepseek-v4.1-flash', 3, 5, '200', ?)`, meta); err != nil {
		t.Fatalf("insert usage row: %v", err)
	}

	result, err := NewRepo(database).GetAdminUsageHistoryCursor(10, "", "", "")
	if err != nil {
		t.Fatalf("get admin usage history: %v", err)
	}
	items := result["items"].([]map[string]any)
	if len(items) != 1 {
		t.Fatalf("expected one usage item, got %#v", result)
	}
	item := items[0]
	if item["provider"] != "B.ai" || item["rawProvider"] != "bai" {
		t.Fatalf("unexpected provider labels: %#v", item)
	}
	if item["model"] != "bai/deepseek-v4.1-flash" || item["rawModel"] != "deepseek-v4.1-flash" {
		t.Fatalf("unexpected model labels: %#v", item)
	}
	if item["account"] != "conn-1" || item["proxy"] != "Proxy A" || item["strategy"] != "round-robin" {
		t.Fatalf("metadata was not extracted: %#v", item)
	}
}

func TestAdminUsageHistoryCursorIncludesErrorRequestDetails(t *testing.T) {
	database, err := OpenDatabase(filepath.Join(t.TempDir(), "usage-admin-errors.sqlite"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer database.Close()

	if _, err := database.Exec(`INSERT INTO usageHistory (timestamp, provider, model, promptTokens, completionTokens, status, meta) VALUES ('2026-09-29T12:00:00Z', 'provider', 'ok-model', 3, 5, '200', '{}')`); err != nil {
		t.Fatalf("insert usage row: %v", err)
	}
	errData := `{"statusCode":429,"latency":{"total":55},"proxy":"Direct","strategy":"fallback","errorMessage":"rate limited"}`
	if _, err := database.Exec(`INSERT INTO requestDetails (id, timestamp, provider, model, connectionId, status, data) VALUES ('err-cursor-1', '2026-09-29T12:05:00.000Z', 'provider', 'err-model', 'conn-err', 'error', ?)`, errData); err != nil {
		t.Fatalf("insert error detail: %v", err)
	}

	result, err := NewRepo(database).GetAdminUsageHistoryCursor(10, "", "", "")
	if err != nil {
		t.Fatalf("get admin usage history: %v", err)
	}
	items := result["items"].([]map[string]any)
	if len(items) != 2 {
		t.Fatalf("expected 2 items (success + error), got %#v", result)
	}
	if items[0]["status"] != "429" || items[0]["errorMessage"] != "rate limited" {
		t.Fatalf("expected newest item to be 429 error, got %#v", items[0])
	}
	if items[1]["status"] != "200" {
		t.Fatalf("expected second item to be 200 success, got %#v", items[1])
	}
}
