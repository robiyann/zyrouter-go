package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/db"
)

const mcpSecret = "zymcp_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

type mcpFixture struct {
	t      *testing.T
	repo   *db.Repo
	router chi.Router
	key    *db.McpKey
}

func newMcpFixture(t *testing.T) *mcpFixture {
	t.Helper()
	database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	f := &mcpFixture{t: t, repo: db.NewRepo(database), router: chi.NewRouter()}
	if f.key, err = f.repo.CreateMcpKey("hermes", mcpSecret); err != nil {
		t.Fatal(err)
	}
	SetupServerRouter(f.router, f.repo, nil)
	return f
}

func (f *mcpFixture) post(body string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.RemoteAddr = "203.0.113.9:4000"
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// tool calls a tool and returns its text and whether it reported an error.
func (f *mcpFixture) tool(name string, args map[string]any) (string, bool) {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	rec := f.post(string(body), "Authorization", "Bearer "+mcpSecret)
	var out struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Result.Content) != 1 {
		f.t.Fatalf("%s answered %d %s", name, rec.Code, rec.Body)
	}
	return out.Result.Content[0].Text, out.Result.IsError
}

func (f *mcpFixture) must(name string, args map[string]any) string {
	f.t.Helper()
	text, failed := f.tool(name, args)
	if failed {
		f.t.Fatalf("%s %v failed: %s", name, args, text)
	}
	return text
}

func TestMcpAcceptsOnlyItsOwnKeys(t *testing.T) {
	f := newMcpFixture(t)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for name, tc := range map[string]struct {
		header []string
		want   int
	}{
		"no key":       {nil, 401},
		"unknown key":  {[]string{"Authorization", "Bearer zymcp_wrong"}, 401},
		"gateway key":  {[]string{"Authorization", "Bearer sk-something"}, 401},
		"from browser": {[]string{"Authorization", "Bearer " + mcpSecret, "Origin", "https://evil.example"}, 403},
		"valid":        {[]string{"Authorization", "Bearer " + mcpSecret}, 200},
	} {
		if rec := f.post(ping, tc.header...); rec.Code != tc.want {
			t.Errorf("%s: %d, want %d", name, rec.Code, tc.want)
		}
	}
	// The key opens /mcp only, not the admin routes themselves.
	req := httptest.NewRequest(http.MethodGet, "/api/keys", nil)
	req.RemoteAddr = "203.0.113.9:4000"
	req.Header.Set("Authorization", "Bearer "+mcpSecret)
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("admin route with an MCP key: %d", rec.Code)
	}
	if err := f.repo.DeleteMcpKey(f.key.ID); err != nil {
		t.Fatal(err)
	}
	if rec := f.post(ping, "Authorization", "Bearer "+mcpSecret); rec.Code != 401 {
		t.Errorf("revoked key: %d", rec.Code)
	}
}

func TestMcpBlocksGuessingAndStoresOnlyAHash(t *testing.T) {
	f := newMcpFixture(t)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for i := range 10 {
		if rec := f.post(ping, "Authorization", fmt.Sprintf("Bearer zymcp_%064x", i)); rec.Code != 401 {
			t.Fatalf("guess %d: %d", i, rec.Code)
		}
	}
	if rec := f.post(ping, "Authorization", "Bearer "+mcpSecret); rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("after 10 guesses: %d", rec.Code)
	}
	var stored string
	if err := f.repo.RawDB().QueryRow(`SELECT id || name || keyHash || hint FROM mcpKeys`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, mcpSecret[:20]) {
		t.Fatal("the key itself is in the database")
	}
}

func TestMcpHandshake(t *testing.T) {
	f := newMcpFixture(t)
	auth := []string{"Authorization", "Bearer " + mcpSecret}
	rec := f.post(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`, auth...)
	if !strings.Contains(rec.Body.String(), `"protocolVersion":"2025-03-26"`) || !strings.Contains(rec.Body.String(), `"id":0`) {
		t.Fatalf("initialize: %s", rec.Body)
	}
	if rec = f.post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, auth...); rec.Code != 202 || rec.Body.Len() != 0 {
		t.Fatalf("notification: %d %q", rec.Code, rec.Body)
	}
	if rec = f.post(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, auth...); strings.Count(rec.Body.String(), `"inputSchema"`) != 6 {
		t.Fatalf("tools/list: %s", rec.Body)
	}
	if rec = f.post(`{"jsonrpc":"2.0","id":3,"method":"nope"}`, auth...); !strings.Contains(rec.Body.String(), "-32601") {
		t.Fatalf("unknown method: %s", rec.Body)
	}
	if rec = f.post(`[]`, auth...); rec.Code != 400 {
		t.Fatalf("batch: %d", rec.Code)
	}
}

func TestMcpStatusIsShortWhenNothingChanged(t *testing.T) {
	f := newMcpFixture(t)
	if out := f.must("admin_write", map[string]any{"method": "POST", "path": "/api/providers", "body": map[string]any{
		"provider": "openai", "name": "acc-1", "apiKey": "sk-very-secret-value-123456", "isActive": 1}}); strings.Contains(out, "very-secret") {
		t.Fatalf("the new account shows its key: %s", out)
	}
	var first struct {
		Rev       string
		Providers []struct {
			ID      string
			Enabled int
		}
	}
	if err := json.Unmarshal([]byte(f.must("router_status", nil)), &first); err != nil {
		t.Fatal(err)
	}
	if len(first.Providers) != 1 || first.Providers[0].Enabled != 1 {
		t.Fatalf("status: %+v", first)
	}
	if again := f.must("router_status", map[string]any{"rev": first.Rev}); len(again) > 60 || !strings.Contains(again, `"changed":false`) {
		t.Fatalf("unchanged status: %s", again)
	}
	var page struct{ Items []struct{ ID string } }
	rows := f.must("accounts", map[string]any{"provider": "openai"})
	if err := json.Unmarshal([]byte(rows), &page); err != nil || len(page.Items) != 1 {
		t.Fatalf("accounts: %v %s", err, rows)
	}
	f.must("admin_write", map[string]any{"method": "POST", "path": "/api/providers/openai/connections/actions",
		"body": map[string]any{"action": "disable", "ids": []string{page.Items[0].ID}}})
	if changed := f.must("router_status", map[string]any{"rev": first.Rev}); strings.Contains(changed, `"changed":false`) {
		t.Fatalf("a disabled account went unnoticed: %s", changed)
	}
}

func TestMcpHidesSecretsUnlessAsked(t *testing.T) {
	f := newMcpFixture(t)
	f.must("admin_write", map[string]any{"method": "POST", "path": "/api/providers", "body": map[string]any{
		"provider": "openai", "name": "acc-1", "apiKey": "sk-very-secret-value-123456"}})
	path := map[string]any{"path": "/api/providers", "max_bytes": 100000}
	if out := f.must("admin_read", path); strings.Contains(out, "very-secret") || !strings.Contains(out, "acc-1") {
		t.Fatalf("plain read: %s", out)
	}
	path["fields"] = []string{"name"}
	if out := f.must("admin_read", path); strings.Contains(out, "createdAt") || !strings.Contains(out, "acc-1") {
		t.Fatalf("read with fields: %s", out)
	}
	f.must("admin_write", map[string]any{"method": "POST", "path": "/api/proxy-pools", "body": map[string]any{
		"name": "p", "proxyUrl": "http://puser:ppass@192.0.2.5:8080"}})
	if out := f.must("admin_read", map[string]any{"path": "/api/proxy-pools"}); strings.Contains(out, "ppass") || !strings.Contains(out, "192.0.2.5") {
		t.Fatalf("proxy login: %s", out)
	}
	if out, failed := f.tool("admin_write", map[string]any{"method": "PUT", "path": "/api/settings", "body": map[string]any{"x": "[hidden]"}}); !failed {
		t.Fatalf("a hidden value was written back: %s", out)
	}
	if out := f.must("admin_read", map[string]any{"path": "/api/providers", "max_bytes": 40}); !strings.Contains(out, "[cut: 40 of") {
		t.Fatalf("long answer: %s", out)
	}
}

func TestMcpRequestLimits(t *testing.T) {
	f := newMcpFixture(t)
	for _, path := range []string{"/usage/stream", "/mcp", "https://example.com/x", "//example.com/x", "api/keys"} {
		if out, failed := f.tool("admin_read", map[string]any{"path": path}); !failed {
			t.Errorf("%s was allowed: %s", path, out)
		}
	}
	if out, failed := f.tool("admin_read", map[string]any{"path": "/api/providers/nope-1"}); !failed || !strings.Contains(out, "HTTP 404") {
		t.Errorf("missing account: %v %s", failed, out)
	}
	if out := f.must("admin_routes", map[string]any{"search": "bansos"}); !strings.Contains(out, "PUT /api/admin/bansos/{id}") || strings.Contains(out, "/api/combos") {
		t.Errorf("routes: %s", out)
	}
	last := 0
	for range 130 {
		last = f.post(`{"jsonrpc":"2.0","id":1,"method":"ping"}`, "Authorization", "Bearer "+mcpSecret).Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("130 calls in a row ended with %d", last)
	}
}
