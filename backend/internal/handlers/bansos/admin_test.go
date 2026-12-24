package bansos_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlers/admin"
	"zyrouter/backend/internal/models"
)

// adminCall runs an admin handler past the login check, which has its own tests.
func adminCall(h http.HandlerFunc, id, body string) (int, string) {
	req := httptest.NewRequest("POST", "/", strings.NewReader(body))
	route := chi.NewRouteContext()
	route.URLParams.Add("id", id)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, route))
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec.Code, rec.Body.String()
}

func TestAdminBansosLifecycle(t *testing.T) {
	env := newBansosEnv(t, answer)
	h := admin.NewAdminHandler(env.repo)
	valid := `{"title":"Baru","publicBaseUrl":"https://linkweb.com/v1/","accountTypeId":"bansos_creator","tokenBudget":10000000000}`
	code, raw := adminCall(h.HandleCreateBansos, "", valid)
	if code != 201 || strings.Contains(raw, "zy_") {
		t.Fatalf("create: %d %s", code, raw)
	}
	var made db.Bansos
	json.Unmarshal([]byte(raw), &made)
	if made.PublicBaseURL != "https://linkweb.com" || made.Status != db.BansosActive {
		t.Fatalf("unexpected bansos: %+v", made)
	}
	if code, raw = adminCall(h.HandleCreateBansos, "", strings.Replace(valid, "10000000000", "0", 1)); code != 400 {
		t.Fatalf("no budget and no end time: %d %s", code, raw)
	}
	before, _, _ := env.repo.RevealApiKeySecret(made.APIKeyID)
	if code, raw = adminCall(h.HandleRotateBansosKey, made.ID, ""); code != 200 {
		t.Fatalf("rotate: %d %s", code, raw)
	}
	if after, _, _ := env.repo.RevealApiKeySecret(made.APIKeyID); after == before || after == "" {
		t.Fatal("rotation must replace the key")
	}
	if code, _ = adminCall(h.HandleUpdateKey, made.APIKeyID, `{"accountTypeId":"administrator"}`); code != 409 {
		t.Fatalf("key route must not change a bansos key, got %d", code)
	}
	if code, _ = adminCall(h.HandleDeleteKey, made.APIKeyID, ""); code != 409 {
		t.Fatalf("key route must not delete a bansos key, got %d", code)
	}
	if code, _ = adminCall(h.HandleDeleteBansos, made.ID, ""); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if key, _ := env.repo.GetApiKeyByID(made.APIKeyID); key != nil {
		t.Fatal("deleting a bansos must delete its key")
	}
	if code, _ = adminCall(h.HandleUpdateBansos, made.ID, valid); code != 404 {
		t.Fatalf("deleted bansos: got %d", code)
	}
}

func TestAccountTypeInUseCannotBeDeleted(t *testing.T) {
	env := newBansosEnv(t, answer)
	if err := env.repo.UpsertAccountType(&models.AccountType{ID: "premium", Name: "Premium", IsActive: 1, QuotaMode: "unlimited"}); err != nil {
		t.Fatal(err)
	}
	if err := env.repo.SetAccountTypeModels("premium", []string{"free-model"}); err != nil {
		t.Fatal(err)
	}
	in := env.bansos.BansosInput
	in.AccountTypeID = "premium"
	if _, err := env.repo.UpdateBansos(env.bansos.ID, in, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := env.repo.DeleteAccountType("premium"); err == nil || !strings.Contains(err.Error(), "Akhir Tahun") {
		t.Fatalf("expected the bansos to be named, got %v", err)
	}
}

func TestKeyExpiryAndBudget(t *testing.T) {
	env := newBansosEnv(t, answer)
	h := admin.NewAdminHandler(env.repo)
	code, raw := adminCall(h.HandleCreateKey, "", `{"name":"a","tokenBudget":500,"restrictions":{"expiresAt":"2030-01-01T07:00:00+07:00"}}`)
	if code != 201 {
		t.Fatalf("%d %s", code, raw)
	}
	var made struct{ ID string }
	json.Unmarshal([]byte(raw), &made)
	state := func() (string, int64) {
		key, err := env.repo.GetApiKeyByID(made.ID)
		if err != nil {
			t.Fatal(err)
		}
		policy, _ := key.ParseRestrictions()
		if policy == nil || policy.ExpiresAt == nil {
			return "", key.TokenBudget
		}
		return *policy.ExpiresAt, key.TokenBudget
	}
	if expires, budget := state(); expires != "2030-01-01T00:00:00Z" || budget != 500 {
		t.Fatalf("created with %q %d", expires, budget)
	}
	adminCall(h.HandleUpdateKey, made.ID, `{"restrictions":{"rateLimit":{"requestsPerMinute":5}}}`)
	if expires, budget := state(); expires == "" || budget != 500 {
		t.Fatalf("an edit that does not mention expiry must keep it: %q %d", expires, budget)
	}
	for _, bad := range []string{`{"restrictions":{"expiresAt":"besok"}}`, `{"tokenBudget":-1}`} {
		if code, _ := adminCall(h.HandleUpdateKey, made.ID, bad); code != 400 {
			t.Errorf("%s: got %d", bad, code)
		}
	}
	adminCall(h.HandleUpdateKey, made.ID, `{"tokenBudget":0,"restrictions":{"expiresAt":""}}`)
	if expires, budget := state(); expires != "" || budget != 0 {
		t.Fatalf("limits must be removable: %q %d", expires, budget)
	}
}

func TestBackupLeavesBansosOutAndKeepsBudgets(t *testing.T) {
	env := newBansosEnv(t, answer)
	if _, err := env.repo.CreateApiKey("key_normal", "zy_normal_key_secret", "normal", "", "user", nil); err != nil {
		t.Fatal(err)
	}
	if err := env.repo.SetKeyBudget("key_normal", 1000, time.Now()); err != nil {
		t.Fatal(err)
	}
	env.repo.AddKeyUsage("key_normal", 300, time.Now())
	out, err := env.repo.ExportDB()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), env.bansos.APIKeyID) {
		t.Fatal("the backup must not hold the bansos key")
	}
	env.repo.AddKeyUsage("key_normal", 500, time.Now())
	var backup db.DatabaseBackup
	if err := json.Unmarshal(raw, &backup); err != nil {
		t.Fatal(err)
	}
	if _, err := env.repo.ImportDB(&backup); err != nil {
		t.Fatal(err)
	}
	if items, _ := env.repo.ListBansos(time.Now()); len(items) != 0 {
		t.Fatal("a restore must remove existing bansos")
	}
	if code, _ := env.call(t, "GET", "/v1/models", ""); code != 401 {
		t.Fatalf("the public key must stop working, got %d", code)
	}
	key, _ := env.repo.GetApiKeyByID("key_normal")
	counter, _ := env.repo.GetKeyCounter("key_normal")
	if key == nil || key.TokenBudget != 1000 || counter == nil || counter.TotalTokens != 800 {
		t.Fatalf("budget must survive without giving tokens back: %+v %+v", key, counter)
	}
}
