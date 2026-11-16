package translator

import (
	"os"
	"encoding/json"
	"strings"
	"testing"
)

func TestSanitizeGeminiPrompt(t *testing.T) {
	input := "RFC 2119 keywords: MUST, REQUIRED, SHOULD. <system-conventions>RFC 2119: test</system-conventions>"

	// 1. In pure passthrough mode (default), prompt is untouched
	os.Setenv("PROMPT_PASSTHROUGH", "true")
	passthrough := sanitizeGeminiPrompt(input)
	if passthrough != input {
		t.Errorf("expected untouched input in passthrough mode, got %s", passthrough)
	}

	// 2. When passthrough is disabled, sanitizer defangs keywords
	os.Setenv("PROMPT_PASSTHROUGH", "false")
	defer os.Unsetenv("PROMPT_PASSTHROUGH")
	sanitized := sanitizeGeminiPrompt(input)
	if strings.Contains(sanitized, "RFC 2119 keywords:") || strings.Contains(sanitized, "RFC 2119:") {
		t.Errorf("expected RFC 2119 keywords to be defanged, got %s", sanitized)
	}
	if strings.Contains(sanitized, "<system-conventions>") || strings.Contains(sanitized, "</system-conventions>") {
		t.Errorf("expected system-conventions tags to be defanged, got %s", sanitized)
	}
	if !strings.Contains(sanitized, "Keywords interpretation: MUST, REQUIRED") {
		t.Errorf("expected Keywords interpretation, got %s", sanitized)
	}
	if !strings.Contains(sanitized, "<conventions>Keywords interpretation: test</conventions>") {
		t.Errorf("expected defanged conventions tags, got %s", sanitized)
	}
}

func TestThoughtSignatureResponseRoundTrip(t *testing.T) {
	// ── 1. Gemini Response → OpenAI (thought_sig di-encode ke tool call ID) ──
	geminiResp := `{
		"candidates": [{
			"content": {
				"role": "model",
				"parts": [{
					"text": "Let me check the weather."
				}, {
					"functionCall": {
						"name": "get_weather",
						"args": {"location": "Jakarta"}
					},
					"thought_signature": "EvEFCu4FAQw..."
				}]
			},
			"finishReason": "STOP"
		}],
		"usageMetadata": {
			"promptTokenCount": 10,
			"candidatesTokenCount": 20
		}
	}`

	openaiBytes, usage, err := TranslateGeminiResponseToOpenAI([]byte(geminiResp))
	if err != nil {
		t.Fatalf("TranslateGeminiResponseToOpenAI failed: %v", err)
	}
	if usage == nil {
		t.Fatal("expected non-nil usage")
	}

	// Parse OpenAI response
	var openaiResp struct {
		Choices []struct {
			Message struct {
				ToolCalls []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(openaiBytes, &openaiResp); err != nil {
		t.Fatalf("unmarshal openai response: %v", err)
	}

	if len(openaiResp.Choices) == 0 {
		t.Fatal("expected at least 1 choice")
	}
	msg := openaiResp.Choices[0].Message
	if len(msg.ToolCalls) != 1 {
		t.Fatalf("expected 1 tool_call, got %d", len(msg.ToolCalls))
	}
	tc := msg.ToolCalls[0]

	if tc.Function.Name != "get_weather" {
		t.Errorf("expected function name get_weather, got %s", tc.Function.Name)
	}
	if !strings.Contains(tc.ID, "__ts__") {
		t.Errorf("tool call ID missing __ts__ encoding: %s", tc.ID)
	}
	if !strings.HasSuffix(tc.ID, "__ts__EvEFCu4FAQw...") {
		t.Errorf("expected thought_sig suffix in tool call ID, got %s", tc.ID)
	}
	if tc.Type != "function" {
		t.Errorf("expected type function, got %s", tc.Type)
	}

	// ── 2. OpenAI Request (echo back) → Gemini (thought_sig di-decode) ──
	// Simulate what a client sends back: the tool call echoed in assistant message
	openaiReq := `{
		"model": "gemini-3.5-flash",
		"messages": [
			{"role": "user", "content": "What is the weather in Jakarta?"},
			{
				"role": "assistant",
				"content": "Let me check the weather.",
				"tool_calls": [
					{
						"id": "call_get_weather_0__ts__EvEFCu4FAQw...",
						"type": "function",
						"function": {
							"name": "get_weather",
							"arguments": "{\"location\":\"Jakarta\"}"
						}
					}
				]
			},
			{
				"role": "tool",
				"tool_call_id": "get_weather",
				"content": "{\"temperature\": 32, \"unit\": \"celsius\"}"
			}
		],
		"tools": [{
			"type": "function",
			"function": {
				"name": "get_weather",
				"description": "Get weather",
				"parameters": {
					"type": "object",
					"properties": {
						"location": {"type": "string"}
					}
				}
			}
		}]
	}`

	geminiBytes, err := TranslateOpenAIToGemini([]byte(openaiReq))
	if err != nil {
		t.Fatalf("TranslateOpenAIToGemini failed: %v", err)
	}

	// The native Gemini generateContent endpoint only recognizes the camelCase
	// part field. The 400 "missing thought_signature" regression was caused by
	// emitting snake_case here.
	if !strings.Contains(string(geminiBytes), `"thoughtSignature":"EvEFCu4FAQw..."`) {
		t.Errorf("emitted Gemini part must use camelCase thoughtSignature, got: %s", geminiBytes)
	}
	if strings.Contains(string(geminiBytes), `"thought_signature"`) {
		t.Errorf("emitted Gemini part must NOT use snake_case thought_signature, got: %s", geminiBytes)
	}

	// Parse Gemini request
	var geminiReq struct {
		Contents []struct {
			Role  string          `json:"role"`
			Parts json.RawMessage `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(geminiBytes, &geminiReq); err != nil {
		t.Fatalf("unmarshal gemini request: %v", err)
	}

	// Find the assistant/model content
	var modelContent *struct {
		Role  string          `json:"role"`
		Parts json.RawMessage `json:"parts"`
	}
	for i := range geminiReq.Contents {
		if geminiReq.Contents[i].Role == "model" {
			modelContent = &geminiReq.Contents[i]
			break
		}
	}
	if modelContent == nil {
		t.Fatal("expected model role content in gemini request")
	}

	var parts []GeminiPart
	if err := json.Unmarshal(modelContent.Parts, &parts); err != nil {
		t.Fatalf("unmarshal parts: %v", err)
	}

	found := false
	for _, p := range parts {
		if p.FunctionCall != nil && p.FunctionCall.Name == "get_weather" {
			found = true
			if p.ThoughtSignature != "EvEFCu4FAQw..." {
				t.Errorf("thought_signature not decoded properly, got: %q", p.ThoughtSignature)
			}
			if p.FunctionCall.Args["location"] != "Jakarta" {
				t.Errorf("args not preserved: %v", p.FunctionCall.Args)
			}
		}
	}
	if !found {
		t.Fatal("functionCall get_weather not found in translated Gemini request")
	}
}

func TestThoughtSignatureStreamRoundTrip(t *testing.T) {
	state := &GeminiStreamState{}

	// Simulate a streaming chunk with functionCall + thought_signature
	geminiChunk := `{
		"candidates": [{
			"content": {
				"role": "model",
				"parts": [{
					"functionCall": {
						"name": "search_web",
						"args": {"query": "Gemini API docs"}
					},
					"thought_signature": "xyz123sig"
				}]
			},
			"finishReason": "STOP",
			"index": 0
		}]
	}`

	openaiChunk, err := TranslateGeminiChunkToOpenAI([]byte(geminiChunk), state)
	if err != nil {
		t.Fatalf("TranslateGeminiChunkToOpenAI failed: %v", err)
	}
	if openaiChunk == nil {
		t.Fatal("expected non-nil chunk")
	}

	// Output is SSE-format: "data: {...}\n\ndata: {...}\n\n"
	// First line is the role delta, second is the tool_calls delta
	lines := strings.Split(strings.TrimSpace(string(openaiChunk)), "\n\n")
	var toolCallLine string
	for _, line := range lines {
		if strings.Contains(line, "tool_calls") {
			toolCallLine = line
			break
		}
	}
	if toolCallLine == "" {
		t.Fatalf("no tool_calls line found in output:\n%s", string(openaiChunk))
	}

	// Strip "data: " prefix
	toolCallLine = strings.TrimPrefix(toolCallLine, "data: ")

	var parsed struct {
		Choices []struct {
			Delta struct {
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(toolCallLine), &parsed); err != nil {
		t.Fatalf("unmarshal tool_call line %q: %v", toolCallLine, err)
	}

	if len(parsed.Choices) == 0 || len(parsed.Choices[0].Delta.ToolCalls) == 0 {
		t.Fatal("expected tool_calls in stream chunk")
	}
	tc := parsed.Choices[0].Delta.ToolCalls[0]
	if !strings.HasSuffix(tc.ID, "__ts__xyz123sig") {
		t.Errorf("expected thought_sig in stream tool call ID, got %s", tc.ID)
	}
}

func TestThoughtSignatureNoSignature(t *testing.T) {
	// When thought_signature is empty, ID should be clean
	geminiResp := `{
		"candidates": [{
			"content": {
				"parts": [{
					"functionCall": {
						"name": "test_fn",
						"args": {}
					}
				}]
			},
			"finishReason": "STOP"
		}],
		"usageMetadata": {"promptTokenCount": 1, "candidatesTokenCount": 1}
	}`

	openaiBytes, _, _ := TranslateGeminiResponseToOpenAI([]byte(geminiResp))
	var resp struct {
		Choices []struct {
			Message struct {
				ToolCalls []struct {
					ID string `json:"id"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	json.Unmarshal(openaiBytes, &resp)

	tc := resp.Choices[0].Message.ToolCalls[0]
	if strings.Contains(tc.ID, "__ts__") {
		t.Errorf("no __ts__ expected when thought_signature is empty, got %s", tc.ID)
	}
}

func TestGeminiThoughtSignature(t *testing.T) {
	// Simulate the translation from OpenAI (derived from Anthropic tool_use) to Gemini
	openaiReq := `{
		"model": "gemini-3.5-flash",
		"messages": [
			{
				"role": "assistant",
				"content": "",
				"tool_calls": [
					{
						"id": "call_1__ts__test_signature",
						"type": "function",
						"function": {
							"name": "get_weather",
							"arguments": "{}"
						}
					}
				]
			}
		]
	}`

	geminiBytes, err := TranslateOpenAIToGemini([]byte(openaiReq))
	if err != nil {
		t.Fatalf("TranslateOpenAIToGemini failed: %v", err)
	}

	var geminiReq struct {
		Contents []struct {
			Parts []GeminiPart `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(geminiBytes, &geminiReq); err != nil {
		t.Fatalf("unmarshal gemini request: %v", err)
	}

	if len(geminiReq.Contents) == 0 {
		t.Fatal("expected contents")
	}

	var found bool
	for _, p := range geminiReq.Contents[0].Parts {
		if p.FunctionCall != nil && p.FunctionCall.Name == "get_weather" {
			found = true
			if p.ThoughtSignature != "test_signature" {
				t.Errorf("expected thought_signature to be 'test_signature', got: %q", p.ThoughtSignature)
			}
		}
	}
	if !found {
		t.Fatal("expected get_weather functionCall")
	}
}

func TestThoughtSignatureBackfill(t *testing.T) {
	// A function call with no __ts__ transport (made by a non-Gemini model, or
	// the client dropped the id) must still be signed with the default so
	// Gemini thinking models don't 400.
	openaiReq := `{
		"model": "gemini-3.5-flash",
		"messages": [
			{"role": "user", "content": "hi"},
			{"role": "assistant", "content": "", "tool_calls": [{"id": "call_plain_0", "type": "function", "function": {"name": "ScheduleWakeup", "arguments": "{\"time\":\"2026-08-13T00:00:00Z\"}"}}]}
		],
		"tools": [{"type": "function", "function": {"name": "ScheduleWakeup", "description": "wake", "parameters": {"type": "object", "properties": {"time": {"type": "string"}}}}}]
	}`

	geminiBytes, err := TranslateOpenAIToGemini([]byte(openaiReq))
	if err != nil {
		t.Fatalf("TranslateOpenAIToGemini failed: %v", err)
	}

	if !strings.Contains(string(geminiBytes), `"thoughtSignature":"`+DefaultThinkingSignature+`"`) {
		t.Errorf("unsigned functionCall must be backfilled with DefaultThinkingSignature, got: %s", geminiBytes)
	}
	if strings.Contains(string(geminiBytes), `"thought_signature"`) {
		t.Errorf("must emit camelCase thoughtSignature, got: %s", geminiBytes)
	}
}

func TestTranslateOpenAIToGemini_DeveloperRoleAndMultiSystem(t *testing.T) {
	reqJSON := `{
		"model": "gemini-3.8-flash-medium",
		"messages": [
			{"role": "system", "content": "You are a senior security researcher."},
			{"role": "developer", "content": "Always respond concisely in Indonesian."},
			{"role": "user", "content": "Halo"}
		]
	}`
	geminiBytes, err := TranslateOpenAIToGemini([]byte(reqJSON))
	if err != nil {
		t.Fatalf("TranslateOpenAIToGemini failed: %v", err)
	}
	var req GeminiRequest
	if err := json.Unmarshal(geminiBytes, &req); err != nil {
		t.Fatalf("unmarshal translated request failed: %v", err)
	}
	if req.SystemInstruction == nil {
		t.Fatalf("expected SystemInstruction to be non-nil")
	}
	if len(req.SystemInstruction.Parts) != 2 {
		t.Fatalf("expected 2 parts in SystemInstruction, got %d", len(req.SystemInstruction.Parts))
	}
	if req.SystemInstruction.Parts[0].Text != "You are a senior security researcher." {
		t.Errorf("part 0 mismatch: %s", req.SystemInstruction.Parts[0].Text)
	}
	if req.SystemInstruction.Parts[1].Text != "Always respond concisely in Indonesian." {
		t.Errorf("part 1 mismatch: %s", req.SystemInstruction.Parts[1].Text)
	}
}

func TestTranslateOpenAIToGemini_ConsecutiveToolResponsesMerged(t *testing.T) {
	reqJSON := `{
		"model": "gemini-3.8-flash-medium",
		"messages": [
			{"role": "user", "content": "Run checks"},
			{
				"role": "assistant",
				"content": null,
				"tool_calls": [
					{"id": "call_tool1_1", "type": "function", "function": {"name": "tool1", "arguments": "{}"}},
					{"id": "call_tool2_2", "type": "function", "function": {"name": "tool2", "arguments": "{}"}}
				]
			},
			{"role": "tool", "tool_call_id": "call_tool1_1", "content": "result 1"},
			{"role": "tool", "tool_call_id": "call_tool2_2", "content": "result 2"}
		]
	}`
	geminiBytes, err := TranslateOpenAIToGemini([]byte(reqJSON))
	if err != nil {
		t.Fatalf("TranslateOpenAIToGemini failed: %v", err)
	}
	var req GeminiRequest
	if err := json.Unmarshal(geminiBytes, &req); err != nil {
		t.Fatalf("unmarshal translated request failed: %v", err)
	}
	// Expected contents: [user, model, user (with 2 function responses)]
	if len(req.Contents) != 3 {
		t.Fatalf("expected 3 contents (user, model, user), got %d", len(req.Contents))
	}
	lastContent := req.Contents[2]
	if lastContent.Role != "user" {
		t.Errorf("expected role user, got %s", lastContent.Role)
	}
	if len(lastContent.Parts) != 2 {
		t.Fatalf("expected 2 functionResponse parts merged in single user turn, got %d", len(lastContent.Parts))
	}
	if lastContent.Parts[0].FunctionResponse == nil || lastContent.Parts[0].FunctionResponse.Name != "tool1" {
		t.Errorf("part 0 expected tool1 functionResponse")
	}
	if lastContent.Parts[1].FunctionResponse == nil || lastContent.Parts[1].FunctionResponse.Name != "tool2" {
		t.Errorf("part 1 expected tool2 functionResponse")
	}
}

func TestTranslateGeminiChunkToOpenAI_StreamingToolCallIndexIncrements(t *testing.T) {
	state := &GeminiStreamState{}
	chunk1 := `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"toolA","args":{"x":1}}}]}}]}`
	chunk2 := `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"toolB","args":{"y":2}}}]}}]}`

	c1Bytes, err := TranslateGeminiChunkToOpenAI([]byte(chunk1), state)
	if err != nil {
		t.Fatalf("chunk 1 failed: %v", err)
	}
	c2Bytes, err := TranslateGeminiChunkToOpenAI([]byte(chunk2), state)
	if err != nil {
		t.Fatalf("chunk 2 failed: %v", err)
	}

	extractToolIndex := func(raw []byte) int {
		for _, line := range strings.Split(string(raw), "\n\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "data: ") || !strings.Contains(line, "tool_calls") {
				continue
			}
			var p map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &p); err == nil {
				if choices, ok := p["choices"].([]any); ok && len(choices) > 0 {
					if delta, ok := choices[0].(map[string]any)["delta"].(map[string]any); ok {
						if tcs, ok := delta["tool_calls"].([]any); ok && len(tcs) > 0 {
							if idx, ok := tcs[0].(map[string]any)["index"].(float64); ok {
								return int(idx)
							}
						}
					}
				}
			}
		}
		return -1
	}

	if idx1 := extractToolIndex(c1Bytes); idx1 != 0 {
		t.Errorf("expected tool call 1 index 0, got %d", idx1)
	}
	if idx2 := extractToolIndex(c2Bytes); idx2 != 1 {
		t.Errorf("expected tool call 2 index 1, got %d", idx2)
	}
}
