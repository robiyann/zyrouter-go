package handlers

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/db"
)

// Everything a published bansos key, or a visitor without a key, may reach.
// Any other route must answer 401 or 403, so a new admin route that is missing
// from the access rules fails here.
func TestOnlyPublicRoutesAreReachableWithABansosKey(t *testing.T) {
	inference := map[string]bool{
		"/models": true, "/models/info": true, "/models/{kind}": true,
		"/chat/completions": true, "/responses": true, "/messages": true,
		"/messages/count_tokens": true, "/systemone": true, "/api/chat": true,
	}
	open := map[string]bool{
		"/health": true, "/api/hello": true, "/api/auth/login": true,
		"/api/auth/logout": true, "/api/auth/status": true,
		"/mcp":             true, // has its own keys, see mcp_test.go
		"/bansos/_/{file}": true, "/bansos/{id}": true, "/bansos/{id}/data": true, "/bansos/{id}/live": true, "/bansos/{id}/stats": true,
	}

	database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	repo := db.NewRepo(database)
	if err := repo.SetModelAlias("public-model", "openai/gpt-4o"); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetAccountTypeModels("bansos_creator", []string{"public-model"}); err != nil {
		t.Fatal(err)
	}
	const secret = "zy_test-bansos-key-0123456789"
	if _, err := repo.CreateBansos(db.BansosInput{
		Title: "t", PublicBaseURL: "https://api.example.com", AccountTypeID: "bansos_creator",
		TokenBudget: 1000, ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	}, secret, time.Now()); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	SetupServerRouter(router, repo, nil)

	checked := 0
	err = chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if open[route] || inference[strings.TrimPrefix(route, "/v1")] {
			return nil
		}
		path := strings.NewReplacer("{", "", "}", "").Replace(route)
		for _, token := range []string{"", secret} {
			req := httptest.NewRequest(method, path, strings.NewReader("{}"))
			req.RemoteAddr = "203.0.113.9:4000"
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			want := http.StatusUnauthorized
			if token != "" {
				want = http.StatusForbidden
			}
			if rec.Code != want {
				t.Errorf("%s %s with key=%v returned %d, want %d", method, route, token != "", rec.Code, want)
			}
		}
		checked++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 90 {
		t.Fatalf("only %d admin routes were checked", checked)
	}
}
