package chat

import (
	"encoding/json"
	"strings"
)

const aliasPromptSep = "\n\n"

func normalizeSystemPromptMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "prepend":
		return "prepend"
	case "override":
		return "override"
	default:
		return "append"
	}
}

// applyAliasSystemPrompt injects an opt-in custom model system prompt exactly
// once at the chat entry boundary (before combo/failover retries). When prompt
// is empty it returns body untouched with zero allocations.
func applyAliasSystemPrompt(body []byte, prompt, mode string) []byte {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" || len(body) == 0 {
		return body
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil || payload == nil {
		return body
	}
	if !applyAliasSystemPromptMap(payload, false, prompt, mode) {
		return body
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return body
	}
	return out
}

// applyAliasSystemPromptMap mutates a decoded chat/messages payload map in
// place. When isClaudeNative is true it writes to the top-level Anthropic
// `system` field; otherwise it handles OpenAI `messages`, Responses
// `instructions`, or native Gemini `systemInstruction`.
func applyAliasSystemPromptMap(payload map[string]any, isClaudeNative bool, prompt, mode string) bool {
	prompt = strings.TrimSpace(prompt)
	if payload == nil || prompt == "" {
		return false
	}
	mode = normalizeSystemPromptMode(mode)

	if isClaudeNative {
		return applyClaudeSystemPrompt(payload, prompt, mode)
	}
	if _, hasContents := payload["contents"]; hasContents {
		if _, hasMessages := payload["messages"]; !hasMessages {
			return applyGeminiSystemPrompt(payload, prompt, mode)
		}
	}
	if instr, ok := payload["instructions"].(string); ok {
		next := mergeSystemPromptText(instr, prompt, mode)
		if next == instr {
			return false
		}
		payload["instructions"] = next
		return true
	}
	return applyOpenAIMessagesSystemPrompt(payload, prompt, mode)
}

func mergeSystemPromptText(existing, injected, mode string) string {
	existing = strings.TrimSpace(existing)
	injected = strings.TrimSpace(injected)
	if injected == "" {
		return existing
	}
	if existing == "" || mode == "override" {
		return injected
	}
	if strings.Contains(existing, injected) {
		return existing
	}
	if mode == "prepend" {
		return injected + aliasPromptSep + existing
	}
	return existing + aliasPromptSep + injected
}

func extractMessageText(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				if t, _ := m["text"].(string); strings.TrimSpace(t) != "" {
					parts = append(parts, t)
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func applyOpenAIMessagesSystemPrompt(payload map[string]any, prompt, mode string) bool {
	rawMsgs, ok := payload["messages"].([]any)
	if !ok {
		return false
	}

	// Collect any existing leading/scattered system or developer messages so we
	// always emit a single unified leading `system` message (required by Mistral
	// and optimal for OpenAI/Anthropic prompt caching).
	var existingParts []string
	rest := make([]any, 0, len(rawMsgs))
	for _, item := range rawMsgs {
		m, ok := item.(map[string]any)
		if !ok {
			rest = append(rest, item)
			continue
		}
		role, _ := m["role"].(string)
		lowerRole := strings.ToLower(strings.TrimSpace(role))
		if lowerRole == "system" || lowerRole == "developer" {
			if txt := strings.TrimSpace(extractMessageText(m["content"])); txt != "" {
				existingParts = append(existingParts, txt)
			}
			continue
		}
		rest = append(rest, item)
	}

	merged := mergeSystemPromptText(strings.Join(existingParts, aliasPromptSep), prompt, mode)
	out := make([]any, 0, len(rest)+1)
	out = append(out, map[string]any{
		"role":    "system",
		"content": merged,
	})
	out = append(out, rest...)
	payload["messages"] = out
	return true
}

func applyClaudeSystemPrompt(payload map[string]any, prompt, mode string) bool {
	switch existing := payload["system"].(type) {
	case string:
		payload["system"] = mergeSystemPromptText(existing, prompt, mode)
		return true
	case []any:
		if mode == "override" {
			payload["system"] = prompt
			return true
		}
		for _, item := range existing {
			if m, ok := item.(map[string]any); ok {
				if txt, _ := m["text"].(string); strings.Contains(txt, prompt) {
					return false
				}
			}
		}
		block := map[string]any{"type": "text", "text": prompt}
		if mode == "prepend" {
			payload["system"] = append([]any{block}, existing...)
		} else {
			payload["system"] = append(existing, block)
		}
		return true
	default:
		payload["system"] = prompt
		return true
	}
}

func applyGeminiSystemPrompt(payload map[string]any, prompt, mode string) bool {
	var existing string
	if si, ok := payload["systemInstruction"].(map[string]any); ok {
		existing = extractMessageText(si["parts"])
	}
	merged := mergeSystemPromptText(existing, prompt, mode)
	payload["systemInstruction"] = map[string]any{
		"parts": []any{map[string]any{"text": merged}},
	}
	return true
}
