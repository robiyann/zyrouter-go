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

	"zyrouter/backend/internal/auth"
	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/providers"
	internalproxy "zyrouter/backend/internal/proxy"
	"zyrouter/backend/internal/proxy/executor"
	"zyrouter/backend/internal/tokensaver"
	"zyrouter/backend/internal/tracing"
	"zyrouter/backend/internal/translator"
	"zyrouter/backend/internal/usagetracker"
)

const maxFallbackAttempts = 10

// handleAccountFallback forwards a request with automatic account fallback.
// When every usable account is at its concurrency limit it waits briefly for a
// free slot before giving up with errAccountsBusy.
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
	deadline := time.NewTimer(accountQueueWait)
	defer deadline.Stop()
	for {
		freed := h.slots.changed()
		err := h.tryAccounts(ctx, w, provider, model, pinnedConnectionID, body, isStream, translateResponse, endpoint)
		if !errors.Is(err, errAccountsBusy) {
			return err
		}
		select {
		case <-freed:
		case <-deadline.C:
			return errAccountsBusy
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// tryAccounts makes one pass over the provider's accounts.
func (h *ChatHandler) tryAccounts(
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

	orderedConns, noAuthConn, noAuthData, selErr := h.selectOrderedConnections(provider, nil, model)
	if selErr != nil || (len(orderedConns) == 0 && noAuthConn == nil) {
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
					// tryForwardWithConnection already records relay health using
					// relayCountsAsFailure; recording again here quarantined a healthy
					// relay after three provider 429s.
					log.Warn("fallback", "no-auth proxy failed, retrying next proxy", "provider", provider, "model", model, "status", ue.StatusCode, "attempt", attempt+1)
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(100 * time.Millisecond):
					}
					continue
				}
				return lastNoAuthErr
			}
			if lastNoAuthErr != nil {
				return lastNoAuthErr
			}
			defaultKey := cfg.DefaultAPIKey
			if defaultKey == "" {
				defaultKey = "public"
			}
			return h.tryForwardWithConnection(ctx, w, provider, model, "default", &ConnectionData{APIKey: defaultKey}, body, isStream, translateResponse, endpoint)
		}
		if selErr != nil {
			return selErr
		}
		return fmt.Errorf("no active connections for provider: %s", provider)
	}
	if noAuthConn != nil && len(orderedConns) == 0 {
		// Virtual no-auth connection with multi-proxy retry support
		var lastNoAuthErr error
		for attempt := 0; attempt < 8; attempt++ {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			connObj, connData := noAuthConn, noAuthData
			if attempt > 0 {
				var gErr error
				connObj, connData, gErr = h.getBestConnection(provider, "", nil, model)
				if gErr != nil || connObj == nil || connData == nil {
					break
				}
			}
			lastNoAuthErr = h.tryForwardWithConnection(ctx, w, provider, model, connObj.ID, connData, body, isStream, translateResponse, endpoint)
			if lastNoAuthErr == nil {
				return nil
			}
			var ue *upstreamError
			if errors.As(lastNoAuthErr, &ue) && ue != nil && (ue.StatusCode == 403 || ue.StatusCode == 429 || ue.StatusCode >= 500) {
				// tryForwardWithConnection already records relay health using
				// relayCountsAsFailure; recording again here quarantined a healthy
				// relay after three provider 429s.
				log.Warn("fallback", "no-auth proxy failed, retrying next proxy", "provider", provider, "model", model, "status", ue.StatusCode, "attempt", attempt+1)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(100 * time.Millisecond):
				}
				continue
			}
			return lastNoAuthErr
		}
		return lastNoAuthErr
	}

	var excludeIDs []string
	var lastErr error
	attempts := 0
	busy := false
	var consecutive429Count int
	var first429ConnID string

	for _, c := range orderedConns {
		if ctxErr := ctx.Err(); ctxErr != nil {
			// The caller is already gone. Retrying here only burns other
			// accounts and incorrectly changes their cooldown state.
			return ctxErr
		}
		if attempts >= maxFallbackAttempts {
			busy = false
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
		connData, err := h.parseConnectionData(provider, c)
		if err != nil || connObj == nil {
			continue
		}
		attempts++
		upstreamKey := extractAPIKey(connData)
		if upstreamKey == "" {
			providerCfg, pErr := h.getProviderConfig(provider, connData)
			if pErr != nil || providerCfg.DefaultAPIKey == "" {
				continue
			}
		}
		log.Debug("fallback", "trying connection", "provider", providerLabel, "providerId", provider, "model", modelLabel, "modelId", model, "account", c.Name, "email", c.Email, "priority", c.Priority)
		if err := h.tryForwardWithConnection(ctx, w, provider, model, c.ID, connData, body, isStream, translateResponse, endpoint); err == nil {
			return nil
		} else if errors.Is(err, errAccountsBusy) {
			busy = true
			attempts--
			continue
		} else {
			lastErr = err
		}
		if cw, ok := w.(*committedResponseWriter); ok && cw.IsCommitted() {
			return lastErr
		}
		if errors.Is(lastErr, context.Canceled) || ctx.Err() != nil {
			return lastErr
		}
		var ue *upstreamError
		transportFailure := isRetryableConnectionError(lastErr)
		if (errors.As(lastErr, &ue) && ue != nil && h.isAccountError(provider, ue)) || transportFailure {
			// Extract error text from upstream body for classification
			statusCode := http.StatusBadGateway
			errorText := ""
			if ue != nil {
				statusCode = ue.StatusCode
				errorText = extractErrorText(ue.Body)
			}

			// Get current backoff level from this connection
			currentBackoffLevel := h.Repo.GetConnectionBackoffLevel(connObj.ID)
			// Classify error using per-provider rules first, then global rules
			customRules := h.effectiveProviderErrorRules(provider)
			classification := providers.ClassifyErrorWithRules(statusCode, errorText, currentBackoffLevel, customRules)

			// Circuit breaker: detect consecutive 429 errors across accounts for the same request,
			// unless a specific short concurrency/rate-limit rule matched (e.g. FreePi 1-request-at-a-time).
			isShortKnownRule := classification.MatchedRuleID != "" && classification.Action == providers.ActionCooldown && classification.CooldownMs <= 5000
			// A text rule names this exact error, so it is not an unexplained prompt rejection.
			isNamedByRule := classification.MatchedText && classification.Action != providers.ActionBackoff
			if statusCode == http.StatusTooManyRequests && !isShortKnownRule && !isNamedByRule {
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
					return lastErr
				}
			} else if statusCode != http.StatusTooManyRequests {
				consecutive429Count = 0
			}

			cooldownSec := int((classification.CooldownMs + 999) / 1000) // ceil to seconds
			switch classification.Action {
			case providers.ActionDelete:
				if delErr := h.Repo.DeleteProviderConnection(connObj.ID); delErr != nil {
					log.Warn("fallback", "failed to auto-delete connection on error rule", "connection", connObj.ID, "error", delErr)
					h.Repo.LockConnectionModel(connObj.ID, model, 120, classification.NewBackoffLevel)
				} else {
					log.Warn("fallback", "account auto-deleted by error rule", "failed_account", c.Name, "email", c.Email, "provider", providerLabel, "status", statusCode, "rule", classification.MatchedRuleID)
				}
			case providers.ActionDisable:
				if disErr := h.Repo.DisableProviderConnection(connObj.ID); disErr != nil {
					log.Warn("fallback", "failed to disable connection on error rule", "connection", connObj.ID, "error", disErr)
					h.Repo.LockConnectionModel(connObj.ID, model, 120, classification.NewBackoffLevel)
				} else {
					log.Warn("fallback", "account disabled by error rule", "failed_account", c.Name, "email", c.Email, "provider", providerLabel, "status", statusCode, "rule", classification.MatchedRuleID)
				}
			case providers.ActionIgnore:
				log.Warn("fallback", "account error ignored by rule, cycling to next connection", "failed_account", c.Name, "provider", providerLabel, "status", statusCode, "rule", classification.MatchedRuleID)
			default:
				h.Repo.LockConnectionModel(connObj.ID, model, cooldownSec, classification.NewBackoffLevel)
				log.Warn("fallback", "account failed, cycling to next connection", "failed_account", c.Name, "email", c.Email, "provider", providerLabel, "providerId", provider, "model", modelLabel, "modelId", model, "status", statusCode, "transport", transportFailure, "cooldown_s", cooldownSec, "rule", classification.MatchedRuleID)
			}
			excludeIDs = append(excludeIDs, c.ID)
			continue
		}
		return lastErr
	}
	if busy {
		return errAccountsBusy
	}
	if lastErr != nil {
		return lastErr
	}
	return fmt.Errorf("no available connections for provider: %s", provider)
}

// isAccountError reports whether an error is handled on the account and moves on
// to the next one. A provider's own error rule can cover any status.
func (h *ChatHandler) isAccountError(provider string, ue *upstreamError) bool {
	return providers.RetryableStatusCodes[ue.StatusCode] ||
		providers.ClassifyErrorWithRules(ue.StatusCode, extractErrorText(ue.Body), 0, h.effectiveProviderErrorRules(provider)).MatchedRule
}

func (h *ChatHandler) effectiveProviderErrorRules(provider string) []providers.ProviderErrorRule {
	canonical := providers.ResolveAlias(provider)
	if h != nil && h.Repo != nil {
		if settings, err := h.Repo.GetSettings(); err == nil && settings != nil && settings.ProviderErrorRules != nil {
			if rules, ok := settings.ProviderErrorRules[canonical]; ok {
				return rules
			}
		}
	}
	return providers.DefaultProviderErrorRules(canonical)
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
		// The client set no limit, so the provider rejected a missing limit or
		// the high default an executor added.
		if request["max_tokens"] == nil && request["max_completion_tokens"] == nil {
			request["max_tokens"] = 8192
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
	if !h.slots.tryAcquire(connectionID, h.accountConcurrencyLimit(provider)) {
		return errAccountsBusy
	}
	defer h.slots.release(connectionID)
	ctx = translator.WithUsageCapture(ctx)
	if strat, ok := h.getProviderStrategy(provider); ok && strat.GzipRequests != nil {
		ctx = internalproxy.WithGzipAllowed(ctx, *strat.GzipRequests)
	}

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

	pipedBody := h.applyTokenSaversForContextWithFormat(ctx, body, detectTokenSaverFormat(provider, endpoint, body))
	start := time.Now()
	metrics := &streamMetrics{}
	if isStream {
		metrics.ResponseBuf.OnOutputTokens = usagetracker.GetTracker().RecordLiveTokens
	}
	var fwdErr error

	usagetracker.GetTracker().TrackPending(modelLabel, providerLabel, connectionID, true, false)
	defer func() {
		hasErr := fwdErr != nil
		usagetracker.GetTracker().TrackPending(modelLabel, providerLabel, connectionID, false, hasErr)
	}()
	httpClient := h.getClientForConnection(connData)
	var connPSD map[string]any
	if connData != nil {
		connPSD = connData.ProviderSpecificData
	}
	pubModel := publicModelFromContext(ctx)
	if pubModel == "" || pubModel == "unknown" {
		pubModel = model
	} else {
		public := newPublicResponseWriter(w, pubModel)
		defer public.finish()
		w = public
	}

	buildExecReq := func(key string, nextBody []byte) *executor.Request {
		return &executor.Request{
			Ctx:           ctx,
			Client:        httpClient,
			Config:        providerCfg,
			APIKey:        key,
			Body:          nextBody,
			IsStream:      isStream,
			ClaudeClient:  endpoint == "/v1/v1/messages" || endpoint == "/v1/messages",
			TranslateResp: translateResponse,
			ConnectionID:  connectionID,
			ConnData:      connPSD,
			ModelName:     model,
			PublicModel:   pubModel,
			ResponseBuf:   &metrics.ResponseBuf,
			StartTime:     start,
			TTFT:          &metrics.TTFT,
		}
	}

	forward := func(nextBody []byte) error {
		if exec := executor.Get(provider); exec != nil {
			return exec(w, buildExecReq(apiKey, nextBody))
		}
		if providerCfg.IsGeminiNative() {
			return h.forwardGeminiNativeRequest(ctx, w, provider, providerCfg, apiKey, connectionID, nextBody, isStream, translateResponse, httpClient, metrics)
		}
		return h.forwardRequest(ctx, w, providerCfg, apiKey, nextBody, isStream, translateResponse, metrics)
	}
	pipedBody, _ = dropParams(pipedBody, h.knownRejectedParams(provider, model))
	fwdErr = forward(pipedBody)
	var rejected []string
	for parameterRetry := 0; parameterRetry < 3; parameterRetry++ {
		names, explicit := namedRejectedParams(fwdErr)
		retryBody, dropped := dropParams(pipedBody, names)
		if len(dropped) == 0 {
			var ok bool
			if retryBody, ok = retryUnsupportedParameters(fwdErr, pipedBody); !ok {
				break
			}
		} else if explicit {
			rejected = append(rejected, dropped...)
		}
		log.Info("router", "retrying after provider rejected unsupported parameters", "provider", provider, "model", model, "attempt", parameterRetry+1, "dropped", strings.Join(dropped, ","))
		pipedBody = retryBody
		fwdErr = forward(pipedBody)
	}
	if fwdErr == nil {
		h.rememberRejectedParams(provider, model, rejected)
	}

	var ue *upstreamError
	if errors.As(fwdErr, &ue) && ue != nil && ue.StatusCode == http.StatusUnauthorized && connectionID != "" {
		refreshedKey, _, rErr := h.forceRefreshOAuthToken(connectionID)
		if rErr == nil && refreshedKey != "" && refreshedKey != apiKey {
			log.Info("fallback", "reactive 401 token refresh success, retrying request", "conn", connectionID)
			apiKey = refreshedKey
			fwdErr = forward(pipedBody)
		}
	}

	latencyMs := time.Since(start).Milliseconds()

	// If the stream already emitted a completion sentinel ([DONE] or message_stop),
	// any trailing read error or context cancellation caused by the client closing
	// the connection after receiving the final chunk must not mark the request as failed.
	if fwdErr != nil && isStream && metrics != nil {
		if metrics.ResponseBuf.SawTerminalSentinel() {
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

	var proxyPoolID string
	if connData != nil {
		proxyPoolID = connData.ProxyPoolID
	}
	if fwdErr == nil {
		if proxyPoolID != "" && proxyPoolID != "__none__" {
			h.Repo.RecordProxySuccess(proxyPoolID)
		}
		if unlockErr := h.Repo.UnlockConnectionModel(connectionID, model); unlockErr != nil {
			log.Warn("fallback", "unlock failed", "provider", provider, "model", model, "error", unlockErr)
		}
		usage := translator.GetAndClearUsage(ctx)
		if usage == nil {
			usage = &translator.OpenAIUsage{}
		}
		logInfo := newUsageLogInfo(ctx, provider, model, connectionID, proxyPoolID, apiKey, endpoint)
		h.logUsage(logInfo, usage, latencyMs, body, metrics)
	} else {
		clientCanceled := errors.Is(fwdErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)
		if !clientCanceled && proxyPoolID != "" && proxyPoolID != "__none__" && relayCountsAsFailure(fwdErr) {
			h.Repo.RecordProxyFailure(proxyPoolID, fwdErr.Error())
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
		if auditMetadataFromContext(ctx).BansosID != "" {
			// Upstream errors can quote the prompt.
			detailedErrMsg, errBodyStr = fmt.Sprintf("HTTP %d", statusCode), ""
		}

		if projectProbeCached(connectionID) {
			log.Debug("fallback", "upstream skipped (cached no-project)", "provider", provider, "model", model, "conn", connectionID, "error", fwdErr)
		} else {
			log.Warn("fallback", "upstream failed", "provider", provider, "model", model, "conn", connectionID, "status", statusCode, "error", detailedErrMsg)
		}

		// Output that already reached the client used tokens, so it counts even
		// though the stream did not finish.
		if isStream && metrics.ResponseBuf.LiveTokensEmitted() > 0 {
			usage := translator.GetAndClearUsage(ctx)
			logInfo := newUsageLogInfo(ctx, provider, model, connectionID, proxyPoolID, apiKey, endpoint)
			logInfo.Status, logInfo.ErrorMessage = fmt.Sprintf("%d", statusCode), detailedErrMsg
			if clientCanceled {
				logInfo.Status, logInfo.ErrorMessage = "499", "client closed the stream"
			}
			h.logUsage(logInfo, usage, latencyMs, body, metrics)
			return fwdErr
		}

		// Also record failed request in usagetracker so recent log reflects error immediately
		now := time.Now().UTC()
		auditMetadata := auditMetadataFromContext(ctx)
		baseReqID := fmt.Sprintf("%d-%s", now.UnixMilli(), model)
		if ctxReqID := middleware.GetRequestIDFromContext(ctx); ctxReqID != "" {
			baseReqID = ctxReqID
		}
		reqID := fmt.Sprintf("%s-err-%d", baseReqID, now.UnixNano())
		pubModel := publicModelFromContext(ctx)
		errDisplayModel := modelLabel
		if pubModel != "" && pubModel != "unknown" {
			errDisplayModel = pubModel
		}
		usagetracker.GetTracker().PushRecent(usagetracker.RecentRequest{
			ID:               reqID,
			Timestamp:        now.Format(time.RFC3339),
			Model:            errDisplayModel,
			Provider:         providerLabel,
			Account:          accountLabel,
			Proxy:            proxyLabel,
			Strategy:         stratLabel,
			PromptTokens:     0,
			CompletionTokens: 0,
			DurationMs:       latencyMs,
			Latency:          fmt.Sprintf("%.2fs", float64(latencyMs)/1000.0),
			Status:           fmt.Sprintf("%d", statusCode),
			PublicModel:      pubModel,
			ErrorMessage:     detailedErrMsg,
			ClientIdentity:   auditMetadata.ClientIdentity,
			ClientUser:       auditMetadata.ClientUser,
			ClientIP:         auditMetadata.ClientIP,
			ClientSource:     auditMetadata.ClientSource,
			APIKeyID:         auditMetadata.APIKeyID,
		}, h.Repo)

		// Record in SQLite requestDetails
		reqData, _ := json.Marshal(map[string]any{
			"id": reqID, "provider": providerLabel, "providerId": provider, "model": modelLabel, "modelId": model,
			"publicModel":  pubModel,
			"connectionId": connectionID, "account": accountLabel,
			"proxy": proxyLabel, "strategy": stratLabel, "status": "error",
			"statusCode": statusCode,
			"timestamp":  now.Format("2006-01-02T15:04:05.000Z"),
			"client": map[string]string{
				"identity": auditMetadata.ClientIdentity,
				"user":     auditMetadata.ClientUser,
				"ip":       auditMetadata.ClientIP,
				"source":   auditMetadata.ClientSource,
				"apiKeyId": auditMetadata.APIKeyID,
			},
			"latency":      map[string]int64{"total": latencyMs},
			"error":        detailedErrMsg,
			"errorMessage": detailedErrMsg,
			"response":     map[string]any{"error": detailedErrMsg, "raw": errBodyStr},
		})
		_ = h.Repo.InsertRequestDetail(reqID, provider, model, connectionID, "error", string(reqData))
	}
	return fwdErr
}

func detectTokenSaverFormat(provider, endpoint string, body []byte) string {
	if endpoint == "/v1/messages" && (provider == "claude" || provider == "anthropic") {
		return "claude"
	}
	// If a caller already supplied a native Gemini body (contents[] without messages[]),
	// preserve Gemini systemInstruction instead of wrapping an OpenAI messages[] array.
	if (provider == "gemini" || provider == "antigravity") && bytes.Contains(body, []byte(`"contents"`)) && !bytes.Contains(body, []byte(`"messages"`)) {
		return "gemini"
	}
	return ""
}

// applyTokenSaversForContext applies account-type token-saver caps without
// mutating process-wide admin defaults.
func (h *ChatHandler) applyTokenSavers(body []byte) []byte {
	return h.applyTokenSaversWithFormat(body, "")
}

func (h *ChatHandler) applyTokenSaversWithFormat(body []byte, format string) []byte {
	if h.TokenSaver == nil {
		return body
	}
	return h.applyTokenSaversWithFlags(
		body,
		format,
		h.TokenSaver.RTKEnabled(),
		h.TokenSaver.CavemanEnabled(),
		h.TokenSaver.CavemanLevel(),
		h.TokenSaver.PonytailEnabled(),
		h.TokenSaver.PonytailLevel(),
	)
}

func (h *ChatHandler) applyTokenSaversForContext(ctx context.Context, body []byte) []byte {
	return h.applyTokenSaversForContextWithFormat(ctx, body, "")
}

func (h *ChatHandler) applyTokenSaversForContextWithFormat(ctx context.Context, body []byte, format string) []byte {
	if h.TokenSaver == nil {
		return body
	}
	key := middleware.GetAuthenticatedApiKeyFromContext(ctx)
	if key == nil || key.AccountTypeID == nil || strings.TrimSpace(*key.AccountTypeID) == "" || *key.AccountTypeID == "administrator" || h.Repo == nil {
		return h.applyTokenSaversWithFormat(body, format)
	}
	typ, err := h.Repo.GetAccountType(strings.TrimSpace(*key.AccountTypeID))
	if err != nil || typ == nil {
		return body
	}
	return h.applyTokenSaversWithFlags(
		body,
		format,
		h.TokenSaver.RTKEnabled() && typ.AllowRTK,
		h.TokenSaver.CavemanEnabled() && typ.AllowCaveman,
		h.TokenSaver.CavemanLevel(),
		h.TokenSaver.PonytailEnabled() && typ.AllowPonytail,
		h.TokenSaver.PonytailLevel(),
	)
}

func (h *ChatHandler) applyTokenSaversWithFlags(body []byte, format string, rtk, caveman bool, cavemanLevel string, ponytail bool, ponytailLevel string) []byte {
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
		if next, did := tokensaver.InjectSystemPromptForFormat(out, format, prompt); did {
			out = next
		}
	}
	if ponytail {
		prompt := tokensaver.GetPonytailPrompt(ponytailLevel)
		if next, did := tokensaver.InjectSystemPromptForFormat(out, format, prompt); did {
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

// relayCountsAsFailure reports whether an upstream error says something about
// the relay itself. A 4xx answered by the provider (such as 429 for a key's
// limit) is the provider's answer, passed through the relay, so it does not
// quarantine the relay. A 403 can mean the relay's address is blocked, so it
// still counts.
func relayCountsAsFailure(err error) bool {
	var ue *upstreamError
	if errors.As(err, &ue) && ue != nil {
		return ue.StatusCode >= 500 || ue.StatusCode == http.StatusForbidden
	}
	return true
}
