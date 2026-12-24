package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRefreshProviderLimitsKeepsInventory(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		w.Write([]byte(`{"data":[{"id":"a","context_length":1048576},{"id":"removed","context_length":4096}]}`))
	}))
	defer upstream.Close()
	for _, q := range []string{
		`INSERT INTO providerNodes(id,type,name,data,createdAt,updatedAt) VALUES('openai-compatible-n1','openai-compatible','N','{"baseUrl":"` + upstream.URL + `/v1"}','x','x')`,
		`INSERT INTO providerConnections(id,provider,authType,name,priority,isActive,data,createdAt,updatedAt) VALUES('c1','openai-compatible-n1','apikey','k',1,1,'{"apiKey":"secret"}','x','x')`,
	} {
		if _, err := repo.RawDB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	h := NewAdminHandler(repo)
	if err := h.repo.SetProviderFetchedInventory("openai-compatible-n1", []string{"a"}); err != nil {
		t.Fatal(err)
	}
	h.refreshProviderLimits(context.Background())
	if got := h.limits.Resolve("openai-compatible-n1", "a"); got.Context != 1048576 || got.Source != "provider" {
		t.Fatalf("limit = %+v", got)
	}
	list, _, err := h.repo.GetProviderFetchedInventory("openai-compatible-n1")
	if err != nil || len(list) != 1 {
		t.Fatalf("a background refresh must not restore removed models: %v %v", list, err)
	}
}
