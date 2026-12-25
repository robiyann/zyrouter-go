package chat

import "testing"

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
