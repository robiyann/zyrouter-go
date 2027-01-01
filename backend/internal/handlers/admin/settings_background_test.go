package admin

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSettingsLeaveTheBackgroundImageAlone(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	h := NewAdminHandler(repo)
	save := func(body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.HandleUpdateSettings(rec, httptest.NewRequest("PUT", "/api/settings", strings.NewReader(body)))
		if rec.Code != 200 {
			t.Fatalf("save: %d %s", rec.Code, rec.Body)
		}
	}
	stored := func() string {
		s, err := repo.GetSettings()
		if err != nil {
			t.Fatal(err)
		}
		return s.BackgroundImage
	}
	save(`{"brandName":"A","backgroundImage":"data:image/png;base64,AAAA"}`)
	rec := httptest.NewRecorder()
	h.HandleGetSettings(rec, httptest.NewRequest("GET", "/api/settings", nil))
	if strings.Contains(rec.Body.String(), "AAAA") || !strings.Contains(rec.Body.String(), `"brandName":"A"`) {
		t.Errorf("GET must send the settings without the image: %s", rec.Body)
	}
	save(rec.Body.String()) // what every settings form does
	save(`{"brandName":"B","backgroundImage":""}`)
	if got := stored(); got != "data:image/png;base64,AAAA" {
		t.Errorf("image after other saves = %q", got)
	}
	save(`{"backgroundImage":"data:image/png;base64,BBBB"}`)
	if got := stored(); got != "data:image/png;base64,BBBB" {
		t.Errorf("new image = %q", got)
	}
}
