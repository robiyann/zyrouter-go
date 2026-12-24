package chat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/models"
)

func TestApplyAliasSystemPrompt_EmptyPromptIsZeroOp(t *testing.T) {
	orig := []byte(`{"model":"fast","messages":[{"role":"user","content":"hi"}]}`)
	got := applyAliasSystemPrompt(orig, "   ", "append")
	if !bytes.Equal(got, orig) {
		t.Fatalf("expected byte-identical body when prompt is empty, got %s", string(got))
	}
}

func TestApplyAliasSystemPrompt_OpenAIModesAndIdempotency(t *testing.T) {
	base := []byte(`{"model":"hermes-go","messages":[{"role":"system","content":"Hermes harness rules"},{"role":"user","content":"hello"}]}`)

	// 1. Append preserves Hermes harness rules first and appends custom instructions.
	appended := applyAliasSystemPrompt(base, "Always reply in concise Indonesian.", "append")
	var dec map[string]any
	if err := json.Unmarshal(appended, &dec); err != nil {
		t.Fatalf("unmarshal appended: %v", err)
	}
	msgs := dec["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("expected single merged system message + user, got %d messages", len(msgs))
	}
	sysContent := msgs[0].(map[string]any)["content"].(string)
	if !strings.HasPrefix(sysContent, "Hermes harness rules") || !strings.HasSuffix(sysContent, "Always reply in concise Indonesian.") {
		t.Fatalf("unexpected append system content: %q", sysContent)
	}

	// Idempotent: re-applying does not duplicate.
	again := applyAliasSystemPrompt(appended, "Always reply in concise Indonesian.", "append")
	var decAgain map[string]any
	_ = json.Unmarshal(again, &decAgain)
	if got := decAgain["messages"].([]any)[0].(map[string]any)["content"].(string); got != sysContent {
		t.Fatalf("expected idempotent injection, got %q", got)
	}

	// 2. Prepend puts custom prompt before client prompt.
	prepended := applyAliasSystemPrompt(base, "Global framing", "prepend")
	var decPre map[string]any
	_ = json.Unmarshal(prepended, &decPre)
	preSys := decPre["messages"].([]any)[0].(map[string]any)["content"].(string)
	if !strings.HasPrefix(preSys, "Global framing") || !strings.HasSuffix(preSys, "Hermes harness rules") {
		t.Fatalf("unexpected prepend system content: %q", preSys)
	}

	// 3. Override replaces client system prompt.
	overridden := applyAliasSystemPrompt(base, "Pure CS Bot", "override")
	var decOv map[string]any
	_ = json.Unmarshal(overridden, &decOv)
	if got := decOv["messages"].([]any)[0].(map[string]any)["content"].(string); got != "Pure CS Bot" {
		t.Fatalf("expected override content 'Pure CS Bot', got %q", got)
	}
}

func TestApplyAliasSystemPrompt_ClaudeAndGemini(t *testing.T) {
	claudePayload := map[string]any{
		"model":    "claude-sonnet",
		"system":   "Client system",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}
	if !applyAliasSystemPromptMap(claudePayload, true, "Labs prompt", "append") {
		t.Fatal("expected claude system prompt injection")
	}
	if got := claudePayload["system"].(string); got != "Client system\n\nLabs prompt" {
		t.Fatalf("unexpected claude system: %q", got)
	}

	geminiBody := []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	gotGemini := applyAliasSystemPrompt(geminiBody, "Gemini persona", "append")
	var decGem map[string]any
	if err := json.Unmarshal(gotGemini, &decGem); err != nil {
		t.Fatalf("unmarshal gemini: %v", err)
	}
	si := decGem["systemInstruction"].(map[string]any)
	parts := si["parts"].([]any)
	if txt := parts[0].(map[string]any)["text"].(string); txt != "Gemini persona" {
		t.Fatalf("unexpected gemini systemInstruction: %q", txt)
	}
}

// A combo injects only its own prompt. Prompts saved on member aliases must
// never reach a combo request, whichever way the combo is resolved.
func TestComboNeverUsesMemberSystemPrompts(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	for _, alias := range []string{"persona-a", "persona-b"} {
		if err := repo.SetModelAliasRecord(alias, "oc", "mimo-v2.5-free", nil, nil, 1); err != nil {
			t.Fatal(err)
		}
		if err := repo.UpdateModelAliasSystemPrompt(alias, "MEMBER "+alias, "override"); err != nil {
			t.Fatal(err)
		}
	}
	combo := &models.Combo{ID: "combo-1", Name: "route-1", Models: `["persona-a","persona-b"]`, Strategy: "fallback"}
	if err := repo.CreateCompositeAlias("public-combo", combo, 1); err != nil {
		t.Fatal(err)
	}
	h := NewChatHandler(repo)

	check := func(label string, info *ModelInfo, wantPrompt, wantMode string) {
		t.Helper()
		if info == nil || len(info.ComboModels) != 2 {
			t.Fatalf("%s: combo did not resolve: %+v", label, info)
		}
		if info.SystemPrompt != wantPrompt || info.SystemPromptMode != wantMode {
			t.Fatalf("%s: prompt %q mode %q, want %q mode %q", label, info.SystemPrompt, info.SystemPromptMode, wantPrompt, wantMode)
		}
	}
	resolve := func(name string) *ModelInfo {
		t.Helper()
		info, err := h.resolveModel(name)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}

	check("public alias", resolve("public-combo"), "", "")
	check("combo name", resolve("route-1"), "", "")
	check("combo entry", h.resolveModelEntry("route-1"), "", "")

	if err := repo.UpdateModelAliasSystemPrompt("public-combo", "COMBO", "append"); err != nil {
		t.Fatal(err)
	}
	check("combo prompt set", resolve("public-combo"), "COMBO", "append")

	if direct := resolve("persona-a"); direct.SystemPrompt != "MEMBER persona-a" {
		t.Fatalf("a member called directly must keep its prompt, got %q", direct.SystemPrompt)
	}
}

// Combo members written as provider/model may use the canonical provider ID the
// dashboard stores, even when clients must use a shorter or custom prefix.
func TestComboAcceptsDirectProviderTargets(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	if err := repo.SetProviderPrefix("mistral", "mst"); err != nil {
		t.Fatal(err)
	}
	h := NewChatHandler(repo)
	for i, tc := range []struct{ member, provider, model string }{
		{"antigravity/gemini-3-flash", "antigravity", "gemini-3-flash"},
		{"ag/gemini-3-flash", "antigravity", "gemini-3-flash"},
		{"mistral/org/some-model", "mistral", "org/some-model"},
		{"deepseek/deepseek-chat", "deepseek", "deepseek-chat"},
	} {
		alias := fmt.Sprintf("direct-%d", i)
		members, _ := json.Marshal([]string{tc.member, "fast-model"})
		combo := &models.Combo{ID: alias, Name: "route-" + alias, Models: string(members), Strategy: "fallback"}
		if err := repo.CreateCompositeAlias(alias, combo, 1); err != nil {
			t.Fatal(err)
		}
		info, err := h.resolveModel(alias)
		if err != nil {
			t.Errorf("%s: %v", tc.member, err)
			continue
		}
		if info.Provider != tc.provider || info.Model != tc.model {
			t.Errorf("%s resolved to %s/%s", tc.member, info.Provider, info.Model)
		}
		key := &models.APIKey{ID: "k", IsActive: 1}
		if !h.isPublicAliasAllowed(key, alias, info) {
			t.Errorf("%s: combo is hidden from an unrestricted key", tc.member)
		}
	}
	// Clients still have to use the configured prefix.
	if _, err := h.resolveModel("mistral/org/some-model"); err == nil {
		t.Error("client request bypassed the configured provider prefix")
	}
}
