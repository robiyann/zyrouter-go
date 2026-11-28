package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"zyrouter/backend/internal/auth"
	"zyrouter/backend/internal/db"
)

func TestAdminAPIKeyIsHashedAndSealedAtRest(t *testing.T) {
	file, err := os.CreateTemp("", "admin-key-*.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	defer os.Remove(file.Name())
	database, err := db.OpenDatabase(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	repo := db.NewRepo(database)
	h := NewAdminHandler(repo)
	req := httptest.NewRequest(http.MethodPost, "/api/keys", strings.NewReader(`{"name":"production"}`))
	created := httptest.NewRecorder()
	h.HandleCreateKey(created, req)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	var response struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.ID == "" || !strings.HasPrefix(response.Key, "zy_") {
		t.Fatalf("unexpected create response: %+v", response)
	}

	var storedKey, storedHash, storedEnc, accountType string
	if err := database.QueryRow(`SELECT key, keyHash, COALESCE(encryptedKey,''), accountTypeId FROM apiKeys WHERE id = ?`, response.ID).Scan(&storedKey, &storedHash, &storedEnc, &accountType); err != nil {
		t.Fatal(err)
	}
	if storedKey == response.Key || storedHash != db.HashUserSecret(response.Key) || !strings.HasPrefix(storedEnc, "v1:") || storedEnc == response.Key || accountType != "administrator" {
		t.Fatalf("secret was not stored safely: key=%q hashSet=%t encPrefix=%t type=%q", storedKey, storedHash != "", strings.HasPrefix(storedEnc, "v1:"), accountType)
	}

	router := chi.NewRouter()
	router.Post("/api/keys/{id}/reveal", h.HandleRevealKey)
	router.Post("/api/keys/{id}/rotate", h.HandleRotateKey)

	// Unauthenticated POST & GET requests must never reveal the secret.
	unauthRec := httptest.NewRecorder()
	router.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodPost, "/api/keys/"+response.ID+"/reveal", nil))
	if unauthRec.Code != http.StatusUnauthorized || strings.Contains(unauthRec.Body.String(), response.Key) {
		t.Fatalf("unauthenticated reveal must be rejected with 401: status=%d body=%s", unauthRec.Code, unauthRec.Body.String())
	}
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/api/keys/"+response.ID+"/reveal", nil))
	if getRec.Code != http.StatusMethodNotAllowed || strings.Contains(getRec.Body.String(), response.Key) {
		t.Fatalf("GET reveal must be rejected with 405: status=%d body=%s", getRec.Code, getRec.Body.String())
	}

	// Authenticated dashboard session must succeed with no-store headers and return exact secret.
	sessionToken := auth.CreateSession()
	defer auth.InvalidateSession(sessionToken)

	// Cross-site request even with session cookie must be rejected.
	crossSiteReq := httptest.NewRequest(http.MethodPost, "/api/keys/"+response.ID+"/reveal", nil)
	crossSiteReq.AddCookie(&http.Cookie{Name: "auth_token", Value: sessionToken})
	crossSiteReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossSiteRec := httptest.NewRecorder()
	router.ServeHTTP(crossSiteRec, crossSiteReq)
	if crossSiteRec.Code != http.StatusForbidden || strings.Contains(crossSiteRec.Body.String(), response.Key) {
		t.Fatalf("cross-site reveal must be denied: status=%d body=%s", crossSiteRec.Code, crossSiteRec.Body.String())
	}

	authReq := httptest.NewRequest(http.MethodPost, "/api/keys/"+response.ID+"/reveal", nil)
	authReq.AddCookie(&http.Cookie{Name: "auth_token", Value: sessionToken})
	authRec := httptest.NewRecorder()
	router.ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusOK {
		t.Fatalf("authenticated reveal failed: status=%d body=%s", authRec.Code, authRec.Body.String())
	}
	if !strings.Contains(authRec.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("expected no-store Cache-Control header, got %q", authRec.Header().Get("Cache-Control"))
	}
	var revealed struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(authRec.Body.Bytes(), &revealed); err != nil || revealed.Key != response.Key {
		t.Fatalf("unexpected revealed secret: got=%q want=%q err=%v", revealed.Key, response.Key, err)
	}

	// Rotation must replace hash + encrypted secret and invalidate the old key.
	rotateReq := httptest.NewRequest(http.MethodPost, "/api/keys/"+response.ID+"/rotate", nil)
	rotateReq.AddCookie(&http.Cookie{Name: "auth_token", Value: sessionToken})
	rotateRec := httptest.NewRecorder()
	router.ServeHTTP(rotateRec, rotateReq)
	if rotateRec.Code != http.StatusOK {
		t.Fatalf("rotate failed: status=%d body=%s", rotateRec.Code, rotateRec.Body.String())
	}
	var rotated struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(rotateRec.Body.Bytes(), &rotated); err != nil || rotated.Key == "" || rotated.Key == response.Key {
		t.Fatalf("expected new rotated key, got %+v err=%v", rotated, err)
	}
	if oldFound, err := repo.GetApiKeyByKey(response.Key); err != nil || oldFound != nil {
		t.Fatalf("old key must no longer authenticate after rotation: found=%v err=%v", oldFound != nil, err)
	}
	if newFound, err := repo.GetApiKeyByKey(rotated.Key); err != nil || newFound == nil || newFound.ID != response.ID {
		t.Fatalf("rotated key must authenticate: found=%v err=%v", newFound, err)
	}

	// Tampered ciphertext must fail AES-GCM authentication.
	if _, err := database.Exec(`UPDATE apiKeys SET encryptedKey = 'v1:AAAA' WHERE id = ?`, response.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.RevealApiKeySecret(response.ID); err == nil {
		t.Fatalf("expected tampered encryptedKey to fail decryption")
	}

	if err := h.repo.SetModelAliasRecord("fast-gemini", "google", "gemini-2.5-pro", nil, []string{"chat"}, 1); err != nil {
		t.Fatal(err)
	}
	aliases := httptest.NewRecorder()
	h.HandleGetModelAliases(aliases, httptest.NewRequest(http.MethodGet, "/api/model-aliases", nil))
	if aliases.Code != http.StatusOK || !strings.Contains(aliases.Body.String(), `"alias":"fast-gemini"`) {
		t.Fatalf("structured alias listing failed: status=%d body=%s", aliases.Code, aliases.Body.String())
	}
}

func TestModelPolicyPreviewUsesPublishedAliases(t *testing.T) {
	file, err := os.CreateTemp("", "admin-policy-*.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	defer os.Remove(file.Name())
	database, err := db.OpenDatabase(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	repo := db.NewRepo(database)
	if err := repo.SetModelAliasRecord("fast-gemini", "google", "gemini-2.5-pro", nil, nil, 1); err != nil {
		t.Fatal(err)
	}
	h := NewAdminHandler(repo)
	req := httptest.NewRequest(http.MethodPost, "/api/admin/model-policy/preview", strings.NewReader(`{"models":["fast-gemini"],"restrictions":{"allowedModels":["fast-gemini"],"allowedProviders":["google"]}}`))
	rec := httptest.NewRecorder()
	h.HandlePreviewModelPolicy(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"allowed":true`) {
		t.Fatalf("unexpected policy preview: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSecuritySummaryIsAggregateOnly(t *testing.T) {
	file, err := os.CreateTemp("", "admin-security-*.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	defer os.Remove(file.Name())
	database, err := db.OpenDatabase(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	h := NewAdminHandler(db.NewRepo(database))
	rec := httptest.NewRecorder()
	h.HandleSecuritySummary(rec, httptest.NewRequest(http.MethodGet, "/api/admin/security/summary", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"legacyGatewayPlaintext":0`) || strings.Contains(rec.Body.String(), "keyHash") {
		t.Fatalf("unexpected or sensitive security summary: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAdminAPIKeySupportsAccountTypeID(t *testing.T) {
	file, err := os.CreateTemp("", "admin-key-type-*.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	defer os.Remove(file.Name())
	database, err := db.OpenDatabase(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	h := NewAdminHandler(db.NewRepo(database))
	req := httptest.NewRequest(http.MethodPost, "/api/keys", strings.NewReader(`{"name":"user-key","accountTypeId":"user"}`))
	created := httptest.NewRecorder()
	h.HandleCreateKey(created, req)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	var response struct {
		ID            string `json:"id"`
		Key           string `json:"key"`
		AccountTypeID string `json:"accountTypeId"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.AccountTypeID != "user" {
		t.Fatalf("expected accountTypeId 'user', got %q", response.AccountTypeID)
	}

	var storedType string
	if err := database.QueryRow(`SELECT accountTypeId FROM apiKeys WHERE id = ?`, response.ID).Scan(&storedType); err != nil {
		t.Fatal(err)
	}
	if storedType != "user" {
		t.Fatalf("expected stored accountTypeId 'user', got %q", storedType)
	}

	// Update accountTypeId
	updateReq := httptest.NewRequest(http.MethodPut, "/api/keys/"+response.ID, strings.NewReader(`{"accountTypeId":"paid_user"}`))
	chiCtx := chi.NewRouteContext()
	chiCtx.URLParams.Add("id", response.ID)
	updateReq = updateReq.WithContext(context.WithValue(updateReq.Context(), chi.RouteCtxKey, chiCtx))
	updated := httptest.NewRecorder()
	h.HandleUpdateKey(updated, updateReq)
	if updated.Code != http.StatusOK {
		t.Fatalf("update status=%d body=%s", updated.Code, updated.Body.String())
	}

	if err := database.QueryRow(`SELECT accountTypeId FROM apiKeys WHERE id = ?`, response.ID).Scan(&storedType); err != nil {
		t.Fatal(err)
	}
	if storedType != "paid_user" {
		t.Fatalf("expected updated stored accountTypeId 'paid_user', got %q", storedType)
	}
}

func TestAdminKeyListPagination(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	database := repo.RawDB()
	if _, err := database.Exec(`INSERT INTO apiKeys (id, key, keyHash, name, isActive, createdAt, accountTypeId) VALUES ('key-user', 'zy_1234567', ?, 'User tier key', 1, '2026-09-08T02:00:00Z', 'user'), ('key-admin', 'zy_7654321', ?, 'Admin key', 1, '2026-09-08T01:00:00Z', 'administrator')`, db.HashUserSecret("zy_1234567"), db.HashUserSecret("zy_7654321")); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	h := NewAdminHandler(repo)
	h.HandleGetKeys(rec, httptest.NewRequest(http.MethodGet, "/api/keys?page=1&pageSize=1", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"total":2`) || !strings.Contains(rec.Body.String(), `"accountTypeId":"user"`) {
		t.Fatalf("key pagination failed: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func setupAdminTestDB(t *testing.T) (*db.Repo, func()) {
	file, err := os.CreateTemp("", "admin-test-*.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	database, err := db.OpenDatabase(file.Name())
	if err != nil {
		os.Remove(file.Name())
		t.Fatal(err)
	}
	repo := db.NewRepo(database)
	cleanup := func() {
		database.Close()
		os.Remove(file.Name())
	}
	return repo, cleanup
}

func TestHandleTestModelAlias(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	if err := repo.SetModelAliasRecord("test-alias", "google", "gemini-2.5-pro", nil, nil, 1); err != nil {
		t.Fatal(err)
	}
	h := NewAdminHandler(repo)

	testReq := httptest.NewRequest(http.MethodPost, "/api/model-aliases/test-alias/test", nil)
	chiCtx := chi.NewRouteContext()
	chiCtx.URLParams.Add("alias", "test-alias")
	testReq = testReq.WithContext(context.WithValue(testReq.Context(), chi.RouteCtxKey, chiCtx))
	rec := httptest.NewRecorder()
	h.HandleTestModelAlias(rec, testReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("test alias status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"resolved":true`) || !strings.Contains(rec.Body.String(), `"google"`) {
		t.Fatalf("unexpected alias test body: %s", rec.Body.String())
	}
}

func TestHandleFetchProviderConnectionModels_IncludesCatalog(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()

	h := NewAdminHandler(repo)

	req := httptest.NewRequest(http.MethodGet, "/api/providers/gemini/models", nil)
	chiCtx := chi.NewRouteContext()
	chiCtx.URLParams.Add("id", "gemini")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, chiCtx))
	rec := httptest.NewRecorder()

	h.HandleFetchProviderConnectionModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Provider  string           `json:"provider"`
		Models    []map[string]any `json:"models"`
		Inventory map[string]any   `json:"inventory"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("failed to decode: %v", err)
	}
	if len(payload.Models) == 0 {
		t.Fatalf("expected models from catalog, got 0")
	}
	if payload.Inventory == nil {
		t.Fatalf("expected model source inventory metadata: %s", rec.Body.String())
	}
	found := false
	for _, m := range payload.Models {
		if id, _ := m["id"].(string); strings.Contains(id, "gemini") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected gemini model in models list: %s", rec.Body.String())
	}
}

func TestHandleFetchProviderConnectionModels_FreePiUsesLocalCatalog(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()

	h := NewAdminHandler(repo)

	req := httptest.NewRequest(http.MethodGet, "/api/providers/freepi/models", nil)
	chiCtx := chi.NewRouteContext()
	chiCtx.URLParams.Add("id", "freepi")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, chiCtx))
	rec := httptest.NewRecorder()

	h.HandleFetchProviderConnectionModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Provider  string           `json:"provider"`
		Models    []map[string]any `json:"models"`
		Inventory map[string]any   `json:"inventory"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("failed to decode: %v", err)
	}
	if payload.Inventory["liveFetchAttempted"] != false {
		t.Fatalf("expected liveFetchAttempted=false for freepi, got %#v", payload.Inventory["liveFetchAttempted"])
	}
	if len(payload.Models) != 10 {
		t.Fatalf("expected 10 freepi catalog models, got %d", len(payload.Models))
	}
}

func TestHandleTestProviderModel_Validation(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()

	h := NewAdminHandler(repo)

	// Missing model should return 400
	req := httptest.NewRequest(http.MethodPost, "/api/providers/gemini/test-model", strings.NewReader(`{"model":""}`))
	chiCtx := chi.NewRouteContext()
	chiCtx.URLParams.Add("id", "gemini")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, chiCtx))
	rec := httptest.NewRecorder()

	h.HandleTestProviderModel(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty model, got %d", rec.Code)
	}
}

func TestHandleSetModelAliasRejectsCaseInsensitiveCollision(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	if err := repo.SetModelAliasRecord("Fast-Gemini", "gemini", "gemini-2.5-pro", nil, nil, 1); err != nil {
		t.Fatal(err)
	}

	h := NewAdminHandler(repo)
	req := httptest.NewRequest(http.MethodPost, "/api/model-aliases", strings.NewReader(`{"alias":"fast-gemini","target":"openai/gpt-4o","provider":"openai","upstreamModel":"gpt-4o"}`))
	rec := httptest.NewRecorder()
	h.HandleSetModelAlias(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "model_alias_conflict") {
		t.Fatalf("expected case-insensitive alias collision, status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHandleSetModelAliasCreatesCompositeAtomically(t *testing.T) {
	repo, cleanup := setupAdminTestDB(t)
	defer cleanup()
	h := NewAdminHandler(repo)
	req := httptest.NewRequest(http.MethodPost, "/api/model-aliases", strings.NewReader(`{"alias":"unified-chat","kind":"composite","comboName":"unified-route","strategy":"round-robin","members":["openai/gpt-4o","anthropic/claude-sonnet"]}`))
	rec := httptest.NewRecorder()
	h.HandleSetModelAlias(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("composite create status=%d body=%s", rec.Code, rec.Body.String())
	}
	target, err := repo.GetModelAlias("unified-chat")
	if err != nil || target != "combo:unified-route" {
		t.Fatalf("composite alias target mismatch: target=%q err=%v", target, err)
	}
	combo, err := repo.GetComboByName("unified-route")
	if err != nil || combo == nil || !strings.Contains(combo.Models, "openai/gpt-4o") {
		t.Fatalf("composite combo was not persisted atomically: combo=%+v err=%v", combo, err)
	}
}
