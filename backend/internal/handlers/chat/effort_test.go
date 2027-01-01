package chat

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"zyrouter/backend/internal/providers"
)

func TestRefusedEffortIsReplacedAndRemembered(t *testing.T) {
	for name, tc := range map[string]struct{ answer, asked, want string }{
		"names its levels":   {`{"error":{"message":"reasoning_effort must be one of: none, low, high, max (request id: 2)"}}`, "medium", "high"},
		"gives no reason":    {`{"error":{"message":"The model provider rejected the request","param":null}}`, "medium", "high"},
		"no reason, minimal": {`{"error":{"message":"The model provider rejected the request"}}`, "minimal", "low"},
		"OpenAI style":       {`{"error":{"message":"Unsupported value: 'medium' is not supported with this model. Supported values are: 'low' and 'max'.","param":"reasoning_effort","code":"unsupported_value"}}`, "medium", "low"},
	} {
		var sent []string
		h, repo := limitedHandler(t, 0, func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			effort := bodyEffort(raw)
			sent = append(sent, effort)
			w.Header().Set("Content-Type", "application/json")
			if effort == tc.asked {
				w.WriteHeader(400)
				io.WriteString(w, tc.answer)
				return
			}
			io.WriteString(w, okAnswer)
		})
		send := func(h *ChatHandler, model string) string {
			sent = nil
			rec := httptest.NewRecorder()
			body := []byte(`{"model":"` + model + `","reasoning_effort":"` + tc.asked + `","messages":[{"role":"user","content":"hi"}]}`)
			if err := h.handleAccountFallback(context.Background(), rec, "bn", model, "", body, false, false, "/v1/chat/completions"); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if got := rec.Header().Get(effortHeader); got != tc.asked+" -> "+tc.want {
				t.Errorf("%s: header %q", name, got)
			}
			return strings.Join(sent, " ")
		}
		if got := send(h, "m"); got != tc.asked+" "+tc.want {
			t.Errorf("%s: first request sent %q", name, got)
		}
		if got := send(h, "m"); got != tc.want {
			t.Errorf("%s: second request sent %q", name, got)
		}
		if got := send(NewChatHandler(repo), "m"); got != tc.want {
			t.Errorf("%s: after a restart it sent %q", name, got)
		}
		if got := send(h, "other"); got != tc.asked+" "+tc.want {
			t.Errorf("%s: another model must be learned on its own, sent %q", name, got)
		}
	}
}

func TestEffortIsLeftAloneWhenItIsNotTheCause(t *testing.T) {
	calls, refuse := 0, true
	h, _ := limitedHandler(t, 0, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if refuse {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"bad tool schema"}}`)
			return
		}
		io.WriteString(w, okAnswer)
	})
	send := func() error {
		calls = 0
		return h.handleAccountFallback(context.Background(), httptest.NewRecorder(), "bn", "m", "", []byte(`{"model":"m","reasoning_effort":"medium","messages":[]}`), false, false, "/v1/chat/completions")
	}
	if send() == nil || calls != 2 || send() == nil || calls != 1 {
		t.Errorf("one try with another effort is enough, last request made %d calls", calls)
	}
	refuse = false
	if send() != nil || len(h.EffortRules("bn")) != 0 {
		t.Error("learned a rule from an unrelated error")
	}
}

// Some providers refuse an effort only now and then.
func TestEffortRefusedAfterItWorked(t *testing.T) {
	calls := 0
	h, _ := limitedHandler(t, 0, func(w http.ResponseWriter, r *http.Request) {
		calls++
		raw, _ := io.ReadAll(r.Body)
		if calls == 2 && bodyEffort(raw) == "medium" {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"The model provider rejected the request"}}`)
			return
		}
		io.WriteString(w, okAnswer)
	})
	for range 3 {
		if err := h.handleAccountFallback(context.Background(), httptest.NewRecorder(), "bn", "m", "", []byte(`{"model":"m","reasoning_effort":"medium","messages":[]}`), false, false, "/v1/chat/completions"); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 4 || len(h.EffortRules("bn")) != 1 {
		t.Errorf("%d calls, rules %+v", calls, h.EffortRules("bn"))
	}
}

func TestPoolAsksWhetherTheEffortCausesA429(t *testing.T) {
	rig := newPoolRig(t, 10)
	rig.configure(t, "round-robin", providers.ProviderErrorRule{ID: "r", Status: 429, Action: providers.ActionCooldown, CooldownSec: 60, Enabled: true})
	var efforts []string
	refused := []string{"medium"}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		efforts = append(efforts, bodyEffort(raw))
		w.Header().Set("Content-Type", "application/json")
		if slices.Contains(refused, bodyEffort(raw)) {
			w.WriteHeader(429)
			return
		}
		io.WriteString(w, okAnswer)
	}))
	defer mock.Close()
	if _, err := rig.raw.Exec(`UPDATE providerConnections SET data = json_set(data, '$.baseUrl', ?, '$.providerSpecificData.baseUrl', ?)`, mock.URL, mock.URL); err != nil {
		t.Fatal(err)
	}
	send := func(effort string) (int, string) {
		efforts = nil
		rec := httptest.NewRecorder()
		rig.handleSingleModel(context.Background(), rec, []byte(`{"model":"m","reasoning_effort":"`+effort+`","messages":[]}`), &ModelInfo{Provider: "bn", Model: "m"}, false, false)
		return rec.Code, strings.Join(efforts, " ")
	}
	send("high") // the provider works
	for i, want := range []string{"medium medium high", "medium medium high", "high"} {
		if code, got := send("medium"); code != 200 || got != want {
			t.Errorf("request %d: %d, sent %q, want %q", i+1, code, got, want)
		}
	}
	if rules := rig.EffortRules("bn"); len(rules) != 1 || rules[0].To != "high" || rules[0].Manual {
		t.Errorf("rules: %+v", rules)
	}
	if err := rig.SetEffortRule("bn", "*", "low", "high"); err != nil {
		t.Fatal(err)
	}
	if _, got := send("low"); got != "high" {
		t.Errorf("a manual rule is not applied: %q", got)
	}
	if rig.SetEffortRule("bn", "*", "low", "") != nil || rig.SetEffortRule("bn", "*", "low", "huge") == nil {
		t.Error("remove must work and an unknown effort must be refused")
	}
	if _, got := send("low"); got != "low" {
		t.Errorf("a removed rule is still applied: %q", got)
	}
}

func TestNearestEffort(t *testing.T) {
	for _, tc := range []struct{ from, allowed, want string }{
		{"medium", "none low high max", "high"}, {"medium", "none low", "low"}, {"xhigh", "low high max", "high"},
		{"none", "low high", "low"}, {"minimal", "none low", "low"}, {"high", "none max", "max"}, {"max", "low xhigh", "xhigh"},
	} {
		if got := nearestEffort(tc.from, strings.Fields(tc.allowed)); got != tc.want {
			t.Errorf("%s of %s: %s, want %s", tc.from, tc.allowed, got, tc.want)
		}
	}
}

func TestWithEffortKeepsTheRest(t *testing.T) {
	got := string(withEffort([]byte(`{"reasoning":{"effort":"medium","summary":"auto"},"big":12345678901234567890}`), "high"))
	if got != `{"big":12345678901234567890,"reasoning":{"effort":"high","summary":"auto"}}` {
		t.Error(got)
	}
}

func TestPublicErrorDetailHidesThePrompt(t *testing.T) {
	got := publicErrorDetail(429, []byte(`{"error":{"message":"RAHASIA","type":"rate_limit_error","code":"teks RAHASIA"}}`),
		[]byte(`{"reasoning_effort":"medium","tools":[{},{}],"messages":[{"content":"RAHASIA"}]}`))
	if got != "HTTP 429 (rate_limit_error, effort medium, 2 tools, 1 KB)" {
		t.Error(got)
	}
}
