package chat

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/models"
)

func TestOpenCodeAutoRelayRotationSkipsQuarantinedRelays(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	healthy, err := repo.InsertProxyPool(db.ProxyPoolData{
		Name: "relay-healthy", ProxyURL: "https://healthy.vercel.app", Type: "vercel",
	})
	if err != nil {
		t.Fatalf("insert healthy pool: %v", err)
	}
	bad, err := repo.InsertProxyPool(db.ProxyPoolData{
		Name: "relay-bad", ProxyURL: "https://bad.vercel.app", Type: "vercel",
	})
	if err != nil {
		t.Fatalf("insert quarantined pool: %v", err)
	}
	healthyID := healthy["id"].(string)
	badID := bad["id"].(string)
	now := time.Now().UTC()
	if _, err := database.Exec(`INSERT INTO proxyQuarantine
		(id, name, proxyUrl, proxyType, failCount, totalFailures, totalSuccess, status, createdAt, updatedAt, quarantinedUntil)
		VALUES (?, 'relay-bad', 'https://bad.vercel.app', 'vercel', 3, 3, 0, 'quarantined', ?, ?, ?)`,
		badID, now.Format(time.RFC3339), now.Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatalf("insert quarantine: %v", err)
	}
	settings, _ := json.Marshal(map[string]any{"providerStrategies": map[string]any{"opencode": map[string]any{}}})
	if err := repo.SaveSettings(&models.Setting{ID: 1, Data: string(settings)}); err != nil {
		t.Fatalf("save settings: %v", err)
	}

	h := NewChatHandler(repo)
	for i := 0; i < 20; i++ {
		connData := &ConnectionData{}
		h.applyProviderProxyStrategy("opencode", connData)
		if connData.ProxyPoolID == badID {
			t.Fatalf("picked quarantined relay %s on iteration %d", badID, i)
		}
		if connData.ProxyPoolID != healthyID {
			t.Fatalf("picked unexpected relay %q, want %q", connData.ProxyPoolID, healthyID)
		}
	}
}

func TestPreferHealthyPools_SkipsQuarantinedRelays(t *testing.T) {
	got := preferHealthyPools([]string{"a", "b", "c"}, map[string]bool{"b": true})
	if len(got) != 2 || got[0] != "a" || got[1] != "c" {
		t.Fatalf("got %v, want [a c]", got)
	}
}

func TestPreferHealthyPools_AllQuarantinedKeepsFullList(t *testing.T) {
	all := []string{"a", "b"}
	got := preferHealthyPools(all, map[string]bool{"a": true, "b": true})
	if len(got) != 2 {
		t.Fatalf("got %v, want the full list so traffic is not stopped", got)
	}
}

func TestPickRotatedProxyPool_NeverPicksQuarantinedRelay(t *testing.T) {
	h := &ChatHandler{}
	pools := preferHealthyPools([]string{"a", "b", "c", "d"}, map[string]bool{"b": true})
	seen := map[string]int{}
	for range 30 {
		seen[h.pickRotatedProxyPool("tokenrt", pools, "round-robin")]++
	}
	if seen["b"] != 0 {
		t.Fatalf("quarantined relay picked %d times", seen["b"])
	}
	for _, id := range []string{"a", "c", "d"} {
		if seen[id] == 0 {
			t.Errorf("healthy relay %s never picked: %v", id, seen)
		}
	}
}

func TestRelayCountsAsFailure(t *testing.T) {
	if relayCountsAsFailure(&upstreamError{StatusCode: 429, Body: []byte("Too many requests")}) {
		t.Error("a provider 429 must not quarantine the relay")
	}
	if !relayCountsAsFailure(&upstreamError{StatusCode: 502}) {
		t.Error("a 5xx must count")
	}
	if !relayCountsAsFailure(&upstreamError{StatusCode: 403}) {
		t.Error("a 403 may mean the relay is blocked, so it must count")
	}
	if !relayCountsAsFailure(errors.New("read upstream stream: timeout")) {
		t.Error("a transport error must count")
	}
}
