package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"zyrouter/backend/internal/db"
)

func TestHandleTopologyMapReturnsSatelliteProvidersAndEnrichedEvents(t *testing.T) {
	dir := t.TempDir()
	conn, err := db.OpenDatabase(filepath.Join(dir, "topo.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()
	repo := db.NewRepo(conn)

	// Seed a cached public IP and one active provider connection
	if err := repo.UpsertIPGeoCache(&db.IPGeoRecord{
		IP:          "8.8.8.8",
		Country:     "United States",
		CountryCode: "US",
		City:        "Mountain View",
		Lat:         37.4056,
		Lon:         -122.0775,
		ISP:         "Google LLC",
	}); err != nil {
		t.Fatalf("seed geo cache: %v", err)
	}

	if _, err := conn.Exec(
		`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt) VALUES (?, ?, ?, ?, 1, '{}', datetime('now'), datetime('now'))`,
		"conn-ag-1", "antigravity", "oauth", "AG Primary",
	); err != nil {
		t.Fatalf("seed provider connection: %v", err)
	}

	if _, err := conn.Exec(
		`INSERT INTO usageHistory (timestamp, provider, model, connectionId, promptTokens, completionTokens, status, meta) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		"2026-11-25T10:00:00Z", "antigravity", "claude-sonnet-4-6", "conn-ag-1", 320, 180, "200", `{"clientIp":"8.8.8.8","clientIdentity":"Client Node","latency":"1.20s"}`,
	); err != nil {
		t.Fatalf("seed usage history: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/topology/map", nil)
	rec := httptest.NewRecorder()
	HandleTopologyMap(repo)(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		Satellite struct {
			Name          string  `json:"name"`
			AltitudeRatio float64 `json:"altitudeRatio"`
		} `json:"satellite"`
		Providers []struct {
			ID     string  `json:"id"`
			Region string  `json:"region"`
			Lat    float64 `json:"lat"`
			Lon    float64 `json:"lon"`
		} `json:"providers"`
		Events []struct {
			Model       string `json:"model"`
			ProviderRaw string `json:"providerRaw"`
			ClientIP    string `json:"clientIp"`
			Geo         struct {
				City        string  `json:"city"`
				CountryCode string  `json:"countryCode"`
				Lat         float64 `json:"lat"`
				Lon         float64 `json:"lon"`
				Resolved    bool    `json:"resolved"`
			} `json:"geo"`
			ProviderGeo struct {
				Region string  `json:"region"`
				Lat    float64 `json:"lat"`
				Lon    float64 `json:"lon"`
			} `json:"providerGeo"`
		} `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode topology payload: %v", err)
	}

	if payload.Satellite.Name == "" || payload.Satellite.AltitudeRatio <= 1.0 {
		t.Fatalf("expected orbital satellite metadata above globe radius 1.0, got %+v", payload.Satellite)
	}
	if len(payload.Providers) == 0 {
		t.Fatalf("expected at least 1 active provider node")
	}
	if len(payload.Events) == 0 {
		t.Fatalf("expected seeded usage event")
	}
	ev := payload.Events[0]
	if ev.ClientIP != "8.8.8.8" || ev.Geo.City != "Mountain View" || ev.Geo.CountryCode != "US" || !ev.Geo.Resolved {
		t.Fatalf("expected enriched cached geo for 8.8.8.8, got %+v", ev)
	}
	if ev.ProviderGeo.Region == "" || (ev.ProviderGeo.Lat == 0 && ev.ProviderGeo.Lon == 0) {
		t.Fatalf("expected provider cloud coordinates, got %+v", ev.ProviderGeo)
	}
}

func TestHandleTopologyMapRanksActiveKeysAndProviderActivity(t *testing.T) {
	dir := t.TempDir()
	conn, err := db.OpenDatabase(filepath.Join(dir, "topo-scale.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()
	repo := db.NewRepo(conn)

	// Seed 25 active API keys and 2 inactive keys.
	for i := 1; i <= 27; i++ {
		active := 1
		if i > 25 {
			active = 0
		}
		id := fmt.Sprintf("key-%03d", i)
		raw := fmt.Sprintf("zy_prefix_%03d_secret", i)
		name := fmt.Sprintf("Client %03d", i)
		if _, err := conn.Exec(
			`INSERT INTO apiKeys (id, key, name, isActive, createdAt, accountTypeId) VALUES (?, ?, ?, ?, ?, 'user')`,
			id, raw, name, active, fmt.Sprintf("2026-12-01T00:00:%02dZ", i),
		); err != nil {
			t.Fatalf("insert key %s: %v", id, err)
		}
	}

	nowTS := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	// Give key-003 (5 requests) and key-001 (3 requests) the most recent traffic, plus 1 error on mistral.
	for i := 0; i < 5; i++ {
		if _, err := conn.Exec(
			`INSERT INTO usageHistory (timestamp, provider, model, apiKey, promptTokens, completionTokens, status, meta) VALUES (?, 'mistral', 'devstral', 'key-003', 100, 50, '200', '{"apiKeyId":"key-003"}')`,
			nowTS,
		); err != nil {
			t.Fatalf("insert usage: %v", err)
		}
	}
	for i := 0; i < 3; i++ {
		status := "200"
		if i == 0 {
			status = "429"
		}
		if _, err := conn.Exec(
			`INSERT INTO usageHistory (timestamp, provider, model, apiKey, promptTokens, completionTokens, status, meta) VALUES (?, 'antigravity', 'claude-sonnet', 'key-001', 200, 100, ?, '{"apiKeyId":"key-001"}')`,
			nowTS, status,
		); err != nil {
			t.Fatalf("insert usage: %v", err)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/topology/map", nil)
	rec := httptest.NewRecorder()
	HandleTopologyMap(repo)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		IngressSummary   db.TopologyIngressSummary              `json:"ingressSummary"`
		ProviderActivity map[string]db.TopologyProviderActivity `json:"providerActivity"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if payload.IngressSummary.TotalKeys != 27 || payload.IngressSummary.TotalActiveKeys != 25 {
		t.Fatalf("expected 27 total / 25 active keys, got %+v", payload.IngressSummary)
	}
	if len(payload.IngressSummary.TopKeys) != 7 {
		t.Fatalf("expected 7 top keys, got %d", len(payload.IngressSummary.TopKeys))
	}
	if payload.IngressSummary.TopKeys[0].ID != "key-003" || payload.IngressSummary.TopKeys[0].Requests15m != 5 {
		t.Fatalf("expected key-003 first with 5 reqs, got %+v", payload.IngressSummary.TopKeys[0])
	}
	if payload.IngressSummary.TopKeys[1].ID != "key-001" || payload.IngressSummary.TopKeys[1].Requests15m != 3 || payload.IngressSummary.TopKeys[1].Errors15m != 1 {
		t.Fatalf("expected key-001 second with 3 reqs / 1 err, got %+v", payload.IngressSummary.TopKeys[1])
	}
	if pa := payload.ProviderActivity["antigravity"]; pa.Requests15m != 3 || pa.Errors15m != 1 || pa.Tokens15m != 900 {
		t.Fatalf("unexpected antigravity activity: %+v", pa)
	}
	if pa := payload.ProviderActivity["mistral"]; pa.Requests15m != 5 || pa.Errors15m != 0 || pa.Tokens15m != 750 {
		t.Fatalf("unexpected mistral activity: %+v", pa)
	}
}

func TestHandleTopologyMapScale2000Keys40Providers(t *testing.T) {
	dir := t.TempDir()
	conn, err := db.OpenDatabase(filepath.Join(dir, "topo-2k.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()
	repo := db.NewRepo(conn)

	tx, err := conn.Begin()
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	keyStmt, err := tx.Prepare(`INSERT INTO apiKeys (id, key, name, isActive, createdAt, accountTypeId) VALUES (?, ?, ?, 1, '2026-12-01T00:00:00Z', 'user')`)
	if err != nil {
		t.Fatalf("prepare key: %v", err)
	}
	for i := 1; i <= 2000; i++ {
		if _, err := keyStmt.Exec(fmt.Sprintf("k-%04d", i), fmt.Sprintf("zy_scale_%04d_sec", i), fmt.Sprintf("Tenant %04d", i)); err != nil {
			t.Fatalf("insert key %d: %v", i, err)
		}
	}
	keyStmt.Close()

	usageStmt, err := tx.Prepare(`INSERT INTO usageHistory (timestamp, provider, model, apiKey, promptTokens, completionTokens, status, meta) VALUES (?, ?, 'm-1', ?, 120, 80, ?, ?)`)
	if err != nil {
		t.Fatalf("prepare usage: %v", err)
	}
	nowTS := time.Now().UTC().Add(-3 * time.Minute).Format(time.RFC3339)
	for i := 0; i < 4000; i++ {
		keyID := fmt.Sprintf("k-%04d", (i%200)+1)
		if i < 600 {
			keyID = fmt.Sprintf("k-%04d", (i%7)+1950) // Make 7 keys near the end hottest
		}
		prov := fmt.Sprintf("custom-prov-%02d", (i%40)+1)
		status := "200"
		if i%40 == 39 {
			status = "502"
		}
		if _, err := usageStmt.Exec(nowTS, prov, keyID, status, fmt.Sprintf(`{"apiKeyId":"%s"}`, keyID)); err != nil {
			t.Fatalf("insert usage %d: %v", i, err)
		}
	}
	usageStmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit tx: %v", err)
	}

	start := time.Now()
	summary, err := repo.GetTopologyActivitySummary(15*time.Minute, 7)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("GetTopologyActivitySummary failed: %v", err)
	}
	if summary.Ingress.TotalActiveKeys != 2000 {
		t.Fatalf("expected 2000 active keys, got %d", summary.Ingress.TotalActiveKeys)
	}
	if len(summary.Ingress.TopKeys) != 7 {
		t.Fatalf("expected 7 top keys, got %d", len(summary.Ingress.TopKeys))
	}
	if summary.Ingress.TopKeys[0].Requests15m < 80 {
		t.Fatalf("expected hottest keys ranked first (>=80 reqs), got %+v", summary.Ingress.TopKeys[0])
	}
	if len(summary.ProviderActivity) != 40 {
		t.Fatalf("expected 40 providers aggregated, got %d", len(summary.ProviderActivity))
	}
	if summary.ProviderActivity["custom-prov-40"].Errors15m != 100 {
		t.Fatalf("expected 100 errors on custom-prov-40, got %+v", summary.ProviderActivity["custom-prov-40"])
	}
	t.Logf("2,000 keys + 40 providers + 4,000 usage rows summarized in %v", elapsed)
}
