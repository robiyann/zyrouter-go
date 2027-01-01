package middleware

import (
	"strings"
	"testing"
	"time"

	"zyrouter/backend/internal/models"
)

func TestBannedAddressIsRefusedUntilTheBanEnds(t *testing.T) {
	l := newLimitRig(0, 0) // a ban also works without limits
	l.SetBans(map[string]time.Time{"1.1.1.1": l.now.Add(time.Hour), "2.2.2.2": {}, IPGroup("2001:db8::1"): {}})
	code := func(path, ip string) int { return l.send(t, l.request(t, path, ip)).Code }
	for _, ip := range []string{"1.1.1.1", "2.2.2.2", "2001:db8::abcd"} {
		if got := code("/v1/chat/completions", ip); got != 403 {
			t.Errorf("%s: %d", ip, got)
		}
	}
	if rec := l.send(t, l.request(t, "/v1/messages", "1.1.1.1")); !strings.Contains(rec.Body.String(), `"type":"error"`) || rec.Header().Get("Retry-After") != "" {
		t.Errorf("anthropic format: %s", rec.Body)
	}
	if got := code("/v1/chat/completions", "3.3.3.3"); got != 200 {
		t.Errorf("another address: %d", got)
	}
	bansosKey := l.key
	l.key = &models.APIKey{ID: "own-key"}
	if got := code("/v1/chat/completions", "1.1.1.1"); got != 200 {
		t.Errorf("a normal key from a banned address: %d", got)
	}
	l.key = bansosKey
	l.now = l.now.Add(time.Hour)
	if got := code("/v1/chat/completions", "1.1.1.1"); got != 200 {
		t.Errorf("after the ban: %d", got)
	}
	if got := code("/v1/chat/completions", "2.2.2.2"); got != 403 {
		t.Errorf("a ban without end: %d", got)
	}
}

func TestRefusedCountsForgetAfterADay(t *testing.T) {
	l := newLimitRig(1, 0)
	for range 4 {
		l.send(t, l.request(t, "/v1/chat/completions", "1.1.1.1"))
	}
	if got, _ := l.Refused(); got["1.1.1.1"].Count != 3 {
		t.Fatalf("refused: %+v", got)
	}
	l.now = l.now.Add(25 * time.Hour)
	if got, _ := l.Refused(); len(got) != 0 {
		t.Fatalf("a day later: %+v", got)
	}
}
