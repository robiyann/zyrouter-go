package executor

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"zyrouter/backend/internal/log"

	"github.com/google/uuid"

	"zyrouter/backend/internal/proxy"
	"zyrouter/backend/internal/translator"
)

// ---- Provider-specific executors ----

// ForwardGrokCLI forwards to grok-cli using Responses API format.
// Transforms Chat Completions body → Responses API body before forwarding.
func ForwardGrokCLI(w http.ResponseWriter, req *Request) error {
	transformedBody, _, err := buildResponsesBody(req.Body)
	if err != nil {
		return fmt.Errorf("transform body: %w", err)
	}
	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := proxy.ForwardGrokCLI(ctx, req.Client, req.Config, req.APIKey, transformedBody, req.IsStream)
	if err != nil {
		return fmt.Errorf("ForwardGrokCLI: %w", err)
	}
	defer resp.Body.Close()
	return handleCodexStream(w, req, resp.Body)
}

// ForwardCodex forwards to codex using Responses API format.
// Transforms Chat Completions body → Responses API body before forwarding.
func ForwardCodex(w http.ResponseWriter, req *Request) error {
	transformedBody, _, err := buildResponsesBody(req.Body)
	if err != nil {
		return fmt.Errorf("transform body: %w", err)
	}
	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := proxy.ForwardCodex(ctx, req.Client, req.Config, req.APIKey, transformedBody, req.IsStream)
	if err != nil {
		return fmt.Errorf("ForwardCodex: %w", err)
	}
	defer resp.Body.Close()
	return handleCodexStream(w, req, resp.Body)
}

// ForwardIflow forwards to iflow with HMAC-SHA256 signature.
// Injects stream_options and generates HMAC headers before forwarding.
func ForwardIflow(w http.ResponseWriter, req *Request) error {
	var reqMap map[string]interface{}
	if err := json.Unmarshal(req.Body, &reqMap); err != nil {
		return fmt.Errorf("parse body: %w", err)
	}
	if req.IsStream {
		reqMap["stream"] = true
		if _, ok := reqMap["stream_options"]; !ok {
			reqMap["stream_options"] = map[string]interface{}{"include_usage": true}
		}
	}
	reqBody, err := json.Marshal(reqMap)
	if err != nil {
		return fmt.Errorf("marshal iflow body: %w", err)
	}

	// HMAC-SHA256 signature
	sessionID := "session-" + uuid.New().String()
	timestamp := time.Now().UnixMilli()
	userAgent := "iFlow-Cli"
	payload := userAgent + ":" + sessionID + ":" + strconv.FormatInt(timestamp, 10)

	mac := hmac.New(sha256.New, []byte(req.APIKey))
	mac.Write([]byte(payload))
	signature := hex.EncodeToString(mac.Sum(nil))

	extraHeaders := map[string]string{
		"User-Agent":        userAgent,
		"session-id":        sessionID,
		"x-iflow-timestamp": strconv.FormatInt(timestamp, 10),
		"x-iflow-signature": signature,
	}
	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := proxy.ForwardIflow(ctx, req.Client, req.Config, req.APIKey, reqBody, req.IsStream, extraHeaders)
	if err != nil {
		return fmt.Errorf("ForwardIflow upstream: %w", err)
	}
	defer resp.Body.Close()

	if req.IsStream {
		return execSSEStream(w, resp.Body, req)
	}
	return jsonResponse(req.Ctx, w, resp.Body, req.TranslateResp, req.ResponseBuf)
}

// ForwardKimchi forwards to kimchi with Anthropic field stripping.
// Cleans Anthropic-specific fields from body before forwarding.
func ForwardKimchi(w http.ResponseWriter, req *Request) error {
	var reqBody map[string]any
	if err := json.Unmarshal(req.Body, &reqBody); err != nil {
		return fmt.Errorf("parse request body: %w", err)
	}

	CleanKimchiBody(reqBody)

	cleanedBody, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("marshal cleaned body: %w", err)
	}

	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := proxy.ForwardKimchi(ctx, req.Client, req.Config, req.APIKey, cleanedBody, req.IsStream)
	if err != nil {
		return fmt.Errorf("ForwardKimchi: %w", err)
	}
	defer resp.Body.Close()

	if req.IsStream {
		return execSSEStream(w, resp.Body, req)
	}
	return jsonResponse(req.Ctx, w, resp.Body, req.TranslateResp, req.ResponseBuf)
}

// ForwardKiro forwards to kiro with AWS EventStream response handling.
// Uses EventStream binary parsing instead of standard SSE.
func ForwardKiro(w http.ResponseWriter, req *Request) error {
	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := proxy.ForwardKiro(ctx, req.Client, req.Config, req.APIKey, req.Body, req.IsStream)
	if err != nil {
		return fmt.Errorf("ForwardKiro: %w", err)
	}
	defer resp.Body.Close()
	return handleKiroStream(w, req, resp.Body)
}

// ForwardAzure forwards to Azure OpenAI with dynamic URL from env vars.
func ForwardAzure(w http.ResponseWriter, req *Request) error {
	var oreq struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(req.Body, &oreq); err != nil {
		log.Warn("executor", "azure unmarshal body", "error", err)
	}
	modelName := oreq.Model
	if modelName == "" {
		modelName = "gpt-4"
	}

	endpoint := os.Getenv("AZURE_ENDPOINT")
	apiVersion := os.Getenv("AZURE_API_VERSION")
	if apiVersion == "" {
		apiVersion = "2024-10-01-preview"
	}
	deployment := os.Getenv("AZURE_DEPLOYMENT")
	if deployment == "" {
		deployment = modelName
	}
	if endpoint == "" {
		endpoint = "https://api.openai.com"
	}

	baseURL := strings.TrimRight(endpoint, "/")
	url := fmt.Sprintf("%s/openai/deployments/%s/chat/completions?api-version=%s",
		baseURL, deployment, apiVersion)

	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	r, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(req.Body))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("api-key", req.APIKey)
	if req.IsStream {
		r.Header.Set("Accept", "text/event-stream")
	}

	resp, err := req.Client.Do(r)
	if err != nil {
		return fmt.Errorf("upstream request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 1*1024*1024))
		if readErr != nil {
			return &proxy.UpstreamError{StatusCode: resp.StatusCode, Body: []byte("failed to read error body")}
		}
		return &proxy.UpstreamError{StatusCode: resp.StatusCode, Body: errBody}
	}

	if req.IsStream {
		return execSSEStream(w, resp.Body, req)
	}
	return jsonResponse(req.Ctx, w, resp.Body, req.TranslateResp, req.ResponseBuf)
}

// ForwardCommandcode forwards to CommandCode with NDJSON→SSE translation.
func ForwardCommandcode(w http.ResponseWriter, req *Request) error {
	var oreq struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(req.Body, &oreq); err != nil {
		log.Warn("executor", "commandcode unmarshal body", "error", err)
	}

	// Force stream=true — commandcode always uses NDJSON
	var reqMap map[string]interface{}
	if err := json.Unmarshal(req.Body, &reqMap); err != nil {
		return fmt.Errorf("parse body: %w", err)
	}
	reqMap["stream"] = true
	reqBody, err := json.Marshal(reqMap)
	if err != nil {
		return fmt.Errorf("marshal commandcode body: %w", err)
	}

	// Build request with custom headers (not using proxy.ForwardCommandcode)
	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	r, err := http.NewRequestWithContext(ctx, "POST", req.Config.BaseURL, bytes.NewReader(reqBody))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+req.APIKey)
	r.Header.Set("x-session-id", uuid.New().String())
	r.Header.Set("x-command-code-version", "0.25.7")
	r.Header.Set("x-cli-environment", "cli")
	r.Header.Set("Accept", "text/event-stream")

	resp, err := req.Client.Do(r)
	if err != nil {
		return fmt.Errorf("upstream request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 1*1024*1024))
		if readErr != nil {
			return &proxy.UpstreamError{StatusCode: resp.StatusCode, Body: []byte("failed to read error body")}
		}
		return &proxy.UpstreamError{StatusCode: resp.StatusCode, Body: errBody}
	}

	return handleCommandcodeStream(w, req, resp.Body, oreq.Model)
}

// defaultOutputTokens is sent only when the client sets no limit and the
// provider needs one. It is high so that long answers are not cut off.
const defaultOutputTokens = 65536

var opencodeMessagesModels = map[string]bool{
	"union-alpha":      true,
	"union-alpha-free": true,
}

func normalizeOpencodeModel(body []byte) ([]byte, string) {
	var bodyMap map[string]any
	if err := json.Unmarshal(body, &bodyMap); err != nil {
		return body, ""
	}
	rawModel, _ := bodyMap["model"].(string)
	cleanModel := strings.ToLower(strings.TrimSpace(rawModel))
	if idx := strings.LastIndex(cleanModel, "/"); idx != -1 {
		cleanModel = cleanModel[idx+1:]
	}
	switch cleanModel {
	case "mimo-v2.6", "mimo-2.6", "mimo-v2.6-flash-free", "mimo-2.6-flash-free", "mimo-v2.6-flash", "mimo-2.6-flash":
		cleanModel = "mimo-v2.6-flash-free"
	case "glm-5.3", "glm-5.3-flash", "glm-5.3-flash-free", "glm-5.3-free", "glm-5":
		cleanModel = "glm-5.3-flash-free"
	case "deepseek-v4.1-flash", "deepseek-v4.1-flash-free", "deepseek-v4.1-flash-oc":
		cleanModel = "deepseek-v4.1-flash-free"
	case "mimo-v2.5", "mimo-2.5", "mimo":
		cleanModel = "mimo-v2.5-free"
	case "muse-spark-1.3", "muse-spark":
		cleanModel = "muse-spark-1.3-contributor-free"
	case "muse-spark-1.2":
		cleanModel = "muse-spark-1.2-contributor-free"
	case "nemotron-3-ultra":
		cleanModel = "nemotron-3-ultra-free"
	case "nemotron-3.5-lightning":
		cleanModel = "nemotron-3.5-lightning-free"
	case "ling-3.0-flash-fin", "ling-3.0-flash":
		cleanModel = "ling-3.0-flash-fin-free"
	case "jev-1.13":
		cleanModel = "jev-1.13-free"
	case "union-alpha-free":
		cleanModel = "union-alpha"
	}
	bodyMap["model"] = cleanModel
	newBody, err := json.Marshal(bodyMap)
	if err != nil {
		return body, cleanModel
	}
	return newBody, cleanModel
}

func opencodeMessagesURL(baseURL string) string {
	baseURL = strings.TrimRight(baseURL, "/")
	if strings.HasSuffix(baseURL, "/chat/completions") {
		return strings.TrimSuffix(baseURL, "/chat/completions") + "/messages"
	}
	if strings.HasSuffix(baseURL, "/v1") {
		return baseURL + "/messages"
	}
	if strings.HasSuffix(baseURL, "/messages") {
		return baseURL
	}
	return baseURL + "/messages"
}

func opencodeMessagesPath(path string) string {
	path = strings.TrimRight(path, "/")
	if strings.HasSuffix(path, "/chat/completions") {
		return strings.TrimSuffix(path, "/chat/completions") + "/messages"
	}
	if strings.HasSuffix(path, "/v1") {
		return path + "/messages"
	}
	if strings.HasSuffix(path, "/messages") {
		return path
	}
	return path + "/messages"
}

// ForwardOpencode handles requests for opencode (free tier) via pure Go proxy routing.
// Implements the PR #4188 file-search quartet fingerprint & always-stream upstream protocol.
func ForwardOpencode(w http.ResponseWriter, req *Request) error {
	normBody, cleanModel := normalizeOpencodeModel(req.Body)

	apiKey := req.APIKey
	if apiKey == "" || strings.HasPrefix(apiKey, "zy_") {
		apiKey = "public"
	}

	if isJevModel(normBody) {
		return forwardJevSystemOne(w, req, apiKey)
	}

	if isMuseSparkModel(normBody) {
		return forwardMuseSparkResponses(w, req, apiKey)
	}

	if opencodeMessagesModels[cleanModel] {
		body := normBody
		var bodyMap map[string]any
		if err := json.Unmarshal(body, &bodyMap); err == nil {
			if mt, ok := bodyMap["max_tokens"].(float64); !ok || mt <= 0 {
				bodyMap["max_tokens"] = defaultOutputTokens
			}
			if newBody, err := json.Marshal(bodyMap); err == nil {
				body = newBody
			}
		}

		cfg := *req.Config
		relayPath, usingEdgeRelay := cfg.StaticHeaders["x-relay-path"]
		cfg.StaticHeaders = proxy.BuildOpenCodeHeaders(cfg.StaticHeaders, req.SessionID, req.IsStream)
		cfg.StaticHeaders["anthropic-version"] = "2023-06-01"

		if usingEdgeRelay {
			cfg.StaticHeaders["x-relay-path"] = opencodeMessagesPath(relayPath)
		} else {
			cfg.BaseURL = opencodeMessagesURL(cfg.BaseURL)
		}

		ctx := req.Ctx
		if ctx == nil {
			ctx = context.Background()
		}
		resp, err := proxy.ForwardOpenAI(ctx, req.Client, &cfg, apiKey, body, req.IsStream)
		if err != nil {
			return fmt.Errorf("ForwardOpencode (messages route): %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			_, bodyErr := proxy.UpstreamBody(resp)
			return bodyErr
		}

		if req.IsStream {
			return execSSEStream(w, resp.Body, req)
		}
		return jsonResponse(req.Ctx, w, resp.Body, req.TranslateResp, req.ResponseBuf)
	}

	// 1. Cloak tools with the official 4-tool quartet (bash, glob, grep, read) to satisfy Zen gate
	cloakedBody := proxy.CloakOpenCodeTools(normBody, false)
	body := InjectReasoningContent(cloakedBody, "opencode")

	cfg := *req.Config
	cfg.NoAuth = true
	// Upstream Zen MUST always be called with stream=true to bypass 403 FreeTierError
	cfg.StaticHeaders = proxy.BuildOpenCodeHeaders(cfg.StaticHeaders, req.SessionID, true)
	// OpenCode Free Tier strictly requires NO Authorization header
	delete(cfg.StaticHeaders, "Authorization")
	delete(cfg.StaticHeaders, "authorization")
	apiKey = ""

	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}

	// Forward through rotated proxy client
	resp, err := proxy.ForwardOpenAI(ctx, req.Client, &cfg, apiKey, body, true)
	if err != nil {
		return fmt.Errorf("ForwardOpencode: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, bodyErr := proxy.UpstreamBody(resp)
		return bodyErr
	}

	// If client requested SSE streaming, stream chunks directly
	if req.IsStream {
		return execSSEStream(w, resp.Body, req)
	}

	// If client requested non-streaming JSON, aggregate upstream SSE chunks in memory
	return aggregateOpencodeSSEToJSON(ctx, w, resp.Body, cleanModel, req.TranslateResp, req.ResponseBuf)
}

func aggregateOpencodeSSEToJSON(ctx context.Context, w http.ResponseWriter, upstream io.Reader, defaultModel string, translate bool, buf io.Writer) error {
	var (
		fullID       string
		created      int64 = time.Now().Unix()
		modelName          = defaultModel
		finishReason       = "stop"
		contentBuf   strings.Builder
		reasoningBuf strings.Builder
		promptTokens int
		compTokens   int
		totalTokens  int
	)

	scanner := bufio.NewScanner(upstream)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		dataStr := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if dataStr == "[DONE]" {
			break
		}

		var chunk struct {
			ID      string `json:"id"`
			Created int64  `json:"created"`
			Model   string `json:"model"`
			Choices []struct {
				Index int `json:"index"`
				Delta struct {
					Role             string `json:"role"`
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
				TotalTokens      int `json:"total_tokens"`
			} `json:"usage"`
		}

		if err := json.Unmarshal([]byte(dataStr), &chunk); err == nil {
			if chunk.ID != "" && fullID == "" {
				fullID = chunk.ID
			}
			if chunk.Created != 0 {
				created = chunk.Created
			}
			if chunk.Model != "" {
				modelName = chunk.Model
			}
			if len(chunk.Choices) > 0 {
				c := chunk.Choices[0]
				if c.Delta.Content != "" {
					contentBuf.WriteString(c.Delta.Content)
				}
				if c.Delta.ReasoningContent != "" {
					reasoningBuf.WriteString(c.Delta.ReasoningContent)
				}
				if c.FinishReason != nil && *c.FinishReason != "" {
					finishReason = *c.FinishReason
				}
			}
			if chunk.Usage != nil {
				promptTokens = chunk.Usage.PromptTokens
				compTokens = chunk.Usage.CompletionTokens
				totalTokens = chunk.Usage.TotalTokens
			}
		}
	}

	if fullID == "" {
		fullID = fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano())
	}

	finalContent := contentBuf.String()
	finalReasoning := reasoningBuf.String()

	msgMap := map[string]any{
		"role":    "assistant",
		"content": finalContent,
	}
	if finalReasoning != "" {
		msgMap["reasoning_content"] = finalReasoning
	}

	if totalTokens == 0 {
		promptTokens = len(finalContent) / 4
		compTokens = len(finalContent) / 4
		totalTokens = promptTokens + compTokens
	}

	respMap := map[string]any{
		"id":      fullID,
		"object":  "chat.completion",
		"created": created,
		"model":   modelName,
		"choices": []map[string]any{
			{
				"index":         0,
				"message":       msgMap,
				"finish_reason": finishReason,
			},
		},
		"usage": map[string]int{
			"prompt_tokens":     promptTokens,
			"completion_tokens": compTokens,
			"total_tokens":      totalTokens,
		},
	}

	bodyBytes, err := json.Marshal(respMap)
	if err != nil {
		return fmt.Errorf("marshal aggregated JSON: %w", err)
	}

	if buf != nil {
		buf.Write(bodyBytes)
	}

	if usage := translator.ParseResponseUsage(bodyBytes); usage != nil {
		if ctx != nil {
			translator.SetUsage(ctx, usage)
		} else {
			translator.SetLastUsage(usage)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(bodyBytes)
	return nil
}

var opencodeGoMessagesModels = map[string]bool{
	"minimax-m3":   true,
	"minimax-m2.7": true,
	"minimax-m2.5": true,
	"qwen3.7-max":  true,
	"qwen3.7-plus": true,
	"qwen3.6-plus": true,
}

// ForwardOpencodeGo handles requests for opencode-go (paid tier).
func ForwardOpencodeGo(w http.ResponseWriter, req *Request) error {
	body := InjectReasoningContent(req.Body, "opencode-go")

	if isJevModel(body) {
		apiKey := req.APIKey
		return forwardJevGoSystemOne(w, req, apiKey)
	}

	var reqObj struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &reqObj); err != nil {
		log.Warn("executor", "opencode unmarshal body", "error", err)
	}

	if opencodeGoMessagesModels[reqObj.Model] {
		// Route to /zen/go/v1/messages (Anthropic/Claude format)
		messagesURL := "https://opencode.ai/zen/go/v1/messages"
		headers := map[string]string{
			"Content-Type":      "application/json",
			"x-api-key":         req.APIKey,
			"anthropic-version": "2023-06-01",
		}
		if req.IsStream {
			headers["Accept"] = "text/event-stream"
		}
		ctx := req.Ctx
		if ctx == nil {
			ctx = context.Background()
		}
		resp, err := proxy.DoRequest(ctx, req.Client, "POST", messagesURL, headers, body)
		if err != nil {
			return fmt.Errorf("ForwardOpencodeGo (messages route): %w", err)
		}
		defer resp.Body.Close()

		if req.IsStream {
			return execSSEStream(w, resp.Body, req)
		}
		return jsonResponse(req.Ctx, w, resp.Body, req.TranslateResp, req.ResponseBuf)
	}

	// Default OpenAI format endpoint: https://opencode.ai/zen/go/v1/chat/completions
	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := proxy.ForwardOpenAI(ctx, req.Client, req.Config, req.APIKey, body, req.IsStream)
	if err != nil {
		return fmt.Errorf("ForwardOpencodeGo (default route): %w", err)
	}
	defer resp.Body.Close()

	if req.IsStream {
		return execSSEStream(w, resp.Body, req)
	}
	return jsonResponse(req.Ctx, w, resp.Body, req.TranslateResp, req.ResponseBuf)
}
