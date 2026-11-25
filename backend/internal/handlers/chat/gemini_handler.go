package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/providers"
	"zyrouter/backend/internal/proxy"
	"zyrouter/backend/internal/proxy/oauth"
	"zyrouter/backend/internal/translator"
)

// forwardGeminiNativeRequest handles forwarding for gemini-native providers (antigravity).
func (h *ChatHandler) forwardGeminiNativeRequest(
	ctx context.Context,
	w http.ResponseWriter,
	provider string,
	cfg *providers.ProviderConfig,
	apiKey string,
	connectionID string,
	body []byte,
	isStream bool,
	translateResponse bool,
	client *http.Client,
	metrics *streamMetrics,
) error {
	if client == nil {
		client = h.Client
	}
	// Extract model
	var reqMeta struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &reqMeta); err != nil {
		log.Warn("gemini", "parse model failed", "error", err)
	}
	modelName := reqMeta.Model
	if modelName == "" {
		modelName = "gemini-3-flash"
	}

	// OAuth refresh for providers using Gemini-native format (antigravity, etc)
	var projectID string
	refreshedKey, pid, err := h.refreshOAuthTokenIfExpired(connectionID, apiKey)
	if err != nil {
		log.Warn("gemini", "token refresh error", "conn", connectionID, "error", err)
	} else {
		apiKey = refreshedKey
		projectID = pid
	}

	if (provider == "antigravity" || provider == "gemini-cli") && projectID == "" && !projectProbeCached(connectionID) {
		pid, authFailed, noProject := fetchAntigravityProjectID(ctx, client, apiKey)
		switch {
		case pid != "":
			projectID = pid
			h.storeAntigravityProjectID(connectionID, pid)
		case authFailed:
			// Upstream rejected the token (401/403) — refresh once and retry.
			// A missing/empty project is NOT an auth failure; refreshing there
			// only hammers the onboarding RPCs (the 429 source) without helping.
			log.Info("gemini", "force refresh OAuth token", "conn", connectionID)
			refreshedKey, pid2, err2 := h.forceRefreshOAuthToken(connectionID)
			if err2 == nil && refreshedKey != "" {
				apiKey = refreshedKey
				if pid2 != "" {
					projectID = pid2
					h.storeAntigravityProjectID(connectionID, pid2)
				} else if pid2, _, _ := fetchAntigravityProjectID(ctx, client, apiKey); pid2 != "" {
					projectID = pid2
					h.storeAntigravityProjectID(connectionID, pid2)
				}
			}
		case noProject:
			// Google definitively said this token has no project. Cache it so
			// client retries stop re-probing the onboarding RPCs.
			cacheProjectMissing(connectionID)
		}
	}

	if projectID == "" {
		if provider == "antigravity" {
			projectID = generateAntigravityFallbackProjectID(connectionID)
			h.storeAntigravityProjectID(connectionID, projectID)
			log.Info("gemini", "generated fallback projectID for antigravity", "conn", connectionID, "projectID", projectID)
		} else {
			log.Info("gemini", "no projectID, fallback to OpenAI", "provider", provider)
			return h.forwardRequestWithClient(ctx, w, cfg, apiKey, body, isStream, translateResponse, metrics, client)
		}
	}
	backendModel, thinkingLevel := translator.NormalizeAntigravityModel(modelName)
	log.Debug("gemini", "upstream dispatch", "provider", h.displayProviderLabel(provider), "providerId", provider, "client_model", h.displayModelLabel(provider, modelName), "modelId", modelName, "upstream_model", backendModel, "thinking_level", thinkingLevel, "endpoint", "v1internal")
	var bodyCloser io.Closer
	resp, err := proxy.ForwardGemini(ctx, client, cfg, apiKey, string(body), isStream, projectID, modelName)
	if err != nil {
		// If upstream returns 401/403 for Antigravity, trigger automatic OAuth refresh and retry once
		var ue *proxy.UpstreamError
		if errors.As(err, &ue) && ue != nil && (ue.StatusCode == 401 || ue.StatusCode == 403) && provider == "antigravity" && connectionID != "" {
			log.Info("gemini", "antigravity token expired, triggering automatic reactive OAuth refresh", "conn", connectionID)
			refreshedKey, pid2, rErr := h.forceRefreshOAuthToken(connectionID)
			if rErr == nil && refreshedKey != "" {
				apiKey = refreshedKey
				if pid2 != "" {
					projectID = pid2
				}
				resp2, err2 := proxy.ForwardGemini(ctx, client, cfg, apiKey, string(body), isStream, projectID, modelName)
				if err2 == nil {
					resp = resp2
					err = nil
				} else {
					return err2
				}
			} else {
				return err
			}
		} else {
			return err
		}
	}
	if resp != nil && resp.Body != nil {
		bodyCloser = resp.Body
	}
	defer func() {
		if bodyCloser != nil {
			bodyCloser.Close()
		}
	}()
	// Handle response — antigravity wraps non-streaming response in {"response": {...}}
	// For streaming (SSE), the events are NOT wrapped — pipe directly.
	if projectID != "" && !isStream {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		if err != nil {
			log.Error("gemini", "read response body failed", "error", err)
			return fmt.Errorf("read gemini response body: %w", err)
		}
		unwrapped := translator.UnwrapAntigravityResponse(raw)
		return h.handleGeminiNonStream(ctx, w, bytes.NewReader(unwrapped), translateResponse, metrics)
	}
	if isStream {
		contentType := resp.Header.Get("Content-Type")
		if !strings.HasPrefix(strings.ToLower(contentType), "text/event-stream") {
			return h.handleGeminiNonStream(ctx, w, resp.Body, translateResponse, metrics)
		}
		stallReader := proxy.NewStallReader(resp.Body, 0, provider)
		bodyCloser = stallReader
		return h.handleGeminiStream(ctx, w, stallReader, translateResponse, metrics)
	}
	return h.handleGeminiNonStream(ctx, w, resp.Body, translateResponse, metrics)
}

// storeAntigravityProjectID persists a discovered Antigravity project ID on the
// connection so later requests skip the onboarding RPCs entirely.
var oauthRefreshLocks sync.Map

func getOAuthRefreshLock(connectionID string) *sync.Mutex {
	val, _ := oauthRefreshLocks.LoadOrStore(connectionID, &sync.Mutex{})
	return val.(*sync.Mutex)
}

func (h *ChatHandler) storeAntigravityProjectID(connectionID, pid string) {
	if connectionID == "" || pid == "" || h == nil || h.Repo == nil {
		return
	}
	db := h.Repo.RawDB()
	if db == nil {
		return
	}
	go func() {
		if _, err := db.Exec("UPDATE providerConnections SET data = json_set(data, '$.projectId', ?) WHERE id = ?", pid, connectionID); err != nil {
			log.Warn("gemini", "update projectId failed", "conn", connectionID, "error", err)
		}
	}()
}

// refreshOAuthTokenIfExpired checks and refreshes OAuth token for any provider with refreshToken.
func (h *ChatHandler) refreshOAuthTokenIfExpired(connectionID, currentToken string) (string, string, error) {
	if connectionID == "" || h == nil || h.Repo == nil {
		return currentToken, "", nil
	}

	db := h.Repo.RawDB()
	if db == nil {
		return currentToken, "", nil
	}
	mu := getOAuthRefreshLock(connectionID)
	mu.Lock()
	defer mu.Unlock()
	row := db.QueryRow("SELECT provider, data FROM providerConnections WHERE id = ?", connectionID)
	var provider string
	var rawData string
	if err := row.Scan(&provider, &rawData); err != nil {
		return currentToken, "", nil
	}

	var connMap map[string]interface{}
	if err := json.Unmarshal([]byte(rawData), &connMap); err != nil {
		return currentToken, "", nil
	}

	oauthData := providers.ParseOAuthConnection(connMap)
	projectID := ""
	if oauthData != nil {
		projectID = oauthData.ProjectID
	}
	if oauthData == nil || oauthData.RefreshToken == "" || !oauthData.IsExpired() {
		if oauthData != nil && oauthData.AccessToken != "" {
			return oauthData.AccessToken, projectID, nil
		}
		return currentToken, projectID, nil
	}
	// Try per-provider OAuth refresher first
	if refresher := oauth.Get(provider); refresher != nil {
		log.Info("oauth", "token expired, custom refresh", "provider", provider, "project", projectID)
		result, err := refresher(context.Background(), &oauth.Params{
			Client:       h.Client,
			Provider:     provider,
			RefreshToken: oauthData.RefreshToken,
			AccessToken:  currentToken,
		})
		if err != nil {
			return currentToken, projectID, fmt.Errorf("OAuth refresh for %s: %w", provider, err)
		}
		update := oauth.BuildConnectionUpdate(result)
		var existing map[string]interface{}
		_ = json.Unmarshal([]byte(rawData), &existing)
		if existing == nil {
			existing = make(map[string]interface{})
		}
		for k, v := range update {
			existing[k] = v
		}
		if result.AccountID != "" {
			existing["accountId"] = result.AccountID
		}
		if result.ProjectID != "" {
			existing["projectId"] = result.ProjectID
		}
		mergedJSON, err := json.Marshal(existing)
		if err != nil {
			log.Error("oauth", "marshal connection data failed", "conn", connectionID, "error", err)
		} else {
			db.Exec("UPDATE providerConnections SET data = ?, updatedAt = ? WHERE id = ?",
				string(mergedJSON), time.Now().UTC().Format(time.RFC3339), connectionID)
		}
		log.Info("oauth", "token refreshed", "provider", provider, "project", result.ProjectID)
		return result.AccessToken, result.ProjectID, nil
	}
	// Fall back to standard OAuth2
	cfg, ok := providers.KnownOAuthConfigs[provider]
	if !ok {
		return currentToken, projectID, nil
	}

	log.Info("oauth", "token expired, standard refresh", "provider", provider, "project", projectID)
	tokenResp, err := providers.RefreshToken(cfg, oauthData.RefreshToken)
	if err != nil {
		return currentToken, projectID, fmt.Errorf("OAuth refresh for %s: %w", provider, err)
	}

	update := tokenResp.BuildConnectionUpdate()
	var existing map[string]interface{}
	if err := json.Unmarshal([]byte(rawData), &existing); err != nil {
		log.Error("oauth", "unmarshal connection data failed", "conn", connectionID, "error", err)
		existing = make(map[string]interface{})
	}
	for k, v := range update {
		existing[k] = v
	}
	mergedJSON, err := json.Marshal(existing)
	if err != nil {
		log.Error("oauth", "marshal connection data failed", "conn", connectionID, "error", err)
	} else {
		db.Exec("UPDATE providerConnections SET data = ?, updatedAt = ? WHERE id = ?",
			string(mergedJSON), time.Now().UTC().Format(time.RFC3339), connectionID)
	}

	log.Info("oauth", "token refreshed", "provider", provider, "project", projectID)
	return tokenResp.AccessToken, projectID, nil
}

// forceRefreshOAuthToken unconditionally refreshes the OAuth token for a connection ID.
func (h *ChatHandler) forceRefreshOAuthToken(connectionID string) (string, string, error) {
	if connectionID == "" || h == nil || h.Repo == nil {
		return "", "", nil
	}

	db := h.Repo.RawDB()
	if db == nil {
		return "", "", nil
	}
	mu := getOAuthRefreshLock(connectionID)
	mu.Lock()
	defer mu.Unlock()
	row := db.QueryRow("SELECT provider, data FROM providerConnections WHERE id = ?", connectionID)
	var provider string
	var rawData string
	if err := row.Scan(&provider, &rawData); err != nil {
		return "", "", err
	}

	var connMap map[string]interface{}
	if err := json.Unmarshal([]byte(rawData), &connMap); err != nil {
		return "", "", err
	}

	oauthData := providers.ParseOAuthConnection(connMap)
	if oauthData == nil || oauthData.RefreshToken == "" {
		return "", "", fmt.Errorf("no refresh token available")
	}

	// Try per-provider OAuth refresher first
	if refresher := oauth.Get(provider); refresher != nil {
		log.Info("oauth", "force refresh", "provider", provider)
		result, err := refresher(context.Background(), &oauth.Params{
			Client:       h.Client,
			Provider:     provider,
			RefreshToken: oauthData.RefreshToken,
		})
		if err == nil && result != nil {
			var existing map[string]interface{}
			if err := json.Unmarshal([]byte(rawData), &existing); err != nil {
				log.Error("oauth", "unmarshal conn data failed", "conn", connectionID, "error", err)
				existing = make(map[string]interface{})
			}
			existing["accessToken"] = result.AccessToken
			if result.RefreshToken != "" {
				existing["refreshToken"] = result.RefreshToken
			}
			if result.ProjectID != "" {
				existing["projectId"] = result.ProjectID
			}
			existing["expiresAt"] = time.Now().Add(time.Duration(result.ExpiresIn) * time.Second).Format(time.RFC3339)
			mergedJSON, err := json.Marshal(existing)
			if err != nil {
				log.Error("oauth", "marshal conn data failed", "conn", connectionID, "error", err)
			} else {
				db.Exec("UPDATE providerConnections SET data = ?, updatedAt = ? WHERE id = ?",
					string(mergedJSON), time.Now().UTC().Format(time.RFC3339), connectionID)
			}
			return result.AccessToken, result.ProjectID, nil
		}
	}

	// Fall back to standard OAuth2
	cfg, ok := providers.KnownOAuthConfigs[provider]
	if !ok {
		return "", "", fmt.Errorf("no OAuth config for %s", provider)
	}

	log.Info("oauth", "force refresh (standard)", "provider", provider)
	tokenResp, err := providers.RefreshToken(cfg, oauthData.RefreshToken)
	if err != nil {
		return "", "", fmt.Errorf("OAuth refresh for %s: %w", provider, err)
	}

	update := tokenResp.BuildConnectionUpdate()
	var existing map[string]interface{}
	if err := json.Unmarshal([]byte(rawData), &existing); err != nil {
		log.Error("oauth", "unmarshal conn data failed", "conn", connectionID, "error", err)
		existing = make(map[string]interface{})
	}
	for k, v := range update {
		existing[k] = v
	}
	mergedJSON, err := json.Marshal(existing)
	if err != nil {
		log.Error("oauth", "marshal conn data failed", "conn", connectionID, "error", err)
	} else {
		db.Exec("UPDATE providerConnections SET data = ?, updatedAt = ? WHERE id = ?",
			string(mergedJSON), time.Now().UTC().Format(time.RFC3339), connectionID)
	}

	pid := ""
	if v, ok := existing["projectId"].(string); ok {
		pid = v
	}
	return tokenResp.AccessToken, pid, nil
}

// handleGeminiStream processes Gemini stream SSE chunks and translates to OpenAI format.
// The stream drops the first SSE line (model metadata), then translates each content block SSE.
func (h *ChatHandler) handleGeminiStream(ctx context.Context, w http.ResponseWriter, upstream io.Reader, translateResponse bool, metrics *streamMetrics) error {
	flusher := proxy.WriteSSEHeaders(w)
	geminiState := &translator.GeminiStreamState{}
	streamError := false
	start := time.Now()
	// One session per stream so the OpenAI→Claude translation state cannot
	// collide across concurrent requests; always cleared on exit.
	sessionKey := fmt.Sprintf("gemini-stream-%d", time.Now().UnixNano())
	defer translator.ClearStreamState(sessionKey)

	err := proxy.ScanStream(upstream, func(chunk []byte) {
		if streamError {
			return
		}
		chunkStr := strings.TrimSpace(string(chunk))
		if chunkStr == "" || chunkStr == "[DONE]" {
			return
		}
		if proxy.IsErrorPayload(chunk) {
			streamError = true
			_, _ = w.Write(proxy.SafeSSEErrorFrame())
			if flusher != nil {
				flusher.Flush()
			}
			return
		}

		// Unwrap antigravity envelope if present (SSE chunks may be wrapped as {"response": {...}})
		unwrapped := translator.UnwrapAntigravityResponse(chunk)

		// Translate each Gemini SSE chunk to OpenAI SSE chunk
		openaiChunk, err := translator.TranslateGeminiChunkToOpenAI(unwrapped, geminiState)
		if err != nil {
			log.Error("gemini", "chunk translate error", "error", err)
			return
		}
		if openaiChunk == nil {
			return
		}

		if metrics.TTFT == 0 {
			metrics.TTFT = time.Since(start).Milliseconds()
		}
		metrics.ResponseBuf.Write(openaiChunk)

		if translateResponse {
			// openaiChunk may have multiple SSE lines -- split and translate each
			for _, sse := range strings.Split(string(openaiChunk), "\n") {
				sse = strings.TrimSpace(sse)
				if !strings.HasPrefix(sse, "data: ") {
					continue
				}
				claudeChunk, tErr := translator.TranslateOpenAIToClaudeStreamSession(sessionKey, []byte(strings.TrimPrefix(sse, "data: ")))
				if tErr != nil {
					log.Error("gemini", "claude translate error", "error", tErr)
					continue
				}
				if claudeChunk == nil {
					continue
				}
				w.Write(claudeChunk)
			}
		} else {
			w.Write(openaiChunk)
			w.Write([]byte("\n\n"))
		}
		if flusher != nil {
			flusher.Flush()
		}
	})
	// Pull actual accumulated usage (incl. cached tokens) out of the session so
	// the log sees real numbers instead of the fallback estimate.
	if translateResponse {
		if usage := translator.GetStreamUsage(sessionKey); usage != nil {
			translator.SetUsage(ctx, usage)
		}
	} else if geminiState.Usage != nil {
		translator.SetUsage(ctx, geminiState.Usage)
	}
	if streamError {
		return &upstreamError{StatusCode: http.StatusBadGateway, Body: []byte(`{"error":{"message":"upstream stream error"}}`)}
	}
	return err
}

// handleGeminiNonStream translates a Gemini non-stream response to OpenAI format,
// and then to Claude format if translateResponse is true.
func (h *ChatHandler) handleGeminiNonStream(ctx context.Context, w http.ResponseWriter, upstream io.Reader, translateResp bool, metrics *streamMetrics) error {
	body, err := io.ReadAll(io.LimitReader(upstream, 64<<20))
	if err != nil {
		return fmt.Errorf("read gemini response body: %w", err)
	}

	if metrics != nil {
		metrics.ResponseBuf.Write(body)
	}
	if proxy.IsErrorPayload(body) {
		return &upstreamError{StatusCode: http.StatusBadGateway, Body: body}
	}
	if !json.Valid(body) {
		return &upstreamError{StatusCode: http.StatusBadGateway, Body: body}
	}

	// Use the full translator which handles tool calls, thinking, etc.
	openaiResp, usage, err := translator.TranslateGeminiResponseToOpenAI(body)
	if err == nil && usage != nil {
		translator.SetUsage(ctx, usage)
	}
	if err != nil {
		return &upstreamError{StatusCode: http.StatusBadGateway, Body: body}
	}

	if translateResp {
		// OpenAI → Claude (Anthropic) format
		claudeResp, claudeUsage, tErr := translator.TranslateOpenAIToClaude(openaiResp)
		if tErr == nil && claudeUsage != nil {
			translator.SetUsage(ctx, claudeUsage)
		}
		if tErr != nil || claudeResp == nil {
			return &upstreamError{StatusCode: http.StatusBadGateway, Body: openaiResp}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write(claudeResp)
		return nil
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write(openaiResp)
	return nil
}

func generateAntigravityFallbackProjectID(seed string) string {
	if seed == "" {
		seed = "antigravity-default"
	}
	hash := sha256.Sum256([]byte(seed))
	return fmt.Sprintf("cloudcode-pa-%x", hash[:5])
}
