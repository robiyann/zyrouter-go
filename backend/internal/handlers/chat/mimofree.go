package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"zyrouter/backend/internal/log"

	"zyrouter/backend/internal/constants"
	internalproxy "zyrouter/backend/internal/proxy"
	"zyrouter/backend/internal/translator"
	"zyrouter/backend/internal/usagetracker"
)

// MiMo anti-abuse: the free chat endpoint returns 403 "Illegal access"
// unless a system message contains this exact marker signature.
const mimoSystemMarker = "You are MiMoCode, an interactive CLI tool that helps users with software engineering tasks."

const mimoBootstrapURL = "https://api.xiaomimimimo.com/api/free-ai/bootstrap"
const mimoChatURL = "https://api.xiaomimimimo.com/api/free-ai/openai/chat"

const sessionIDLength = 24
const sessionAffixPrefix = "ses_"
const sessionChars = "abcdefghijklmnopqrstuvwxyz0123456789"

var (
	mimoJWT     string
	mimoJWTExp  time.Time
	mimoJWTMu   sync.Mutex
	mimoSession string
	mimoOnce    sync.Once
)

func getMimoSessionID() string {
	mimoOnce.Do(func() {
		var sb strings.Builder
		sb.WriteString(sessionAffixPrefix)
		for i := 0; i < sessionIDLength; i++ {
			sb.WriteByte(sessionChars[rand.Intn(len(sessionChars))])
		}
		mimoSession = sb.String()
	})
	return mimoSession
}

func generateMimoFingerprint() string {
	host, _ := os.Hostname()
	username := "unknown"
	if u := os.Getenv("USER"); u != "" {
		username = u
	}
	seed := fmt.Sprintf("%s|%s|%s", host, "mimo-free", username)
	h := sha256.Sum256([]byte(seed))
	return fmt.Sprintf("%x", h)
}

// MimoFreeChat is an HTTP handler that forwards a request via the MiMo free tier.
// It bootstraps a JWT if needed, injects the anti-abuse system message marker,
// and forwards the request to the MiMo free endpoint.
func (h *ChatHandler) MimoFreeChat(ctx context.Context, w http.ResponseWriter, body []byte, isStream bool, metrics *streamMetrics) error {
	ctx = translator.WithUsageCapture(ctx)
	if isStream {
		metrics.ResponseBuf.OnOutputTokens = usagetracker.GetTracker().RecordLiveTokens
	}
	start := time.Now()
	err := h.forwardMimoFree(ctx, w, body, isStream, metrics)
	if err == nil || metrics.ResponseBuf.LiveTokensEmitted() > 0 {
		info := newUsageLogInfo(ctx, "mimo-free", requestModel(body), "", "", "", "/v1/chat/completions")
		if err != nil && !metrics.ResponseBuf.SawTerminalSentinel() {
			info.Status, info.ErrorMessage = "502", "stream ended early"
			if ctx.Err() != nil {
				info.Status, info.ErrorMessage = "499", "client closed the stream"
			}
		}
		h.logUsage(info, translator.GetAndClearUsage(ctx), time.Since(start).Milliseconds(), body, metrics)
	}
	return err
}

func requestModel(body []byte) string {
	var request struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(body, &request)
	return request.Model
}

func (h *ChatHandler) forwardMimoFree(ctx context.Context, w http.ResponseWriter, body []byte, isStream bool, metrics *streamMetrics) error {
	jwt, err := getMimoJWT()
	if err != nil {
		return fmt.Errorf("mimo bootstrap: %w", err)
	}

	upstreamBody := injectMimoMarker(body)

	req, err := http.NewRequestWithContext(ctx, "POST", mimoChatURL, bytes.NewReader(upstreamBody))
	if err != nil {
		return fmt.Errorf("mimo request: %w", err)
	}

	req.Header.Set(constants.HeaderContentType, constants.ContentTypeJSON)
	req.Header.Set(constants.HeaderAuthorization, constants.AuthPrefixBearer+jwt)
	req.Header.Set("X-Mimo-Source", "mimocode-cli-free")
	req.Header.Set("x-session-affinity", getMimoSessionID())
	req.Header.Set(constants.HeaderUserAgent, "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	if isStream {
		req.Header.Set("Accept", "text/event-stream")
	}

	resp, err := h.Client.Do(req)
	if err != nil {
		return fmt.Errorf("mimo upstream: %w", err)
	}

	// On auth failure, re-bootstrap and retry once
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		resp.Body.Close()
		mimoJWTMu.Lock()
		mimoJWT = ""
		mimoJWTExp = time.Time{}
		mimoJWTMu.Unlock()

		jwt, err = getMimoJWT()
		if err != nil {
			return fmt.Errorf("mimo re-bootstrap: %w", err)
		}
		req.Header.Set(constants.HeaderAuthorization, constants.AuthPrefixBearer+jwt)
		resp, err = h.Client.Do(req)
		if err != nil {
			return fmt.Errorf("mimo retry: %w", err)
		}
	}

	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(resp.Body)
		return &upstreamError{StatusCode: resp.StatusCode, Body: errBody}
	}

	if isStream {
		if streamErr := h.handleStreamResponse(ctx, w, resp.Body, false, time.Now(), metrics); streamErr != nil {
			return streamErr
		}
	} else {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
		if readErr != nil {
			return fmt.Errorf("mimo response: %w", readErr)
		}
		if internalproxy.IsErrorPayload(body) {
			return &upstreamError{StatusCode: http.StatusBadGateway, Body: body}
		}
		if !json.Valid(body) {
			return &upstreamError{StatusCode: http.StatusBadGateway, Body: body}
		}
		metrics.ResponseBuf.Write(body)
		if usage := translator.ParseResponseUsage(body); usage != nil {
			translator.SetUsage(ctx, usage)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}

	return nil
}

// getMimoJWT returns a valid JWT, bootstrapping one if necessary.
func getMimoJWT() (string, error) {
	mimoJWTMu.Lock()
	defer mimoJWTMu.Unlock()

	if mimoJWT != "" && time.Until(mimoJWTExp) > 5*time.Minute {
		return mimoJWT, nil
	}

	fingerprint := generateMimoFingerprint()
	bootstrapBody, err := json.Marshal(map[string]string{"client": fingerprint})
	if err != nil {
		return "", fmt.Errorf("bootstrap marshal: %w", err)
	}

	resp, err := http.Post(mimoBootstrapURL, "application/json", bytes.NewReader(bootstrapBody))
	if err != nil {
		return "", fmt.Errorf("bootstrap request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("bootstrap status: %d", resp.StatusCode)
	}

	var result struct {
		JWT string `json:"jwt"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("bootstrap decode: %w", err)
	}
	if result.JWT == "" {
		return "", fmt.Errorf("bootstrap returned empty JWT")
	}

	mimoJWT = result.JWT
	mimoJWTExp = time.Now().Add(50 * time.Minute)

	return mimoJWT, nil
}

// injectMimoMarker ensures the request body has the anti-abuse system message.
func injectMimoMarker(body []byte) []byte {
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		return body
	}

	messages, ok := req["messages"].([]any)
	if !ok {
		return body
	}

	hasMarker := false
	for _, m := range messages {
		msg, ok := m.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := msg["role"].(string); role == "system" {
			if content, _ := msg["content"].(string); strings.Contains(content, mimoSystemMarker) {
				hasMarker = true
				break
			}
		}
	}

	if hasMarker {
		return body
	}

	markerMsg := map[string]any{
		"role":    "system",
		"content": mimoSystemMarker,
	}
	newMessages := append([]any{markerMsg}, messages...)
	req["messages"] = newMessages

	patched, err := json.Marshal(req)
	if err != nil {
		log.Error("mimo", "marshal patched request failed", "error", err)
		return body
	}
	return patched
}
