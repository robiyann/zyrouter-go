package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/models"
)

func postBulk(t *testing.T, handler http.HandlerFunc, provider, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	route := chi.NewRouteContext()
	route.URLParams.Add("id", provider)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, route))
	rec := httptest.NewRecorder()
	handler(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestBulkProviderConnections(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	h := NewAdminHandler(repo)

	items := make([]string, 100)
	for i := range items {
		items[i] = fmt.Sprintf(`{"provider":"mistral","name":"k%d","data":"{\"apiKey\":\"key-%d\",\"keep\":\"yes\"}"}`, i, i%99)
	}
	items = append(items, `{"provider":"mistral","data":"{\"apiKey\":\" \"}"}`)
	list := `{"connections":[` + strings.Join(items, ",") + `]}`
	code, out := postBulk(t, h.HandleBulkCreateProviderConnections, "", list)
	if code != 200 || out["created"] != 99.0 || out["skipped"] != 1.0 || len(out["errors"].([]any)) != 1 {
		t.Fatalf("create: %d %v", code, out)
	}
	if _, out = postBulk(t, h.HandleBulkCreateProviderConnections, "", list); out["created"] != 0.0 || out["skipped"] != 100.0 {
		t.Fatalf("sending the list again must add nothing: %v", out)
	}
	conns, _ := repo.GetProviderConnections("mistral", false)
	if len(conns) != 99 || *conns[0].Priority != 1 || *conns[98].Priority != 99 {
		t.Fatalf("unexpected accounts: %d", len(conns))
	}

	a, b := conns[0].ID, conns[1].ID
	code, out = postBulk(t, h.HandleBulkUpdateProviderConnections, "", fmt.Sprintf(`{"updates":[{"id":%q,"isActive":false,"proxyPoolId":"pool-1"},{"id":%q,"priority":500}]}`, a, b))
	if code != 200 || out["updated"] != 2.0 {
		t.Fatalf("update: %d %v", code, out)
	}
	first, _ := repo.GetProviderConnectionByID(a)
	second, _ := repo.GetProviderConnectionByID(b)
	if first.IsActive != 0 || !strings.Contains(first.Data, `"proxyPoolId":"pool-1"`) || !strings.Contains(first.Data, `"apiKey":"key-0"`) || !strings.Contains(first.Data, `"keep":"yes"`) {
		t.Fatalf("first account: %+v", first)
	}
	if second.IsActive != 1 || *second.Priority != 500 || strings.Contains(second.Data, "proxyPoolId") {
		t.Fatalf("second account: %+v", second)
	}
	postBulk(t, h.HandleBulkUpdateProviderConnections, "", fmt.Sprintf(`{"updates":[{"id":%q,"proxyPoolId":null}]}`, a))
	if first, _ = repo.GetProviderConnectionByID(a); strings.Contains(first.Data, "proxyPoolId") || first.IsActive != 0 {
		t.Fatalf("null must remove only the proxy: %+v", first)
	}

	other := &models.ProviderConnection{ID: "other", Provider: "openai", AuthType: "apikey", Data: `{}`}
	if err := repo.CreateProviderConnectionFull(other); err != nil {
		t.Fatal(err)
	}
	if _, out = postBulk(t, h.HandleBulkDeleteProviderConnections, "mistral", fmt.Sprintf(`{"connectionIds":[%q,%q,"other"]}`, a, b)); out["deleted"] != 2.0 {
		t.Fatalf("delete: %v", out)
	}
	if kept, _ := repo.GetProviderConnectionByID("other"); kept == nil {
		t.Fatal("an account of another provider was deleted")
	}
	if code, _ = postBulk(t, h.HandleBulkCreateProviderConnections, "", `{"connections":[]}`); code != 400 {
		t.Fatalf("empty list: %d", code)
	}
}

func TestBulkModelsAndAliases(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	h := NewAdminHandler(repo)

	if err := repo.SetProviderFetchedInventory("node-1", []string{"a", "org/b", "c"}); err != nil {
		t.Fatal(err)
	}
	if code, out := postBulk(t, h.HandleBulkDeleteProviderInventoryModels, "node-1", `{"models":["a","org/b"]}`); code != 200 {
		t.Fatalf("delete models: %d %v", code, out)
	}
	if left, _, _ := repo.GetProviderFetchedInventory("node-1"); len(left) != 1 || left[0] != "c" {
		t.Fatalf("inventory: %v", left)
	}

	if err := repo.SetModelAlias("Taken", "mistral/original"); err != nil {
		t.Fatal(err)
	}
	_, out := postBulk(t, h.HandleBulkCreateModelAliases, "", `{"aliases":[
		{"alias":"one","target":"mistral/org/m1"},{"alias":"ONE","target":"mistral/m2"},{"alias":"taken","target":"mistral/m3"},
		{"alias":"bad/name","target":"mistral/m4"},{"alias":"two","target":"no-model"},{"alias":"three","target":"combo:x"}]}`)
	if created := out["created"].([]any); len(created) != 1 || created[0] != "one" || len(out["errors"].([]any)) != 5 {
		t.Fatalf("aliases: %v", out)
	}
	if target, _ := repo.GetModelAlias("Taken"); target != "mistral/original" {
		t.Fatalf("existing alias was overwritten: %q", target)
	}
}

func TestBulkProxyPools(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	h := NewAdminHandler(repo)
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer relay.Close()
	for _, id := range []string{"good", "bad", "keep"} {
		if _, err := repo.RawDB().Exec(`INSERT INTO proxyPools (id, isActive, testStatus, data, createdAt, updatedAt) VALUES (?, 1, 'untested', ?, 'x', 'x')`,
			id, fmt.Sprintf(`{"type":"vercel","proxyUrl":"%s/%s"}`, relay.URL, id)); err != nil {
			t.Fatal(err)
		}
	}
	status := func(id string) (s string) {
		_ = repo.RawDB().QueryRow(`SELECT testStatus FROM proxyPools WHERE id = ?`, id).Scan(&s)
		return s
	}
	_, out := postBulk(t, h.HandleBulkTestProxyPools, "", `{"ids":["good","good","bad","missing"]}`)
	results := out["results"].(map[string]any)
	if len(results) != 2 || results["good"].(map[string]any)["ok"] != true || results["bad"].(map[string]any)["ok"] != false {
		t.Fatalf("results: %v", out)
	}
	if status("good") != "active" || status("bad") != "error" {
		t.Fatalf("stored: %s %s", status("good"), status("bad"))
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"ids":["keep"]}`)).WithContext(cancelled)
	h.HandleBulkTestProxyPools(httptest.NewRecorder(), req)
	if status("keep") != "untested" {
		t.Fatalf("a cancelled test marked the proxy as %s", status("keep"))
	}

	if _, out = postBulk(t, h.HandleBulkDeleteProxyPools, "", `{"ids":["bad","missing"]}`); out["deleted"] != 1.0 || status("good") == "" {
		t.Fatalf("delete: %v", out)
	}
}
