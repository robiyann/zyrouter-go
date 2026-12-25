package chat

import (
	"errors"
	"testing"
)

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
