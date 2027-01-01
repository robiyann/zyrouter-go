package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"zyrouter/backend/internal/auth"
)

func TestDashboardUsesTheAPIHostForModels(t *testing.T) {
	f := newMcpFixture(t)
	session := auth.CreateSession()
	do := func(method, url, token, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader("{}"))
		req.RemoteAddr = "127.0.0.1:4000"
		req.Header.Set("X-9r-Via-Proxy", "1")
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("CF-Connecting-IP", "203.0.113.9")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, req)
		return rec
	}
	const panel, api = "https://panel.example.com", "https://api.example.com"

	rec := do("POST", panel+"/api/admin/ai-token", session, panel)
	var got struct{ Token, BaseURL string }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Token == "" || got.BaseURL != api {
		t.Fatalf("token: %d %s", rec.Code, rec.Body)
	}
	pre := do("OPTIONS", api+"/v1/chat/completions", "", panel)
	if pre.Code != http.StatusNoContent || pre.Header().Get("Access-Control-Allow-Origin") != panel {
		t.Fatalf("preflight: %d %v", pre.Code, pre.Header())
	}
	if rec = do("GET", api+"/models", got.Token, panel); rec.Code != 200 || rec.Header().Get("Access-Control-Allow-Origin") != panel {
		t.Fatalf("models: %d %s", rec.Code, rec.Body)
	}
	if rec = do("POST", api+"/v1/chat/completions", got.Token, panel); rec.Code != http.StatusBadRequest {
		t.Fatalf("an empty chat must pass the access checks: %d %s", rec.Code, rec.Body)
	}
	for _, origin := range []string{"https://evil.com", "https://panel.evil.com", "http://panel.example.com"} {
		if rec = do("POST", api+"/v1/chat/completions", got.Token, origin); rec.Code != 403 || rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: %d", origin, rec.Code)
		}
	}
	for _, path := range []string{"/api/keys", "/api/settings", "/usage/stats", "/api/admin/mcp-keys"} {
		if rec = do("GET", panel+path, got.Token, ""); rec.Code != http.StatusForbidden {
			t.Errorf("the token opens %s: %d", path, rec.Code)
		}
	}
	if rec = do("POST", panel+"/api/admin/ai-token", got.Token, panel); rec.Code != http.StatusForbidden {
		t.Errorf("the token can renew itself: %d", rec.Code)
	}
	if auth.ValidateAIToken(got.Token, time.Now().Add(auth.AITokenTTL)) {
		t.Error("the token never expires")
	}
	auth.InvalidateSession(session)
	if rec = do("GET", api+"/models", got.Token, panel); rec.Code != http.StatusUnauthorized {
		t.Errorf("after signing out: %d", rec.Code)
	}
}
