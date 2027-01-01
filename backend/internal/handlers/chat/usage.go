package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"zyrouter/backend/internal/log"

	"zyrouter/backend/internal/bansos"
	"zyrouter/backend/internal/constants"
	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/pricing"
	"zyrouter/backend/internal/translator"
	"zyrouter/backend/internal/usagetracker"
)

// LogUsage is the exported method to persist a usage record and update connection metadata.
func (h *ChatHandler) LogUsage(info *UsageLogInfo, usage *translator.OpenAIUsage, latencyMs int64, requestBody []byte, metrics *streamMetrics) {
	h.logUsage(info, usage, latencyMs, requestBody, metrics)
}

// logUsage persists a usage record and updates connection metadata.
func (h *ChatHandler) logUsage(info *UsageLogInfo, usage *translator.OpenAIUsage, latencyMs int64, requestBody []byte, metrics *streamMetrics) {
	if usage == nil {
		usage = &translator.OpenAIUsage{}
	}
	var ttftMs int64
	var respContent string
	if metrics != nil {
		ttftMs = metrics.TTFT
		respContent = metrics.ResponseBuf.String()
		if len(respContent) > constants.MaxResponseContentLen {
			respContent = respContent[:constants.MaxResponseContentLen] + "...[truncated]"
		}
	}

	status := info.Status
	if status == "" {
		status = "200"
	}

	// Fallback token estimation if upstream emitted zero tokens
	if usage.PromptTokens == 0 && len(requestBody) > 0 {
		usage.PromptTokens = CountValueChars(requestBody) / 4
		if usage.PromptTokens == 0 {
			usage.PromptTokens = 1
		}
	}
	estimated := usage.CompletionTokens == 0
	if estimated && len(respContent) > 0 {
		usage.CompletionTokens = CountValueChars(respContent) / 4
		if usage.CompletionTokens == 0 {
			usage.CompletionTokens = 1
		}
	}

	// The captured response is truncated, and an interrupted stream never sends
	// its final usage. The live count covers everything that was streamed.
	if metrics != nil && (status != "200" || estimated) {
		usage.CompletionTokens = max(usage.CompletionTokens, metrics.ResponseBuf.LiveTokensEmitted())
	}

	totalTokens := usage.PromptTokens + usage.CompletionTokens
	now := time.Now().UTC()
	if err := h.Repo.AddKeyUsage(info.APIKeyID, int64(totalTokens), now); err != nil {
		log.Error("usage", "update key counter failed", "error", err)
	}
	if info.BansosID != "" {
		bansos.Record(info.APIKeyID, info.PublicModel, int64(totalTokens), now)
		info.Visit.Answered(bansos.Answer{
			Model: info.PublicModel, OK: status == "200",
			Input: usage.PromptTokens, Output: usage.CompletionTokens, Cache: usage.GetCachedTokens(),
			FirstMs: ttftMs, TotalMs: latencyMs,
		})
	}
	reqID := fmt.Sprintf("%d-%s", now.UnixMilli(), info.Model)
	cost := pricing.EstimateCost(info.Model, usage.PromptTokens, usage.CompletionTokens)
	publicModel := info.PublicModel
	if publicModel == "" {
		publicModel = "unknown"
	}
	clientRequestID := info.RequestID
	if clientRequestID == "" {
		clientRequestID = reqID
	}

	accountLabel := h.displayAccountLabel(info.ConnectionID)
	proxyLabel := "Direct"
	stratLabel := "fallback"
	if info.ProxyPoolID != "" && info.ProxyPoolID != "__none__" {
		if pool, pErr := h.Repo.GetProxyPool(info.ProxyPoolID); pErr == nil && pool != nil {
			proxyLabel = pool.Name
			if pool.Type != "" {
				proxyLabel = fmt.Sprintf("%s (%s)", pool.Name, strings.ToUpper(pool.Type))
			}
		} else {
			proxyLabel = info.ProxyPoolID
		}
	}

	if info.ConnectionID != "" && h.Repo != nil {
		if c, err := h.Repo.GetProviderConnectionByID(info.ConnectionID); err == nil && c != nil {
			accountLabel = h.displayAccountLabel(info.ConnectionID)
			var cData map[string]any
			if proxyLabel == "Direct" && json.Unmarshal([]byte(c.Data), &cData) == nil {
				if poolID, ok := cData["proxyPoolId"].(string); ok && poolID != "" && poolID != "__none__" {
					if pool, pErr := h.Repo.GetProxyPool(poolID); pErr == nil && pool != nil {
						proxyLabel = pool.Name
						if pool.Type != "" {
							proxyLabel = fmt.Sprintf("%s (%s)", pool.Name, strings.ToUpper(pool.Type))
						}
					} else {
						proxyLabel = poolID
					}
				}
			}
		}
	}

	if strat, ok := h.getProviderStrategy(info.Provider); ok && strat.FallbackStrategy != nil && *strat.FallbackStrategy != "" {
		stratLabel = *strat.FallbackStrategy
		if stratLabel == "round-robin" && strat.StickyRoundRobinLimit > 1 {
			stratLabel = fmt.Sprintf("round-robin (sticky=%d)", strat.StickyRoundRobinLimit)
		}
	}

	metaBytes, _ := json.Marshal(map[string]any{
		"provider": info.Provider, "model": info.Model, "connectionId": info.ConnectionID,
		"publicModel": publicModel, "requestId": clientRequestID, "latencyMs": latencyMs,
		"clientIdentity": info.ClientIdentity, "clientUser": info.ClientUser, "clientIp": info.ClientIP, "clientSource": info.ClientSource, "apiKeyId": info.APIKeyID,
		"proxy": proxyLabel, "proxyPoolId": info.ProxyPoolID, "strategy": stratLabel, "account": accountLabel,
	})
	metaJSON := string(metaBytes)
	providerLabel := h.displayProviderLabel(info.Provider)
	modelLabel := h.displayModelLabel(info.Provider, info.Model)
	displayModel := modelLabel
	if publicModel != "" && publicModel != "unknown" {
		displayModel = publicModel
	}

	cachedTokens := usage.GetCachedTokens()
	cacheCreationTokens := usage.CacheCreationInputTokens

	log.Debug("router", "success", "provider", providerLabel, "providerId", info.Provider, "model", modelLabel, "modelId", info.Model, "conn", info.ConnectionID, "latency_ms", latencyMs, "in_tokens", usage.PromptTokens, "out_tokens", usage.CompletionTokens, "cached", cachedTokens, "cost", fmt.Sprintf("$%.4f", cost))
	tokensJSON := fmt.Sprintf(`{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d,"cached_tokens":%d,"cache_creation_input_tokens":%d}`, usage.PromptTokens, usage.CompletionTokens, totalTokens, cachedTokens, cacheCreationTokens)
	if err := h.Repo.InsertUsageHistory(info.Provider, info.Model, info.ConnectionID, usageKeyValue(info.APIKey), info.Endpoint, usage.PromptTokens, usage.CompletionTokens, cost, status, totalTokens, metaJSON, tokensJSON); err != nil {
		log.Error("usage", "insert failed", "error", err)
	}

	// A finished bansos request has no chat content to show, and the usage
	// history already has everything else.
	if info.BansosID == "" || status != "200" {
		reqMsgs := extractRequestMessages(requestBody)
		if info.BansosID != "" {
			reqMsgs, respContent = nil, ""
		}

		reqData, err := json.Marshal(map[string]any{
			"id": reqID, "provider": providerLabel, "providerId": info.Provider, "model": modelLabel, "modelId": info.Model,
			"connectionId": info.ConnectionID, "account": accountLabel,
			"proxy": proxyLabel, "strategy": stratLabel, "status": status, "error": info.ErrorMessage,
			"timestamp": now.Format("2006-01-02T15:04:05.000Z"),
			"client": map[string]string{
				"identity": info.ClientIdentity,
				"user":     info.ClientUser,
				"ip":       info.ClientIP,
				"source":   info.ClientSource,
				"apiKeyId": info.APIKeyID,
			},
			"latency": map[string]int64{"ttft": ttftMs, "total": latencyMs},
			"tokens": map[string]int{
				"prompt_tokens": usage.PromptTokens, "completion_tokens": usage.CompletionTokens,
				"cached_tokens": cachedTokens, "cache_creation_input_tokens": cacheCreationTokens,
				"reasoning_tokens": usage.ReasoningTokens(),
			},
			"request":  map[string]any{"messages": reqMsgs},
			"response": map[string]any{"content": respContent},
		})
		if err != nil {
			log.Error("usage", "marshal request detail failed", "error", err)
		} else if err := h.Repo.InsertRequestDetail(reqID, info.Provider, info.Model, info.ConnectionID, status, string(reqData)); err != nil {
			log.Error("usage", "insert request detail failed", "error", err)
		}
	}

	if usage.CompletionTokens > 0 && (metrics == nil || metrics.ResponseBuf.LiveTokensEmitted() == 0) {
		usagetracker.GetTracker().RecordLiveTokens(usage.CompletionTokens)
	}

	usagetracker.GetTracker().PushRecent(usagetracker.RecentRequest{
		ID:               clientRequestID,
		Timestamp:        now.Format(time.RFC3339),
		Model:            displayModel,
		Provider:         providerLabel,
		Account:          accountLabel,
		Proxy:            proxyLabel,
		Strategy:         stratLabel,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
		CachedTokens:     cachedTokens,
		Cost:             cost,
		DurationMs:       latencyMs,
		Latency:          fmt.Sprintf("%.2fs", float64(latencyMs)/1000.0),
		Status:           status,
		ErrorMessage:     info.ErrorMessage,
		PublicModel:      publicModel,
		ClientIdentity:   info.ClientIdentity,
		ClientUser:       info.ClientUser,
		ClientIP:         info.ClientIP,
		ClientSource:     info.ClientSource,
		APIKeyID:         info.APIKeyID,
	}, h.Repo)
}

// newUsageLogInfo describes a forwarded request for logUsage.
func newUsageLogInfo(ctx context.Context, provider, model, connectionID, proxyPoolID, upstreamKey, endpoint string) *UsageLogInfo {
	audit := auditMetadataFromContext(ctx)
	return &UsageLogInfo{
		Provider:       provider,
		Model:          model,
		ConnectionID:   connectionID,
		ProxyPoolID:    proxyPoolID,
		APIKey:         upstreamKey,
		Endpoint:       endpoint,
		PublicModel:    publicModelFromContext(ctx),
		RequestID:      middleware.GetRequestIDFromContext(ctx),
		ClientAPIKey:   audit.ClientAPIKey,
		APIKeyID:       audit.APIKeyID,
		ClientIdentity: audit.ClientIdentity,
		ClientUser:     audit.ClientUser,
		ClientIP:       audit.ClientIP,
		ClientSource:   audit.ClientSource,
		BansosID:       audit.BansosID,
		Visit:          bansos.VisitFrom(ctx),
	}
}

// extractRequestMessages extracts truncated messages from the request body for logging.
func extractRequestMessages(body []byte) []map[string]string {
	var req translator.OpenAIRequest
	if err := json.Unmarshal(body, &req); err != nil || len(req.Messages) == 0 {
		return nil
	}
	msgs := make([]map[string]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		content := extractContent(m.Content)
		if len(content) > constants.MaxMessageContentLen {
			content = content[:constants.MaxMessageContentLen] + "..."
		}
		msgs = append(msgs, map[string]string{"role": m.Role, "content": content})
	}
	if len(msgs) > constants.MaxLoggedMessages {
		msgs = msgs[len(msgs)-constants.MaxLoggedMessages:]
	}
	return msgs
}

// extractContent handles content that is either a string or array of content blocks.
func extractContent(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, block := range v {
			if m, ok := block.(map[string]any); ok {
				if text, ok := m["text"].(string); ok {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, " ")
	default:
		return fmt.Sprintf("%v", content)
	}
}

// maskAPIKey returns a masked version of an API key for storage.
func maskAPIKey(key string) string {
	if len(key) <= 8 {
		return "***"
	}
	return key[:4] + "***" + key[len(key)-4:]
}

// usageKeyValue keeps a stable, non-secret identifier for new Zyrouter keys.
// Legacy keys retain the historical mask format for compatibility.
func usageKeyValue(key string) string {
	if strings.HasPrefix(key, "zy_") && len(key) > 12 {
		return key[:12]
	}
	return maskAPIKey(key)
}
