package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"zyrouter/backend/internal/providers"
)

func TestErrorRulesRunForAnyStatus(t *testing.T) {
	const credits = `{"error":{"message":"insufficient credits: add credits to continue"}}`
	type rules = []providers.ProviderErrorRule
	del := func(status int, text string) rules {
		return rules{{ID: "r", Status: status, Text: text, Action: providers.ActionDelete, Enabled: true}}
	}
	for _, tc := range []struct {
		name   string
		status int
		body   string
		rules  rules
		combo  bool
		first  string // state of the failing account afterwards
		code   int
	}{
		{"402 without a rule cools down", 402, credits, nil, false, "locked", 200},
		{"402 delete rule", 402, credits, del(402, "Insufficient Credits"), false, "deleted", 200},
		{"402 delete rule in a combo", 402, credits, del(402, "insufficient credits"), true, "deleted", 200},
		{"402 rule with other text", 402, credits, del(402, "suspended"), false, "locked", 200},
		{"400 rule by text", 400, `{"error":{"message":"account suspended"}}`, del(0, "suspended"), false, "deleted", 200},
		{"400 without a rule stays a client error", 400, `{"error":{"message":"bad input"}}`, nil, false, "kept", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, repo := limitedHandler(t, 0, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.Contains(r.Header.Get("Authorization"), "sk-1") {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
					return
				}
				_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hi"}}]}`))
			})
			settings, _ := repo.GetSettings()
			settings.ProviderErrorRules = map[string][]providers.ProviderErrorRule{"bn": tc.rules}
			if err := repo.UpdateSettingsData(settings); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			body := []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
			var err error
			if tc.combo {
				h.handleComboFallback(context.Background(), rec, body, []string{"bn/m"}, "fallback", false, false, "c", 1)
			} else {
				err = h.handleAccountFallback(context.Background(), rec, "bn", "m", "", body, false, false, "/v1/chat/completions")
			}
			if (err == nil && rec.Code == 200) != (tc.code == 200) {
				t.Errorf("err = %v, code = %d, want %d", err, rec.Code, tc.code)
			}
			state := "deleted"
			if c, _ := repo.GetProviderConnectionByID("slot-1"); c != nil {
				state = "kept"
				if strings.Contains(c.Data, "modelLock_") {
					state = "locked"
				}
			}
			if state != tc.first {
				t.Errorf("failing account is %s, want %s", state, tc.first)
			}
			if c, _ := repo.GetProviderConnectionByID("slot-2"); c == nil {
				t.Error("the working account must stay")
			}
		})
	}
}

func TestTextRuleRunsOnRepeated429(t *testing.T) {
	h, repo := limitedHandler(t, 0, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(429)
		_, _ = w.Write([]byte(`{"error":{"message":"0 credits left"}}`))
	})
	settings, _ := repo.GetSettings()
	settings.ProviderErrorRules = map[string][]providers.ProviderErrorRule{"bn": {{ID: "r", Status: 429, Text: "0 credits left", Action: providers.ActionDisable, Enabled: true}}}
	if err := repo.UpdateSettingsData(settings); err != nil {
		t.Fatal(err)
	}
	_ = h.handleAccountFallback(context.Background(), httptest.NewRecorder(), "bn", "m", "", []byte(`{"model":"m","messages":[]}`), false, false, "/v1/chat/completions")
	for _, id := range []string{"slot-1", "slot-2"} {
		if c, _ := repo.GetProviderConnectionByID(id); c == nil || c.IsActive != 0 {
			t.Errorf("%s should be disabled by the rule", id)
		}
	}
}
