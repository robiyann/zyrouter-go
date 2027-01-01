package bansos_test

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlers"
)

const bansosTestKey = "zy_public_bansos_flow_key"

type bansosEnv struct {
	db     *sql.DB
	repo   *db.Repo
	server *httptest.Server
	bansos *db.Bansos
}

// newBansosEnv runs the real router with real key checks in front of a mock upstream.
func newBansosEnv(t *testing.T, upstream http.HandlerFunc) *bansosEnv {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	database, err := db.OpenDatabase(filepath.Join(dir, "data.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	mock := httptest.NewServer(upstream)
	repo := db.NewRepo(database)
	for i := range 2 {
		data, _ := json.Marshal(map[string]any{"apiKey": "sk-mock", "baseUrl": mock.URL, "providerSpecificData": map[string]any{"baseUrl": mock.URL}})
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
			VALUES (?, 'openai-compatible-mock', 'apikey', ?, ?, 1, ?, 'x', 'x')`, fmt.Sprintf("conn-%d", i+1), fmt.Sprintf("Akun Rahasia %d", i+1), i+1, string(data)); err != nil {
			t.Fatal(err)
		}
	}
	for _, alias := range []string{"free-model", "paid-model"} {
		if err := repo.SetModelAliasRecord(alias, "openai-compatible-mock", "upstream-secret-model", nil, []string{"chat"}, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.SetAccountTypeModels("bansos_creator", []string{"free-model"}); err != nil {
		t.Fatal(err)
	}
	b, err := repo.CreateBansos(db.BansosInput{
		Title: "Akhir Tahun", Message: "Gratis", PublicBaseURL: "https://linkweb.com",
		AccountTypeID: "bansos_creator", TokenBudget: 100,
	}, bansosTestKey, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	handlers.SetupServerRouter(r, repo, handlers.NewTokenSaverConfig(false, false, false))
	server := httptest.NewServer(r)
	t.Cleanup(func() { server.Close(); mock.Close(); database.Close() })
	return &bansosEnv{db: database, repo: repo, server: server, bansos: b}
}

func (e *bansosEnv) call(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, e.server.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+bansosTestKey)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

func (e *bansosEnv) used(t *testing.T) int64 {
	t.Helper()
	c, err := e.repo.GetKeyCounter(e.bansos.APIKeyID)
	if err != nil || c == nil {
		t.Fatalf("no counter: %v", err)
	}
	return c.TotalTokens
}

func answer(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"id":"1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"JAWABAN-RAHASIA"},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":10,"total_tokens":40}}`)
}

const chatBody = `{"model":"free-model","max_tokens":50,"messages":[{"role":"user","content":"PERTANYAAN-RAHASIA"}]}`

var inferenceRoutes = map[string]string{
	"/v1/chat/completions": chatBody,
	"/v1/messages":         chatBody,
	"/v1/responses":        `{"model":"free-model","input":"PERTANYAAN-RAHASIA"}`,
}

func TestBansosKeyLimitsOnEveryRoute(t *testing.T) {
	env := newBansosEnv(t, answer)
	var want int64
	for path, body := range inferenceRoutes {
		if code, res := env.call(t, "POST", path, body); code != 200 {
			t.Fatalf("%s: expected 200, got %d %s", path, code, res)
		}
		if want += 40; env.used(t) != want {
			t.Fatalf("%s: expected %d tokens used, got %d", path, want, env.used(t))
		}
	}
	check := func(state, code string) {
		t.Helper()
		for path, body := range inferenceRoutes {
			status, res := env.call(t, "POST", path, body)
			if status != 403 || !strings.Contains(res, `"code":"`+code+`"`) {
				t.Errorf("%s on %s: got %d %s", state, path, status, res)
			}
			if path == "/v1/messages" && !strings.HasPrefix(res, `{"error":{"code":"`) {
				t.Errorf("%s: messages must use the Anthropic error shape: %s", state, res)
			}
		}
	}
	check("exhausted", "budget_exhausted")

	in := env.bansos.BansosInput
	in.TokenBudget, in.IsPaused = 10_000, true
	if _, err := env.repo.UpdateBansos(env.bansos.ID, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	check("paused", "key_paused")

	in.IsPaused, in.ExpiresAt = false, time.Now().Add(-time.Minute).Format(time.RFC3339)
	if _, err := env.repo.UpdateBansos(env.bansos.ID, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	check("expired", "key_expired")

	in.ExpiresAt = ""
	if _, err := env.repo.UpdateBansos(env.bansos.ID, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	if code, res := env.call(t, "POST", "/v1/chat/completions", chatBody); code != 200 {
		t.Fatalf("a topped-up bansos must work again with the same key: %d %s", code, res)
	}
}

func TestBansosKeyStaysInsideItsAccess(t *testing.T) {
	env := newBansosEnv(t, answer)
	if code, _ := env.call(t, "POST", "/v1/chat/completions", strings.Replace(chatBody, "free-model", "paid-model", 1)); code != 403 {
		t.Fatalf("model outside the account type: got %d", code)
	}
	for _, path := range []string{"/api/keys", "/api/settings", "/api/admin/account-types", "/api/usage/history", "/api/providers"} {
		if code, _ := env.call(t, "GET", path, ""); code != 403 {
			t.Errorf("%s must be closed to a bansos key, got %d", path, code)
		}
	}
	if code, res := env.call(t, "GET", "/v1/models", ""); code != 200 || !strings.Contains(res, "free-model") || strings.Contains(res, "paid-model") {
		t.Fatalf("unexpected model list: %d %s", code, res)
	}
}

func TestBansosNeverStoresChatContent(t *testing.T) {
	fail := false
	env := newBansosEnv(t, func(w http.ResponseWriter, r *http.Request) {
		if fail {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"cannot process PERTANYAAN-RAHASIA"}}`)
			return
		}
		answer(w, r)
	})
	env.call(t, "POST", "/v1/chat/completions", chatBody)
	fail = true
	before := env.used(t)
	env.call(t, "POST", "/v1/chat/completions", chatBody)
	if env.used(t) != before {
		t.Fatal("a request that failed before any output must not use budget")
	}
	rows, err := env.db.Query(`SELECT data FROM requestDetails UNION ALL SELECT meta FROM usageHistory`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var data string
		rows.Scan(&data)
		count++
		if strings.Contains(data, "RAHASIA\"") || strings.Contains(data, "TANYAAN-RAHASIA") || strings.Contains(data, "JAWABAN") {
			t.Errorf("chat content was stored: %s", data)
		}
	}
	if count < 2 {
		t.Fatalf("expected both requests to be logged, got %d rows", count)
	}
	var finished, failed int
	_ = env.db.QueryRow(`SELECT COUNT(*) FILTER (WHERE status = '200'), COUNT(*) FILTER (WHERE status = 'error') FROM requestDetails`).Scan(&finished, &failed)
	if finished != 0 || failed == 0 {
		t.Errorf("details: %d finished, %d failed; only failures are worth a row", finished, failed)
	}
}

func TestInterruptedStreamUsesBudget(t *testing.T) {
	stop := make(chan struct{})
	env := newBansosEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for range 20 {
			fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", strings.Repeat("kata ", 80))
			w.(http.Flusher).Flush()
		}
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	})
	defer close(stop)
	req, _ := http.NewRequest("POST", env.server.URL+"/v1/chat/completions", strings.NewReader(strings.Replace(chatBody, `"max_tokens":50`, `"stream":true`, 1)))
	req.Header.Set("Authorization", "Bearer "+bansosTestKey)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(res.Body)
	for read := 0; read < 8000 && scanner.Scan(); read += len(scanner.Bytes()) {
	}
	res.Body.Close()

	deadline := time.Now().Add(5 * time.Second)
	for env.used(t) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if used := env.used(t); used < 1500 {
		t.Fatalf("the full streamed output must count, got %d tokens", used)
	}
	var status string
	if err := env.db.QueryRow(`SELECT status FROM usageHistory ORDER BY id DESC LIMIT 1`).Scan(&status); err != nil || status != "499" {
		t.Fatalf("expected one 499 row, got %q %v", status, err)
	}
	if code, res := env.call(t, "POST", "/v1/chat/completions", chatBody); code != 403 {
		t.Fatalf("budget must be exhausted now: %d %s", code, res)
	}
}

func TestBansosLimitsEachVisitor(t *testing.T) {
	env := newBansosEnv(t, answer)
	in := env.bansos.BansosInput
	in.IPPerMinute, in.IPConcurrent, in.TokenBudget = 2, 1, 0
	in.ExpiresAt = time.Now().Add(time.Hour).Format(time.RFC3339)
	saved, err := env.repo.UpdateBansos(env.bansos.ID, in, time.Now())
	if err != nil || saved.IPPerMinute != 2 || saved.IPConcurrent != 1 {
		t.Fatalf("limits not saved: %+v %v", saved, err)
	}
	post := func(path, ip string, body io.Reader, headers ...string) (int, string) {
		req, _ := http.NewRequest("POST", env.server.URL+path, body)
		req.Header.Set("Authorization", "Bearer "+bansosTestKey)
		req.Header.Set("X-9r-Via-Proxy", "1")
		req.Header.Set("X-Real-IP", ip)
		for i := 0; i < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}
	for range 2 {
		if code, res := post("/v1/chat/completions", "1.1.1.1", strings.NewReader(chatBody)); code != 200 {
			t.Fatalf("inside the limit: %d %s", code, res)
		}
	}
	if code, res := post("/v1/messages", "1.1.1.1", strings.NewReader(chatBody)); code != 429 || !strings.Contains(res, `"type":"error"`) {
		t.Errorf("over the limit: %d %s", code, res)
	}
	// The body is not valid gzip: an answer of 400 would mean it was read.
	if code, _ := post("/v1/chat/completions", "1.1.1.1", strings.NewReader("not gzip"), "Content-Encoding", "gzip"); code != 429 {
		t.Errorf("gzip over the limit: %d, want 429 before the body is read", code)
	}
	if code, _ := post("/v1/chat/completions", "2.2.2.2", strings.NewReader(chatBody)); code != 200 {
		t.Errorf("another visitor: %d", code)
	}
}
