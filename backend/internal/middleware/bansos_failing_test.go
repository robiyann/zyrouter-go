package middleware

import (
	"testing"
	"time"
)

func TestVisitorWhoKeepsFailingHasToWait(t *testing.T) {
	l := newLimitRig(0, 0)
	ask := func(ip, model string, ok bool) int {
		t.Helper()
		l.now = l.now.Add(time.Second)
		code := l.send(t, l.request(t, "/v1/messages", ip)).Code
		if code == 200 {
			l.Result("b1", ip, model, ok)
		}
		return code
	}
	// Nobody gets an answer: the provider is down, so nobody is to blame.
	for range 10 {
		if ask("1.1.1.1", "m", false) != 200 {
			t.Fatal("blamed a visitor for an outage")
		}
	}
	ask("1.1.1.1", "m", true)
	for range 2 {
		ask("1.1.1.1", "m", false)
	}
	ask("2.2.2.2", "other", true)
	ask("1.1.1.1", "m", false)
	if ask("1.1.1.1", "m", false) != 200 {
		t.Fatal("another model says nothing about this one")
	}
	ask("2.2.2.2", "m", true)
	ask("1.1.1.1", "m", false)
	if code := ask("1.1.1.1", "m", false); code != 429 {
		t.Fatalf("still allowed while others get answers: %d", code)
	}
	if ask("2.2.2.2", "m", true) != 200 {
		t.Error("another visitor has to wait too")
	}
	if got, _ := l.Refused(); got["1.1.1.1"].Why[WhileResting] != 1 {
		t.Errorf("reason: %+v", got)
	}
	l.now = l.now.Add(failureRest)
	if ask("1.1.1.1", "m", false) != 200 || ask("1.1.1.1", "m", false) != 429 {
		t.Error("one try after the wait, then wait again")
	}
	l.now = l.now.Add(failureRest)
	ask("1.1.1.1", "m", true)
	for range 2 {
		if ask("1.1.1.1", "m", false) != 200 {
			t.Error("an answer must clear the record")
		}
	}
}
