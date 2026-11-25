package db

import (
	"path/filepath"
	"testing"
)

func TestIPGeoCacheRoundTrip(t *testing.T) {
	dir := t.TempDir()
	conn, err := OpenDatabase(filepath.Join(dir, "geo.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	repo := NewRepo(conn)
	if got, err := repo.GetIPGeoCache("8.8.8.8"); err != nil {
		t.Fatalf("get missing geo: %v", err)
	} else if got != nil {
		t.Fatalf("expected nil for uncached IP, got %+v", got)
	}

	entry := &IPGeoRecord{
		IP:          "8.8.8.8",
		Country:     "United States",
		CountryCode: "US",
		City:        "Mountain View",
		Lat:         37.4056,
		Lon:         -122.0775,
		ISP:         "Google LLC",
		IsPrivate:   false,
		UpdatedAt:   "2026-11-25T10:00:00Z",
	}
	if err := repo.UpsertIPGeoCache(entry); err != nil {
		t.Fatalf("upsert geo: %v", err)
	}

	got, err := repo.GetIPGeoCache("8.8.8.8")
	if err != nil {
		t.Fatalf("get cached geo: %v", err)
	}
	if got == nil || got.City != "Mountain View" || got.CountryCode != "US" || got.Lat != 37.4056 {
		t.Fatalf("unexpected cached geo record: %+v", got)
	}

	// Upsert update
	entry.City = "San Jose"
	if err := repo.UpsertIPGeoCache(entry); err != nil {
		t.Fatalf("update geo: %v", err)
	}
	updated, err := repo.GetIPGeoCache("8.8.8.8")
	if err != nil || updated == nil || updated.City != "San Jose" {
		t.Fatalf("expected updated city San Jose, got %+v, err=%v", updated, err)
	}
}
