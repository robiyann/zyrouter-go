package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/auth"
	"zyrouter/backend/internal/db"
)

func TestBanAnAddressFromTheDashboard(t *testing.T) {
	f := newMcpFixture(t)
	if err := f.repo.SetModelAlias("m", "openai/gpt-4o"); err != nil {
		t.Fatal(err)
	}
	if err := f.repo.SetAccountTypeModels("bansos_creator", []string{"m"}); err != nil {
		t.Fatal(err)
	}
	const secret = "zy_ban-test-key-0123456789"
	b, err := f.repo.CreateBansos(db.BansosInput{Title: "t", PublicBaseURL: "https://api.example.com", AccountTypeID: "bansos_creator", TokenBudget: 1e6}, secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, ip := range []string{"198.51.100.7", "198.51.100.7", "2001:db8::1", "2001:db8::2", "127.0.0.1"} {
		if _, err := f.repo.RawDB().Exec(`INSERT INTO usageHistory (timestamp, provider, model, promptTokens, completionTokens, status, meta) VALUES (?, 'p', 'm', 10, 5, '200', json_object('apiKeyId', ?, 'clientIp', ?))`,
			time.Now().UTC().Format(time.RFC3339Nano), b.APIKeyID, ip); err != nil {
			t.Fatal(err)
		}
	}
	// req_a failed on two accounts; req_b failed once and then worked.
	for _, id := range []string{"req_a-err-1", "req_a-err-2", "req_b-err-1"} {
		if err := f.repo.InsertRequestDetail(id, "p", "m", "c", "error", `{"client":{"ip":"198.51.100.7","apiKeyId":"`+b.APIKeyID+`"}}`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.repo.RawDB().Exec(`UPDATE usageHistory SET meta = json_set(meta, '$.requestId', 'req_b') WHERE id = (SELECT MIN(id) FROM usageHistory)`); err != nil {
		t.Fatal(err)
	}
	session := auth.CreateSession()
	router := f.router
	do := func(method, path, token, ip, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = ip + ":4000"
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	admin := func(method, path, body string) *httptest.ResponseRecorder {
		return do(method, path, session, "203.0.113.9", body)
	}
	visit := func() int { return do("GET", "/v1/models", secret, "198.51.100.7", "").Code }

	var got struct {
		Visitors []struct {
			IP               string
			Requests, Tokens int
			Refused          int
			Failed, Attempts int
		}
		Bans []db.BansosBan
	}
	list := func() {
		t.Helper()
		got.Visitors, got.Bans = nil, nil
		rec := admin("GET", "/api/admin/bansos-visitors", "")
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	list()
	if len(got.Visitors) != 2 || got.Visitors[0].Requests != 2 || got.Visitors[0].Tokens != 30 || got.Visitors[1].Requests != 2 {
		t.Fatalf("an IPv6 /64 counts as one and local addresses are left out: %+v", got.Visitors)
	}
	if v := got.Visitors[0]; v.IP != "198.51.100.7" || v.Failed != 1 || v.Attempts != 2 {
		t.Fatalf("a request counts once, and only when no account answered: %+v", v)
	}
	if visit() != 200 {
		t.Fatal("the visitor is refused before the ban")
	}
	if rec := admin("POST", "/api/admin/bansos-bans", `{"ip":" 198.51.100.7 ","hours":24,"reason":"spam"}`); rec.Code != 200 {
		t.Fatalf("ban: %d %s", rec.Code, rec.Body)
	}
	if visit() != http.StatusForbidden {
		t.Fatal("the ban does not work at once")
	}
	list()
	if len(got.Bans) != 1 || got.Bans[0].Reason != "spam" || got.Bans[0].ExpiresAt == "" || got.Visitors[0].Refused != 1 {
		t.Fatalf("after the ban: %+v", got)
	}
	// A restart keeps the ban.
	router = chi.NewRouter()
	SetupServerRouter(router, f.repo, nil)
	if visit() != http.StatusForbidden {
		t.Fatal("the ban is gone after a restart")
	}
	if rec := admin("DELETE", "/api/admin/bansos-bans?ip=198.51.100.7", ""); rec.Code != 200 || visit() != 200 {
		t.Fatalf("unban: %d, visitor %d", rec.Code, visit())
	}
	if rec := admin("DELETE", "/api/admin/bansos-bans?ip=198.51.100.7", ""); rec.Code != 404 {
		t.Errorf("unban twice: %d", rec.Code)
	}
	for _, body := range []string{`{"ip":"nope"}`, `{"ip":"127.0.0.1"}`, `{"ip":"10.0.0.1"}`, `{"ip":""}`, `{"ip":"198.51.100.7","hours":-1}`} {
		if rec := admin("POST", "/api/admin/bansos-bans", body); rec.Code != 400 {
			t.Errorf("%s: %d", body, rec.Code)
		}
	}
}
