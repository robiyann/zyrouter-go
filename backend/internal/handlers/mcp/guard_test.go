package mcp

import (
	"fmt"
	"testing"
	"time"
)

func TestGuardBlocksAfterTenWrongKeys(t *testing.T) {
	g := &guard{failures: map[string]*failure{}}
	now := time.Now()
	logged := 0
	for i := 1; i <= failureLimit; i++ {
		if g.blocked("203.0.113.1", now) > 0 {
			t.Fatalf("blocked before attempt %d", i)
		}
		if worth, _ := g.fail("203.0.113.1", now); worth {
			logged++
		}
	}
	if g.blocked("203.0.113.1", now) != failureWindow || logged != 2 {
		t.Fatalf("blocked %v, logged %d", g.blocked("203.0.113.1", now), logged)
	}
	if g.blocked("203.0.113.2", now) > 0 {
		t.Fatal("another address is blocked too")
	}
	if g.blocked("203.0.113.1", now.Add(failureWindow)) > 0 {
		t.Fatal("the block never ends")
	}
}

func TestGuardTreatsAnIPv6NetworkAsOneAddress(t *testing.T) {
	g := &guard{failures: map[string]*failure{}}
	now := time.Now()
	for i := range failureLimit {
		g.fail(fmt.Sprintf("2001:db8::%x", i+1), now)
	}
	if g.blocked("2001:db8::ffff", now) == 0 {
		t.Fatal("changing the address within a /64 avoids the block")
	}
}

func TestGuardMemoryIsBounded(t *testing.T) {
	g := &guard{failures: map[string]*failure{}}
	now := time.Now()
	for i := range maxGuardedIPs + 500 {
		g.fail(fmt.Sprintf("10.%d.%d.%d", i>>16, i>>8&255, i&255), now)
	}
	if len(g.failures) > maxGuardedIPs {
		t.Fatalf("%d addresses kept", len(g.failures))
	}
	if worth, _ := g.fail("192.0.2.1", now.Add(failureWindow)); !worth || len(g.failures) != 1 {
		t.Fatalf("old addresses stay: %d", len(g.failures))
	}
}
