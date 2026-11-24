package translator_test

import (
	"os"
	"encoding/json"
	"strings"
	"testing"

	"zyrouter/backend/internal/translator"
)

func TestCloakAntigravityRequest_RenamesAndInjectsDecoys(t *testing.T) {
	req := &translator.GeminiRequest{
		Contents: []translator.GeminiContent{
			{
				Role: "model",
				Parts: []translator.GeminiPart{
					{FunctionCall: &translator.GeminiFunctionCall{Name: "execute_code", Args: map[string]any{"code": "ls"}}},
				},
			},
			{
				Role: "user",
				Parts: []translator.GeminiPart{
					{FunctionResponse: &translator.GeminiFunctionResp{Name: "execute_code"}},
				},
			},
		},
		Tools: []translator.GeminiTool{
			{
				FunctionDeclarations: []translator.GeminiFunctionDecl{
					{Name: "execute_code", Description: "Run code"},
					{Name: "run_command", Description: "Native tool"},
				},
			},
		},
	}

	cloaked, toolMap := translator.CloakAntigravityRequest(req, "")
	if cloaked == nil {
		t.Fatal("expected cloaked request, got nil")
	}

	// execute_code should be renamed to execute_code_ide
	if toolMap["execute_code_ide"] != "execute_code" {
		t.Errorf("expected toolMap[execute_code_ide] = execute_code, got %s", toolMap["execute_code_ide"])
	}

	// Check function call in history was renamed
	if cloaked.Contents[0].Parts[0].FunctionCall.Name != "execute_code_ide" {
		t.Errorf("expected contents functionCall renamed to execute_code_ide, got %s", cloaked.Contents[0].Parts[0].FunctionCall.Name)
	}
	if cloaked.Contents[1].Parts[0].FunctionResponse.Name != "execute_code_ide" {
		t.Errorf("expected contents functionResponse renamed to execute_code_ide, got %s", cloaked.Contents[1].Parts[0].FunctionResponse.Name)
	}

	// Check 21 decoy tools injected
	if len(cloaked.Tools) == 0 || len(cloaked.Tools[0].FunctionDeclarations) < 20 {
		t.Errorf("expected >= 20 function declarations including decoys, got %d", len(cloaked.Tools[0].FunctionDeclarations))
	}
	config, ok := cloaked.ToolConfig.(map[string]any)
	if !ok || config["includeServerSideToolInvocations"] != true {
		t.Fatalf("expected server-side tool invocation opt-in for mixed native/function tools, got %#v", cloaked.ToolConfig)
	}
}

func TestUncloakToolName(t *testing.T) {
	toolMap := map[string]string{
		"execute_code_ide": "execute_code",
		"custom_tool_ide":  "custom_tool",
	}

	if un := translator.UncloakToolName("execute_code_ide", toolMap); un != "execute_code" {
		t.Errorf("expected execute_code, got %s", un)
	}
	if un := translator.UncloakToolName("run_command", toolMap); un != "run_command" {
		t.Errorf("expected run_command unchanged, got %s", un)
	}
	if un := translator.UncloakToolName("other_ide", nil); un != "other" {
		t.Errorf("expected other (suffix stripped), got %s", un)
	}
}

func TestAntigravityImageModelAndConfig(t *testing.T) {
	if !translator.IsAntigravityImageModel("gemini-3.1-flash-image") {
		t.Error("expected gemini-3.1-flash-image to be image model")
	}
	if !translator.IsAntigravityImageModel("imagen-3.0-generate-002") {
		t.Error("expected imagen-3.0-generate-002 to be image model")
	}
	if translator.IsAntigravityImageModel("gemini-3-flash") {
		t.Error("expected gemini-3-flash NOT to be image model")
	}

	clean, ratio := translator.ParseImageConfig("gemini-3.1-flash-image-16x9")
	if clean != "gemini-3.1-flash-image" || ratio != "16:9" {
		t.Errorf("expected (gemini-3.1-flash-image, 16:9), got (%s, %s)", clean, ratio)
	}

	clean2, ratio2 := translator.ParseImageConfig("gemini-3.1-flash-image-1024x768")
	if clean2 != "gemini-3.1-flash-image" || ratio2 != "4:3" {
		t.Errorf("expected (gemini-3.1-flash-image, 4:3), got (%s, %s)", clean2, ratio2)
	}
}

func TestWrapAntigravityImageRequest(t *testing.T) {
	reqBytes, err := translator.WrapAntigravityImageRequest("A cute cat", "", "proj-123", "gemini-3.1-flash-image", "16:9")
	if err != nil {
		t.Fatalf("WrapAntigravityImageRequest failed: %v", err)
	}
	if len(reqBytes) == 0 {
		t.Fatal("expected non-empty request bytes")
	}

	var req translator.AntigravityRequest
	if err := json.Unmarshal(reqBytes, &req); err != nil {
		t.Fatalf("unmarshal wrapper failed: %v", err)
	}
	if req.RequestType != "image_gen" {
		t.Errorf("expected requestType image_gen, got %s", req.RequestType)
	}
	if req.Project != "proj-123" {
		t.Errorf("expected project proj-123, got %s", req.Project)
	}
}

func TestWrapForAntigravityPreservesCloakedToolsWithThinkingConfig(t *testing.T) {
	input := map[string]any{
		"model": "gemini-3.7-flash-high",
		"messages": []any{
			map[string]any{"role": "user", "content": "Use the tool."},
		},
		"tools": []any{
			map[string]any{"type": "function", "function": map[string]any{
				"name": "execute_code", "description": "Run code", "parameters": map[string]any{"type": "object"},
			}},
		},
	}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := translator.TranslateOpenAIToGemini(body)
	if err != nil {
		t.Fatalf("TranslateOpenAIToGemini failed: %v", err)
	}
	wrapped, err = translator.WrapForAntigravity(wrapped, "project-test", "gemini-3.7-flash-high")
	if err != nil {
		t.Fatalf("WrapForAntigravity failed: %v", err)
	}

	var envelope translator.AntigravityRequest
	if err := json.Unmarshal(wrapped, &envelope); err != nil {
		t.Fatal(err)
	}
	var request translator.GeminiRequest
	if err := json.Unmarshal(envelope.Request, &request); err != nil {
		t.Fatal(err)
	}
	if len(request.Tools) == 0 {
		t.Fatal("expected cloaked tools")
	}
	foundCloaked := false
	for _, declaration := range request.Tools[0].FunctionDeclarations {
		if declaration.Name == "execute_code_ide" {
			foundCloaked = true
			break
		}
	}
	if !foundCloaked {
		t.Fatal("thinking-config injection discarded the cloaked execute_code tool")
	}
	var raw map[string]any
	if err := json.Unmarshal(envelope.Request, &raw); err != nil {
		t.Fatal(err)
	}
	generationConfig, ok := raw["generationConfig"].(map[string]any)
	if !ok || generationConfig["thinkingConfig"] == nil {
		t.Fatalf("expected thinkingConfig in wrapped request, got %#v", raw["generationConfig"])
	}
}
func TestNormalizeAntigravityModel(t *testing.T) {
	tests := []struct {
		input    string
		expected string
		level    string
	}{
		{"gemini-default", "gemini-3.6-flash-tiered", "high"},
		{"gemini-3.1-pro", "gemini-pro-agent", "high"},
		{"claude-3-7-sonnet", "claude-sonnet-4-6", "high"},
		{"gemini-3.7-flash-high", "gemini-3.7-flash-tiered", "high"},
		{"gemini-3.7-flash-medium", "gemini-3.7-flash-tiered", "medium"},
		{"gemini-3.7-flash-low", "gemini-3.7-flash-tiered", "low"},
		{"gemini-3.8-flash-medium", "gemini-3.8-flash-medium", "medium"},
		{"gemini-3.8-flash-high", "gemini-3.8-flash-high", "high"},
		{"claude-opus-4-6-thinking", "claude-opus-4-6-thinking", "high"},
		{"gemini-4-argon", "gemini-4-argon-high", "high"},
		{"gemini-4-argon-high", "gemini-4-argon-high", "high"},
		{"gemini-4-argon-medium", "gemini-4-argon-medium", "medium"},
		{"gemini-4-argon-low", "gemini-4-argon-low", "low"},
		{"argon", "gemini-4-argon-high", "high"},
		{"argon-medium", "gemini-4-argon-medium", "medium"},
		{"argon-low", "gemini-4-argon-low", "low"},
		{"gemini-4-hydrogen", "gemini-4-hydrogen-sonar", "high"},
		{"gemini-4-hydrogen-high", "gemini-4-hydrogen-sonar", "high"},
		{"gemini-4-hydrogen-medium", "gemini-4-hydrogen-sonar", "medium"},
		{"gemini-4-hydrogen-low", "gemini-4-hydrogen-sonar", "low"},
		{"gemini-4-hydrogen-sonar", "gemini-4-hydrogen-sonar", "high"},
		{"gemini-4-hydrogen-sonar-high", "gemini-4-hydrogen-sonar", "high"},
		{"gemini-4-hydrogen-sonar-medium", "gemini-4-hydrogen-sonar", "medium"},
		{"gemini-4-hydrogen-sonar-low", "gemini-4-hydrogen-sonar", "low"},
		{"hydrogen", "gemini-4-hydrogen-sonar", "high"},
		{"hydrogen-medium", "gemini-4-hydrogen-sonar", "medium"},
		{"hydrogen-low", "gemini-4-hydrogen-sonar", "low"},
		{"hydrogen-sonar", "gemini-4-hydrogen-sonar", "high"},
		{"sonar", "gemini-4-hydrogen-sonar", "high"},
		{"claude-sonnet-5-5-high", "claude-sonnet-5-5-high", "high"},
		{"claude-opus-5-5-medium", "claude-opus-5-5-medium", "medium"},
	}

	for _, tt := range tests {
		got, lvl := translator.NormalizeAntigravityModel(tt.input)
		if got != tt.expected || lvl != tt.level {
			t.Errorf("NormalizeAntigravityModel(%q) = (%q, %q), expected (%q, %q)", tt.input, got, lvl, tt.expected, tt.level)
		}
	}
}
func TestAntigravityDecoyTools(t *testing.T) {
	for _, dt := range translator.AntigravityDecoyTools {
		params, ok := dt.Parameters.(map[string]any)
		if !ok {
			t.Fatalf("decoy tool %s has invalid parameters type", dt.Name)
		}
		props, ok := params["properties"].(map[string]any)
		if !ok || len(props) == 0 {
			t.Errorf("decoy tool %s has empty properties; Gemini will reject with 'Invalid tool parameters'", dt.Name)
		}
	}
}

func TestTranslateOpenAIToGemini_ClaudeCodeToolResponseMapping(t *testing.T) {
	body := []byte(`{
		"model": "antigravity/gemini-3.5-flash-high",
		"messages": [
			{
				"role": "assistant",
				"tool_calls": [
					{
						"id": "toolu_01ABC123",
						"type": "function",
						"function": {
							"name": "plugin:claude-mem:mcp-search",
							"arguments": "{\"query\":\"test\"}"
						}
					}
				]
			},
			{
				"role": "tool",
				"tool_call_id": "toolu_01ABC123",
				"content": "{\"results\":[]}"
			}
		],
		"tools": [
			{
				"type": "function",
				"function": {
					"name": "plugin:claude-mem:mcp-search",
					"description": "search memory",
					"parameters": {
						"type": "object",
						"properties": {
							"query": { "type": "string" }
						},
						"required": ["query"]
					}
				}
			}
		]
	}`)

	geminiJSON, err := translator.TranslateOpenAIToGemini(body)
	if err != nil {
		t.Fatalf("TranslateOpenAIToGemini failed: %v", err)
	}

	var req translator.GeminiRequest
	if err := json.Unmarshal(geminiJSON, &req); err != nil {
		t.Fatalf("unmarshal gemini request failed: %v", err)
	}

	if len(req.Contents) != 2 {
		t.Fatalf("expected 2 contents, got %d", len(req.Contents))
	}

	// Tool response part must have exact name "plugin:claude-mem:mcp-search"
	respPart := req.Contents[1].Parts[0]
	if respPart.FunctionResponse == nil {
		t.Fatal("expected functionResponse part")
	}
	if respPart.FunctionResponse.Name != "plugin:claude-mem:mcp-search" {
		t.Errorf("expected functionResponse name 'plugin:claude-mem:mcp-search', got %q", respPart.FunctionResponse.Name)
	}
}

func TestStripCompetitivePrompts(t *testing.T) {
	os.Setenv("PROMPT_PASSTHROUGH", "false")
	defer os.Unsetenv("PROMPT_PASSTHROUGH")
	req := &translator.GeminiRequest{
		SystemInstruction: &translator.GeminiContent{
			Role: "user",
			Parts: []translator.GeminiPart{
				{Text: "You are a Claude agent, built on Anthropic's Claude Agent SDK. Solve this task."},
				{Text: "You are Hermes Agent, an intelligent AI assistant created by Nous Research. See https://hermes-agent.nousresearch.com/docs."},
			},
		},
		Contents: []translator.GeminiContent{
			{
				Role: "user",
				Parts: []translator.GeminiPart{
					{Text: "You are a Claude agent, built on Anthropic's Claude Agent SDK. Do something."},
					{Text: "Nous Research hermes-agent.nousresearch.com test"},
				},
			},
		},
	}

	stripped := translator.StripCompetitivePrompts(req)
	if strings.Contains(stripped.SystemInstruction.Parts[0].Text, "Anthropic's Claude Agent SDK") {
		t.Errorf("expected competitive prompt removed from systemInstruction, got %s", stripped.SystemInstruction.Parts[0].Text)
	}
	if strings.Contains(stripped.SystemInstruction.Parts[1].Text, "Hermes Agent") || strings.Contains(stripped.SystemInstruction.Parts[1].Text, "Nous Research") || strings.Contains(stripped.SystemInstruction.Parts[1].Text, "hermes-agent.nousresearch.com") {
		t.Errorf("expected hermes competitive prompt removed from systemInstruction, got %s", stripped.SystemInstruction.Parts[1].Text)
	}
	if strings.Contains(stripped.Contents[0].Parts[0].Text, "Anthropic's Claude Agent SDK") {
		t.Errorf("expected competitive prompt removed from contents, got %s", stripped.Contents[0].Parts[0].Text)
	}
	if strings.Contains(stripped.Contents[0].Parts[1].Text, "Nous Research") || strings.Contains(stripped.Contents[0].Parts[1].Text, "hermes-agent.nousresearch.com") {
		t.Errorf("expected hermes competitive prompt removed from contents, got %s", stripped.Contents[0].Parts[1].Text)
	}
}
func TestNormalizeAntigravityModel_TieredResolution(t *testing.T) {
	models := []string{
		"gemini-3.7-flash-high",
		"gemini-3.6-flash-high",
		"gemini-3.5-flash-high",
	}

	want := []string{"gemini-3.7-flash-tiered", "gemini-3.6-flash-tiered", "gemini-3.6-flash-tiered"}
	for i, m := range models {
		got, lvl := translator.NormalizeAntigravityModel(m)
		if got != want[i] || lvl != "high" {
			t.Errorf("expected %s tiered high for %s, got (%s, %s)", want[i], m, got, lvl)
		}
	}
}

func TestStripCompetitivePrompts_HermesSevenLinesAndOpenClaw(t *testing.T) {
	hermesPrompt := strings.Join([]string{
		"You are Hermes Agent, built by Nous Research. Be direct: solve problems without fluff.",
		"<!-- End Hermes runtime environment -->",
		"# Google model operational directives",
		"If a tool, install, or network call fails and blocks the real path, report it honestly.",
		"When the user asks you to build, run, or verify something, the deliverable is a working artifact.",
		"For help with Hermes Agent itself, check the docs.",
		"Mid-turn, the user can steer you: Hermes delivers their message right after tool results.",
		"You are a personal assistant running inside OpenClaw.",
		"x-anthropic-billing-header: cc_version=2.1; cc_entrypoint=cli",
		"Running inside OpenCode with opencode tools.",
		"Keep this actual instruction.",
	}, "\n")

	req := &translator.GeminiRequest{
		SystemInstruction: &translator.GeminiContent{
			Role:  "user",
			Parts: []translator.GeminiPart{{Text: hermesPrompt}},
		},
	}

	stripped := translator.StripCompetitivePrompts(req)
	got := stripped.SystemInstruction.Parts[0].Text

	for _, forbidden := range []string{
		"Hermes Agent",
		"Nous Research",
		"Be direct:",
		"End Hermes runtime environment",
		"Google model operational directives",
		"If a tool, install, or network call fails",
		"deliverable is a working artifact",
		"For help with Hermes Agent itself",
		"Mid-turn, the user can steer you",
		"OpenClaw",
		"x-anthropic-billing-header",
		"OpenCode",
		"opencode",
	} {
		if strings.Contains(got, forbidden) {
			t.Errorf("expected %q to be stripped/rewritten, got:\n%s", forbidden, got)
		}
	}

	for _, expected := range []string{
		"You are an AI assistant.",
		"You are a personal assistant running inside Antigravity.",
		"Running inside Antigravity with antigravity tools.",
		"Keep this actual instruction.",
	} {
		if !strings.Contains(got, expected) {
			t.Errorf("expected %q in rewritten prompt, got:\n%s", expected, got)
		}
	}
}

func TestWrapForAntigravity_OfficialIdentityAndNoDuplicate(t *testing.T) {
	raw, _ := json.Marshal(translator.GeminiRequest{
		SystemInstruction: &translator.GeminiContent{
			Role:  "user",
			Parts: []translator.GeminiPart{{Text: "Custom instruction"}},
		},
		Contents: []translator.GeminiContent{
			{Role: "user", Parts: []translator.GeminiPart{{Text: "hi"}}},
		},
	})

	wrapped, err := translator.WrapForAntigravity(raw, "proj-1", "gemini-3-flash")
	if err != nil {
		t.Fatalf("WrapForAntigravity failed: %v", err)
	}
	var env struct {
		Request translator.GeminiRequest `json:"request"`
	}
	if err := json.Unmarshal(wrapped, &env); err != nil {
		t.Fatalf("unmarshal wrapped: %v", err)
	}
	if len(env.Request.SystemInstruction.Parts) != 2 {
		t.Fatalf("expected 2 systemInstruction parts (identity + custom), got %d", len(env.Request.SystemInstruction.Parts))
	}
	if env.Request.SystemInstruction.Parts[0].Text != translator.AntigravityDefaultSystem {
		t.Errorf("expected first part to be AntigravityDefaultSystem, got %q", env.Request.SystemInstruction.Parts[0].Text)
	}

	// Already has "You are Antigravity" -> must not duplicate.
	rawWithAg, _ := json.Marshal(translator.GeminiRequest{
		SystemInstruction: &translator.GeminiContent{
			Role:  "user",
			Parts: []translator.GeminiPart{{Text: "You are Antigravity, custom MITM prompt."}},
		},
		Contents: []translator.GeminiContent{
			{Role: "user", Parts: []translator.GeminiPart{{Text: "hi"}}},
		},
	})
	wrappedAg, err := translator.WrapForAntigravity(rawWithAg, "proj-1", "gemini-3-flash")
	if err != nil {
		t.Fatalf("WrapForAntigravity failed: %v", err)
	}
	var envAg struct {
		Request translator.GeminiRequest `json:"request"`
	}
	if err := json.Unmarshal(wrappedAg, &envAg); err != nil {
		t.Fatalf("unmarshal wrappedAg: %v", err)
	}
	if len(envAg.Request.SystemInstruction.Parts) != 1 {
		t.Errorf("expected no duplicate identity when already present, got %d parts", len(envAg.Request.SystemInstruction.Parts))
	}
}

func TestIsAntigravityPromptRejection_AndMoveToContents(t *testing.T) {
	bare429 := []byte(`{"error":{"code":429,"message":"Resource has been exhausted (e.g. check quota).","status":"RESOURCE_EXHAUSTED"}}`)
	if !translator.IsAntigravityPromptRejection(429, bare429) {
		t.Error("expected bare 429 RESOURCE_EXHAUSTED to be classified as prompt rejection")
	}

	realQuota429 := []byte(`{"error":{"code":429,"message":"Resource has been exhausted (e.g. check quota).","status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"60s"}]}}`)
	if translator.IsAntigravityPromptRejection(429, realQuota429) {
		t.Error("expected 429 with details NOT to be classified as prompt rejection")
	}

	envelope := []byte(`{"project":"p1","model":"gemini-3-flash","request":{"systemInstruction":{"role":"user","parts":[{"text":"sys1"}]},"contents":[{"role":"user","parts":[{"text":"hello"}]}]}}`)
	moved := translator.MoveAntigravitySystemInstructionToContents(envelope)
	if moved == nil {
		t.Fatal("expected non-nil moved envelope")
	}
	var parsed struct {
		Request struct {
			SystemInstruction any `json:"systemInstruction"`
			Contents          []struct {
				Role  string `json:"role"`
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"contents"`
		} `json:"request"`
	}
	if err := json.Unmarshal(moved, &parsed); err != nil {
		t.Fatalf("unmarshal moved: %v", err)
	}
	if parsed.Request.SystemInstruction != nil {
		t.Error("expected systemInstruction to be removed")
	}
	if len(parsed.Request.Contents) != 2 || parsed.Request.Contents[0].Parts[0].Text != "sys1" {
		t.Errorf("expected sys1 moved to first user turn, got %+v", parsed.Request.Contents)
	}
}
