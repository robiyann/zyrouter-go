package executor

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/proxy"
)

const (
	defaultFreePiClientVersion = "0.6.28"
	defaultMistralVibeVersion  = "3.1.4"
	defaultMistralVibeOS       = "windows"
	defaultMistralVibeArch     = "amd64"
	defaultMistralPoolCooldown = 210 * time.Second // 3m30s cooldown on Vibe pool before re-probing $300 quota
	mistralBase62Alphabet      = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
)

var (
	mistralQuotaErrPattern = regexp.MustCompile(`(?i)(quota|allowance|credit|billing|exceed|exhaust|limit reached|insufficient|payment)`)
	// mistralAccountSessions keeps a stable session_id UUID per Mistral connection
	// across the lifetime of the process, matching mistral-bridge's MistralAccount.SessionID.
	mistralAccountSessions sync.Map // key: accountKey -> string (UUID)
	// mistralPoolDownUntil tracks per-account pool quota cooldowns ("<accountKey>:<pool>" -> unixMilli).
	mistralPoolDownUntil sync.Map
)

var allowedMistralFreePiParams = map[string]bool{
	"model":               true,
	"messages":            true,
	"temperature":         true,
	"top_p":               true,
	"max_tokens":          true,
	"stream":              true,
	"stop":                true,
	"random_seed":         true,
	"response_format":     true,
	"tools":               true,
	"tool_choice":         true,
	"presence_penalty":    true,
	"frequency_penalty":   true,
	"n":                   true,
	"parallel_tool_calls": true,
	"prediction":          true,
	"prompt_mode":         true,
	"safe_prompt":         true,
	"stream_options":      true,
	"reasoning_effort":    true,
}

type mistralThinkingSpec struct {
	UpstreamID    string
	Efforts       map[string]bool
	DefaultEffort string
}

var mistralThinkingSpecs = map[string]mistralThinkingSpec{
	"deepseek-v4-1-flash": {
		UpstreamID:    "deepseek-v4-1-flash-1017",
		Efforts:       map[string]bool{"none": true, "low": true, "high": true, "xhigh": true, "max": true},
		DefaultEffort: "high",
	},
	"deepseek-v4.1-flash": {
		UpstreamID:    "deepseek-v4-1-flash-1017",
		Efforts:       map[string]bool{"none": true, "low": true, "high": true, "xhigh": true, "max": true},
		DefaultEffort: "high",
	},
	"deepseek-v4-1-flash-1017": {
		UpstreamID:    "deepseek-v4-1-flash-1017",
		Efforts:       map[string]bool{"none": true, "low": true, "high": true, "xhigh": true, "max": true},
		DefaultEffort: "high",
	},
	"deepseek": {
		UpstreamID:    "deepseek-v4-1-flash-1017",
		Efforts:       map[string]bool{"none": true, "low": true, "high": true, "xhigh": true, "max": true},
		DefaultEffort: "high",
	},
	"zai-glm-5-3-flash": {
		UpstreamID:    "zai-glm-5-3-flash",
		Efforts:       map[string]bool{"low": true, "high": true, "max": true},
		DefaultEffort: "",
	},
	"glm-5-3-flash": {
		UpstreamID:    "zai-glm-5-3-flash",
		Efforts:       map[string]bool{"low": true, "high": true, "max": true},
		DefaultEffort: "",
	},
	"glm-5.3-flash": {
		UpstreamID:    "zai-glm-5-3-flash",
		Efforts:       map[string]bool{"low": true, "high": true, "max": true},
		DefaultEffort: "",
	},
	"glm": {
		UpstreamID:    "zai-glm-5-3-flash",
		Efforts:       map[string]bool{"low": true, "high": true, "max": true},
		DefaultEffort: "",
	},
}

type freePiExpectSpec struct {
	UpstreamID string
	ExpectedID string
	Exact      bool
}

var freePiModelSpecs = map[string]freePiExpectSpec{
	"deepseek-v4-flash":   {UpstreamID: "deepseek-v4-flash", ExpectedID: "deepseek-v4-flash-0731", Exact: true},
	"deepseek-v4.1-flash": {UpstreamID: "deepseek-v4.1-flash", ExpectedID: "deepseek-v4.1-flash-1017", Exact: true},
	"glm-5.3-flash":       {UpstreamID: "glm-5.3-flash", ExpectedID: "glm-5.3-flash", Exact: true},
	"qwen3.7-flash":       {UpstreamID: "qwen3.7-flash", ExpectedID: "qwen/qwen3.7-flash", Exact: true},
	"gpt-oss-20b":         {UpstreamID: "gpt-oss-20b", ExpectedID: "openai/gpt-oss-20b", Exact: true},
	"ling-3.1-flash":      {UpstreamID: "ling-3.1-flash", ExpectedID: "inclusionai/ling-3.1-flash", Exact: true},
	"ling-3.0-flash":      {UpstreamID: "ling-3.0-flash", ExpectedID: "inclusionai/ling-3.0-flash", Exact: true},
	"ling-3.0-tiny":       {UpstreamID: "ling-3.0-tiny", ExpectedID: "inclusionai/ling-3.0-tiny", Exact: true},
	"solar-mini-4":        {UpstreamID: "solar-mini-4", ExpectedID: "upstage/solar-mini4", Exact: true},
	"hy4-flash":           {UpstreamID: "hy4-flash", ExpectedID: "tencent/hy4-flash", Exact: true},
}

// ForwardMistral forwards requests to Mistral with Vibe Pro ($300) -> API ($30)
// dual-pool quota attribution, per-pool quota cooldown, reasoning effort
// normalization, tool-ID hashing, and OpenAI-compatible response normalization.
func ForwardMistral(w http.ResponseWriter, req *Request) error {
	if req == nil || req.Config == nil {
		return fmt.Errorf("ForwardMistral: missing request or provider config")
	}

	basePayload, upstreamModel, err := prepareMistralBasePayload(req)
	if err != nil {
		return err
	}

	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}

	accountKey := mistralAccountKey(req)
	pools := selectActiveMistralPools(accountKey, resolveMistralPoolOrder(req.ConnData))

	var resp *http.Response
	var lastErr error
	for idx, pool := range pools {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		payload := make(map[string]any, len(basePayload)+1)
		for k, v := range basePayload {
			payload[k] = v
		}
		if pool == "vibe" {
			payload["metadata"] = buildMistralVibeMetadata(req, accountKey)
		} else {
			delete(payload, "metadata")
		}
		outBody, mErr := json.Marshal(payload)
		if mErr != nil {
			return fmt.Errorf("marshal mistral body: %w", mErr)
		}

		attemptResp, attemptErr := proxy.ForwardOpenAI(ctx, req.Client, req.Config, req.APIKey, outBody, req.IsStream)
		if attemptErr == nil {
			resp = attemptResp
			break
		}

		normErr := normalizeMistralFreePiError("ForwardMistral upstream", attemptErr)
		lastErr = normErr

		var ue *proxy.UpstreamError
		if errors.As(normErr, &ue) && ue != nil {
			// 429 / 402 / 403 fail over to the next pool in POOL_ORDER (vibe -> apikey/Studio).
			// Only the "vibe" sub-pool is placed into the 3m30s cooldown on quota exhaustion;
			// the Mistral API key itself stays active on Studio ("apikey") without locking the account.
			if ue.StatusCode == http.StatusTooManyRequests ||
				ue.StatusCode == http.StatusPaymentRequired ||
				ue.StatusCode == http.StatusForbidden {
				if pool == "vibe" && isMistralQuotaExhausted(ue.Body) {
					setMistralPoolCooldown(accountKey, "vibe", defaultMistralPoolCooldown)
				}
				if idx+1 < len(pools) {
					log.Warn("mistral", "pool rejected request, failing over to secondary quota pool",
						"fromPool", pool, "toPool", pools[idx+1], "status", ue.StatusCode, "model", upstreamModel)
					continue
				}
			}
			// 400 / 422 / 401 etc. are request or key errors and fail identically on every pool.
			return normErr
		}

		// Transport/network failure before stream headers committed: try next pool if available.
		if idx+1 < len(pools) && ctx.Err() == nil {
			continue
		}
		return normErr
	}

	if resp == nil {
		if lastErr != nil {
			return lastErr
		}
		return fmt.Errorf("ForwardMistral: no upstream response")
	}

	var bodyCloser io.Closer = resp.Body
	defer func() {
		if bodyCloser != nil {
			bodyCloser.Close()
		}
	}()

	publicModel := resolvePublicModelName(req, upstreamModel)
	if req.IsStream && strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		stallReader := proxy.NewStallReader(resp.Body, 0, "mistral")
		bodyCloser = stallReader
		return execSSEStream(w, newSSENormalizerReader(stallReader, publicModel), req)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
	if err != nil {
		return fmt.Errorf("read mistral response: %w", err)
	}
	if proxy.IsErrorPayload(raw) {
		return &proxy.UpstreamError{StatusCode: http.StatusBadGateway, Body: raw}
	}
	if !json.Valid(raw) {
		return &proxy.UpstreamError{StatusCode: http.StatusBadGateway, Body: raw}
	}
	norm := normalizeMistralLikeJSON(raw, publicModel)
	return jsonResponse(req.Ctx, w, bytes.NewReader(norm), req.TranslateResp, req.ResponseBuf)
}

// ForwardFreePi forwards requests to FreePi with Mistral-param scrubbing,
// forbidden x-session-id protection, and pre-header silent-fallback verification.
func ForwardFreePi(w http.ResponseWriter, req *Request) error {
	if req == nil || req.Config == nil {
		return fmt.Errorf("ForwardFreePi: missing request or provider config")
	}

	outBody, spec, err := prepareFreePiRequest(req)
	if err != nil {
		return err
	}

	headers := buildFreePiHeaders(req)
	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}

	resp, err := proxy.DoRequest(ctx, req.Client, http.MethodPost, req.Config.BaseURL, headers, outBody)
	if err != nil {
		return normalizeMistralFreePiError("ForwardFreePi upstream", err)
	}

	var bodyCloser io.Closer = resp.Body
	defer func() {
		if bodyCloser != nil {
			bodyCloser.Close()
		}
	}()

	publicModel := resolvePublicModelName(req, spec.UpstreamID)
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if req.IsStream && (contentType == "" || strings.HasPrefix(contentType, "text/event-stream")) {
		stallReader := proxy.NewStallReader(resp.Body, 0, "freepi")
		bodyCloser = stallReader

		verifiedReader, verifyErr := preflightFreePiSSE(stallReader, spec)
		if verifyErr != nil {
			return verifyErr
		}
		return execSSEStream(w, newSSENormalizerReader(verifiedReader, publicModel), req)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
	if err != nil {
		return fmt.Errorf("read freepi response: %w", err)
	}
	if proxy.IsErrorPayload(raw) {
		return &proxy.UpstreamError{StatusCode: http.StatusBadGateway, Body: raw}
	}
	if !json.Valid(raw) {
		return &proxy.UpstreamError{StatusCode: http.StatusBadGateway, Body: raw}
	}
	if warn := silentFallbackWarning(raw, spec); warn != "" {
		return &proxy.UpstreamError{StatusCode: http.StatusBadGateway, Body: upstreamFallbackErrorBody(warn)}
	}
	norm := normalizeMistralLikeJSON(raw, publicModel)
	return jsonResponse(req.Ctx, w, bytes.NewReader(norm), req.TranslateResp, req.ResponseBuf)
}

func normalizeMistralFreePiError(prefix string, err error) error {
	var ue *proxy.UpstreamError
	if errors.As(err, &ue) && ue != nil {
		if ue.StatusCode == http.StatusUnprocessableEntity {
			return &proxy.UpstreamError{
				StatusCode: http.StatusBadRequest,
				Body:       ue.Body,
				Header:     ue.Header,
			}
		}
		return ue
	}
	return fmt.Errorf("%s: %w", prefix, err)
}

func resolvePublicModelName(req *Request, fallback string) string {
	if req != nil {
		if p := strings.TrimSpace(req.PublicModel); p != "" && p != "unknown" {
			return p
		}
		if m := strings.TrimSpace(req.ModelName); m != "" {
			return m
		}
	}
	return fallback
}

func scrubChatParams(rawMap map[string]any) map[string]any {
	out := make(map[string]any, len(rawMap))
	for k, v := range rawMap {
		if allowedMistralFreePiParams[k] {
			out[k] = v
		}
	}
	if _, hasMax := out["max_tokens"]; !hasMax {
		if mct, ok := rawMap["max_completion_tokens"]; ok && mct != nil {
			out["max_tokens"] = mct
		}
	}
	if msgs, ok := out["messages"].([]any); ok {
		out["messages"] = scrubMistralMessages(msgs)
	}
	return out
}

var allowedMistralMessageFields = map[string]bool{
	"role":         true,
	"content":      true,
	"name":         true,
	"tool_calls":   true,
	"tool_call_id": true,
	"prefix":       true,
}

func scrubMistralMessages(msgs []any) []any {
	cleaned := make([]any, 0, len(msgs))
	for _, rawMsg := range msgs {
		msgMap, ok := rawMsg.(map[string]any)
		if !ok {
			cleaned = append(cleaned, rawMsg)
			continue
		}
		m := make(map[string]any, len(msgMap))
		for k, v := range msgMap {
			if allowedMistralMessageFields[k] {
				m[k] = v
			}
		}
		if role, ok := m["role"].(string); ok && strings.EqualFold(strings.TrimSpace(role), "developer") {
			m["role"] = "system"
		}
		cleaned = append(cleaned, m)
	}
	return cleaned
}

func extractRawEffort(rawMap map[string]any) string {
	if eff, ok := rawMap["reasoning_effort"].(string); ok && strings.TrimSpace(eff) != "" {
		return strings.TrimSpace(eff)
	}
	if rObj, ok := rawMap["reasoning"].(map[string]any); ok {
		if eff, ok := rObj["effort"].(string); ok && strings.TrimSpace(eff) != "" {
			return strings.TrimSpace(eff)
		}
	}
	if tObj, ok := rawMap["thinking"].(map[string]any); ok {
		if typ, ok := tObj["type"].(string); ok {
			switch strings.ToLower(strings.TrimSpace(typ)) {
			case "enabled":
				return "high"
			case "disabled":
				return "none"
			}
		}
	}
	return ""
}

func normalizeMistralEffort(spec mistralThinkingSpec, raw string) string {
	eff := strings.ToLower(strings.TrimSpace(raw))
	if eff == "" || eff == "auto" || eff == "default" {
		eff = strings.ToLower(strings.TrimSpace(spec.DefaultEffort))
	}
	if eff == "" {
		return ""
	}
	switch eff {
	case "minimal":
		eff = "low"
	case "medium":
		eff = "high"
	}
	if spec.Efforts[eff] {
		return eff
	}
	switch eff {
	case "none":
		return ""
	case "xhigh":
		if spec.Efforts["max"] {
			return "max"
		}
	}
	return "high"
}

func toMistralToolID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) == 9 {
		allAlnum := true
		for i := 0; i < len(id); i++ {
			c := id[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
				allAlnum = false
				break
			}
		}
		if allAlnum {
			return id
		}
	}
	sum := sha256.Sum256([]byte(id))
	var out [9]byte
	for i := range out {
		out[i] = mistralBase62Alphabet[int(sum[i])%len(mistralBase62Alphabet)]
	}
	return string(out[:])
}

func formatClientToolCallID(upstreamID string) string {
	upstreamID = strings.TrimSpace(upstreamID)
	if upstreamID == "" {
		return "call_" + toMistralToolID(uuid.NewString())
	}
	if strings.HasPrefix(upstreamID, "call_") {
		return upstreamID
	}
	return "call_" + upstreamID
}

func normalizeMistralToolsParam(raw any) []any {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	out := make([]any, 0, len(list))
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if typ, _ := m["type"].(string); typ == "function" && m["function"] != nil {
			out = append(out, m)
			continue
		}
		if name, _ := m["name"].(string); name != "" {
			fn := map[string]any{"name": name}
			if desc, ok := m["description"]; ok {
				fn["description"] = desc
			}
			if schema, ok := m["input_schema"]; ok {
				fn["parameters"] = schema
			} else if params, ok := m["parameters"]; ok {
				fn["parameters"] = params
			}
			out = append(out, map[string]any{
				"type":     "function",
				"function": fn,
			})
		}
	}
	return out
}

func normalizeMistralToolChoice(raw any) any {
	switch v := raw.(type) {
	case string:
		return v
	case map[string]any:
		if typ, _ := v["type"].(string); typ == "function" && v["function"] != nil {
			return v
		}
		if name, _ := v["name"].(string); name != "" {
			return map[string]any{
				"type":     "function",
				"function": map[string]any{"name": name},
			}
		}
		if typ, _ := v["type"].(string); typ != "" {
			switch strings.ToLower(typ) {
			case "any":
				return "required"
			case "auto", "none":
				return strings.ToLower(typ)
			}
		}
		return v
	default:
		return raw
	}
}

func extractMistralTextOnly(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, item := range c {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := m["type"].(string)
			if typ == "thinking" || typ == "reasoning" {
				continue
			}
			if typ == "text" || typ == "input_text" || typ == "output_text" || typ == "" {
				if txt, ok := m["text"].(string); ok && txt != "" {
					parts = append(parts, txt)
				}
			}
		}
		return strings.Join(parts, "")
	default:
		if c == nil {
			return ""
		}
		b, err := json.Marshal(c)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

func normalizeMistralMessagesStrict(raw any) []any {
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	var sysParts []string
	var rest []any

	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		role = strings.ToLower(strings.TrimSpace(role))

		switch role {
		case "system", "developer":
			if txt := extractMistralTextOnly(m["content"]); strings.TrimSpace(txt) != "" {
				sysParts = append(sysParts, txt)
			}
		case "assistant":
			txt := extractMistralTextOnly(m["content"])
			var normTCs []any
			if rawTCs, ok := m["tool_calls"].([]any); ok && len(rawTCs) > 0 {
				for _, tcItem := range rawTCs {
					tcMap, ok := tcItem.(map[string]any)
					if !ok {
						continue
					}
					id, _ := tcMap["id"].(string)
					if id == "" {
						id = uuid.NewString()
					}
					fnMap := map[string]any{}
					if fn, ok := tcMap["function"].(map[string]any); ok {
						if name, ok := fn["name"].(string); ok {
							fnMap["name"] = name
						}
						switch args := fn["arguments"].(type) {
						case string:
							fnMap["arguments"] = args
						case nil:
							fnMap["arguments"] = "{}"
						default:
							if b, err := json.Marshal(args); err == nil {
								fnMap["arguments"] = string(b)
							} else {
								fnMap["arguments"] = "{}"
							}
						}
					}
					normTCs = append(normTCs, map[string]any{
						"id":       toMistralToolID(id),
						"type":     "function",
						"function": fnMap,
					})
				}
			}
			if txt == "" && len(normTCs) == 0 {
				continue
			}
			msg := map[string]any{
				"role":    "assistant",
				"content": txt,
			}
			if len(normTCs) > 0 {
				msg["tool_calls"] = normTCs
			}
			if pfx, ok := m["prefix"].(bool); ok && pfx {
				msg["prefix"] = true
			}
			rest = append(rest, msg)
		case "tool", "function":
			tcID, _ := m["tool_call_id"].(string)
			if tcID == "" {
				if name, ok := m["name"].(string); ok && name != "" {
					tcID = name
				} else {
					tcID = "missing"
				}
			}
			txt := extractMistralTextOnly(m["content"])
			if txt == "" {
				txt = "(empty)"
			}
			msg := map[string]any{
				"role":         "tool",
				"tool_call_id": toMistralToolID(tcID),
				"content":      txt,
			}
			if name, ok := m["name"].(string); ok && name != "" {
				msg["name"] = name
			}
			rest = append(rest, msg)
		default:
			var userContent any = m["content"]
			if arr, isArr := userContent.([]any); isArr {
				var parts []any
				hasMedia := false
				var textBuf strings.Builder
				for _, sub := range arr {
					sm, ok := sub.(map[string]any)
					if !ok {
						continue
					}
					typ, _ := sm["type"].(string)
					switch typ {
					case "text", "input_text":
						if txt, ok := sm["text"].(string); ok {
							textBuf.WriteString(txt)
							parts = append(parts, map[string]any{"type": "text", "text": txt})
						}
					case "image_url":
						hasMedia = true
						parts = append(parts, map[string]any{"type": "image_url", "image_url": sm["image_url"]})
					}
				}
				if !hasMedia {
					userContent = textBuf.String()
				} else {
					userContent = parts
				}
			} else if _, isStr := userContent.(string); !isStr {
				userContent = extractMistralTextOnly(userContent)
			}
			rest = append(rest, map[string]any{
				"role":    "user",
				"content": userContent,
			})
		}
	}

	out := make([]any, 0, len(rest)+2)
	if len(sysParts) > 0 {
		out = append(out, map[string]any{
			"role":    "system",
			"content": strings.Join(sysParts, "\n\n"),
		})
	}
	out = append(out, rest...)

	if len(out) > 0 {
		if last, ok := out[len(out)-1].(map[string]any); ok && last["role"] == "assistant" {
			if _, hasTC := last["tool_calls"]; hasTC {
				out = append(out, map[string]any{
					"role":    "user",
					"content": "Continue.",
				})
			} else {
				last["prefix"] = true
			}
		}
	}
	return out
}

func prepareMistralBasePayload(req *Request) (map[string]any, string, error) {
	var rawMap map[string]any
	if err := json.Unmarshal(req.Body, &rawMap); err != nil {
		return nil, "", fmt.Errorf("parse mistral body: %w", err)
	}
	requestedModel := strings.TrimSpace(req.ModelName)
	if requestedModel == "" {
		requestedModel, _ = rawMap["model"].(string)
	}
	lowerModel := strings.ToLower(strings.TrimSpace(requestedModel))
	lowerModel = strings.TrimPrefix(lowerModel, "mistral/")
	lowerModel = strings.TrimPrefix(lowerModel, "vibe/")

	rawEffort := extractRawEffort(rawMap)
	out := scrubChatParams(rawMap)
	delete(out, "metadata")

	if rf, ok := out["response_format"].(map[string]any); ok {
		if typ, _ := rf["type"].(string); typ == "json_schema" && rf["json_schema"] == nil {
			out["response_format"] = map[string]any{"type": "json_object"}
		}
	}
	if _, hasTools := out["tools"]; hasTools {
		if tools := normalizeMistralToolsParam(out["tools"]); len(tools) > 0 {
			out["tools"] = tools
		} else {
			delete(out, "tools")
		}
	}
	if tc, hasTC := out["tool_choice"]; hasTC {
		out["tool_choice"] = normalizeMistralToolChoice(tc)
	}
	if rawMsgs, ok := rawMap["messages"]; ok {
		out["messages"] = normalizeMistralMessagesStrict(rawMsgs)
	}

	upstreamModel := requestedModel
	if spec, ok := mistralThinkingSpecs[lowerModel]; ok {
		upstreamModel = spec.UpstreamID
		if eff := normalizeMistralEffort(spec, rawEffort); eff != "" {
			out["reasoning_effort"] = eff
		} else {
			delete(out, "reasoning_effort")
		}
	} else if rawEffort != "" {
		eff := strings.ToLower(rawEffort)
		switch eff {
		case "none", "disabled":
			delete(out, "reasoning_effort")
		case "minimal":
			out["reasoning_effort"] = "low"
		case "medium":
			out["reasoning_effort"] = "high"
		default:
			out["reasoning_effort"] = eff
		}
	}
	out["model"] = upstreamModel
	return out, upstreamModel, nil
}

// resolveMistralPoolOrder determines the quota pool order for a Mistral connection.
// Per mistral-bridge.md, the default order is ["vibe", "apikey"]: deduct the $300
// Vibe Pro quota first, and fall back to the $30 API quota only if Vibe rejects.
//   - "vibe,apikey" / "auto" / "" (unset): ["vibe", "apikey"]
//   - "vibe" / "vibe-only":               ["vibe"] (strict $300 Vibe only)
//   - "apikey" / "api" / "studio":        ["apikey"] ($30 API/Studio only)
//   - "apikey,vibe":                      ["apikey", "vibe"]
func resolveMistralPoolOrder(connData map[string]any) []string {
	rawMode := ""
	if connData != nil {
		for _, key := range []string{"poolMode", "mistralPool", "pool", "authMode"} {
			if val, ok := connData[key].(string); ok && strings.TrimSpace(val) != "" {
				rawMode = strings.ToLower(strings.TrimSpace(val))
				break
			}
		}
	}
	switch rawMode {
	case "", "auto", "vibe,apikey", "vibe+apikey":
		return []string{"vibe", "apikey"}
	case "vibe", "vibe-only", "vibe_code":
		return []string{"vibe"}
	case "apikey", "api", "api_key", "studio", "standard":
		return []string{"apikey"}
	case "apikey,vibe", "api,vibe":
		return []string{"apikey", "vibe"}
	default:
		var pools []string
		seen := map[string]bool{}
		for _, part := range strings.Split(rawMode, ",") {
			p := strings.TrimSpace(part)
			if p == "api" || p == "studio" {
				p = "apikey"
			}
			if (p == "vibe" || p == "apikey") && !seen[p] {
				seen[p] = true
				pools = append(pools, p)
			}
		}
		if len(pools) > 0 {
			return pools
		}
		return []string{"vibe", "apikey"}
	}
}

func mistralAccountKey(req *Request) string {
	if req != nil {
		if cid := strings.TrimSpace(req.ConnectionID); cid != "" {
			return cid
		}
		if key := strings.TrimSpace(req.APIKey); key != "" {
			sum := sha256.Sum256([]byte(key))
			return "key-" + hex.EncodeToString(sum[:8])
		}
	}
	return "default"
}

func selectActiveMistralPools(accountKey string, configured []string) []string {
	if len(configured) <= 1 {
		return configured
	}
	nowMs := time.Now().UnixMilli()
	var active []string
	type downEntry struct {
		pool  string
		until int64
	}
	var cooling []downEntry
	for _, p := range configured {
		k := accountKey + ":" + p
		if v, ok := mistralPoolDownUntil.Load(k); ok {
			if until, ok2 := v.(int64); ok2 && until > nowMs {
				cooling = append(cooling, downEntry{pool: p, until: until})
				continue
			}
		}
		active = append(active, p)
	}
	if len(active) > 0 {
		return active
	}
	// If every configured pool is in cooldown, try all of them ordered by earliest cooldown expiry.
	sort.Slice(cooling, func(i, j int) bool { return cooling[i].until < cooling[j].until })
	out := make([]string, len(cooling))
	for i, c := range cooling {
		out[i] = c.pool
	}
	return out
}

func setMistralPoolCooldown(accountKey, pool string, dur time.Duration) {
	if accountKey == "" || pool == "" || dur <= 0 {
		return
	}
	mistralPoolDownUntil.Store(accountKey+":"+pool, time.Now().Add(dur).UnixMilli())
}

func resetMistralPoolCooldowns() {
	mistralPoolDownUntil.Range(func(key, _ any) bool {
		mistralPoolDownUntil.Delete(key)
		return true
	})
}

func isMistralQuotaExhausted(body []byte) bool {
	msg := strings.ToLower(strings.TrimSpace(string(body)))
	if msg == "" || strings.Contains(msg, "rate limit") {
		return false
	}
	return mistralQuotaErrPattern.MatchString(msg)
}

func stableMistralSessionID(accountKey string) string {
	if accountKey == "" {
		accountKey = "default"
	}
	if existing, ok := mistralAccountSessions.Load(accountKey); ok {
		if s, ok2 := existing.(string); ok2 && s != "" {
			return s
		}
	}
	fresh := uuid.NewString()
	actual, _ := mistralAccountSessions.LoadOrStore(accountKey, fresh)
	if s, ok := actual.(string); ok && s != "" {
		return s
	}
	return fresh
}

func buildMistralVibeMetadata(req *Request, accountKey string) map[string]any {
	vibeOS := defaultMistralVibeOS
	vibeArch := defaultMistralVibeArch
	vibeVersion := defaultMistralVibeVersion
	sessionID := strings.TrimSpace(req.SessionID)

	if req.ConnData != nil {
		if s, ok := req.ConnData["vibeOS"].(string); ok && strings.TrimSpace(s) != "" {
			vibeOS = strings.TrimSpace(s)
		}
		if s, ok := req.ConnData["vibeArch"].(string); ok && strings.TrimSpace(s) != "" {
			vibeArch = strings.TrimSpace(s)
		}
		if s, ok := req.ConnData["vibeVersion"].(string); ok && strings.TrimSpace(s) != "" {
			vibeVersion = strings.TrimSpace(s)
		}
		if sessionID == "" {
			if s, ok := req.ConnData["sessionId"].(string); ok && strings.TrimSpace(s) != "" {
				sessionID = strings.TrimSpace(s)
			}
		}
	}
	if sessionID == "" {
		sessionID = stableMistralSessionID(accountKey)
	}

	return map[string]any{
		"call_source": "vibe_code",
		"host_kind":   "local",
		"call_type":   "main_call",
		"os":          vibeOS,
		"arch":        vibeArch,
		"version":     vibeVersion,
		"session_id":  sessionID,
	}
}

func resolveFreePiSpec(model string, connData map[string]any) freePiExpectSpec {
	clean := strings.TrimSpace(model)
	lower := strings.ToLower(clean)
	lower = strings.TrimPrefix(lower, "freepi/")
	lower = strings.TrimPrefix(lower, "fp/")
	bare := strings.TrimPrefix(lower, "fp-")

	var spec freePiExpectSpec
	if known, ok := freePiModelSpecs[bare]; ok {
		spec = known
	} else if known, ok := freePiModelSpecs[lower]; ok {
		spec = known
	} else {
		if clean == "" {
			clean = lower
		}
		// Strip leading provider prefix if passed inside ModelName
		if idx := strings.Index(clean, "/"); idx > 0 {
			pref := strings.ToLower(clean[:idx])
			if pref == "freepi" || pref == "fp" {
				clean = clean[idx+1:]
			}
		}
		spec = freePiExpectSpec{
			UpstreamID: clean,
			ExpectedID: strings.ToLower(clean),
			Exact:      false,
		}
	}

	if connData != nil {
		for _, k := range []string{"expectedId", "expectedModel"} {
			if v, ok := connData[k].(string); ok && strings.TrimSpace(v) != "" {
				spec.ExpectedID = strings.TrimSpace(v)
				spec.Exact = true
				break
			}
		}
	}
	return spec
}

func prepareFreePiRequest(req *Request) ([]byte, freePiExpectSpec, error) {
	var rawMap map[string]any
	if err := json.Unmarshal(req.Body, &rawMap); err != nil {
		return nil, freePiExpectSpec{}, fmt.Errorf("parse freepi body: %w", err)
	}
	model := strings.TrimSpace(req.ModelName)
	if model == "" {
		model, _ = rawMap["model"].(string)
	}
	spec := resolveFreePiSpec(model, req.ConnData)

	out := scrubChatParams(rawMap)
	out["model"] = spec.UpstreamID

	// FreePi rejects or degrades requests carrying Mistral-specific fields.
	delete(out, "reasoning_effort")
	delete(out, "metadata")
	delete(out, "prompt_mode")
	delete(out, "safe_prompt")
	delete(out, "random_seed")

	b, err := json.Marshal(out)
	if err != nil {
		return nil, freePiExpectSpec{}, fmt.Errorf("marshal freepi body: %w", err)
	}
	return b, spec, nil
}

func buildFreePiHeaders(req *Request) map[string]string {
	clientVer := defaultFreePiClientVersion
	if req.Config != nil {
		if v, ok := req.Config.StaticHeaders["x-client-version"]; ok && strings.TrimSpace(v) != "" {
			clientVer = strings.TrimSpace(v)
		}
	}
	if req.ConnData != nil {
		if v, ok := req.ConnData["clientVersion"].(string); ok && strings.TrimSpace(v) != "" {
			clientVer = strings.TrimSpace(v)
		}
	}

	headers := make(map[string]string, 4)
	if req.Config != nil && req.Config.StaticHeaders != nil {
		for k, v := range req.Config.StaticHeaders {
			if strings.EqualFold(k, "x-session-id") {
				continue
			}
			headers[k] = v
		}
	}
	headers["Authorization"] = "Bearer " + req.APIKey
	headers["Content-Type"] = "application/json"
	headers["x-client-version"] = clientVer
	if req.IsStream {
		headers["Accept"] = "text/event-stream"
	}
	return headers
}

func modelMatchesExpectation(got, expect string, exact bool) bool {
	got = strings.ToLower(strings.TrimSpace(got))
	expect = strings.ToLower(strings.TrimSpace(expect))
	if got == "" || expect == "" {
		return true
	}
	if exact {
		return got == expect
	}
	return strings.Contains(got, expect)
}

func silentFallbackWarning(raw []byte, spec freePiExpectSpec) string {
	if strings.TrimSpace(spec.ExpectedID) == "" {
		return ""
	}
	var parsed map[string]any
	if json.Unmarshal(raw, &parsed) != nil {
		return ""
	}
	got, _ := parsed["model"].(string)
	if strings.TrimSpace(got) == "" {
		return ""
	}
	if modelMatchesExpectation(got, spec.ExpectedID, spec.Exact) {
		return ""
	}
	return fmt.Sprintf("upstream served %q instead of %q (silent fallback)", got, spec.ExpectedID)
}

func upstreamFallbackErrorBody(msg string) []byte {
	b, _ := json.Marshal(map[string]any{
		"error": map[string]any{
			"message": msg,
			"type":    "upstream_fallback",
			"code":    http.StatusBadGateway,
		},
	})
	return b
}

// preflightFreePiSSE buffers up to 20 initial SSE events before any HTTP 200
// SSE header is committed to the client, returning a 502 UpstreamError if
// FreePi silently substituted a different model.
func preflightFreePiSSE(upstream io.Reader, spec freePiExpectSpec) (io.Reader, error) {
	if strings.TrimSpace(spec.ExpectedID) == "" {
		return upstream, nil
	}

	br := bufio.NewReaderSize(upstream, 64*1024)
	var buffered bytes.Buffer
	scannedDataEvents := 0

	for scannedDataEvents < 20 {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			buffered.Write(line)
			trimmed := strings.TrimSpace(string(line))
			if strings.HasPrefix(trimmed, "data:") {
				payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
				if payload == "[DONE]" {
					break
				}
				if payload != "" {
					if proxy.IsErrorPayload([]byte(payload)) {
						return nil, &proxy.UpstreamError{StatusCode: http.StatusBadGateway, Body: []byte(payload)}
					}
					scannedDataEvents++
					var ev map[string]any
					if json.Unmarshal([]byte(payload), &ev) == nil {
						if got, _ := ev["model"].(string); strings.TrimSpace(got) != "" {
							if !modelMatchesExpectation(got, spec.ExpectedID, spec.Exact) {
								warn := fmt.Sprintf("upstream served %q instead of %q (silent fallback)", got, spec.ExpectedID)
								return nil, &proxy.UpstreamError{
									StatusCode: http.StatusBadGateway,
									Body:       upstreamFallbackErrorBody(warn),
								}
							}
							break
						}
					}
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, fmt.Errorf("preflight freepi stream: %w", err)
		}
	}

	return io.MultiReader(&buffered, br), nil
}

// normalizeMistralLikeJSON rewrites model ID and normalizes Mistral/FreePi
// response quirks (array content -> text + reasoning_content, object tool
// arguments -> JSON string, empty content with tool_calls -> null, finish_reason).
func normalizeMistralLikeJSON(raw []byte, publicModel string) []byte {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return raw
	}
	if publicModel != "" {
		obj["model"] = publicModel
	}
	choices, ok := obj["choices"].([]any)
	if ok {
		for _, ch := range choices {
			choice, ok := ch.(map[string]any)
			if !ok {
				continue
			}
			msg, ok := choice["message"].(map[string]any)
			if !ok {
				continue
			}
			textContent, extractedThinking, wasArray := extractContentAndThinking(msg["content"])
			if wasArray {
				msg["content"] = textContent
			}
			if existingReasoning, _ := msg["reasoning_content"].(string); existingReasoning == "" && extractedThinking != "" {
				msg["reasoning_content"] = extractedThinking
			}

			toolCalls, hasTools := normalizeToolCalls(msg["tool_calls"])
			if hasTools {
				msg["tool_calls"] = toolCalls
				if contentStr, _ := msg["content"].(string); strings.TrimSpace(contentStr) == "" {
					msg["content"] = nil
				}
				if fr, _ := choice["finish_reason"].(string); fr != "length" {
					choice["finish_reason"] = "tool_calls"
				}
			}
		}
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return out
}

func extractContentAndThinking(content any) (text string, thinking string, wasArray bool) {
	switch v := content.(type) {
	case string:
		return v, "", false
	case []any:
		var textParts, thinkParts []string
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := m["type"].(string)
			switch strings.ToLower(typ) {
			case "text":
				if t, _ := m["text"].(string); t != "" {
					textParts = append(textParts, t)
				}
			case "thinking":
				if t, _ := m["text"].(string); t != "" {
					thinkParts = append(thinkParts, t)
				} else if nested, ok := m["thinking"].([]any); ok {
					for _, n := range nested {
						if nm, ok := n.(map[string]any); ok {
							if nt, _ := nm["text"].(string); nt != "" {
								thinkParts = append(thinkParts, nt)
							}
						}
					}
				}
			}
		}
		return strings.Join(textParts, ""), strings.Join(thinkParts, ""), true
	default:
		return "", "", false
	}
}

func normalizeToolCalls(raw any) ([]any, bool) {
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 {
		return nil, false
	}
	for _, item := range arr {
		tc, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if id, ok := tc["id"].(string); ok && strings.TrimSpace(id) != "" {
			tc["id"] = formatClientToolCallID(id)
		}
		fn, ok := tc["function"].(map[string]any)
		if !ok {
			continue
		}
		args, exists := fn["arguments"]
		if !exists || args == nil {
			fn["arguments"] = "{}"
			continue
		}
		if _, isStr := args.(string); !isStr {
			if b, err := json.Marshal(args); err == nil {
				fn["arguments"] = string(b)
			} else {
				fn["arguments"] = "{}"
			}
		}
	}
	return arr, true
}

type sseNormalizerReader struct {
	br          *bufio.Reader
	publicModel string
	outBuf      bytes.Buffer
	eof         bool
}

func newSSENormalizerReader(src io.Reader, publicModel string) io.Reader {
	return &sseNormalizerReader{
		br:          bufio.NewReaderSize(src, 64*1024),
		publicModel: publicModel,
	}
}

func (r *sseNormalizerReader) Read(p []byte) (int, error) {
	for r.outBuf.Len() == 0 && !r.eof {
		line, err := r.br.ReadBytes('\n')
		if len(line) > 0 {
			r.outBuf.Write(normalizeSSELine(line, r.publicModel))
		}
		if err != nil {
			if err == io.EOF {
				r.eof = true
			} else {
				if r.outBuf.Len() > 0 {
					break
				}
				return 0, err
			}
		}
	}
	if r.outBuf.Len() == 0 {
		return 0, io.EOF
	}
	return r.outBuf.Read(p)
}

func normalizeSSELine(line []byte, publicModel string) []byte {
	trimmed := strings.TrimRight(string(line), "\r\n")
	if !strings.HasPrefix(trimmed, "data:") {
		return line
	}
	payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
	if payload == "" || payload == "[DONE]" {
		return line
	}
	var ev map[string]any
	if json.Unmarshal([]byte(payload), &ev) != nil || ev == nil {
		return line
	}

	delete(ev, "p")
	if publicModel != "" {
		ev["model"] = publicModel
	}
	if id, _ := ev["id"].(string); strings.TrimSpace(id) == "" {
		ev["id"] = "chatcmpl-" + uuid.NewString()
	}
	if _, ok := ev["created"]; !ok {
		ev["created"] = time.Now().Unix()
	}

	if choices, ok := ev["choices"].([]any); ok {
		for _, ch := range choices {
			choice, ok := ch.(map[string]any)
			if !ok {
				continue
			}
			delta, ok := choice["delta"].(map[string]any)
			if !ok {
				continue
			}
			textContent, extractedThinking, wasArray := extractContentAndThinking(delta["content"])
			if wasArray {
				if textContent != "" {
					delta["content"] = textContent
				} else {
					delete(delta, "content")
				}
			}
			if existingReasoning, _ := delta["reasoning_content"].(string); existingReasoning == "" && extractedThinking != "" {
				delta["reasoning_content"] = extractedThinking
			}
			if toolCalls, hasTools := normalizeToolCalls(delta["tool_calls"]); hasTools {
				delta["tool_calls"] = toolCalls
			}
		}
	}

	norm, err := json.Marshal(ev)
	if err != nil {
		return line
	}
	return append([]byte("data: "), append(norm, '\n')...)
}
