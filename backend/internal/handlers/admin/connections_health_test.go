package admin

import (
	"encoding/json"
	"testing"
	"time"

	"zyrouter/backend/internal/handlers/chat"
)

func TestConnectionRowShowsHealth(t *testing.T) {
	soon, later := time.Now().Add(time.Minute).UTC(), time.Now().Add(time.Hour).UTC()
	worked := time.Now().Add(-time.Minute)
	lock := func(until time.Time) string { return until.Format(time.RFC3339) }
	data, _ := json.Marshal(map[string]any{"modelLock_b": lock(soon), "modelLock_a": lock(later), "modelLock_old": lock(worked)})
	for name, tc := range map[string]struct {
		data   string
		health chat.AccountHealth
		want   string
	}{
		"new":     {"{}", chat.AccountHealth{}, "new"},
		"healthy": {"{}", chat.AccountHealth{LastSuccess: worked}, "healthy"},
		"trial":   {"{}", chat.AccountHealth{LastSuccess: worked, Trial: true}, "trial"},
		"resting": {string(data), chat.AccountHealth{Trial: true}, "resting"},
	} {
		var row connectionRow
		row.setHealth(tc.data, tc.health)
		if row.Status != tc.want {
			t.Errorf("%s: status = %s", name, row.Status)
		}
		if name == "resting" && (len(row.RestModels) != 2 || row.RestModels[0] != "a" || row.RestUntil.Unix() != later.Unix()) {
			t.Errorf("resting: %v until %v", row.RestModels, row.RestUntil)
		}
	}
}
