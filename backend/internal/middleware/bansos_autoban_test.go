package middleware

import (
	"testing"
	"time"
)

func TestAutoBan(t *testing.T) {
	l := newLimitRig(1, 0)
	l.key.BansosAutoBanPercent, l.key.BansosAutoBanHours = 50, 24
	bans := make(chan AutoBan, 5)
	l.OnAutoBan(func(b AutoBan) { bans <- b })
	post := func(ip string) int { return l.send(t, l.request(t, "/v1/messages", ip)).Code }
	// Each round: one request that fits the limit, then some that do not.
	round := func(ip string, over int) {
		l.now = l.now.Add(time.Minute)
		for range over + 1 {
			post(ip)
		}
	}
	for range 150 {
		round("1.1.1.1", 0)
		round("10.0.0.5", 3)
	}
	if post("1.1.1.1") == 403 || post("10.0.0.5") == 403 || len(bans) != 0 {
		t.Fatal("banned a visitor within the limits, or an address in our own network")
	}
	for range 50 {
		round("2.2.2.2", 1)
	}
	if code := post("2.2.2.2"); code != 429 { // request 101 decides
		t.Fatalf("judged too early: %d", code)
	}
	if code := post("2.2.2.2"); code != 403 {
		t.Fatalf("50%% is not above 50%%, got %d", code)
	}
	b := <-bans
	if b.IP != "2.2.2.2" || b.BansosID != "b1" || b.Kept > 50 || !b.Until.Equal(l.now.Add(24*time.Hour)) {
		t.Fatalf("ban: %+v", b)
	}
	l.now = l.now.Add(24 * time.Hour)
	round("2.2.2.2", 20)
	if code := post("2.2.2.2"); code == 403 {
		t.Error("the old record counts again after the ban")
	}

	l.key.BansosAutoBanPercent = 0
	for range 20 {
		round("3.3.3.3", 10)
	}
	if code := post("3.3.3.3"); code == 403 || len(bans) != 0 {
		t.Error("banned while auto ban is off")
	}
}

func TestRefusalsSayWhy(t *testing.T) {
	l := newLimitRig(1, 0)
	for range 33 {
		l.send(t, l.request(t, "/v1/messages", "1.1.1.1"))
	}
	l.SetBans(map[string]time.Time{"1.1.1.1": {}})
	l.send(t, l.request(t, "/v1/messages", "1.1.1.1"))
	got, _ := l.Refused()
	if why := got["1.1.1.1"].Why; why[TooFast] != 30 || why[WhileBlocked] != 2 || why[WhileBanned] != 1 || got["1.1.1.1"].Count != 33 {
		t.Fatalf("%+v", got)
	}
}
