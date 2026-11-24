package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"zyrouter/backend/internal/providers"
	"zyrouter/backend/internal/translator"
)

// ForwardGemini sends an OpenAI-format request to a Gemini-native endpoint.
// projectID is non-empty for antigravity (cloudcode-pa.googleapis.com).
func ForwardGemini(ctx context.Context, client *http.Client, cfg *providers.ProviderConfig, apiKey, bodyStr string, isStream bool, projectID, modelName string) (*http.Response, error) {
	body := []byte(bodyStr)
	if projectID != "" {
		modelName, _ = translator.NormalizeAntigravityModel(modelName)
	}

	var sendBody []byte
	if projectID != "" && translator.IsAntigravityImageModel(modelName) {
		isStream = false
		cleanModel, aspectRatio := translator.ParseImageConfig(modelName)

		var oreq struct {
			Prompt   string `json:"prompt"`
			Messages []struct {
				Content any `json:"content"`
			} `json:"messages"`
		}
		prompt := ""
		if err := json.Unmarshal(body, &oreq); err == nil {
			if oreq.Prompt != "" {
				prompt = oreq.Prompt
			} else {
				for _, m := range oreq.Messages {
					if s, ok := m.Content.(string); ok && s != "" {
						prompt = s
					}
				}
			}
		}

		wrapped, err := translator.WrapAntigravityImageRequest(prompt, "", projectID, cleanModel, aspectRatio)
		if err != nil {
			return nil, fmt.Errorf("wrap antigravity image: %w", err)
		}
		sendBody = wrapped
	} else {
		// Translate OpenAI → Gemini native
		geminiBody, err := translator.TranslateOpenAIToGemini(body)
		if err != nil {
			return nil, fmt.Errorf("translate to Gemini: %w", err)
		}

		// Wrap for antigravity if needed
		sendBody = geminiBody
		if projectID != "" {
			wrapped, err := translator.WrapForAntigravity(geminiBody, projectID, modelName)
			if err != nil {
				return nil, fmt.Errorf("wrap for antigravity: %w", err)
			}
			sendBody = wrapped
		}
	}

	// Build URL
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	if idx := strings.Index(baseURL, "/v1beta/openai"); idx != -1 {
		baseURL = baseURL[:idx]
	} else if idx := strings.Index(baseURL, "/v1/"); idx != -1 {
		baseURL = baseURL[:idx]
	}

	action := "generateContent"
	if isStream {
		action = "streamGenerateContent?alt=sse"
	}
	var requestURL string
	if projectID != "" {
		requestURL = fmt.Sprintf("%s/v1internal:%s", baseURL, action)
	} else {
		requestURL = fmt.Sprintf("%s/v1beta/models/%s:%s", baseURL, modelName, action)
	}

	ua := "antigravity/hub/2.33.0 darwin/arm64"

	headers := map[string]string{
		"Content-Type":      "application/json",
		"Authorization":     "Bearer " + apiKey,
		"User-Agent":        ua,
		"X-Goog-Api-Client": "gl-node/18.18.2 gccl/0.1.0-antigravity",
		"X-Client-Version":  "0.1.28",
	}
	if isStream {
		headers["Accept"] = "text/event-stream"
	}

	doRequest := func(payload []byte) (*http.Response, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", requestURL, bytes.NewReader(payload))
		if err != nil {
			return nil, nil, fmt.Errorf("create request: %w", err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}

		resp, err := client.Do(req)
		if err != nil {
			return nil, nil, fmt.Errorf("upstream request: %w", err)
		}
		if resp.StatusCode != http.StatusOK {
			errBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 1*1024*1024))
			resp.Body.Close()
			if readErr != nil {
				return nil, nil, fmt.Errorf("upstream returned %d and body read failed: %w", resp.StatusCode, readErr)
			}
			return resp, errBody, nil
		}
		return resp, nil, nil
	}

	resp, errBody, err := doRequest(sendBody)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		// If Antigravity rejects systemInstruction with a bare 429 RESOURCE_EXHAUSTED
		// (no quota details), retry once with system text moved into the first user turn.
		if projectID != "" && !translator.IsAntigravityImageModel(modelName) && translator.IsAntigravityPromptRejection(resp.StatusCode, errBody) {
			if moved := translator.MoveAntigravitySystemInstructionToContents(sendBody); moved != nil {
				retryResp, retryErrBody, retryErr := doRequest(moved)
				if retryErr != nil {
					return nil, retryErr
				}
				resp = retryResp
				errBody = retryErrBody
				if resp.StatusCode == http.StatusOK {
					return resp, nil
				}
			}
		}
		if projectID != "" && translator.IsAntigravityPromptRejection(resp.StatusCode, errBody) {
			// Request-scoped rejection: classify as 400 so the account is not cooled down/locked.
			return nil, &UpstreamError{StatusCode: http.StatusBadRequest, Body: errBody}
		}
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Body: errBody}
	}
	return resp, nil
}
