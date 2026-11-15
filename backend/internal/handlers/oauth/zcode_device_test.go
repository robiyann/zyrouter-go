package oauth

import (
	"encoding/json"
	"testing"

	"zyrouter/backend/internal/db"
)

func TestSaveZcodeConnection_reusesAccountRowAndIdentity(t *testing.T) {
	database, cleanup := setupOAuthTestDB(t)
	defer cleanup()
	handler := NewOAuthHandler(db.NewRepo(database))

	data1 := map[string]any{
		"access_token": "plan-jwt-one",
		"deviceId":     "dev-1",
		"sessionSeed":  "seed-1",
		"accountUUID":  "acct-1",
	}
	if err := handler.saveZcodeConnection("user@example.com", "", data1); err != nil {
		t.Fatalf("first login failed: %v", err)
	}
	firstID := data1["connection"].(string)

	data2 := map[string]any{
		"access_token": "plan-jwt-two",
		"deviceId":     "dev-2",
		"sessionSeed":  "seed-2",
		"accountUUID":  "acct-1",
	}
	if err := handler.saveZcodeConnection("user@example.com", "", data2); err != nil {
		t.Fatalf("second login failed: %v", err)
	}
	secondID := data2["connection"].(string)

	if secondID != firstID {
		t.Fatalf("re-login created a second row: %q vs %q", secondID, firstID)
	}

	var count int
	if err := database.QueryRow(
		"SELECT COUNT(*) FROM providerConnections WHERE provider = 'zcode'").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected one zcode row after re-login, got %d", count)
	}

	var raw string
	if err := database.QueryRow(
		"SELECT data FROM providerConnections WHERE id = ?", firstID).Scan(&raw); err != nil {
		t.Fatalf("read data: %v", err)
	}
	var data struct {
		APIKey               string         `json:"apiKey"`
		ProviderSpecificData map[string]any `json:"providerSpecificData"`
	}
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		t.Fatalf("parse data: %v", err)
	}
	if data.APIKey != "plan-jwt-two" {
		t.Errorf("expected the newest plan JWT, got %q", data.APIKey)
	}
	if got, _ := data.ProviderSpecificData["deviceId"].(string); got != "dev-1" {
		t.Errorf("device identity was replaced: %q", got)
	}
	if got, _ := data.ProviderSpecificData["sessionSeed"].(string); got != "seed-1" {
		t.Errorf("session seed was replaced: %q", got)
	}
}

func TestSaveZcodeConnection_separateAccountsStaySeparate(t *testing.T) {
	database, cleanup := setupOAuthTestDB(t)
	defer cleanup()
	handler := NewOAuthHandler(db.NewRepo(database))

	dataA := map[string]any{"access_token": "jwt-a"}
	dataB := map[string]any{"access_token": "jwt-b"}
	if err := handler.saveZcodeConnection("a@example.com", "", dataA); err != nil {
		t.Fatalf("login a failed: %v", err)
	}
	if err := handler.saveZcodeConnection("b@example.com", "", dataB); err != nil {
		t.Fatalf("login b failed: %v", err)
	}
	idA := dataA["connection"].(string)
	idB := dataB["connection"].(string)
	if idA == "" || idB == "" || idA == idB {
		t.Fatalf("expected two distinct rows, got %q and %q", idA, idB)
	}
	var count int
	if err := database.QueryRow(
		"SELECT COUNT(*) FROM providerConnections WHERE provider = 'zcode' AND isActive = 1").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected both accounts active, got %d", count)
	}
}
