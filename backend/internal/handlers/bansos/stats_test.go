package bansos_test

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	stats "zyrouter/backend/internal/bansos"
	"zyrouter/backend/internal/db"
)

func TestStatsCountEachVisitorRequestOnce(t *testing.T) {
	down := false
	env := newBansosEnv(t, func(w http.ResponseWriter, r *http.Request) {
		if down || strings.HasSuffix(r.Header.Get("Authorization"), "sk-first") {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":{"message":"RAHASIA upstream"}}`)
			return
		}
		answer(w, r)
	})
	if _, err := env.db.Exec(`UPDATE providerConnections SET data = replace(data, 'sk-mock', 'sk-first') WHERE id = 'conn-1'`); err != nil {
		t.Fatal(err)
	}
	in := env.bansos.BansosInput
	in.TokenBudget = 1e9
	if _, err := env.repo.UpdateBansos(env.bansos.ID, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	for range 24 {
		if code, raw := env.call(t, "POST", "/v1/chat/completions", chatBody); code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
	}
	// Not taken on, so not counted.
	if code, _ := env.call(t, "POST", "/v1/chat/completions", strings.Replace(chatBody, "free", "paid", 1)); code < 400 {
		t.Fatalf("paid model: %d", code)
	}
	down = true
	if code, _ := env.call(t, "POST", "/v1/messages", chatBody); code < 500 {
		t.Fatalf("outage: %d", code)
	}

	res, raw := env.get(t, "/bansos/"+env.bansos.ID+"/stats")
	got := fields(t, raw)
	hours := got["hours"].([]any)
	if res.StatusCode != 200 || got["requests"] != 25.0 || len(hours) != 24 || hours[23].(float64)+hours[22].(float64) != 25 {
		t.Fatalf("requests: %s", raw)
	}
	if got["success"] != 96.0 || got["successOf"] != 25.0 || got["input"] != 720.0 || got["output"] != 240.0 {
		t.Errorf("figures: %s", raw)
	}
	model := got["models"].([]any)[0].(map[string]any)
	if model["id"] != "free-model" || model["state"] != "good" || model["tokens"] != 960.0 {
		t.Errorf("model: %v", model)
	}
	if _, shown := got["people"]; shown {
		t.Error("the address of a local proxy is not a visitor")
	}
	allowed := "hours hourAt requests success successOf firstMs speed people models input output cache "
	for name := range got {
		if !strings.Contains(allowed, name+" ") {
			t.Errorf("unexpected public field %q", name)
		}
	}
	for _, secret := range []string{"127.0.0.1", "conn-", "Akun", "openai-compatible", "upstream", "cost", env.bansos.APIKeyID, bansosTestKey} {
		if strings.Contains(raw, secret) {
			t.Errorf("stats leak %q", secret)
		}
	}

	// A restart keeps the figures, deleting the bansos removes them.
	after, total, _, err := stats.NewStats(env.repo).Day(env.bansos, time.Now())
	if err != nil || len(after) == 0 || total.Requests != 25 || total.OK != 24 || total.Input != 720 {
		t.Errorf("after a restart: %+v %v", total, err)
	}
	if err := env.repo.DeleteBansos(env.bansos.ID); err != nil {
		t.Fatal(err)
	}
	key := db.BansosStatKey{BansosID: env.bansos.ID, Model: "free-model", Slot: 1e6}
	if err := env.repo.AddBansosStats(map[db.BansosStatKey]db.BansosStat{key: {Requests: 1}}, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	var left int
	env.db.QueryRow(`SELECT COUNT(*) FROM bansosStats`).Scan(&left)
	if left != 0 {
		t.Errorf("%d rows of a deleted bansos are left", left)
	}
}

func TestStatsStreamsAndVisitorsWhoLeave(t *testing.T) {
	stall := make(chan struct{})
	env := newBansosEnv(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		chunk := func(s string) { fmt.Fprintf(w, "data: %s\n\n", s); w.(http.Flusher).Flush() }
		time.Sleep(120 * time.Millisecond)
		chunk(`{"id":"1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"Halo halo halo"}}]}`)
		if strings.Contains(string(raw), "PERGI") {
			select {
			case <-stall:
			case <-r.Context().Done():
			}
			return
		}
		time.Sleep(300 * time.Millisecond)
		chunk(`{"id":"1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":60,"total_tokens":65}}`)
		chunk("[DONE]")
	})
	defer close(stall)
	in := env.bansos.BansosInput
	in.TokenBudget = 1e9
	if _, err := env.repo.UpdateBansos(env.bansos.ID, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	stream := strings.Replace(chatBody, `"max_tokens"`, `"stream":true,"max_tokens"`, 1)
	if code, _ := env.call(t, "POST", "/v1/chat/completions", stream); code != 200 {
		t.Fatal(code)
	}
	req, _ := http.NewRequest("POST", env.server.URL+"/v1/chat/completions", strings.NewReader(strings.Replace(stream, "PERTANYAAN", "PERGI", 1)))
	req.Header.Set("Authorization", "Bearer "+bansosTestKey)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Read(make([]byte, 10))
	res.Body.Close()
	time.Sleep(300 * time.Millisecond)

	env.get(t, "/bansos/"+env.bansos.ID+"/stats") // saves the counts
	_, total, err := env.repo.GetBansosStats(env.bansos.ID, time.Now())
	if err != nil || total.Requests != 1 || total.OK != 1 || total.Streams != 1 {
		t.Fatalf("a visitor who left must not count: %+v %v", total, err)
	}
	if total.FirstMs < 100 || total.FirstMs > 400 || total.GenMs < 250 || total.GenTokens != 60 {
		t.Errorf("times: %+v", total)
	}
}

func TestStatsKeepEarlierTotalsAndCountPeople(t *testing.T) {
	database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "data.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	repo := db.NewRepo(database)
	repo.SetModelAliasRecord("m", "openai", "m", nil, []string{"chat"}, 1)
	repo.SetAccountTypeModels("bansos_creator", []string{"m"})
	b, err := repo.CreateBansos(db.BansosInput{Title: "t", PublicBaseURL: "https://a.example", AccountTypeID: "bansos_creator", TokenBudget: 9}, "zy_k", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, ip := range []string{"8.8.8.8", "8.8.8.8", "2001:db8:1:2::1", "2001:db8:1:2::9"} {
		meta := fmt.Sprintf(`{"apiKeyId":%q,"clientIp":%q}`, b.APIKeyID, ip)
		if err := repo.InsertUsageHistory("p", "m", "c", "k", "/v1", 100, 10, 0, "200", 110, meta, `{"cached_tokens":40}`); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // a second start must not add them again
		_, total, people, err := stats.NewStats(repo).Day(b, time.Now())
		if err != nil || total.Input != 400 || total.Output != 40 || total.Cache != 160 || people != 2 {
			t.Fatalf("total %+v, people %d, %v", total, people, err)
		}
	}
}
