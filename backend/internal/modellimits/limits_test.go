package modellimits

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	_ "modernc.org/sqlite"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/dbtest"
)

func testRepo(t *testing.T) *db.Repo {
	t.Helper()
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { database.Close() })
	if err := dbtest.CreateTables(database); err != nil {
		t.Fatal(err)
	}
	return db.NewRepo(database)
}

func TestFromPayloadReadsKnownFieldNames(t *testing.T) {
	for raw, want := range map[string]storedLimit{
		`{"context_length":40960}`:                                                        {Context: 40960},
		`{"context_window":1048576,"max_output_tokens":393216}`:                           {Context: 1048576, Output: 393216},
		`{"max_context_length":"32768"}`:                                                  {Context: 32768},
		`{"capabilities":{"contextWindow":1048576,"maxOutput":384000}}`:                   {Context: 1048576, Output: 384000},
		`{"context_length":0,"top_provider":{"context_length":8192}}`:                     {Context: 8192},
		`{"context_length":-5,"context_window":1.5,"max_model_len":99999999999,"id":"x"}`: {},
	} {
		var item map[string]any
		if err := json.Unmarshal([]byte(raw), &item); err != nil {
			t.Fatal(err)
		}
		if got := fromPayload(item); got != want {
			t.Errorf("%s: got %+v, want %+v", raw, got, want)
		}
	}
}

func TestCatalogFind(t *testing.T) {
	c := catalog{Models: map[string]int{
		"glm-5-3-flash": 1048576, "claude-opus-5-5": 1000000, "deepseek-v4-1-flash": 1048576,
		"qwen3-30b-a3b-instruct-2507": 262144, "gpt-4-5": 128000, "gpt-5": 400000,
	}}
	c.index()
	for model, want := range map[string]int{
		"z-ai/GLM-5.3-Flash":                           1048576,
		"zai-glm-5-3-flash":                            1048576,
		"claude-5.5-opus":                              1000000,
		"claude-opus-5-5-high":                         1000000,
		"deepseek-v4.1-flash-1017":                     1048576,
		"logits/deepseek-v4.1-flash-abliterated-value": 1048576,
		"Qwen/Qwen3-30B-A3B-Instruct-2507-FP8":         262144,
		"gpt-5.4":                                      0, // not gpt-4.5 and not gpt-5
		"gpt-5-mini":                                   0, // a different model
		"unknown":                                      0,
		"":                                             0,
	} {
		if got, _ := c.find(model); got != want {
			t.Errorf("%q: got %d, want %d", model, got, want)
		}
	}
}

func TestResolveOrderAndPersistence(t *testing.T) {
	repo := testRepo(t)
	devStatus := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dev" {
			w.WriteHeader(devStatus)
			w.Write([]byte(`{"a":{"models":{"m-1":{"limit":{"context":1000}},"only-dev":{"limit":{"context":3000}}}},"b":{"models":{"only-dev":{"limit":{"context":3000}}}},"c":{"models":{"only-dev":{"limit":{"context":9000}}}}}`))
			return
		}
		w.Write([]byte(`{"data":[{"id":"v/m-1:free","context_length":500},{"id":"v/m-1","context_length":2000}]}`))
	}))
	defer server.Close()
	oldRouter, oldDev := openRouterURL, modelsDevURL
	openRouterURL, modelsDevURL = server.URL+"/router", server.URL+"/dev"
	defer func() { openRouterURL, modelsDevURL = oldRouter, oldDev }()

	s := New(repo)
	if got := s.Resolve("node", "m-1"); got.Context != 0 {
		t.Fatalf("an unknown size must stay unknown, got %+v", got)
	}
	devStatus = http.StatusBadGateway
	if err := s.RefreshCatalog(context.Background()); err == nil {
		t.Fatal("a failed download must be reported")
	}
	devStatus = http.StatusOK
	if err := s.RefreshCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	check := func(s *Service, model string, context int, source string) {
		t.Helper()
		if got := s.Resolve("Node", model); got.Context != context || got.Source != source {
			t.Fatalf("%s: got %+v, want %d from %s", model, got, context, source)
		}
	}
	check(s, "m-1", 2000, "catalog")
	check(s, "only-dev", 3000, "catalog")
	list := []map[string]any{{"id": "m-1", "context_length": 7000.0, "max_output_tokens": 7000.0}}
	if err := s.SaveProviderList("node", list); err != nil {
		t.Fatal(err)
	}
	check(s, "m-1", 7000, "provider")
	if got := s.Resolve("node", "m-1"); got.Output != 0 {
		t.Fatalf("an output limit that fills the window must be dropped, got %d", got.Output)
	}
	if err := s.SetManual("node", "m-1", 5000); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProviderList("node", list); err != nil {
		t.Fatal(err)
	}
	check(s, "m-1", 5000, "manual")
	check(New(repo), "m-1", 5000, "manual") // survives a restart
	check(New(repo), "only-dev", 3000, "catalog")
	if err := s.SetManual("node", "m-1", 0); err != nil {
		t.Fatal(err)
	}
	check(s, "m-1", 7000, "provider")
}
