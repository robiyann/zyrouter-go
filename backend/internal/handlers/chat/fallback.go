package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"
	"zyrouter/backend/internal/log"

	"zyrouter/backend/internal/auditlog"
	"zyrouter/backend/internal/auth"
	"zyrouter/backend/internal/clientstream"
	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/models"
	"zyrouter/backend/internal/providers"
	"zyrouter/backend/internal/proxy/executor"
	"zyrouter/backend/internal/tokensaver"
	"zyrouter/backend/internal/tracing"
	"zyrouter/backend/internal/translator"
	"zyrouter/backend/internal/usagetracker"
)

const maxFallbackAttempts = 10

type quotaReservation struct {
	UserID  string
	Tokens  int64
	Settled bool
}

type quotaReservationContextKey struct{}

// handleAccountFallback attempts to forward a request with automatic account fallback.
func (h *ChatHandler) handleAccountFallback(
	ctx context.Context,
	w http.ResponseWriter,
	provider string,
	model string,
	pinnedConnectionID string,
	body []byte,
	isStream bool,
	translateResponse bool,
	endpoint string,
) error {
	apiKey := middleware.GetAuthenticatedApiKeyFromContext(ctx)
	providerLabel := h.displayProviderLabel(provider)
	modelLabel := h.displayModelLabel(provider, model)
	if pinnedConnectionID != "" {
		if apiKey != nil && !apiKey.IsProviderAllowed(pinnedConnectionID) {
			return fmt.Errorf("%w: '%s'", auth.ErrProviderNotAllowed, pinnedConnectionID)
		}
		connObj, connData, err := h.getBestConnection(provider, pinnedConnectionID, nil, model)
		if err != nil {
			return fmt.Errorf("pinned connection %s: %w", pinnedConnectionID, err)
		}
		log.Debug("fallback", "pinned", "provider", providerLabel, "model", modelLabel, "pinnedConn", pinnedConnectionID, "connObj", connObj.ID)
		return h.tryForwardWithConnection(ctx, w, provider, model, connObj.ID, connData, body, isStream, translateResponse, endpoint)
	}

	if !h.Repo.IsProviderAvailable(provider, model) {
		log.Warn("fallback", "skip unhealthy", "provider", providerLabel, "model", modelLabel, "providerId", provider)
		return fmt.Errorf("provider %s/%s is unhealthy", provider, model)
	}

	allConns, err := h.Repo.GetProviderConnections(provider, true)
	if err != nil || len(allConns) == 0 {
		if cfg, ok := providers.KnownProviders[provider]; ok && (cfg.NoAuth || cfg.DefaultAPIKey != "") {
			var lastNoAuthErr error
			for attempt := 0; attempt < 8; attempt++ {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				connObj, connData, gErr := h.getBestConnection(provider, "", nil, model)
				if gErr != nil || connObj == nil || connData == nil {
					break
				}
				lastNoAuthErr = h.tryForwardWithConnection(ctx, w, provider, model, connObj.ID, connData, body, isStream, translateResponse, endpoint)
				if lastNoAuthErr == nil {
					return nil
				}
				var ue *upstreamError
				if errors.As(lastNoAuthErr, &ue) && ue != nil && (ue.StatusCode == 403 || ue.StatusCode == 429 || ue.StatusCode >= 500) {
					if connData != nil && connData.ProxyPoolID != "" {
						h.Repo.RecordProxyFailure(connData.ProxyPoolID, fmt.Sprintf("HTTP %d", ue.StatusCode))
					}
					log.Warn("fallback", "no-auth proxy failed, retrying next proxy", "provider", provider, "model", model, "status", ue.StatusCode, "attempt", attempt+1)
					time.Sleep(100 * time.Millisecond)
					continue
				}
				return lastNoAuthErr
			}
			if lastNoAuthErr != nil {
				return lastNoAuthErr
			}
			apiKey := cfg.DefaultAPIKey
			if apiKey == "" {
				apiKey = "public"
			}
			return h.tryForwardWithConnection(ctx, w, provider, model, "default", &ConnectionData{APIKey: apiKey}, body, isStream, translateResponse, endpoint)
		}
		return fmt.Errorf("no active connections for provider: %s", provider)
	}

	var excludeIDs []string
	var lastErr error
	attempts := 0
	var consecutive429Count int
	var first429ConnID string
	// Resolve the account once through the normal selector. This is important
	// for provider-level round-robin: the old loop pinned every attempt to the
	// priority-ordered account list, so successful requests stayed on account 1.
	orderedConns := allConns
	var preferredID string
	var preferredData *ConnectionData
	if selected, selectedData, selectErr := h.getBestConnection(provider, "", nil, model); selectErr == nil && selected != nil && selectedData != nil {
		if apiKey == nil || apiKey.IsProviderAllowed(selected.ID) {
			preferredID = selected.ID
			preferredData = selectedData
			orderedConns = make([]*models.ProviderConnection, 0, len(allConns))
			orderedConns = append(orderedConns, selected)
			for _, c := range allConns {
				if c.ID != selected.ID {
					orderedConns = append(orderedConns, c)
				}
			}
		}
	}

	for _, c := range orderedConns {
		if ctxErr := ctx.Err(); ctxErr != nil {
			// The caller is already gone. Retrying here only burns other
			// accounts and incorrectly changes their cooldown state.
			return ctxErr
		}
		if attempts >= maxFallbackAttempts {
			log.Warn("fallback", "attempt limit reached", "provider", providerLabel, "model", modelLabel, "attempts", attempts, "maxAttempts", maxFallbackAttempts)
			break
		}
		if slices.Contains(excludeIDs, c.ID) {
			continue
		}
		if apiKey != nil && !apiKey.IsProviderAllowed(c.ID) {
			continue
		}
		connObj := c
		var connData *ConnectionData
		var err error
		if c.ID == preferredID {
			connData = preferredData
		} else {
			connObj, connData, err = h.getBestConnection(provider, c.ID, nil, model)
		}
		if err != nil || connObj == nil {
			continue
		}
		attempts++
		apiKey := extractAPIKey(connData)
		if apiKey == "" {
			providerCfg, pErr := h.getProviderConfig(provider, connData)
			if pErr == nil && providerCfg.DefaultAPIKey != "" {
				apiKey = providerCfg.DefaultAPIKey
			} else {
				continue
			}
		}
		log.Debug("fallback", "trying connection", "provider", providerLabel, "providerId", provider, "model", modelLabel, "modelId", model, "account", c.Name, "email", c.Email, "priority", c.Priority)
		if err := h.tryForwardWithConnection(ctx, w, provider, model, c.ID, connData, body, isStream, translateResponse, endpoint); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if errors.Is(lastErr, context.Canceled) || ctx.Err() != nil {
			return lastErr
		}
		var ue *upstreamError
		transportFailure := isRetryableConnectionError(lastErr)
		if (errors.As(lastErr, &ue) && ue != nil && providers.RetryableStatusCodes[ue.StatusCode]) || transportFailure {
			// Extract error text from upstream body for classification
			statusCode := http.StatusBadGateway
			errorText := ""
			if ue != nil {
				statusCode = ue.StatusCode
				errorText = extractErrorText(ue.Body)
			}

			// Circuit breaker: detect consecutive 429 errors across accounts for the same request
			if statusCode == http.StatusTooManyRequests {
				consecutive429Count++
				if consecutive429Count == 1 {
					first429ConnID = connObj.ID
				} else if consecutive429Count >= 2 && attempts < len(orderedConns) {
					// Multiple consecutive accounts returned 429 on the exact same request payload
					// while more accounts remain in the pool. This indicates an upstream prompt-driven filter
					// (e.g. Google Cloud Code Assist WAF) rather than genuine per-account rate limits.
					// Abort fallback immediately to protect the remaining account pool from cascade lockout.
					log.Warn("fallback", "circuit breaker tripped: prompt rejected by upstream across multiple accounts (429), aborting failover to protect account pool",
						"provider", providerLabel, "model", modelLabel, "attempts", attempts, "remaining_accounts", len(orderedConns)-attempts)
					if first429ConnID != "" {
						_ = h.Repo.UnlockConnectionModel(first429ConnID, model)
					}
					// Do not lock this second connection, break out of failover loop
					break
				}
			} else {
				consecutive429Count = 0
			}

			// Get current backoff level from this connection
			currentBackoffLevel := h.Repo.GetConnectionBackoffLevel(connObj.ID)
			// Classify error to get dynamic cooldown
			classification := providers.ClassifyError(statusCode, errorText, currentBackoffLevel)
			cooldownSec := int((classification.CooldownMs + 999) / 1000) // ceil to seconds
			errMsg := errorText
			if errMsg == "" {
				if ue != nil {
					errMsg = fmt.Sprintf("%d upstream error", ue.StatusCode)
				} else {
					errMsg = fmt.Sprintf("%d transport failure: %v", statusCode, lastErr)
				}
			}
			h.Repo.LockConnectionModel(connObj.ID, model, cooldownSec, classification.NewBackoffLevel)
			log.Warn("fallback", "account failed, cycling to next connection", "failed_account", c.Name, "email", c.Email, "provider", providerLabel, "providerId", provider, "model", modelLabel, "modelId", model, "status", statusCode, "transport", transportFailure, "cooldown_s", cooldownSec)
			excludeIDs = append(excludeIDs, c.ID)
			continue
		}
		return lastErr
	}
	if lastErr != nil {
		return lastErr
	}
	return fmt.Errorf("no available connections for provider: %s", provider)
}

func isRetryableConnectionError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var networkErr net.Error
	return errors.As(err, &networkErr)
}

// retryUnsupportedParameters returns one provider-compatible request variant
// only when the provider explicitly identifies unsupported request fields.
// This is provider-aware at runtime and avoids guessing from a model name.
func retryUnsupportedParameters(err error, body []byte) ([]byte, bool) {
	var ue *upstreamError
	if !errors.As(err, &ue) || ue == nil || ue.StatusCode != http.StatusBadRequest {
		return nil, false
	}
	errorText := strings.ToLower(string(ue.Body))
	if !strings.Contains(errorText, "unsupported") && !strings.Contains(errorText, "not supported") && !strings.Contains(errorText, "max_tokens") {
		return nil, false
	}
	var request map[string]any
	if json.Unmarshal(body, &request) != nil {
		return nil, false
	}
	changed := false
	for _, param := range []string{"temperature", "top_p", "presence_penalty", "frequency_penalty", "stop"} {
		if strings.Contains(errorText, param) {
			if _, exists := request[param]; exists {
				delete(request, param)
				changed = true
			}
		}
	}
	if strings.Contains(errorText, "max_tokens") {
		if value, ok := request["max_tokens"].(float64); ok && value > 0 && value < 16 {
			request["max_tokens"] = 16
			changed = true
		}
	}
	if !changed {
		return nil, false
	}
	out, marshalErr := json.Marshal(request)
	if marshalErr != nil {
		return nil, false
	}
	return out, true
}

// tryForwardWithConnection attempts a single upstream request using the given connection data.
func (h *ChatHandler) tryForwardWithConnection(
	ctx context.Context,
	w http.ResponseWriter,
	provider string,
	model string,
	connectionID string,
	connData *ConnectionData,
	body []byte,
	isStream bool,
	translateResponse bool,
	endpoint string,
) error {
	ctx = translator.WithUsageCapture(ctx)

	providerCfg, err := h.getProviderConfig(provider, connData)
	if err != nil {
		return fmt.Errorf("get config for %s/%s: %w", provider, model, err)
	}

	apiKey := extractAPIKey(connData)
	if apiKey == "" {
		if providerCfg.DefaultAPIKey != "" {
			apiKey = providerCfg.DefaultAPIKey
		} else {
			return &upstreamError{StatusCode: http.StatusUnauthorized, Body: []byte(`{"error":{"message":"no API key found","type":"auth_error","code":401}}`)}
		}
	}

	if connectionID != "" {
		rekey, _, err := h.refreshOAuthTokenIfExpired(connectionID, apiKey)
		if err == nil {
			apiKey = rekey
		} else {
			log.Warn("fallback", "OAuth token refresh error", "conn", connectionID, "error", err)
		}
	}
	// Extract account label, proxy pool, and routing strategy details for observability
	providerLabel := h.displayProviderLabel(provider)
	modelLabel := h.displayModelLabel(provider, model)
	accountLabel := h.displayAccountLabel(connectionID)
	if connectionID != "" && h.Repo != nil {
		if c, err := h.Repo.GetProviderConnectionByID(connectionID); err == nil && c != nil {
			accountLabel = h.displayAccountLabel(connectionID)
		}
	}

	proxyLabel := "Direct"
	if connData != nil && connData.ProxyPoolID != "" && connData.ProxyPoolID != "__none__" {
		if pool, pErr := h.Repo.GetProxyPool(connData.ProxyPoolID); pErr == nil && pool != nil {
			proxyLabel = pool.Name
			if pool.Type != "" {
				proxyLabel = fmt.Sprintf("%s (%s)", pool.Name, strings.ToUpper(pool.Type))
			}
		} else {
			proxyLabel = connData.ProxyPoolID
		}
	}

	stratLabel := "fallback"
	if strat, ok := h.getProviderStrategy(provider); ok && strat.FallbackStrategy != nil && *strat.FallbackStrategy != "" {
		stratLabel = *strat.FallbackStrategy
		if stratLabel == "round-robin" && strat.StickyRoundRobinLimit > 1 {
			stratLabel = fmt.Sprintf("round-robin (sticky=%d)", strat.StickyRoundRobinLimit)
		}
	}

	log.Debug("router", "dispatch", "provider", providerLabel, "providerId", provider, "model", modelLabel, "modelId", model, "account", accountLabel, "connectionId", connectionID, "proxy", proxyLabel, "strategy", stratLabel, "stream", isStream)

	pipedBody := h.applyTokenSaversForContext(ctx, body)
	start := time.Now()
	metrics := &streamMetrics{}
	var fwdErr error

	usagetracker.GetTracker().TrackPending(modelLabel, providerLabel, connectionID, true, false)
	defer func() {
		hasErr := fwdErr != nil
		usagetracker.GetTracker().TrackPending(modelLabel, providerLabel, connectionID, false, hasErr)
	}()
	httpClient := h.getClientForConnection(connData)

	forward := func(nextBody []byte) error {
		if exec := executor.Get(provider); exec != nil {
			return exec(w, &executor.Request{
				Ctx:           ctx,
				Client:        httpClient,
				Config:        providerCfg,
				APIKey:        apiKey,
				Body:          nextBody,
				IsStream:      isStream,
				ClaudeClient:  endpoint == "/v1/v1/messages" || endpoint == "/v1/messages",
				TranslateResp: translateResponse,
				ModelName:     model,
				ResponseBuf:   &metrics.ResponseBuf,
				StartTime:     start,
				TTFT:          &metrics.TTFT,
			})
		}
		if providerCfg.IsGeminiNative() {
			return h.forwardGeminiNativeRequest(ctx, w, provider, providerCfg, apiKey, connectionID, nextBody, isStream, translateResponse, httpClient, metrics)
		}
		return h.forwardRequest(ctx, w, providerCfg, apiKey, nextBody, isStream, translateResponse, metrics)
	}
	fwdErr = forward(pipedBody)
	for parameterRetry := 0; parameterRetry < 3; parameterRetry++ {
		retryBody, ok := retryUnsupportedParameters(fwdErr, pipedBody)
		if !ok {
			break
		}
		log.Info("router", "retrying after provider rejected unsupported parameters", "provider", provider, "model", model, "attempt", parameterRetry+1)
		pipedBody = retryBody
		fwdErr = forward(pipedBody)
	}

	var ue *upstreamError
	if errors.As(fwdErr, &ue) && ue != nil && ue.StatusCode == http.StatusUnauthorized && connectionID != "" {
		refreshedKey, _, rErr := h.forceRefreshOAuthToken(connectionID)
		if rErr == nil && refreshedKey != "" && refreshedKey != apiKey {
			log.Info("fallback", "reactive 401 token refresh success, retrying request", "conn", connectionID)
			apiKey = refreshedKey
			if exec := executor.Get(provider); exec != nil {
				fwdErr = exec(w, &executor.Request{
					Ctx:           ctx,
					Client:        httpClient,
					Config:        providerCfg,
					APIKey:        apiKey,
					Body:          pipedBody,
					IsStream:      isStream,
					ClaudeClient:  endpoint == "/v1/v1/messages" || endpoint == "/v1/messages",
					TranslateResp: translateResponse,
					ModelName:     model,
					ResponseBuf:   &metrics.ResponseBuf,
					StartTime:     start,
					TTFT:          &metrics.TTFT,
				})
			} else if providerCfg.IsGeminiNative() {
				fwdErr = h.forwardGeminiNativeRequest(ctx, w, provider, providerCfg, apiKey, connectionID, pipedBody, isStream, translateResponse, httpClient, metrics)
			} else {
				fwdErr = h.forwardRequest(ctx, w, providerCfg, apiKey, pipedBody, isStream, translateResponse, metrics)
			}
		}
	}

	latencyMs := time.Since(start).Milliseconds()

	// If the stream already emitted a completion sentinel ([DONE] or message_stop),
	// any trailing read error or context cancellation caused by the client closing
	// the connection after receiving the final chunk must not mark the request as failed.
	if fwdErr != nil && isStream && metrics != nil {
		bufBytes := metrics.ResponseBuf.Bytes()
		if (bytes.Contains(bufBytes, []byte("[DONE]")) || bytes.Contains(bufBytes, []byte("message_stop"))) && !bytes.Contains(bufBytes, []byte("upstream_unavailable")) {
			log.Info("fallback", "treating stream as successful completion (terminal sentinel was delivered)", "provider", provider, "model", model, "trailingError", fwdErr)
			fwdErr = nil
		}
	}

	// Lightweight request trace for /debug/traces (provider/model latency).
	status := "error"
	if fwdErr == nil {
		status = "200"
	} else if ue, ok := fwdErr.(*upstreamError); ok && ue != nil && ue.StatusCode > 0 {
		status = fmt.Sprintf("%d", ue.StatusCode)
	}
	tracing.Record(tracing.Span{
		Provider:   provider,
		Model:      model,
		Status:     status,
		DurationMs: latencyMs,
		TTFTMs:     metrics.TTFT,
	})

	if fwdErr == nil {
		if connData != nil && connData.ProxyPoolID != "" && connData.ProxyPoolID != "__none__" {
			h.Repo.RecordProxySuccess(connData.ProxyPoolID)
		}
		// Clear any existing model lock on success (matching Next.js clearAccountError)
		if unlockErr := h.Repo.UnlockConnectionModel(connectionID, model); unlockErr != nil {
			log.Warn("fallback", "unlock failed", "provider", provider, "model", model, "error", unlockErr)
		}
		usage := translator.GetAndClearUsage(ctx)
		if usage == nil {
			usage = &translator.OpenAIUsage{}
		}
		logInfo := &UsageLogInfo{
			Provider:     provider,
			Model:        model,
			ConnectionID: connectionID,
			ProxyPoolID:  connData.ProxyPoolID,
			APIKey:       apiKey,
			Endpoint:     endpoint,
			PublicModel:  publicModelFromContext(ctx),
			RequestID:    middleware.GetRequestIDFromContext(ctx),
		}
		auditMetadata := auditMetadataFromContext(ctx)
		logInfo.ClientAPIKey = auditMetadata.ClientAPIKey
		logInfo.APIKeyID = auditMetadata.APIKeyID
		logInfo.ClientIdentity = auditMetadata.ClientIdentity
		logInfo.ClientIP = auditMetadata.ClientIP
		if reservation, ok := ctx.Value(quotaReservationContextKey{}).(*quotaReservation); ok {
			logInfo.UserID = reservation.UserID
			logInfo.ReservedTokens = reservation.Tokens
		}
		if logInfo.UserID == "" {
			if key := middleware.GetAuthenticatedApiKeyFromContext(ctx); key != nil && key.UserID != nil {
				logInfo.UserID = strings.TrimSpace(*key.UserID)
			}
		}
		if key := middleware.GetAuthenticatedApiKeyFromContext(ctx); key != nil && key.ClientID != nil {
			logInfo.ClientID = strings.TrimSpace(*key.ClientID)
		}
		h.logUsage(logInfo, usage, latencyMs, body, metrics)
		if reservation, ok := ctx.Value(quotaReservationContextKey{}).(*quotaReservation); ok && !reservation.Settled {
			_ = h.Repo.FinalizeUserQuota(reservation.UserID, reservation.Tokens, int64(usage.PromptTokens+usage.CompletionTokens))
			reservation.Settled = true
		}
	} else {
		if connData != nil && connData.ProxyPoolID != "" && connData.ProxyPoolID != "__none__" {
			h.Repo.RecordProxyFailure(connData.ProxyPoolID, fwdErr.Error())
		}
		if reservation, ok := ctx.Value(quotaReservationContextKey{}).(*quotaReservation); ok && !reservation.Settled {
			_ = h.Repo.FinalizeUserQuota(reservation.UserID, reservation.Tokens, 0)
			reservation.Settled = true
		}
		var ue *upstreamError
		statusCode := 0
		var errBodyStr string
		if errors.As(fwdErr, &ue) && ue != nil {
			statusCode = ue.StatusCode
			errBodyStr = string(ue.Body)
		} else if errors.Is(fwdErr, context.DeadlineExceeded) || strings.Contains(strings.ToLower(fwdErr.Error()), "deadline exceeded") || strings.Contains(strings.ToLower(fwdErr.Error()), "timeout") {
			statusCode = http.StatusGatewayTimeout
		} else if errors.Is(fwdErr, context.Canceled) || strings.Contains(strings.ToLower(fwdErr.Error()), "context canceled") {
			statusCode = 499
		} else if isRetryableConnectionError(fwdErr) {
			statusCode = http.StatusBadGateway
		} else {
			statusCode = http.StatusBadGateway
		}

		detailedErrMsg := fwdErr.Error()
		if ue != nil && len(ue.Body) > 0 {
			if msg := extractErrorText(ue.Body); msg != "" {
				detailedErrMsg = fmt.Sprintf("HTTP %d: %s", ue.StatusCode, msg)
			}
		}

		if projectProbeCached(connectionID) {
			log.Debug("fallback", "upstream skipped (cached no-project)", "provider", provider, "model", model, "conn", connectionID, "error", fwdErr)
		} else {
			log.Warn("fallback", "upstream failed", "provider", provider, "model", model, "conn", connectionID, "status", statusCode, "error", detailedErrMsg)
		}

		// Also record failed request in usagetracker so recent log reflects error immediately
		now := time.Now().UTC()
		auditMetadata := auditMetadataFromContext(ctx)
		reqID := fmt.Sprintf("%d-%s", now.UnixMilli(), model)
		if middleware.GetRequestIDFromContext(ctx) != "" {
			reqID = middleware.GetRequestIDFromContext(ctx)
		}
		usagetracker.GetTracker().PushRecent(usagetracker.RecentRequest{
			ID:               reqID,
			Timestamp:        now.Format(time.RFC3339),
			Model:            modelLabel,
			Provider:         providerLabel,
			Account:          accountLabel,
			Proxy:            proxyLabel,
			Strategy:         stratLabel,
			PromptTokens:     0,
			CompletionTokens: 0,
			DurationMs:       latencyMs,
			Latency:          fmt.Sprintf("%.2fs", float64(latencyMs)/1000.0),
			Status:           fmt.Sprintf("%d", statusCode),
			PublicModel:      publicModelFromContext(ctx),
			ErrorMessage:     detailedErrMsg,
			ClientIdentity:   auditMetadata.ClientIdentity,
			ClientIP:         auditMetadata.ClientIP,
			APIKeyID:         auditMetadata.APIKeyID,
		}, h.Repo)

		// Record in SQLite requestDetails
		reqData, _ := json.Marshal(map[string]any{
			"id": reqID, "provider": providerLabel, "providerId": provider, "model": modelLabel, "modelId": model,
			"connectionId": connectionID, "account": accountLabel,
			"proxy": proxyLabel, "strategy": stratLabel, "status": "error",
			"statusCode": statusCode,
			"timestamp":  now.Format("2006-01-02T15:04:05.000Z"),
			"client": map[string]string{
				"identity": auditMetadata.ClientIdentity,
				"ip":       auditMetadata.ClientIP,
				"apiKeyId": auditMetadata.APIKeyID,
			},
			"latency":      map[string]int64{"total": latencyMs},
			"error":        detailedErrMsg,
			"errorMessage": detailedErrMsg,
			"response":     map[string]any{"error": detailedErrMsg, "raw": errBodyStr},
		})
		_ = h.Repo.InsertRequestDetail(reqID, provider, model, connectionID, "error", string(reqData))
		userID, clientID := "", ""
		if key := middleware.GetAuthenticatedApiKeyFromContext(ctx); key != nil {
			if key.UserID != nil {
				userID = strings.TrimSpace(*key.UserID)
			}
			if key.ClientID != nil {
				clientID = strings.TrimSpace(*key.ClientID)
			}
		}
		clientstream.Get().Publish(clientStreamSubject(userID, clientID), clientstream.Event{
			ID: reqID + ":failed", Type: "request.failed", Timestamp: now.UTC().Format(time.RFC3339Nano),
			RequestID: reqID, Model: publicModelFromContext(ctx), Status: "failed", HTTPStatus: statusCode,
			DurationMs: latencyMs, ErrorCode: "upstream_request_failed",
		})
		auditlog.Get().Log(&auditlog.AuditEntry{
			ID:             reqID,
			Timestamp:      now.Format(time.RFC3339Nano),
			Endpoint:       endpoint,
			Provider:       provider,
			Model:          model,
			ConnectionID:   connectionID,
			APIKey:         apiKey,
			ClientAPIKey:   auditMetadata.ClientAPIKey,
			APIKeyID:       auditMetadata.APIKeyID,
			ClientIdentity: auditMetadata.ClientIdentity,
			ClientIP:       auditMetadata.ClientIP,
			Status:         "error",
			StatusCode:     statusCode,
			DurationMs:     latencyMs,
			ClientRequest: auditlog.HTTPPayload{
				Method: "POST",
				URL:    endpoint,
				Body:   string(body),
			},
			ProviderResponse: auditlog.HTTPPayload{
				Body: errBodyStr,
			},
			Error: fwdErr.Error(),
		})
	}
	return fwdErr
}

func (h *ChatHandler) reserveUserQuota(r *http.Request, body []byte) error {
	key := middleware.GetAuthenticatedApiKey(r)
	if key == nil || key.UserID == nil || h.Repo == nil {
		return nil
	}
	typeID := valueOrEmpty(key.AccountTypeID)
	typ, err := h.Repo.GetAccountType(typeID)
	if err != nil || typ == nil {
		return fmt.Errorf("account type lookup failed")
	}
	if typ.QuotaMode == "unlimited" || typ.QuotaTokens <= 0 {
		return nil
	}
	var raw map[string]any
	inputEstimate := int64(len(body) / 4)
	requestedOutput := int64(1024)
	if json.Unmarshal(body, &raw) == nil {
		for _, field := range []string{"max_tokens", "max_output_tokens"} {
			if value, ok := raw[field].(float64); ok && value > 0 {
				requestedOutput = int64(value)
				break
			}
		}
	}
	requested := inputEstimate + requestedOutput
	if requested < 16 {
		requested = 16
	}
	ok, err := h.Repo.ReserveUserQuota(*key.UserID, typ, requested)
	if err != nil {
		return fmt.Errorf("quota lookup failed: %w", err)
	}
	if !ok {
		return auth.ErrRateLimitExceeded
	}
	*r = *r.WithContext(context.WithValue(r.Context(), quotaReservationContextKey{}, &quotaReservation{UserID: *key.UserID, Tokens: requested}))
	return nil
}

// applyTokenSavers runs RTK compression and prompt injection on the request body.
// false from compress/inject means nothing changed (or unparseable) — keep original, not a failure.
func (h *ChatHandler) applyTokenSavers(body []byte) []byte {
	return h.applyTokenSaversWithFlags(body, h.TokenSaver.RTKEnabled(), h.TokenSaver.CavemanEnabled(), h.TokenSaver.CavemanLevel(), h.TokenSaver.PonytailEnabled(), h.TokenSaver.PonytailLevel())
}

// applyTokenSaversForContext applies account-type-capped user settings without
// mutating the process-wide admin defaults.
func (h *ChatHandler) applyTokenSaversForContext(ctx context.Context, body []byte) []byte {
	key := middleware.GetAuthenticatedApiKeyFromContext(ctx)
	if key == nil || key.UserID == nil || strings.TrimSpace(*key.UserID) == "" || h.Repo == nil {
		return h.applyTokenSavers(body)
	}
	typ, err := h.Repo.GetAccountType(valueOrEmpty(key.AccountTypeID))
	if err != nil || typ == nil {
		return body
	}
	settings := key.UserFeatures
	if settings == nil {
		return body
	}
	rtk := typ.AllowRTK && settings.RTKEnabled != nil && *settings.RTKEnabled
	caveman := typ.AllowCaveman && settings.CavemanEnabled != nil && *settings.CavemanEnabled
	ponytail := typ.AllowPonytail && settings.PonytailEnabled != nil && *settings.PonytailEnabled
	cavemanLevel, ponytailLevel := settings.CavemanLevel, settings.PonytailLevel
	if cavemanLevel == "" {
		cavemanLevel = "full"
	}
	if ponytailLevel == "" {
		ponytailLevel = "full"
	}
	return h.applyTokenSaversWithFlags(body, rtk, caveman, cavemanLevel, ponytail, ponytailLevel)
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func (h *ChatHandler) applyTokenSaversWithFlags(body []byte, rtk, caveman bool, cavemanLevel string, ponytail bool, ponytailLevel string) []byte {
	// Prompt-injection guard: tag (never block) flagged user content. Early
	// detection here means operators can see abuse before it reaches upstream.
	// Toggle via settings.injectionGuardEnabled (off bypasses the scan).
	// Prompt-injection guard: bypassed in pure passthrough router mode.
	if !translator.IsPromptPassthrough() && h.TokenSaver.InjectionGuardEnabled() {
		if inj := tokensaver.DetectInjection(body); inj.Flagged {
			log.Warn("guard", "prompt injection flagged", "reasons", inj.Reasons, "messageId", inj.MessageID)
		}
	}
	out := body
	if rtk {
		if next, did := tokensaver.CompressMessages(out); did {
			out = next
		}
	}
	if caveman {
		prompt := tokensaver.GetCavemanPrompt(cavemanLevel)
		if next, did := tokensaver.InjectSystemPrompt(out, prompt); did {
			out = next
		}
	}
	if ponytail {
		prompt := tokensaver.GetPonytailPrompt(ponytailLevel)
		if next, did := tokensaver.InjectSystemPrompt(out, prompt); did {
			out = next
		}
	}
	return out
}

// extractErrorText attempts to extract a human-readable error message from an upstream error JSON body.
// Checks common fields: error.message, error (string), message, detail, msg.
// Returns "" when the body isn't parseable or has no message field.
func extractErrorText(body []byte) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal(trimmed, &obj); err == nil {
		if errVal, ok := obj["error"]; ok {
			if errMap, ok := errVal.(map[string]any); ok {
				if msg, ok := errMap["message"].(string); ok && strings.TrimSpace(msg) != "" {
					return strings.TrimSpace(msg)
				}
			} else if errMsg, ok := errVal.(string); ok && strings.TrimSpace(errMsg) != "" {
				return strings.TrimSpace(errMsg)
			}
		}
		if msg, ok := obj["message"].(string); ok && strings.TrimSpace(msg) != "" {
			return strings.TrimSpace(msg)
		}
		if detail, ok := obj["detail"].(string); ok && strings.TrimSpace(detail) != "" {
			return strings.TrimSpace(detail)
		}
		if msg, ok := obj["msg"].(string); ok && strings.TrimSpace(msg) != "" {
			return strings.TrimSpace(msg)
		}
	}
	if len(trimmed) > 0 && len(trimmed) <= 300 && !bytes.HasPrefix(trimmed, []byte("<")) {
		return string(trimmed)
	}
	return ""
}

// extractRetryAfter extracts a retryAfter ISO timestamp from an upstream error JSON body.
// Checks common field names: retryAfter, retry_after, resetsAt, resets_at.
// Returns "" when not found or not parseable.
func extractRetryAfter(body []byte) string {
	var parsed struct {
		RetryAfter string `json:"retryAfter"`
		RetryAlt   string `json:"retry_after"`
		ResetsAt   string `json:"resetsAt"`
		ResetsAlt  string `json:"resets_at"`
		Error      struct {
			RetryAfter string `json:"retryAfter"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ""
	}
	if parsed.RetryAfter != "" {
		return parsed.RetryAfter
	}
	if parsed.RetryAlt != "" {
		return parsed.RetryAlt
	}
	if parsed.ResetsAt != "" {
		return parsed.ResetsAt
	}
	if parsed.ResetsAlt != "" {
		return parsed.ResetsAlt
	}
	if parsed.Error.RetryAfter != "" {
		return parsed.Error.RetryAfter
	}
	return ""
}

// formatRetryAfter formats an ISO timestamp into a human-readable "reset after Xm Ys" string.
// Returns "" when the timestamp is empty, unparseable, or in the past.
func formatRetryAfter(isoTimestamp string) string {
	if isoTimestamp == "" {
		return ""
	}
	parsed, err := time.Parse(time.RFC3339, isoTimestamp)
	if err != nil {
		return ""
	}
	diffMs := time.Until(parsed)
	if diffMs <= 0 {
		return "reset after 0s"
	}
	totalSec := int((diffMs + 999) / 1000) // ceil
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	var parts []string
	if h > 0 {
		parts = append(parts, fmt.Sprintf("%dh", h))
	}
	if m > 0 {
		parts = append(parts, fmt.Sprintf("%dm", m))
	}
	if s > 0 || len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("%ds", s))
	}
	return "reset after " + strings.Join(parts, " ")
}
