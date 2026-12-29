package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlers/chat"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/models"
	"zyrouter/backend/internal/providers"
)

type healthCheckRequest struct {
	ConnectionIDs []string `json:"connectionIds,omitempty"`
	// With all set, one page of the matching accounts is checked.
	connectionSelection
	Limit   int `json:"limit,omitempty"`
	Offset  int `json:"offset,omitempty"`
	Probes  int `json:"probes,omitempty"`
	DelayMs int `json:"delayMs,omitempty"`
}

type connectionHealthResult struct {
	ConnectionID    string `json:"connectionId"`
	Name            string `json:"name"`
	Email           string `json:"email,omitempty"`
	Provider        string `json:"provider"`
	Status          string `json:"status"` // "healthy", "rate_limited", "unhealthy", "skipped"
	HTTPStatus      int    `json:"httpStatus,omitempty"`
	LatencyMs       int64  `json:"latencyMs"`
	ProbesRun       int    `json:"probesRun"`
	Message         string `json:"message"`
	RecommendDelete bool   `json:"recommendDelete"`
	ViaProxy        bool   `json:"viaProxy"`
}

// HandleGetProviderErrorRules returns the effective error rules for a provider.
// GET /api/providers/{id}/error-rules
func (h *AdminHandler) HandleGetProviderErrorRules(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(chi.URLParam(r, "id"))
	if rawID == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "provider id is required")
		return
	}
	canonical := providers.ResolveAlias(rawID)
	defaults := providers.DefaultProviderErrorRules(canonical)

	var rules []providers.ProviderErrorRule
	isCustom := false
	if settings, err := h.repo.GetSettings(); err == nil && settings != nil && settings.ProviderErrorRules != nil {
		if custom, ok := settings.ProviderErrorRules[canonical]; ok {
			rules = custom
			isCustom = true
		}
	}
	if !isCustom {
		rules = defaults
	}
	if rules == nil {
		rules = []providers.ProviderErrorRule{}
	}
	if defaults == nil {
		defaults = []providers.ProviderErrorRule{}
	}

	type recentError struct {
		db.ProviderErrorGroup
		Action string `json:"action"` // what the router does now; "none" passes it to the client
	}
	recent := []recentError{}
	groups, err := h.repo.RecentProviderErrors(canonical)
	if err != nil {
		log.Warn("admin", "recent provider errors unavailable", "provider", canonical, "error", err)
	}
	for _, g := range groups {
		action := "none"
		if cls := providers.ClassifyErrorWithRules(g.Status, g.Text, 0, rules); cls.MatchedRule || providers.RetryableStatusCodes[g.Status] {
			action = cls.Action
		}
		recent = append(recent, recentError{g, action})
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"recentErrors": recent,
		"provider":     canonical,
		"isCustom":     isCustom,
		"rules":        rules,
		"defaults":     defaults,
		"actions":      []string{providers.ActionCooldown, providers.ActionBackoff, providers.ActionDisable, providers.ActionDelete, providers.ActionIgnore},
	})
}

// HandleUpdateProviderErrorRules saves or resets error rules for a provider.
// PUT /api/providers/{id}/error-rules
func (h *AdminHandler) HandleUpdateProviderErrorRules(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(chi.URLParam(r, "id"))
	if rawID == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "provider id is required")
		return
	}
	canonical := providers.ResolveAlias(rawID)

	var body struct {
		Rules []providers.ProviderErrorRule `json:"rules"`
		Reset bool                          `json:"reset"`
	}
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	settings, err := h.repo.GetSettings()
	if err != nil || settings == nil {
		settings = db.DefaultSettings()
	}
	if settings.ProviderErrorRules == nil {
		settings.ProviderErrorRules = make(map[string][]providers.ProviderErrorRule)
	}

	if body.Reset {
		delete(settings.ProviderErrorRules, canonical)
		if err := h.repo.UpdateSettingsData(settings); err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		defaults := providers.DefaultProviderErrorRules(canonical)
		if defaults == nil {
			defaults = []providers.ProviderErrorRule{}
		}
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"provider": canonical,
			"isCustom": false,
			"rules":    defaults,
		})
		return
	}

	validActions := map[string]bool{
		providers.ActionCooldown: true,
		providers.ActionBackoff:  true,
		providers.ActionDisable:  true,
		providers.ActionDelete:   true,
		providers.ActionIgnore:   true,
	}

	cleaned := make([]providers.ProviderErrorRule, 0, len(body.Rules))
	for _, rule := range body.Rules {
		action := strings.ToLower(strings.TrimSpace(rule.Action))
		if !validActions[action] {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid action %q", rule.Action))
			return
		}
		if strings.TrimSpace(rule.Text) == "" && rule.Status == 0 {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "each rule must specify a status code or text pattern")
			return
		}
		id := strings.TrimSpace(rule.ID)
		if id == "" {
			id = "rule-" + uuid.NewString()[:8]
		}
		cdSec := rule.CooldownSec
		if action == providers.ActionCooldown && cdSec <= 0 {
			cdSec = 5
		}
		cleaned = append(cleaned, providers.ProviderErrorRule{
			ID:          id,
			Provider:    canonical,
			Text:        strings.TrimSpace(rule.Text),
			Status:      rule.Status,
			Action:      action,
			CooldownSec: cdSec,
			Description: strings.TrimSpace(rule.Description),
			Enabled:     rule.Enabled,
		})
	}

	settings.ProviderErrorRules[canonical] = cleaned
	if err := h.repo.UpdateSettingsData(settings); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"provider": canonical,
		"isCustom": true,
		"rules":    cleaned,
	})
}

// HandleBulkDeleteProviderConnections removes selected connections belonging to a provider.
// POST /api/providers/{id}/connections/bulk-delete
func (h *AdminHandler) HandleBulkDeleteProviderConnections(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(chi.URLParam(r, "id"))
	if rawID == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "provider id is required")
		return
	}
	canonical := providers.ResolveAlias(rawID)

	var body struct {
		ConnectionIDs []string `json:"connectionIds"`
	}
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if len(body.ConnectionIDs) == 0 {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "connectionIds is required")
		return
	}

	deleted, err := h.repo.DeleteConnections(db.ConnectionFilter{Provider: canonical, IDs: body.ConnectionIDs})
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"provider": canonical,
		"deleted":  deleted,
	})
}

// HandleHealthCheckProviderConnections performs a safe, multi-probe manual health check
// on one or more connections of a provider using each connection's own proxy & authentic headers.
// It never auto-deletes accounts; instead it flags confirmed unhealthy keys with recommendDelete.
// POST /api/providers/{id}/health-check
func (h *AdminHandler) HandleHealthCheckProviderConnections(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(chi.URLParam(r, "id"))
	if rawID == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "provider id is required")
		return
	}
	canonical := providers.ResolveAlias(rawID)

	var req healthCheckRequest
	if !providers.IsProviderEnabled(canonical) {
		handlerutil.WriteJSONError(w, http.StatusForbidden, "provider is disabled by ENABLED_PROVIDERS")
		return
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}

	probes := req.Probes
	if probes < 2 {
		probes = 2 // Always confirm with at least 2 probes before flagging unhealthy
	}
	if probes > 3 {
		probes = 3
	}
	delayMs := req.DelayMs
	if delayMs < 200 {
		delayMs = 700
	}
	if delayMs > 3000 {
		delayMs = 3000
	}

	filter := db.ConnectionFilter{Provider: canonical}
	limit := 0
	if req.All {
		filter, _ = req.filter(canonical, h.accountNameBase(canonical))
		limit = max(req.Limit, 0)
	} else if len(req.ConnectionIDs) > 0 {
		filter.IDs = req.ConnectionIDs
	}
	targets, err := h.repo.ListConnections(filter, limit, max(req.Offset, 0))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	chatH := chat.NewChatHandler(h.repo, nil)
	strategyProxyPoolID := ""
	if settings, sErr := h.repo.GetSettings(); sErr == nil && settings != nil && settings.ProviderStrategies != nil {
		if strat, ok := settings.ProviderStrategies[canonical]; ok {
			strategyProxyPoolID = strat.ProxyPoolID
		}
	}
	nodeBaseURL := ""
	if _, nodeData, nErr := h.repo.GetProviderNodeByID(canonical); nErr == nil && nodeData != nil {
		nodeBaseURL = strings.TrimRight(strings.TrimSpace(nodeData.BaseURL), "/")
	}

	results := make([]connectionHealthResult, len(targets))
	sem := make(chan struct{}, 4) // bounded concurrency across separate accounts
	var wg sync.WaitGroup

	for i, conn := range targets {
		wg.Add(1)
		go func(idx int, c *models.ProviderConnection) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			connData := &chat.ConnectionData{}
			if strings.TrimSpace(c.Data) != "" {
				_ = json.Unmarshal([]byte(c.Data), connData)
			}
			if strings.TrimSpace(connData.BaseURL) == "" && nodeBaseURL != "" {
				connData.BaseURL = nodeBaseURL
			}
			if connData.ProxyPoolID == "" && strategyProxyPoolID != "" {
				connData.ProxyPoolID = strategyProxyPoolID
			}
			viaProxy := connData.ProxyPoolID != "" || (connData.ConnectionProxyEnabled && connData.ConnectionProxyURL != "")
			client := chatH.GetClientForConnection(connData)
			cred := chat.ExtractAPIKey(connData)

			results[idx] = runMultiProbeHealthCheck(r.Context(), client, canonical, c, connData, cred, viaProxy, probes, time.Duration(delayMs)*time.Millisecond)
		}(i, conn)
	}
	wg.Wait()

	summary := map[string]int{
		"total":           len(results),
		"healthy":         0,
		"rateLimited":     0,
		"unhealthy":       0,
		"recommendDelete": 0,
	}
	for _, res := range results {
		switch res.Status {
		case "healthy":
			summary["healthy"]++
		case "rate_limited":
			summary["rateLimited"]++
		case "unhealthy":
			summary["unhealthy"]++
		}
		if res.RecommendDelete {
			summary["recommendDelete"]++
		}
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"provider": canonical,
		"probes":   probes,
		"summary":  summary,
		"results":  results,
	})
}

type singleProbeOutcome struct {
	ok         bool
	statusCode int
	message    string
	latencyMs  int64
}

func runMultiProbeHealthCheck(
	ctx context.Context,
	client *http.Client,
	provider string,
	conn *models.ProviderConnection,
	connData *chat.ConnectionData,
	cred string,
	viaProxy bool,
	maxProbes int,
	delay time.Duration,
) connectionHealthResult {
	res := connectionHealthResult{
		ConnectionID: conn.ID,
		Name:         derefString(conn.Name),
		Email:        derefString(conn.Email),
		Provider:     provider,
		ViaProxy:     viaProxy,
	}

	if strings.TrimSpace(cred) == "" && provider != "ollama" && provider != "lmstudio" && provider != "llamacpp" {
		res.Status = "unhealthy"
		res.ProbesRun = 0
		res.Message = "Kredensial / API key kosong"
		res.RecommendDelete = true
		return res
	}

	var last singleProbeOutcome
	for attempt := 1; attempt <= maxProbes; attempt++ {
		if ctx.Err() != nil {
			res.Status = "rate_limited"
			res.Message = "Health check dibatalkan"
			return res
		}
		last = executeProviderSafeProbe(ctx, client, provider, conn, connData, cred)
		res.ProbesRun = attempt
		res.HTTPStatus = last.statusCode
		res.LatencyMs = last.latencyMs

		if last.ok {
			res.Status = "healthy"
			if attempt > 1 {
				res.Message = fmt.Sprintf("%s (terkonfirmasi di probe #%d)", last.message, attempt)
			} else {
				res.Message = last.message
			}
			res.RecommendDelete = false
			return res
		}

		if attempt < maxProbes {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				res.Status = "rate_limited"
				res.Message = "Health check dibatalkan"
				return res
			case <-timer.C:
			}
		}
	}

	// All probes failed — classify carefully so transient 429/5xx aren't flagged for deletion.
	lowerMsg := strings.ToLower(last.message)
	isHardDead := last.statusCode == http.StatusUnauthorized ||
		last.statusCode == http.StatusForbidden ||
		last.statusCode == http.StatusPaymentRequired ||
		isZeroCreditsMessage(lowerMsg) ||
		strings.Contains(lowerMsg, "invalid_api_key") ||
		strings.Contains(lowerMsg, "invalid token") ||
		strings.Contains(lowerMsg, "expired") ||
		strings.Contains(lowerMsg, "revoked")

	if isHardDead {
		res.Status = "unhealthy"
		res.RecommendDelete = true
		res.Message = fmt.Sprintf("Confirmed (%dx probe): %s", res.ProbesRun, last.message)
		return res
	}

	// Rate-limited (e.g. 429 one request at a time), 5xx, or transient network/proxy issue
	res.Status = "rate_limited"
	res.RecommendDelete = false
	res.Message = fmt.Sprintf("Sementara tidak tersedia (%dx probe): %s", res.ProbesRun, last.message)
	return res
}

func executeProviderSafeProbe(
	ctx context.Context,
	client *http.Client,
	provider string,
	conn *models.ProviderConnection,
	connData *chat.ConnectionData,
	cred string,
) singleProbeOutcome {
	req, supported := buildAuthenticProbeRequest(ctx, provider, conn, connData, cred)
	if !supported {
		// No safe zero-cost probe endpoint known for this provider; validate token presence locally
		// rather than sending a risky mismatched request.
		return singleProbeOutcome{
			ok:         true,
			statusCode: http.StatusOK,
			message:    "Kredensial tersimpan (local check; probe upstream dilewati demi keamanan UA)",
		}
	}

	probeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req = req.WithContext(probeCtx)

	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return singleProbeOutcome{
			ok:        false,
			latencyMs: latency,
			message:   fmt.Sprintf("koneksi gagal: %v", err),
		}
	}
	defer func() { _ = resp.Body.Close() }()
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		msg := fmt.Sprintf("OK (HTTP %d)", resp.StatusCode)
		if provider == "freepi" {
			if summary := parseFreePiMeSummary(bodyBytes); summary != "" {
				msg = summary
			}
		}
		return singleProbeOutcome{
			ok:         true,
			statusCode: resp.StatusCode,
			latencyMs:  latency,
			message:    msg,
		}
	}

	errDetail := extractProbeErrorMessage(bodyBytes, resp.StatusCode)
	return singleProbeOutcome{
		ok:         false,
		statusCode: resp.StatusCode,
		latencyMs:  latency,
		message:    errDetail,
	}
}

func buildAuthenticProbeRequest(
	ctx context.Context,
	provider string,
	conn *models.ProviderConnection,
	connData *chat.ConnectionData,
	cred string,
) (*http.Request, bool) {
	baseOverride := strings.TrimRight(strings.TrimSpace(connData.BaseURL), "/")
	if baseOverride == "" && connData.ProviderSpecificData != nil {
		if b, ok := connData.ProviderSpecificData["baseUrl"].(string); ok {
			baseOverride = strings.TrimRight(strings.TrimSpace(b), "/")
		}
	}

	switch provider {
	case "freepi":
		target := "https://api.freepi.ai/me"
		if baseOverride != "" {
			if u, err := url.Parse(baseOverride); err == nil && u.Scheme != "" && u.Host != "" {
				target = u.Scheme + "://" + u.Host + "/me"
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, false
		}
		req.Header.Set("Authorization", "Bearer "+cred)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "node")
		req.Header.Set("x-freepi-features", "choice-prompts")
		cv := "0.6.28"
		if connData.ProviderSpecificData != nil {
			if s, ok := connData.ProviderSpecificData["clientVersion"].(string); ok && strings.TrimSpace(s) != "" {
				cv = strings.TrimSpace(s)
			}
		}
		req.Header.Set("x-client-version", cv)
		return req, true

	case "anthropic", "claude":
		target := "https://api.anthropic.com/v1/models"
		if baseOverride != "" {
			target = baseOverride + "/v1/models"
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, false
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("anthropic-version", "2023-06-01")
		if conn.AuthType == "oauth" {
			req.Header.Set("Authorization", "Bearer "+cred)
			req.Header.Set("User-Agent", "claude-cli/1.0.0 (external, cli)")
			req.Header.Set("anthropic-beta", "oauth-2025-04-20")
		} else {
			req.Header.Set("x-api-key", cred)
		}
		return req, true

	case "github":
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.githubcopilot.com/models", nil)
		if err != nil {
			return nil, false
		}
		req.Header.Set("Authorization", "Bearer "+cred)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Editor-Version", "vscode/1.96.2")
		req.Header.Set("Copilot-Integration-Id", "vscode-chat")
		return req, true

	case "gemini", "gemini-cli":
		target := "https://generativelanguage.googleapis.com/v1beta/models"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, false
		}
		req.Header.Set("Accept", "application/json")
		if conn.AuthType == "oauth" {
			req.Header.Set("Authorization", "Bearer "+cred)
		} else {
			req.Header.Set("x-goog-api-key", cred)
		}
		return req, true
	}

	// Custom Anthropic-compatible nodes
	if strings.HasPrefix(provider, "anthropic-compatible-") && baseOverride != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, deriveHealthModelsURL(baseOverride), nil)
		if err != nil {
			return nil, false
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("anthropic-version", "2023-06-01")
		if conn.AuthType == "oauth" {
			req.Header.Set("Authorization", "Bearer "+cred)
		} else {
			req.Header.Set("x-api-key", cred)
		}
		return req, true
	}

	// OpenAI-compatible & known API providers with safe /models endpoint
	if cfg, ok := providers.KnownProviders[provider]; ok {
		modelsURL := ""
		if baseOverride != "" {
			modelsURL = deriveHealthModelsURL(baseOverride)
		} else if strings.TrimSpace(cfg.BaseURL) != "" {
			modelsURL = deriveHealthModelsURL(cfg.BaseURL)
		}
		if modelsURL != "" {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL, nil)
			if err != nil {
				return nil, false
			}
			req.Header.Set("Accept", "application/json")
			if cred != "" && !cfg.NoAuth {
				if strings.EqualFold(cfg.AuthHeader, "x-api-key") {
					req.Header.Set("x-api-key", cred)
				} else if strings.EqualFold(cfg.AuthScheme, "raw") {
					req.Header.Set("Authorization", cred)
				} else {
					req.Header.Set("Authorization", "Bearer "+cred)
				}
			}
			for k, v := range cfg.StaticHeaders {
				req.Header.Set(k, v)
			}
			return req, true
		}
	}

	// Custom OpenAI-compatible nodes or any provider with an explicit baseUrl
	if baseOverride != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, deriveHealthModelsURL(baseOverride), nil)
		if err != nil {
			return nil, false
		}
		req.Header.Set("Accept", "application/json")
		if cred != "" {
			req.Header.Set("Authorization", "Bearer "+cred)
		}
		return req, true
	}

	return nil, false
}

func isZeroCreditsMessage(lowerMsg string) bool {
	const pat = "0 credits left"
	pos := strings.Index(lowerMsg, pat)
	if pos < 0 {
		return false
	}
	if pos == 0 {
		return true
	}
	prev := lowerMsg[pos-1]
	return (prev < '0' || prev > '9') && prev != ',' && prev != '.'
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func deriveHealthModelsURL(base string) string {
	b := strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(b, "/chat/completions") {
		return strings.TrimSuffix(b, "/chat/completions") + "/models"
	}
	if strings.HasSuffix(b, "/v1") {
		return b + "/models"
	}
	return b + "/v1/models"
}

func parseFreePiMeSummary(body []byte) string {
	var me map[string]any
	if err := json.Unmarshal(body, &me); err != nil || me == nil {
		return ""
	}
	parts := []string{"OK"}
	if email, ok := me["email"].(string); ok && email != "" {
		parts = append(parts, email)
	} else if u, ok := me["username"].(string); ok && u != "" {
		parts = append(parts, u)
	}
	if rem, ok := me["remaining_credits"]; ok {
		parts = append(parts, fmt.Sprintf("credits: %v", rem))
	} else if rem, ok := me["remaining_usd"]; ok {
		parts = append(parts, fmt.Sprintf("remaining: $%v", rem))
	}
	return strings.Join(parts, " | ")
}

func extractProbeErrorMessage(body []byte, status int) string {
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err == nil && parsed != nil {
		if errObj, ok := parsed["error"].(map[string]any); ok {
			if msg, ok := errObj["message"].(string); ok && msg != "" {
				return fmt.Sprintf("HTTP %d: %s", status, msg)
			}
		}
		if msg, ok := parsed["message"].(string); ok && msg != "" {
			return fmt.Sprintf("HTTP %d: %s", status, msg)
		}
		if msg, ok := parsed["detail"].(string); ok && msg != "" {
			return fmt.Sprintf("HTTP %d: %s", status, msg)
		}
	}
	trimmed := strings.TrimSpace(string(body))
	if len(trimmed) > 140 {
		trimmed = trimmed[:140] + "..."
	}
	if trimmed != "" {
		return fmt.Sprintf("HTTP %d: %s", status, trimmed)
	}
	return fmt.Sprintf("HTTP %d", status)
}
