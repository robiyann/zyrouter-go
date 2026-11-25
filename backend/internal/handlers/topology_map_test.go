package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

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
