package admin

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlers/shared"
)

func TestHandleUpdateSettings_SyncsLivePonytailConfig(t *testing.T) {
	file, err := os.CreateTemp("", "admin-settings-*.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	defer os.Remove(file.Name())

	database, err := db.OpenDatabase(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	repo := db.NewRepo(database)
	ts := shared.NewTokenSaverConfig(true, false, false)
	h := NewAdminHandler(repo)
	h.SetTokenSaver(ts)

	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"rtkEnabled":true,"cavemanEnabled":true,"cavemanLevel":"lite","ponytailEnabled":true,"ponytailLevel":"ultra"}`))
	rec := httptest.NewRecorder()
	h.HandleUpdateSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	if !ts.PonytailEnabled() {
		t.Fatal("expected live TokenSaver PonytailEnabled to be true immediately after HandleUpdateSettings")
	}
	if ts.PonytailLevel() != "ultra" {
		t.Fatalf("expected live TokenSaver PonytailLevel=ultra, got %q", ts.PonytailLevel())
	}
	if !ts.CavemanEnabled() || ts.CavemanLevel() != "lite" {
		t.Fatalf("expected live TokenSaver Caveman=(true,lite), got (%v,%q)", ts.CavemanEnabled(), ts.CavemanLevel())
	}

	// Verify disabling Ponytail also updates live runtime immediately.
	req2 := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"ponytailEnabled":false,"ponytailLevel":"lite"}`))
	rec2 := httptest.NewRecorder()
	h.HandleUpdateSettings(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on second update, got %d: %s", rec2.Code, rec2.Body.String())
	}
	if ts.PonytailEnabled() {
		t.Fatal("expected live TokenSaver PonytailEnabled=false after update")
	}
	if ts.PonytailLevel() != "lite" {
		t.Fatalf("expected live TokenSaver PonytailLevel=lite, got %q", ts.PonytailLevel())
	}
}
