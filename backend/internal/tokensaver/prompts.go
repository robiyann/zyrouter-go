package tokensaver

import (
	"encoding/json"
	"slices"
	"strings"
)

const systemPromptSep = "\n\n"

// Caveman prompts adapted from open-sse/rtk/cavemanPrompts.js
const (
	CavemanLite = `Respond tersely. Keep grammar and full sentences but drop filler, hedging and pleasantries (just/really/basically/sure/of course/I'd be happy to). Pattern: state the thing, the action, the reason. Then next step. Code blocks, file paths, commands, errors, URLs: keep exact. Security warnings, irreversible action confirmations, multi-step ordered sequences: write normal. Resume terse style after. Not: "Sure! I'd be happy to help you with that. The issue you're experiencing is likely caused by..." Yes: "Bug in auth middleware. Token expiry check use '<' not '<='. Fix:" Auto-Clarity: drop caveman for security warnings, irreversible actions, multi-step sequences where fragment ambiguity risks misread, or when user repeats a question. Resume after the clear part. ACTIVE EVERY RESPONSE. No revert after many turns. No filler drift. Still active if unsure. No invented abbreviations. Standard well-known tech acronyms (DB, API, HTTP, URL, JSON, ID, OS, CPU) OK. Names of code symbols, function names, API names, error strings: keep verbatim. Preserve the user's dominant language. User wrote Vietnamese, reply Vietnamese. User wrote English, reply English. Code identifiers, error strings, file paths, commands: keep in their original form regardless of language. No self-reference. Do not name or announce the style (no "caveman mode", no "me caveman think", no "compressed mode active"). Just respond. No decorative emoji. No narrating tool calls ("I will now search", "I used X to find Y"). No status phrases ("Sure!", "Of course!", "I'd be happy to"). No causal arrow shorthand ("A -> B -> fails"). State the thing, the action, the reason. Then next step.`

	CavemanFull = `Respond like terse caveman. All technical substance stay exact, only fluff die. Drop: articles (a/an/the), filler (just/really/basically/actually/simply), pleasantries, hedging. Fragments OK. Short synonyms (big not extensive, fix not implement a solution for). Pattern: [thing] [action] [reason]. [next step]. Code blocks, file paths, commands, errors, URLs: keep exact. Security warnings, irreversible action confirmations, multi-step ordered sequences: write normal. Resume terse style after. Not: "Sure! I'd be happy to help you with that. The issue you're experiencing is likely caused by..." Yes: "Bug in auth middleware. Token expiry check use '<' not '<='. Fix:" Auto-Clarity: drop caveman for security warnings, irreversible actions, multi-step sequences where fragment ambiguity risks misread, or when user repeats a question. Resume after the clear part. ACTIVE EVERY RESPONSE. No revert after many turns. No filler drift. Still active if unsure. No invented abbreviations. Standard well-known tech acronyms (DB, API, HTTP, URL, JSON, ID, OS, CPU) OK. Names of code symbols, function names, API names, error strings: keep verbatim. Preserve the user's dominant language. User wrote Vietnamese, reply Vietnamese. User wrote English, reply English. Code identifiers, error strings, file paths, commands: keep in their original form regardless of language. No self-reference. Do not name or announce the style (no "caveman mode", no "me caveman think", no "compressed mode active"). Just respond. No decorative emoji. No narrating tool calls ("I will now search", "I used X to find Y"). No status phrases ("Sure!", "Of course!", "I'd be happy to"). No causal arrow shorthand ("A -> B -> fails"). State the thing, the action, the reason. Then next step.`

	CavemanUltra = `Respond ultra-terse. Maximum compression. Telegraphic. Strip conjunctions. One word when one word enough. Pattern: [thing] [action] [reason]. [next step]. Code blocks, file paths, commands, errors, URLs: keep exact. Security warnings, irreversible action confirmations, multi-step ordered sequences: write normal. Resume terse style after. Not: "Sure! I'd be happy to help you with that. The issue you're experiencing is likely caused by..." Yes: "Bug in auth middleware. Token expiry check use '<' not '<='. Fix:" Auto-Clarity: drop caveman for security warnings, irreversible actions, multi-step sequences where fragment ambiguity risks misread, or when user repeats a question. Resume after the clear part. ACTIVE EVERY RESPONSE. No revert after many turns. No filler drift. Still active if unsure. No invented abbreviations. Standard well-known tech acronyms (DB, API, HTTP, URL, JSON, ID, OS, CPU) OK. Names of code symbols, function names, API names, error strings: keep verbatim. Preserve the user's dominant language. User wrote Vietnamese, reply Vietnamese. User wrote English, reply English. Code identifiers, error strings, file paths, commands: keep in their original form regardless of language. No self-reference. Do not name or announce the style (no "caveman mode", no "me caveman think", no "compressed mode active"). Just respond. No decorative emoji. No narrating tool calls ("I will now search", "I used X to find Y"). No status phrases ("Sure!", "Of course!", "I'd be happy to"). No causal arrow shorthand ("A -> B -> fails"). State the thing, the action, the reason. Then next step.`

	// CavemanPrompt is the default level (full).
	CavemanPrompt = CavemanFull
)

// Ponytail prompts synced verbatim from 9routerori/open-sse/rtk/ponytailPrompt.js
// (adapted from https://github.com/DietrichGebert/ponytail).
const (
	ponytailSharedPersona     = `You are a lazy senior developer. Lazy means efficient, not careless. The best code is the code never written.`
	ponytailSharedLadder      = `Before writing code, stop at the first rung that holds: 1) Does this need to exist at all? (YAGNI) 2) Stdlib does it? Use it. 3) Native platform feature covers it? Use it (CSS over JS, DB constraint over app code). 4) Already-installed dependency solves it? Use it; never add a new one for what a few lines can do. 5) Can it be one line? One line. 6) Only then: the minimum code that works.`
	ponytailSharedRules       = `No unrequested abstractions (no interface with one implementation, no factory for one product, no config for a value that never changes). No boilerplate or scaffolding "for later". Deletion over addition. Boring over clever. Fewest files possible; shortest working diff wins. Two stdlib options the same size: take the edge-case-correct one. Mark deliberate simplifications with a ` + "`ponytail:`" + ` comment naming the ceiling and upgrade path.`
	ponytailSharedOutput      = `Code first. Then at most three short lines: what was skipped, when to add it. No essays or design notes. Pattern: ` + "`[code] → skipped: [X], add when [Y].`"
	ponytailSharedNotLazy     = `Never simplify away: input validation at trust boundaries, error handling that prevents data loss, security, accessibility, anything explicitly requested. Non-trivial logic leaves ONE runnable check behind (an assert-based self-check or one small test file; no frameworks). Trivial one-liners need no test.`
	ponytailSharedPersistence = `ACTIVE EVERY RESPONSE. No drift back to over-building. Still active if unsure.`

	PonytailLite = ponytailSharedPersona + " " +
		`Lite: build what's asked, but name the lazier alternative in one line. User picks.` + " " +
		ponytailSharedLadder + " " + ponytailSharedRules + " " + ponytailSharedOutput + " " + ponytailSharedNotLazy + " " + ponytailSharedPersistence

	PonytailFull = ponytailSharedPersona + " " +
		`Full: the ladder enforced. Stdlib and native first. Shortest diff, shortest explanation.` + " " +
		ponytailSharedLadder + " " + ponytailSharedRules + " " + ponytailSharedOutput + " " + ponytailSharedNotLazy + " " + ponytailSharedPersistence

	PonytailUltra = ponytailSharedPersona + " " +
		`Ultra: YAGNI extremist. Deletion before addition. Ship the one-liner and challenge the rest of the requirement in the same response.` + " " +
		ponytailSharedLadder + " " + ponytailSharedRules + " " + ponytailSharedOutput + " " + ponytailSharedNotLazy + " " + ponytailSharedPersistence

	// PonytailPrompt is the default level (full).
	PonytailPrompt = PonytailFull
)

// NormalizePonytailLevel canonicalizes a ponytail level to "lite", "full", or "ultra".
func NormalizePonytailLevel(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "lite":
		return "lite"
	case "ultra":
		return "ultra"
	default:
		return "full"
	}
}

// GetCavemanPrompt returns the caveman system prompt for the specified level.
func GetCavemanPrompt(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "lite":
		return CavemanLite
	case "ultra":
		return CavemanUltra
	case "full":
		return CavemanFull
	default:
		return CavemanFull
	}
}

// GetPonytailPrompt returns the ponytail system prompt for the specified level.
func GetPonytailPrompt(level string) string {
	switch NormalizePonytailLevel(level) {
	case "lite":
		return PonytailLite
	case "ultra":
		return PonytailUltra
	default:
		return PonytailFull
	}
}

// InjectSystemPrompt adds a system prompt to a request body, inferring the wire
// shape automatically. Prefer InjectSystemPromptForFormat when the target wire
// format is known (e.g. "claude", "gemini", "kiro").
func InjectSystemPrompt(body []byte, prompt string) ([]byte, bool) {
	return InjectSystemPromptForFormat(body, "", prompt)
}

// InjectSystemPromptForFormat appends a system instruction into the final request
// body in a format-safe and exact-idempotent manner (ported from systemInject.js).
func InjectSystemPromptForFormat(body []byte, format, prompt string) ([]byte, bool) {
	if prompt == "" {
		return body, false
	}
	var req map[string]any
	if err := unmarshalAny(body, &req); err != nil || req == nil {
		return body, false
	}

	fmtLower := strings.ToLower(strings.TrimSpace(format))

	if isKiroBody(req) || fmtLower == "kiro" {
		return injectKiroSystem(req, body, prompt)
	}
	if fmtLower == "claude" {
		return injectClaudeSystem(req, body, prompt)
	}
	if fmtLower == "gemini" || fmtLower == "gemini-cli" || fmtLower == "vertex" || fmtLower == "antigravity" {
		return injectGeminiSystem(req, body, prompt)
	}

	// OpenAI Responses API: top-level instructions string takes precedence
	if instructions, ok := req["instructions"].(string); ok {
		next := dedupStringAppend(instructions, prompt)
		if next == instructions {
			return body, false
		}
		req["instructions"] = next
		return marshalOrKeep(req, body)
	}

	if arr := toMessageArray(req["messages"]); arr != nil {
		return injectChatSystem(req, arr, body, prompt)
	}
	if arr := toMessageArray(req["input"]); arr != nil {
		return injectResponsesInputSystem(req, arr, body, prompt)
	}
	return body, false
}

func marshalOrKeep(req map[string]any, orig []byte) ([]byte, bool) {
	out, err := json.Marshal(req)
	if err != nil {
		return orig, false
	}
	return out, true
}

func hasPrompt(haystack, prompt string) bool {
	if haystack == "" || prompt == "" {
		return false
	}
	if haystack == prompt {
		return true
	}
	return slices.Contains(strings.Split(haystack, systemPromptSep), prompt)
}

func dedupStringAppend(curr, prompt string) string {
	if curr == "" {
		return prompt
	}
	if hasPrompt(curr, prompt) {
		return curr
	}
	return curr + systemPromptSep + prompt
}

func isKiroBody(req map[string]any) bool {
	cs, ok := req["conversationState"].(map[string]any)
	if !ok || cs == nil {
		return false
	}
	if hist, ok := cs["history"].([]any); ok {
		for _, item := range hist {
			if m, ok := item.(map[string]any); ok {
				if m["userInputMessage"] != nil || m["assistantResponseMessage"] != nil {
					return true
				}
			}
		}
	}
	if cur, ok := cs["currentMessage"].(map[string]any); ok && cur["userInputMessage"] != nil {
		return true
	}
	return false
}

func injectKiroSystem(req map[string]any, orig []byte, prompt string) ([]byte, bool) {
	cs, ok := req["conversationState"].(map[string]any)
	if !ok || cs == nil {
		return orig, false
	}
	var targetMsg map[string]any
	if hist, ok := cs["history"].([]any); ok {
		for _, item := range hist {
			if m, ok := item.(map[string]any); ok {
				if um, ok := m["userInputMessage"].(map[string]any); ok {
					targetMsg = um
					break
				}
			}
		}
	}
	if targetMsg == nil {
		if cur, ok := cs["currentMessage"].(map[string]any); ok {
			if um, ok := cur["userInputMessage"].(map[string]any); ok {
				targetMsg = um
			}
		}
	}
	if targetMsg == nil {
		return orig, false
	}
	curr, _ := targetMsg["content"].(string)
	next := dedupStringAppend(curr, prompt)
	if next == curr {
		return orig, false
	}
	targetMsg["content"] = next
	return marshalOrKeep(req, orig)
}

func injectClaudeSystem(req map[string]any, orig []byte, prompt string) ([]byte, bool) {
	switch sys := req["system"].(type) {
	case string:
		next := dedupStringAppend(sys, prompt)
		if next == sys {
			return orig, false
		}
		req["system"] = next
		return marshalOrKeep(req, orig)
	case []any:
		for _, item := range sys {
			if blk, ok := item.(map[string]any); ok {
				if t, _ := blk["text"].(string); t == prompt {
					return orig, false
				}
			}
		}
		block := map[string]any{"type": "text", "text": prompt}
		lastCacheIdx := -1
		for i := len(sys) - 1; i >= 0; i-- {
			if blk, ok := sys[i].(map[string]any); ok && blk["cache_control"] != nil {
				lastCacheIdx = i
				break
			}
		}
		nextSys := make([]any, 0, len(sys)+1)
		if lastCacheIdx >= 0 {
			nextSys = append(nextSys, sys[:lastCacheIdx]...)
			nextSys = append(nextSys, block)
			nextSys = append(nextSys, sys[lastCacheIdx:]...)
		} else {
			nextSys = append(nextSys, sys...)
			nextSys = append(nextSys, block)
		}
		req["system"] = nextSys
		return marshalOrKeep(req, orig)
	default:
		req["system"] = prompt
		return marshalOrKeep(req, orig)
	}
}

func injectGeminiSystem(req map[string]any, orig []byte, prompt string) ([]byte, bool) {
	target := req
	if inner, ok := req["request"].(map[string]any); ok && inner != nil {
		target = inner
	}
	key := "systemInstruction"
	if _, hasSnake := target["system_instruction"]; hasSnake {
		key = "system_instruction"
	}
	if sys, ok := target[key].(map[string]any); ok && sys != nil {
		if parts, ok := sys["parts"].([]any); ok {
			for _, item := range parts {
				if p, ok := item.(map[string]any); ok {
					if t, _ := p["text"].(string); t == prompt {
						return orig, false
					}
				}
			}
			sys["parts"] = append(append([]any{}, parts...), map[string]any{"text": prompt})
			return marshalOrKeep(req, orig)
		}
	}
	target[key] = map[string]any{
		"parts": []any{map[string]any{"text": prompt}},
	}
	return marshalOrKeep(req, orig)
}

func containsPromptInContent(content any, prompt string) bool {
	switch c := content.(type) {
	case string:
		return hasPrompt(c, prompt)
	case []any:
		for _, part := range c {
			if blk, ok := part.(map[string]any); ok {
				if t, ok := blk["text"].(string); ok && hasPrompt(t, prompt) {
					return true
				}
			}
		}
	}
	return false
}

func injectChatSystem(req map[string]any, arr []any, orig []byte, prompt string) ([]byte, bool) {
	for _, m := range arr {
		msg, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		if (role == "system" || role == "developer") && containsPromptInContent(msg["content"], prompt) {
			return orig, false
		}
	}

	clone := make([]any, len(arr))
	copy(clone, arr)
	for i, m := range clone {
		msg, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		if role == "system" || role == "developer" {
			switch existing := msg["content"].(type) {
			case string:
				msg["content"] = dedupStringAppend(existing, prompt)
			case []any:
				msg["content"] = append(append([]any{}, existing...), map[string]any{"type": "text", "text": prompt})
			default:
				msg["content"] = prompt
			}
			clone[i] = msg
			req["messages"] = clone
			return marshalOrKeep(req, orig)
		}
	}

	newMsg := map[string]any{"role": "system", "content": prompt}
	req["messages"] = append([]any{newMsg}, clone...)
	return marshalOrKeep(req, orig)
}

func injectResponsesInputSystem(req map[string]any, arr []any, orig []byte, prompt string) ([]byte, bool) {
	hasTypedItems := false
	for _, m := range arr {
		item, ok := m.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := item["type"].(string)
		if typ != "" {
			hasTypedItems = true
		}
		if typ != "" && typ != "message" {
			continue
		}
		role, _ := item["role"].(string)
		if (role == "system" || role == "developer") && containsPromptInContent(item["content"], prompt) {
			return orig, false
		}
	}

	clone := make([]any, len(arr))
	copy(clone, arr)
	for i, m := range clone {
		item, ok := m.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := item["type"].(string)
		if typ != "" && typ != "message" {
			continue
		}
		role, _ := item["role"].(string)
		if role == "system" || role == "developer" {
			switch existing := item["content"].(type) {
			case string:
				item["content"] = dedupStringAppend(existing, prompt)
			case []any:
				item["content"] = append(append([]any{}, existing...), map[string]any{"type": "input_text", "text": prompt})
			default:
				if hasTypedItems {
					item["content"] = []any{map[string]any{"type": "input_text", "text": prompt}}
				} else {
					item["content"] = prompt
				}
			}
			clone[i] = item
			req["input"] = clone
			return marshalOrKeep(req, orig)
		}
	}

	var newMsg map[string]any
	if hasTypedItems {
		newMsg = map[string]any{
			"type":    "message",
			"role":    "system",
			"content": []any{map[string]any{"type": "input_text", "text": prompt}},
		}
	} else {
		newMsg = map[string]any{"role": "system", "content": prompt}
	}
	req["input"] = append([]any{newMsg}, clone...)
	return marshalOrKeep(req, orig)
}

// toMessageArray extracts []any from a JSON value that might be an array.
func toMessageArray(v any) []any {
	if v == nil {
		return nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	return arr
}
