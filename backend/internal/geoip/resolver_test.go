package geoip

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"zyrouter/backend/internal/db"
)

func TestResolverPrivateAndLoopbackImmediate(t *testing.T) {
	dir := t.TempDir()
	conn, err := db.OpenDatabase(filepath.Join(dir, "geoip.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	var externalCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalCalls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	res := NewResolver(db.NewRepo(conn), Options{
		EndpointTemplate: srv.URL + "/%s",
		Origin: Location{
			Country:     "Origin",
			CountryCode: "LOC",
			City:        "Local Gateway",
			Lat:         -6.2088,
			Lon:         106.8456,
		},
	})
	defer res.Close()

	for _, ip := range []string{"127.0.0.1", "::1", "192.168.1.42", "10.0.0.5", "100.64.12.3", ""} {
		loc := res.LookupOrEnqueue(ip)
		if !loc.IsPrivate {
			t.Fatalf("expected private origin for %q, got %+v", ip, loc)
		}
		if loc.Lat != -6.2088 || loc.Lon != 106.8456 {
			t.Fatalf("unexpected origin coords for %q: %+v", ip, loc)
		}
	}

	time.Sleep(80 * time.Millisecond)
	if externalCalls.Load() != 0 {
		t.Fatalf("private IPs must never trigger external GeoIP requests, got %d calls", externalCalls.Load())
	}
}

func TestResolverPublicAsyncLookupAndSQLiteCache(t *testing.T) {
	dir := t.TempDir()
	conn, err := db.OpenDatabase(filepath.Join(dir, "geoip-public.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()
	repo := db.NewRepo(conn)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success":      true,
			"country":      "Singapore",
			"country_code": "SG",
			"city":         "Singapore",
			"latitude":     1.3521,
			"longitude":    103.8198,
			"connection": map[string]any{
				"isp": "DigitalOcean",
			},
		})
	}))
	defer srv.Close()

	res := NewResolver(repo, Options{
		EndpointTemplate: srv.URL + "/%s",
		Timeout:          time.Second,
	})
	defer res.Close()

	// Non-blocking first call returns immediately (pending)
	initial := res.LookupOrEnqueue("1.2.3.4")
	if initial.Resolved {
		t.Fatalf("expected first uncached call to be non-blocking pending")
	}

	// Wait briefly for background goroutine to persist result
	deadline := time.Now().Add(2 * time.Second)
	var cached Location
	for time.Now().Before(deadline) {
		cached = res.LookupOrEnqueue("1.2.3.4")
		if cached.Resolved {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !cached.Resolved || cached.CountryCode != "SG" || cached.City != "Singapore" {
		t.Fatalf("expected async lookup to resolve Singapore, got %+v", cached)
	}

	// Second resolver reading only SQLite (external server closed) must get hit from DB without network!
	srv.Close()
	res2 := NewResolver(repo, Options{EndpointTemplate: srv.URL + "/%s"})
	defer res2.Close()
	fromDB := res2.LookupOrEnqueue("1.2.3.4")
	if !fromDB.Resolved || fromDB.City != "Singapore" || fromDB.ISP != "DigitalOcean" {
		t.Fatalf("expected SQLite warm cache hit, got %+v", fromDB)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected exactly 1 upstream GeoIP call, got %d", hits.Load())
	}
}
