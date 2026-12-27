package deployment

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRelayProjectName(t *testing.T) {
	if got := relayProjectName("  edge-relay  "); got != "edge-relay" {
		t.Fatalf("expected trimmed project name, got %q", got)
	}
	if got := relayProjectName(""); !strings.HasPrefix(got, "relay-") {
		t.Fatalf("expected generated relay name, got %q", got)
	}
}

func TestPlatformRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("unexpected request: method=%s auth=%q", r.Method, r.Header.Get("Authorization"))
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"ok":true}` {
			t.Errorf("unexpected body: %s", body)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"created":true}`))
	}))
	defer server.Close()

	status, body, err := platformRequest(context.Background(), server.Client(), http.MethodPost, server.URL, "test-token", []byte(`{"ok":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusCreated || string(body) != `{"created":true}` {
		t.Fatalf("unexpected response: status=%d body=%s", status, body)
	}
}

func TestNormalizeVercelRegion(t *testing.T) {
	cases := map[string]string{
		"sin1":   "sin1",
		" SYD1 ": "syd1",
		"iad1":   "iad1",
		"":       "",
		"us1":    "",
		"sin":    "",
		"sin12":  "",
		"sin-1":  "",
	}
	for in, want := range cases {
		if got := normalizeVercelRegion(in); got != want {
			t.Errorf("normalizeVercelRegion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVercelRelayCodeIsPureNodeProxy(t *testing.T) {
	for _, want := range []string{
		`export const config = { runtime: "nodejs" };`,
		`import https from "node:https";`,
		`key.startsWith("x-vercel")`,
		`"x-forwarded-for"`,
		`"forwarded"`,
		`req.pipe(openUpstream(`,
	} {
		if !strings.Contains(vercelRelayCode, want) {
			t.Fatalf("relay source missing %q", want)
		}
	}
	if strings.Contains(vercelRelayCode, `runtime: "edge"`) {
		t.Fatal("relay source must not use the edge runtime")
	}
}

func TestPickVercelRegion(t *testing.T) {
	if got := pickVercelRegion("fra1", 0); got != "fra1" {
		t.Fatalf("explicit region got %q, want fra1", got)
	}
	a := jobVercelRegion("", 0)
	b := jobVercelRegion("", 1)
	if a == "" || b == "" || a == b {
		t.Fatalf("bulk auto regions should spread, got %q and %q", a, b)
	}
	if got := jobVercelRegion("iad1", 3); got != "iad1" {
		t.Fatalf("bulk explicit region got %q, want iad1", got)
	}
}

func TestVercelProductionURLUsesAliasNotDeploymentURL(t *testing.T) {
	ready := map[string]any{
		"name": "relay-demo",
		"url":  "relay-demo-abc123-team.vercel.app",
	}
	if got := vercelProductionURL(ready, "fallback-name"); got != "https://relay-demo.vercel.app" {
		t.Fatalf("got %q, want production alias", got)
	}
	if got := vercelProductionURL(map[string]any{"url": "x.vercel.app"}, ""); got != "https://x.vercel.app" {
		t.Fatalf("fallback URL got %q", got)
	}
	withAliases := map[string]any{
		"name":  "relay-demo",
		"alias": []any{"relay-demo-humangitudari-1705.vercel.app", "relay-demo.vercel.app"},
	}
	if got := vercelProductionURL(withAliases, ""); got != "https://relay-demo.vercel.app" {
		t.Fatalf("expected plain production alias, got %q", got)
	}
}
