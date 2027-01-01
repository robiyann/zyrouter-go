package bansos_test

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"zyrouter/backend/internal/db"
)

func (e *bansosEnv) get(t *testing.T, path string, headers ...string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", e.server.URL+path, nil)
	req.Header.Set("Accept-Encoding", "identity")
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res, string(raw)
}

func fields(t *testing.T, raw string) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return out
}

func TestPublicPageIsOneFileForEveryBansos(t *testing.T) {
	env := newBansosEnv(t, answer)
	in := env.bansos.BansosInput
	in.Title = "Bansos <script>alert(1)</script>"
	other, err := env.repo.CreateBansos(in, "zy_another_public_key", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	res, first := env.get(t, "/bansos/"+env.bansos.ID)
	_, second := env.get(t, "/bansos/"+other.ID)
	if res.StatusCode != 200 || first != second || strings.Contains(first, "alert(1)") {
		t.Fatal("every bansos must share the same page, without its own values inside")
	}
	for header, want := range map[string]string{
		"X-Frame-Options": "DENY", "X-Robots-Tag": "noindex", "Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff",
	} {
		if got := res.Header.Get(header); got != want {
			t.Errorf("%s: got %q", header, got)
		}
	}
	if policy := res.Header.Get("Content-Security-Policy"); !strings.Contains(policy, "script-src 'self'") || strings.Contains(policy, "unsafe") {
		t.Errorf("weak CSP: %s", policy)
	}
	if again, body := env.get(t, "/bansos/"+other.ID, "If-None-Match", res.Header.Get("ETag")); again.StatusCode != 304 || body != "" {
		t.Errorf("an unchanged page must answer 304, got %d", again.StatusCode)
	}

	size := 0
	assets := regexp.MustCompile(`/bansos/_/[\w.-]+`).FindAllString(first, -1)
	if len(assets) != 5 {
		t.Fatalf("expected two icons, one stylesheet, and two scripts, got %v", assets)
	}
	for _, path := range append(assets, "/bansos/"+other.ID) {
		res, body := env.get(t, path, "Accept-Encoding", "gzip")
		// A PNG is compressed already, so gzip may not help.
		if zipped := res.Header.Get("Content-Encoding") == "gzip"; res.StatusCode != 200 || !zipped && !strings.HasSuffix(path, ".png") {
			t.Fatalf("%s: %d %q", path, res.StatusCode, res.Header.Get("Content-Encoding"))
		}
		if strings.Contains(path, "/_/") && !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
			t.Errorf("%s must be cached", path)
		}
		size += len(body)
	}
	if size > 60<<10 {
		t.Errorf("the page weighs %d bytes, more than 60 KB", size)
	}
	t.Logf("page: %d bytes compressed", size)

	for _, id := range []string{"abcdefghjk", "nope", "../x"} {
		if res, _ := env.get(t, "/bansos/"+id); res.StatusCode != 404 {
			t.Errorf("%s: got %d", id, res.StatusCode)
		}
	}
	if res, _ := env.get(t, "/bansos/abcdefghjk/data"); res.StatusCode != 404 {
		t.Errorf("unknown data: got %d", res.StatusCode)
	}
}

func TestPublicDataShowsOnlyWhatVisitorsNeed(t *testing.T) {
	env := newBansosEnv(t, answer)
	path := "/bansos/" + env.bansos.ID
	in := env.bansos.BansosInput
	in.TokenBudget = 1000
	update := func() {
		t.Helper()
		if _, err := env.repo.UpdateBansos(env.bansos.ID, in, time.Now()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2100 * time.Millisecond) // the shared payload lives two seconds
	}
	update()
	for range 7 {
		env.call(t, "POST", "/v1/chat/completions", chatBody)
	}
	_, raw := env.get(t, path+"/data")
	data := fields(t, raw)
	allowed := "title message status budget expiresAt key baseUrl models live "
	for name := range data {
		if !strings.Contains(allowed, name+" ") {
			t.Errorf("unexpected public field %q", name)
		}
	}
	live := data["live"].(map[string]any)
	if data["key"] != bansosTestKey || data["baseUrl"] != "https://linkweb.com" || live["used"] != 280.0 || len(live["recent"].([]any)) != 6 {
		t.Fatalf("unexpected data: %s", raw)
	}
	for _, secret := range []string{"Akun Rahasia", "conn-1", "upstream-secret", "openai-compatible", "127.0.0.1", "RAHASIA", "paid-model", env.bansos.APIKeyID} {
		if strings.Contains(raw, secret) {
			t.Errorf("public data leaks %q", secret)
		}
	}
	res, _ := env.get(t, path+"/live", "Accept-Encoding", "gzip")
	if res.ContentLength > 600 {
		t.Errorf("a poll costs %d bytes", res.ContentLength)
	}
	_, rawLive := env.get(t, path+"/live")
	if fields(t, rawLive)["rev"] != live["rev"] || strings.Contains(rawLive, bansosTestKey) {
		t.Errorf("unexpected live payload: %s", rawLive)
	}

	in.IsPaused = true
	update()
	_, raw = env.get(t, path+"/data")
	if closed := fields(t, raw); closed["status"] != db.BansosPaused || strings.Contains(raw, bansosTestKey) || closed["models"] != nil {
		t.Errorf("a paused bansos must hide its key: %s", raw)
	}
	_, rawLive = env.get(t, path+"/live")
	if fields(t, rawLive)["rev"] == live["rev"] {
		t.Error("open pages must notice the pause")
	}
	if err := env.repo.DeleteBansos(env.bansos.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2100 * time.Millisecond)
	if res, _ := env.get(t, path+"/live"); res.StatusCode != 404 {
		t.Errorf("deleted: got %d", res.StatusCode)
	}
}

func TestManyVisitorsShareOneAnswer(t *testing.T) {
	env := newBansosEnv(t, answer)
	path := "/bansos/" + env.bansos.ID + "/live"
	bodies := make([]string, 200)
	var wg sync.WaitGroup
	start := time.Now()
	for i := range bodies {
		wg.Go(func() {
			res, err := http.Get(env.server.URL + path)
			if err != nil {
				return
			}
			defer res.Body.Close()
			raw, _ := io.ReadAll(res.Body)
			bodies[i] = string(raw)
		})
	}
	wg.Wait()
	if time.Since(start) > 1500*time.Millisecond {
		t.Skip("machine too slow to stay inside one cache window")
	}
	for i, b := range bodies {
		if b == "" || b != bodies[0] {
			t.Fatalf("visitor %d got a different answer: %q", i, b)
		}
	}
}
