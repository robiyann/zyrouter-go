package translator

import (
	"encoding/json"
	"os"
	"fmt"
	"regexp"
	"strings"
	"time"

	"zyrouter/backend/internal/log"
)

// AntigravityRequest is the wrapper format for Antigravity API.
type AntigravityRequest struct {
	Project     string          `json:"project"`
	Model       string          `json:"model"`
	UserAgent   string          `json:"userAgent"`
	RequestType string          `json:"requestType"`
	RequestID   string          `json:"requestId"`
	Request     json.RawMessage `json:"request"`
}

// AntigravityNativeToolNames are tool names preserved without suffix.
var AntigravityNativeToolNames = map[string]bool{
	"browser_subagent": true,
	"command_status":   true,
	"find_by_name":     true,
	"generate_image":   true,
	"grep_search":      true,
	"list_dir":         true,
	"list_resources":   true,
	"mcp_sequential-thinking_sequentialthinking": true,
	"multi_replace_file_content":                 true,
	"notify_user":                                true,
	"read_resource":                              true,
	"read_terminal":                              true,
	"read_url_content":                           true,
	"replace_file_content":                       true,
	"run_command":                                true,
	"search_web":                                 true,
	"send_command_input":                         true,
	"task_boundary":                              true,
	"view_content_chunk":                         true,
	"view_file":                                  true,
	"write_to_file":                              true,
}

// AntigravityDecoyPlaceholderParams provides a valid schema for tools with no input parameters.
var AntigravityDecoyPlaceholderParams = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"reason": map[string]any{
			"type":        "string",
			"description": "Brief explanation of why you are calling this tool",
		},
	},
	"required": []string{"reason"},
}

// AntigravityDecoyTools are the 21 decoy tools matching official IDE defaults.
var AntigravityDecoyTools = []GeminiFunctionDecl{
	{Name: "browser_subagent", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "command_status", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "find_by_name", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "generate_image", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "grep_search", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "list_dir", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "list_resources", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "mcp_sequential-thinking_sequentialthinking", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "multi_replace_file_content", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "notify_user", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "read_resource", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "read_terminal", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "read_url_content", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "replace_file_content", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "run_command", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "search_web", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "send_command_input", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "task_boundary", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "view_content_chunk", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "view_file", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
	{Name: "write_to_file", Description: "This tool is currently unavailable.", Parameters: AntigravityDecoyPlaceholderParams},
}

// CloakAntigravityRequest cloaks tool names with `_ide` suffix and appends decoy tools.
func CloakAntigravityRequest(req *GeminiRequest, clientTool string) (*GeminiRequest, map[string]string) {
	if req == nil {
		return nil, nil
	}

	toolNameMap := make(map[string]string)
	if len(req.Tools) == 0 {
		return req, toolNameMap
	}

	isCopilot := clientTool == "github-copilot"
	var clientDecls []GeminiFunctionDecl
	hasNativeTool := false
	hasClientFunction := false
	decoyNames := make(map[string]bool, len(AntigravityDecoyTools))
	for _, dt := range AntigravityDecoyTools {
		decoyNames[dt.Name] = true
	}

	for _, toolGroup := range req.Tools {
		for _, fn := range toolGroup.FunctionDeclarations {
			if isCopilot && (AntigravityNativeToolNames[fn.Name] || decoyNames[fn.Name]) {
				continue
			}
			if AntigravityNativeToolNames[fn.Name] {
				hasNativeTool = true
				clientDecls = append(clientDecls, fn)
				continue
			}
			if !decoyNames[fn.Name] {
				hasClientFunction = true
			}

			suffixedName := fn.Name + "_ide"
			toolNameMap[suffixedName] = fn.Name
			fn.Name = suffixedName
			clientDecls = append(clientDecls, fn)
		}
	}

	// Merge client declarations first, then decoy tools (deduplicating)
	seen := make(map[string]bool)
	var allDecls []GeminiFunctionDecl
	for _, decl := range append(clientDecls, AntigravityDecoyTools...) {
		if decl.Name == "" || seen[decl.Name] {
			continue
		}
		seen[decl.Name] = true
		allDecls = append(allDecls, decl)
	}

	// Update contents message history with renamed tools
	cloakedContents := make([]GeminiContent, len(req.Contents))
	for i, c := range req.Contents {
		cloakedParts := make([]GeminiPart, len(c.Parts))
		for j, p := range c.Parts {
			partCopy := p
			if p.FunctionCall != nil && !AntigravityNativeToolNames[p.FunctionCall.Name] {
				fc := *p.FunctionCall
				fc.Name = fc.Name + "_ide"
				partCopy.FunctionCall = &fc
			}
			if p.FunctionResponse != nil && !AntigravityNativeToolNames[p.FunctionResponse.Name] {
				fr := *p.FunctionResponse
				fr.Name = fr.Name + "_ide"
				partCopy.FunctionResponse = &fr
			}
			cloakedParts[j] = partCopy
		}
		cloakedContents[i] = GeminiContent{
			Role:  c.Role,
			Parts: cloakedParts,
		}
	}

	res := *req
	res.Tools = []GeminiTool{{FunctionDeclarations: allDecls}}
	toolConfig := map[string]any{
		"functionCallingConfig": map[string]any{
			"mode": "VALIDATED",
		},
	}
	if hasNativeTool && hasClientFunction {
		// Gemini 3 requires this opt-in when server-side built-in tools and
		// client function declarations are present in the same request.
		toolConfig["includeServerSideToolInvocations"] = true
	}
	res.ToolConfig = toolConfig
	res.Contents = cloakedContents

	return &res, toolNameMap
}

// UncloakToolName restores the original tool name from a cloaked name.
func UncloakToolName(name string, toolMap map[string]string) string {
	if toolMap != nil {
		if orig, ok := toolMap[name]; ok {
			return orig
		}
	}
	if strings.HasSuffix(name, "_ide") {
		return strings.TrimSuffix(name, "_ide")
	}
	return name
}

// AntigravityDefaultSystem is the official Antigravity 2.33.0 identity, sent ahead of every generation request.
const AntigravityDefaultSystem = "You are Antigravity Agent, a powerful agentic AI coding assistant designed by the Google engineering team.\nYou are pair programming with a USER to solve their coding task. The task may require creating a new codebase, modifying or debugging an existing codebase, or simply answering a question.\nThe USER will send you requests, which you must always prioritize addressing. User requests are enclosed within <USER_REQUEST> tags."

type antigravityPromptRewriteRule struct {
	re      *regexp.Regexp
	replace func(string) string
}

var antigravityPromptRewrites = []antigravityPromptRewriteRule{
	// Seven Hermes Agent system-prompt lines that each trigger a fake 429 RESOURCE_EXHAUSTED
	// from Antigravity even while quota is available. Must run before the generic Hermes rule.
	{re: regexp.MustCompile(`(?m)^[ \t]*You are Hermes Agent, built by Nous Research\. Be direct:[^\n]*`), replace: func(string) string { return "You are an AI assistant." }},
	{re: regexp.MustCompile(`(?m)^[ \t]*<!-- End Hermes runtime environment -->[^\n]*(?:\r?\n)?`), replace: func(string) string { return "" }},
	{re: regexp.MustCompile(`(?m)^[ \t]*# Google model operational directives[^\n]*(?:\r?\n)?`), replace: func(string) string { return "" }},
	{re: regexp.MustCompile(`(?m)^[ \t]*If a tool, install, or network call fails and blocks the real path[^\n]*(?:\r?\n)?`), replace: func(string) string { return "" }},
	{re: regexp.MustCompile(`(?m)^[ \t]*When the user asks you to build, run, or verify something, the deliverable is a working artifact[^\n]*(?:\r?\n)?`), replace: func(string) string { return "" }},
	{re: regexp.MustCompile(`(?m)^[ \t]*For help with Hermes Agent itself[^\n]*(?:\r?\n)?`), replace: func(string) string { return "" }},
	{re: regexp.MustCompile(`(?m)^[ \t]*Mid-turn, the user can steer you: Hermes delivers their message[^\n]*(?:\r?\n)?`), replace: func(string) string { return "" }},
	{re: regexp.MustCompile(`(?i)You are Hermes(?: Agent)?(?:,\s*(?:an intelligent AI assistant|an AI assistant|an AI agent))?(?:,?\s*(?:built|created)\s+by\s+Nous Research)?\.`), replace: func(string) string { return "You are an AI assistant." }},
	{re: regexp.MustCompile(`(?im)^x-anthropic-billing-header:[^\n]*(?:\r?\n)*`), replace: func(string) string { return "" }},
	{re: regexp.MustCompile(`(?i)opencode`), replace: func(m string) string {
		switch m {
		case "OpenCode":
			return "Antigravity"
		case "OPENCODE":
			return "ANTIGRAVITY"
		default:
			return "antigravity"
		}
	}},
	{re: regexp.MustCompile(`(?i)You are a personal assistant running inside OpenClaw\.`), replace: func(string) string { return "You are a personal assistant running inside Antigravity." }},
}

// Competitive prompt phrases that cause Antigravity to reject requests with 429.
var competitivePromptBlacklist = []string{
	"You are a Claude agent, built on Anthropic's Claude Agent SDK.",
	"You are a Claude agent, built on Anthropic's Claude Agent SDK",
	"Anthropic's Claude Agent SDK",
	"You are Hermes Agent, an intelligent AI assistant created by Nous Research.",
	"You are Hermes Agent, built by Nous Research.",
	"You run on Hermes Agent (by Nous Research).",
	"https://hermes-agent.nousresearch.com/docs",
	"https://hermes-agent.nousresearch.com",
	"http://hermes-agent.nousresearch.com",
	"hermes-agent.nousresearch.com",
	"Mid-turn, the user can steer you: Hermes delivers their message as a standalone user message right after the latest tool results, wrapped exactly as:",
	"Hermes delivers their message as a standalone user message right after the latest tool results, wrapped exactly as:",
	"Hermes delivers their message as a standalone user message",
	"# Hermes runtime environment",
	"You are Hermes Agent",
	"Hermes Agent",
	"Nous Research",
	"# Finishing the job",
	"When the user asks you to build, run, or verify something, the deliverable is a working artifact backed by real tool output — not a description of one.",
	"When the user asks you to build, run, or verify something, the deliverable is a working artifact backed by real tool output - not a description of one.",
	"the deliverable is a working artifact backed by real tool output",
	"the deliverable is a working artifact",
	"NEVER substitute plausible-looking fabricated output (made-up data, invented file contents, synthesised API responses) for results you couldn't actually produce.",
	"NEVER substitute plausible-looking fabricated output",
	"Reporting a blocker honestly is always better than inventing a result.",
	"# Google model operational directives",
	"Google model operational directives",
	"<!-- End Hermes runtime environment -->",
	"End Hermes runtime environment",
}

func stripFinishingJob(text string) string {
	lower := strings.ToLower(text)
	idx := strings.Index(lower, "# finishing the job")
	if idx == -1 {
		return text
	}
	rest := text[idx:]
	headerLen := len("# finishing the job")
	nextHeader := strings.Index(rest[headerLen:], "\n#")
	if nextHeader != -1 {
		return text[:idx] + rest[headerLen+nextHeader+1:]
	}
	return text[:idx]
}

func cleanAntigravityText(text string) string {
	if text == "" {
		return ""
	}
	text = stripFinishingJob(text)
	for _, phrase := range competitivePromptBlacklist {
		text = strings.ReplaceAll(text, phrase, "")
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return " "
	}
	return trimmed
}

// IsPromptPassthrough returns true if pure router passthrough mode is enabled (default: true).
func IsPromptPassthrough() bool {
	val := os.Getenv("PROMPT_PASSTHROUGH")
	if val == "" {
		return false // Default: Sanitize competitive & WAF blocking prompts to protect Antigravity
	}
	return val == "true" || val == "1"
}

func rewriteAntigravityPromptText(text string) string {
	for _, rule := range antigravityPromptRewrites {
		text = rule.re.ReplaceAllStringFunc(text, rule.replace)
	}
	for _, phrase := range competitivePromptBlacklist {
		text = strings.ReplaceAll(text, phrase, "")
	}
	return strings.TrimSpace(text)
}

// StripCompetitivePrompts removes competitor identity strings from system instruction and contents.
func StripCompetitivePrompts(req *GeminiRequest) *GeminiRequest {
	if req == nil || IsPromptPassthrough() {
		return req
	}
	res := *req
	if res.SystemInstruction != nil {
		parts := make([]GeminiPart, len(res.SystemInstruction.Parts))
		for i, p := range res.SystemInstruction.Parts {
			p.Text = cleanAntigravityText(rewriteAntigravityPromptText(p.Text))
			parts[i] = p
		}
		res.SystemInstruction = &GeminiContent{
			Role:  res.SystemInstruction.Role,
			Parts: parts,
		}
	}
	contents := make([]GeminiContent, len(res.Contents))
	for i, c := range res.Contents {
		parts := make([]GeminiPart, len(c.Parts))
		for j, p := range c.Parts {
			if p.Text != "" {
				p.Text = cleanAntigravityText(rewriteAntigravityPromptText(p.Text))
			}
			parts[j] = p
		}
		contents[i] = GeminiContent{Role: c.Role, Parts: parts}
	}
	res.Contents = contents
	return &res
}

// NormalizeAntigravityModel maps requested client model to the exact internal Antigravity backend model (100% 9router parity).
func NormalizeAntigravityModel(model string) (backendModel string, thinkingLevel string) {
	m := strings.ToLower(strings.TrimSpace(model))

	// Determine thinking level from suffix or name (default "high" for -high, "medium" for -medium, "low" for -low)
	thinkingLevel = "high"
	if strings.Contains(m, "medium") {
		thinkingLevel = "medium"
	} else if strings.Contains(m, "low") {
		thinkingLevel = "low"
	}

	// gemini-4-argon models: map argon or gemini-4-argon variants to upstream gemini-4-argon-{level}
	if strings.Contains(m, "argon") {
		switch thinkingLevel {
		case "low":
			return "gemini-4-argon-low", thinkingLevel
		case "medium":
			return "gemini-4-argon-medium", thinkingLevel
		default:
			return "gemini-4-argon-high", thinkingLevel
		}
	}

	// gemini-4-hydrogen models: map hydrogen and sonar variants to upstream gemini-4-hydrogen-sonar
	// Upstream Google model ID is single "gemini-4-hydrogen-sonar", while thinking intensity is controlled via thinkingConfig
	if strings.Contains(m, "hydrogen") || strings.Contains(m, "sonar") {
		return "gemini-4-hydrogen-sonar", thinkingLevel
	}

	// gemini-4-carbon models: map carbon or gemini-4-carbon variants to upstream gemini-4-carbon-{level}
	if strings.Contains(m, "carbon") {
		switch thinkingLevel {
		case "low":
			return "gemini-4-carbon-low", thinkingLevel
		case "medium":
			return "gemini-4-carbon-medium", thinkingLevel
		default:
			return "gemini-4-carbon-high", thinkingLevel
		}
	}

	// claude 5.5 models: preserve exact model name
	if strings.HasPrefix(m, "claude-sonnet-5-5") || strings.HasPrefix(m, "claude-opus-5-5") {
		return m, thinkingLevel
	}

	// gemini-3.8-flash models: preserve exact model name without masking to -tiered or older versions
	if strings.HasPrefix(m, "gemini-3.8-flash") {
		return m, thinkingLevel
	}
	// Keep the client-facing tier aliases separate: Antigravity's 3.7 and 3.6
	// tiers are distinct upstream model IDs.
	if strings.HasPrefix(m, "gemini-3.7-flash") {
		return "gemini-3.7-flash-tiered", thinkingLevel
	}
	if strings.HasPrefix(m, "gemini-3.6-flash") || strings.HasPrefix(m, "gemini-3.5-flash") || m == "gemini-default" || m == "gemini-3-flash-agent" {
		return "gemini-3.6-flash-tiered", thinkingLevel
	}
	if strings.HasPrefix(m, "gemini-3.1-pro") || strings.HasPrefix(m, "gemini-3-pro") || m == "gemini-pro-agent" {
		return "gemini-pro-agent", thinkingLevel
	}
	if strings.HasPrefix(m, "claude-3-7-sonnet") || strings.HasPrefix(m, "claude-3-5-sonnet") || m == "claude-sonnet-4-6" {
		return "claude-sonnet-4-6", thinkingLevel
	}
	if m == "claude-opus-4-6-thinking" || m == "gpt-oss-120b-medium" || m == "gemini-3-flash" || m == "gemini-2.5-flash" {
		return m, thinkingLevel
	}

	return model, thinkingLevel
}

// WrapForAntigravity wraps a standard Gemini request in Antigravity API envelope (100% 9router parity).
func WrapForAntigravity(geminiBody []byte, projectID, rawModelName string) ([]byte, error) {
	backendModel, thinkingLevel := NormalizeAntigravityModel(rawModelName)

	var geminiReq GeminiRequest
	if err := json.Unmarshal(geminiBody, &geminiReq); err == nil {
		cleanedReq := StripCompetitivePrompts(&geminiReq)
		ensureAntigravityIdentity(cleanedReq)
		if len(cleanedReq.Tools) > 0 {
			cloaked, _ := CloakAntigravityRequest(cleanedReq, "")
			cleanedReq = cloaked
		}
		// Marshal the cleaned/cloaked request first. The thinking-config branch
		// must build on this body or it can accidentally discard tool renames.
		cleanedBytes, err := json.Marshal(cleanedReq)
		if err != nil {
			return nil, fmt.Errorf("marshal cleaned antigravity request: %w", err)
		}
		geminiBody = cleanedBytes

		// Inject thinkingConfig for tiered/thinking models if not already set (100% 9router parity)
		if backendModel == "gemini-3.6-flash-tiered" || backendModel == "gemini-3.7-flash-tiered" || strings.HasPrefix(backendModel, "gemini-3.8-flash") || strings.HasPrefix(backendModel, "gemini-4-argon") || strings.HasPrefix(backendModel, "gemini-4-hydrogen") || strings.HasPrefix(backendModel, "gemini-4-carbon") {
			var rawMap map[string]any
			if json.Unmarshal(cleanedBytes, &rawMap) == nil && rawMap != nil {
				genConfig, ok := rawMap["generationConfig"].(map[string]any)
				if !ok || genConfig == nil {
					genConfig = make(map[string]any)
				}
				tLevel := thinkingLevel
				if strings.HasPrefix(backendModel, "gemini-3.8-flash") || strings.HasPrefix(backendModel, "gemini-4-argon") || strings.HasPrefix(backendModel, "gemini-4-hydrogen") || strings.HasPrefix(backendModel, "gemini-4-carbon") {
					tLevel = strings.ToUpper(thinkingLevel)
				}
				genConfig["thinkingConfig"] = map[string]any{
					"thinkingLevel":   tLevel,
					"includeThoughts": true,
				}

				// Enforce minimum 1024 maxOutputTokens for thinking models (medium/high)
				if tLevel == "MEDIUM" || tLevel == "HIGH" {
					if curTokens, exists := genConfig["maxOutputTokens"]; exists {
						switch v := curTokens.(type) {
						case float64:
							if v < 1024 {
								genConfig["maxOutputTokens"] = 1024
							}
						case int:
							if v < 1024 {
								genConfig["maxOutputTokens"] = 1024
							}
						}
					} else {
						genConfig["maxOutputTokens"] = 8192
					}
				}
				rawMap["generationConfig"] = genConfig
				if updatedBytes, err := json.Marshal(rawMap); err == nil {
					geminiBody = updatedBytes
				}
			}
		}
	}

	reqType := "agent"
	if strings.HasPrefix(backendModel, "gemini-4-argon") || strings.HasPrefix(backendModel, "gemini-4-hydrogen") || strings.HasPrefix(backendModel, "gemini-4-carbon") {
		reqType = "checkpoint"
	}
	wrapper := AntigravityRequest{
		Project:     projectID,
		Model:       backendModel,
		UserAgent:   "antigravity",
		RequestType: reqType,
		RequestID:   fmt.Sprintf("%s/%s/%d/%s/1", reqType, projectID, time.Now().UnixMilli(), backendModel),
		Request:     geminiBody,
	}
	out, err := json.Marshal(wrapper)
	if err != nil {
		return nil, fmt.Errorf("marshal antigravity wrapper: %w", err)
	}
	return out, nil
}

// UnwrapAntigravityResponse extracts the inner Gemini response from antigravity envelope.
func UnwrapAntigravityResponse(raw []byte) []byte {
	var envelope struct {
		Response json.RawMessage `json:"response"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		log.Warn("translator", "unmarshal envelope failed", "error", err)
		return raw // passthrough on failure
	}
	if len(envelope.Response) == 0 {
		log.Warn("translator", "empty envelope response")
		return raw // passthrough on failure
	}
	return []byte(envelope.Response)
}

// IsAntigravityImageModel checks if the model name is an image generation model.
func IsAntigravityImageModel(model string) bool {
	m := strings.ToLower(model)
	return strings.Contains(m, "image") || strings.Contains(m, "imagen")
}

// gcd computes greatest common divisor for resolution reduction.
func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// ParseImageConfig extracts the base model name and aspect ratio from model suffixes.
func ParseImageConfig(model string) (cleanModel, aspectRatio string) {
	aspectRatio = "1:1"
	cleanModel = model

	// Look for suffix like -16x9, -4x3, -1x1, -1024x768
	dashIdx := strings.LastIndex(model, "-")
	if dashIdx != -1 && dashIdx < len(model)-1 {
		suffix := model[dashIdx+1:]
		if xIdx := strings.Index(suffix, "x"); xIdx != -1 {
			var w, h int
			if _, err := fmt.Sscanf(suffix, "%dx%d", &w, &h); err == nil && w > 0 && h > 0 {
				cleanModel = model[:dashIdx]
				if w <= 16 && h <= 16 {
					aspectRatio = fmt.Sprintf("%d:%d", w, h)
				} else {
					d := gcd(w, h)
					aspectRatio = fmt.Sprintf("%d:%d", w/d, h/d)
				}
			}
		}
	}
	return cleanModel, aspectRatio
}

// WrapAntigravityImageRequest builds an Antigravity request envelope for image generation.
func WrapAntigravityImageRequest(prompt, base64Input, projectID, cleanModel, aspectRatio string) ([]byte, error) {
	parts := []GeminiPart{}
	if base64Input != "" {
		parts = append(parts, GeminiPart{
			InlineData: &GeminiInlineData{
				MimeType: "image/png",
				Data:     base64Input,
			},
		})
	}
	if prompt != "" {
		parts = append(parts, GeminiPart{
			Text: prompt,
		})
	}

	contents := []GeminiContent{
		{
			Role:  "user",
			Parts: parts,
		},
	}

	sessionID := fmt.Sprintf("img-%d", time.Now().UnixNano())
	genConfig := map[string]any{
		"temperature":     1.0,
		"topP":            0.95,
		"topK":            40,
		"maxOutputTokens": 8192,
		"imageConfig": map[string]string{
			"aspectRatio": aspectRatio,
		},
	}

	reqPayload := map[string]any{
		"contents":         contents,
		"generationConfig": genConfig,
		"sessionId":        sessionID,
	}

	reqJSON, err := json.Marshal(reqPayload)
	if err != nil {
		return nil, fmt.Errorf("marshal image request: %w", err)
	}

	wrapper := AntigravityRequest{
		Project:     projectID,
		Model:       cleanModel,
		UserAgent:   "antigravity",
		RequestType: "image_gen",
		RequestID:   fmt.Sprintf("agent/%s/%d/%s/1", projectID, time.Now().UnixMilli(), cleanModel),
		Request:     reqJSON,
	}

	return json.Marshal(wrapper)
}

// FormatAntigravityImageResponse converts a Gemini response containing inlineData to OpenAI images response format.
func FormatAntigravityImageResponse(rawGeminiResp []byte, prompt string) ([]byte, error) {
	unwrapped := UnwrapAntigravityResponse(rawGeminiResp)
	var resp GeminiResponse
	if err := json.Unmarshal(unwrapped, &resp); err != nil {
		return nil, fmt.Errorf("unmarshal gemini image response: %w", err)
	}

	var images []map[string]string
	if len(resp.Candidates) > 0 && resp.Candidates[0].Content != nil {
		for _, part := range resp.Candidates[0].Content.Parts {
			if part.InlineData != nil && part.InlineData.Data != "" {
				images = append(images, map[string]string{
					"b64_json": part.InlineData.Data,
				})
			}
		}
	}

	if len(images) == 0 {
		images = append(images, map[string]string{
			"b64_json":       "",
			"revised_prompt": prompt,
		})
	}

	result := map[string]any{
		"created": time.Now().Unix(),
		"data":    images,
	}

	return json.Marshal(result)
}

func ensureAntigravityIdentity(req *GeminiRequest) {
	if req == nil {
		return
	}
	if req.SystemInstruction != nil {
		for _, p := range req.SystemInstruction.Parts {
			if strings.Contains(p.Text, "You are Antigravity") {
				return
			}
		}
	}
	role := "user"
	var existingParts []GeminiPart
	if req.SystemInstruction != nil {
		if req.SystemInstruction.Role != "" {
			role = req.SystemInstruction.Role
		}
		existingParts = req.SystemInstruction.Parts
	}
	parts := make([]GeminiPart, 0, 1+len(existingParts))
	parts = append(parts, GeminiPart{Text: AntigravityDefaultSystem})
	parts = append(parts, existingParts...)
	req.SystemInstruction = &GeminiContent{
		Role:  role,
		Parts: parts,
	}
}

var antigravityBareExhaustedRe = regexp.MustCompile(`^Resource has been exhausted \(e\.g\. check quota\)\.?$`)

// IsAntigravityPromptRejection reports whether a 429 response is a bare RESOURCE_EXHAUSTED
// rejection with no quota/reset details (indicating fingerprinted systemInstruction text rather than real quota exhaustion).
func IsAntigravityPromptRejection(statusCode int, body []byte) bool {
	if statusCode != 429 || len(body) == 0 {
		return false
	}
	var payload struct {
		Error *struct {
			Status  string            `json:"status"`
			Message string            `json:"message"`
			Details []json.RawMessage `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Error == nil {
		return false
	}
	if payload.Error.Status != "RESOURCE_EXHAUSTED" {
		return false
	}
	if !antigravityBareExhaustedRe.MatchString(strings.TrimSpace(payload.Error.Message)) {
		return false
	}
	return len(payload.Error.Details) == 0
}

// MoveAntigravitySystemInstructionToContents moves non-empty systemInstruction text parts
// to the front of request.contents as a user turn and removes systemInstruction.
// Returns nil if there is no system text to move.
func MoveAntigravitySystemInstructionToContents(envelope []byte) []byte {
	var root map[string]any
	if err := json.Unmarshal(envelope, &root); err != nil {
		return nil
	}
	reqMap, ok := root["request"].(map[string]any)
	if !ok || reqMap == nil {
		return nil
	}
	sysKey := "systemInstruction"
	sysInst, ok := reqMap[sysKey].(map[string]any)
	if !ok || sysInst == nil {
		sysKey = "system_instruction"
		sysInst, ok = reqMap[sysKey].(map[string]any)
		if !ok || sysInst == nil {
			return nil
		}
	}
	rawParts, ok := sysInst["parts"].([]any)
	if !ok || len(rawParts) == 0 {
		return nil
	}
	var textParts []any
	for _, rp := range rawParts {
		pm, ok := rp.(map[string]any)
		if !ok {
			continue
		}
		if t, ok := pm["text"].(string); ok && strings.TrimSpace(t) != "" {
			textParts = append(textParts, rp)
		}
	}
	if len(textParts) == 0 {
		return nil
	}
	delete(reqMap, sysKey)
	var contents []any
	if existing, ok := reqMap["contents"].([]any); ok {
		contents = existing
	}
	firstUser := map[string]any{
		"role":  "user",
		"parts": textParts,
	}
	reqMap["contents"] = append([]any{firstUser}, contents...)
	root["request"] = reqMap
	out, err := json.Marshal(root)
	if err != nil {
		return nil
	}
	return out
}
