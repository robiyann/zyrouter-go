package admin

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/db"
)

func TestErrorRulesListRecentErrors(t *testing.T) {
	database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	repo := db.NewRepo(database)
	now := time.Now().UTC()
	add := func(id, conn string, status int, message string, age time.Duration) {
		t.Helper()
		data := fmt.Sprintf(`{"statusCode":%d,"error":"HTTP %d: %s"}`, status, status, message)
		if _, err := database.Exec(`INSERT INTO requestDetails (id, timestamp, provider, model, connectionId, status, data) VALUES (?, ?, 'p', 'm', ?, 'error', ?)`,
			id, now.Add(-age).Format("2006-01-02T15:04:05.000Z"), conn, data); err != nil {
			t.Fatal(err)
		}
	}
	add("1", "a", 402, "insufficient credits: up to 13 credits", 3*time.Hour)
	add("2", "b", 402, "insufficient credits: up to 14 credits", 2*time.Hour)
	add("3", "a", 400, "bad input", 4*time.Hour)
	add("4", "a", 499, "client left", time.Hour)
	add("5", "a", 402, "old", 9*24*time.Hour)
	if _, err := database.Exec(`INSERT INTO usageHistory (timestamp, provider, model, connectionId, status) VALUES (?, 'p', 'm', 'a', '200')`,
		now.Add(-time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}

	r := chi.NewRouter()
	r.Get("/api/providers/{id}/error-rules", NewAdminHandler(repo).HandleGetProviderErrorRules)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", "/api/providers/p/error-rules", nil))
	var got struct {
		RecentErrors []struct {
			Status, Count, Accounts, Recovered int
			Text, Pattern, Action              string
		} `json:"recentErrors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.RecentErrors) != 2 {
		t.Fatalf("want 2 kinds of error, got %s", rec.Body)
	}
	e := got.RecentErrors[0]
	if e.Status != 402 || e.Count != 2 || e.Accounts != 2 || e.Recovered != 1 || e.Action != "cooldown" ||
		e.Pattern != "insufficient credits: up to" || e.Text != "insufficient credits: up to 14 credits" {
		t.Errorf("402 group = %+v", e)
	}
	if e := got.RecentErrors[1]; e.Status != 400 || e.Action != "none" || e.Pattern != "bad input" {
		t.Errorf("400 group = %+v", e)
	}
}
