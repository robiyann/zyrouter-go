package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/models"
)

func listConnections(t *testing.T, h *AdminHandler, provider, query string) (map[string]any, string) {
	t.Helper()
	req := httptest.NewRequest("GET", "/?"+query, nil)
	route := chi.NewRouteContext()
	route.URLParams.Add("id", provider)
	rec := httptest.NewRecorder()
	h.HandleListConnections(rec, req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, route)))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	return out, rec.Body.String()
}

func seedAccounts(t *testing.T, repo *db.Repo, provider string, n int) {
	t.Helper()
	conns := make([]*models.ProviderConnection, n)
	for i := range conns {
		p, name := i+1, fmt.Sprintf("%s #%d", provider, i+1)
		conns[i] = &models.ProviderConnection{ID: fmt.Sprintf("%s-%06d", provider, i+1), Provider: provider, AuthType: "apikey", Name: &name, Priority: &p, IsActive: 1,
			Data: fmt.Sprintf(`{"apiKey":"sk-secret-%040d","keep":1}`, i+1)}
	}
	if err := repo.CreateProviderConnections(conns); err != nil {
		t.Fatal(err)
	}
}

func names(t *testing.T, h *AdminHandler, provider, query string) string {
	out, _ := listConnections(t, h, provider, query)
	list := []string{}
	for _, item := range out["items"].([]any) {
		list = append(list, item.(map[string]any)["name"].(string))
	}
	return strings.Join(list, " ")
}

func TestGeneratedAccountNames(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	h := NewAdminHandler(repo)
	if _, err := repo.RawDB().Exec(`INSERT INTO providerNodes (id, type, name, data, createdAt, updatedAt) VALUES ('openai-compatible-crl-1', 'openai-compatible', 'Coral AI', '{}', 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	add := func(prefix string, keys ...string) {
		t.Helper()
		items := []map[string]string{}
		for _, key := range keys {
			name := ""
			if own, rest, ok := strings.Cut(key, "|"); ok {
				name, key = own, rest
			}
			items = append(items, map[string]string{"provider": "openai-compatible-crl-1", "name": name, "data": `{"apiKey":"` + key + `"}`})
		}
		raw, _ := json.Marshal(map[string]any{"namePrefix": prefix, "connections": items})
		body := string(raw)
		if code, out := postBulk(t, h.HandleBulkCreateProviderConnections, "", body); code != 200 || out["created"] != float64(len(keys)) {
			t.Fatalf("create: %d %v %s", code, out, body)
		}
	}
	add("", "a", "b")
	add("", "mine|c", "d")
	add("Team X", "e", "f")
	if got := names(t, h, "openai-compatible-crl-1", ""); got != "coral-ai-1 coral-ai-2 mine coral-ai-3 team-x-1 team-x-2" {
		t.Fatalf("names: %s", got)
	}
	// Renaming a part must not reuse a number that another account has.
	out, _ := listConnections(t, h, "openai-compatible-crl-1", "q=team-x")
	id := out["items"].([]any)[0].(map[string]any)["id"]
	if code, _ := postBulk(t, h.HandleConnectionAction, "openai-compatible-crl-1", fmt.Sprintf(`{"action":"rename","ids":[%q]}`, id)); code != 200 {
		t.Fatal(code)
	}
	if got := names(t, h, "openai-compatible-crl-1", ""); got != "coral-ai-1 coral-ai-2 mine coral-ai-3 coral-ai-4 team-x-2" {
		t.Fatalf("partial rename: %s", got)
	}
	postBulk(t, h.HandleConnectionAction, "openai-compatible-crl-1", `{"action":"rename","all":true}`)
	if got := names(t, h, "openai-compatible-crl-1", ""); got != "coral-ai-1 coral-ai-2 coral-ai-3 coral-ai-4 coral-ai-5 coral-ai-6" {
		t.Fatalf("full rename: %s", got)
	}
}

// Names from older versions contain the provider ID. They are shown, and can be
// searched, in the current form without changing the stored name.
func TestOldAccountNamesAreShownShort(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	h := NewAdminHandler(repo)
	const id = "openai-compatible-crl-1"
	if _, err := repo.RawDB().Exec(`INSERT INTO providerNodes (id, type, name, data, createdAt, updatedAt) VALUES (?, 'openai-compatible', 'Coral', '{}', 'x', 'x')`, id); err != nil {
		t.Fatal(err)
	}
	seedAccounts(t, repo, id, 12)
	if got := names(t, h, id, "q=coral-1&limit=2"); got != "coral-1 coral-10" {
		t.Fatalf("shown: %s", got)
	}
	if code, out := postBulk(t, h.HandleConnectionAction, id, `{"action":"disable","all":true,"q":"coral-12"}`); code != 200 || out["updated"] != 1.0 {
		t.Fatalf("action must match the shown names: %d %v", code, out)
	}
	// New accounts continue after the old numbers, so no name is shown twice.
	if code, _ := postBulk(t, h.HandleBulkCreateProviderConnections, "", `{"connections":[{"provider":"`+id+`","data":"{\"apiKey\":\"new\"}"}]}`); code != 200 {
		t.Fatal(code)
	}
	if got := names(t, h, id, "q=coral-13"); got != "coral-13" {
		t.Fatalf("next name: %s", got)
	}
	if c, _ := repo.GetProviderConnectionByID(id + "-000001"); *c.Name != id+" #1" {
		t.Fatalf("stored name changed: %s", *c.Name)
	}
}

func TestConnectionPagesAndActions(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	h := NewAdminHandler(repo)
	seedAccounts(t, repo, "mistral", 250)
	seedAccounts(t, repo, "groq", 3)
	act := func(body string, want float64) {
		t.Helper()
		if code, out := postBulk(t, h.HandleConnectionAction, "mistral", body); code != 200 || out["updated"] != want {
			t.Fatalf("%s: %d %v", body, code, out)
		}
	}

	out, raw := listConnections(t, h, "mistral", "limit=100&offset=200")
	if len(out["items"].([]any)) != 50 || out["total"] != 250.0 || out["matched"] != 250.0 || out["active"] != 250.0 {
		t.Fatalf("page: %v", out)
	}
	if strings.Contains(raw, "sk-secret-0") || strings.Contains(raw, "apiKey") {
		t.Fatal("the list must not contain credentials")
	}
	if got := names(t, h, "mistral", "q=%2325"); got != "mistral-25 mistral-250" {
		t.Fatalf("search: %s", got)
	}
	if got := names(t, h, "mistral", "q=%25"); got != "" {
		t.Fatalf("%% must be searched literally: %s", got)
	}

	act(`{"action":"disable","all":true,"q":"#25","exclude":["mistral-000250"]}`, 1)
	if got := names(t, h, "mistral", "status=disabled"); got != "mistral-25" {
		t.Fatalf("disabled: %s", got)
	}
	act(`{"action":"proxy","ids":["mistral-000001"],"proxyPoolId":"p9"}`, 1)
	c, _ := repo.GetProviderConnectionByID("mistral-000001")
	if !strings.Contains(c.Data, `"proxyPoolId":"p9"`) || !strings.Contains(c.Data, `"keep":1`) {
		t.Fatalf("proxy: %s", c.Data)
	}
	act(`{"action":"proxy","ids":["mistral-000001"]}`, 1)
	if c, _ = repo.GetProviderConnectionByID("mistral-000001"); strings.Contains(c.Data, "proxyPoolId") {
		t.Fatalf("proxy not removed: %s", c.Data)
	}

	act(`{"action":"top","ids":["mistral-000003"]}`, 1)
	act(`{"action":"down","ids":["mistral-000003"]}`, 1)
	act(`{"action":"up","ids":["mistral-000002"]}`, 1)
	if got := names(t, h, "mistral", "limit=4"); got != "mistral-1 mistral-2 mistral-3 mistral-4" {
		t.Fatalf("order: %s", got)
	}

	// An empty selection or another provider's account must never match.
	for _, body := range []string{`{"action":"delete"}`, `{"action":"delete","ids":[]}`, `{"action":"nope","all":true}`} {
		if code, _ := postBulk(t, h.HandleConnectionAction, "mistral", body); code != 400 {
			t.Fatalf("%s: %d", body, code)
		}
	}
	act(`{"action":"delete","ids":["groq-000001"]}`, 0)
	act(`{"action":"delete","all":true}`, 250)
	if out, _ = listConnections(t, h, "groq", ""); out["total"] != 3.0 {
		t.Fatalf("other provider changed: %v", out)
	}
}

// Set ACCOUNT_SCALE=100000 to print timings.
func TestConnectionPagesUseTheIndex(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	h := NewAdminHandler(repo)
	n := 1000
	if v := os.Getenv("ACCOUNT_SCALE"); v != "" {
		fmt.Sscan(v, &n)
	}
	seedAccounts(t, repo, "mistral", n)
	var plan strings.Builder
	rows, err := repo.RawDB().Query(`EXPLAIN QUERY PLAN SELECT id, data FROM providerConnections WHERE provider = 'mistral' ORDER BY CASE WHEN priority IS NULL THEN 999999 ELSE priority END, updatedAt DESC, id LIMIT 100`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a, b, c int
		var detail string
		_ = rows.Scan(&a, &b, &c, &detail)
		plan.WriteString(detail + "\n")
	}
	rows.Close()
	if !strings.Contains(plan.String(), "idx_pc_order") || strings.Contains(plan.String(), "TEMP B-TREE") {
		t.Fatalf("pages must not sort every account: %s", plan.String())
	}
	for _, q := range []string{"limit=100", fmt.Sprintf("limit=100&offset=%d", n-100), "limit=100&q=0999", "limit=100&models=1"} {
		start := time.Now()
		_, raw := listConnections(t, h, "mistral", q)
		t.Logf("%-28s %8s %6d bytes", q, time.Since(start).Round(time.Millisecond/10), len(raw))
	}
	for _, body := range []string{`{"action":"disable","all":true}`, `{"action":"rename","all":true}`, fmt.Sprintf(`{"action":"top","ids":["mistral-%06d"]}`, n), `{"action":"delete","all":true}`} {
		start := time.Now()
		if code, out := postBulk(t, h.HandleConnectionAction, "mistral", body); code != 200 {
			t.Fatalf("%s %v", body, out)
		}
		t.Logf("%-50s %s", body, time.Since(start).Round(time.Millisecond))
	}
}
