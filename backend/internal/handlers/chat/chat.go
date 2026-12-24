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
	"net/http/httptest"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/auth"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/modellimits"
	"zyrouter/backend/internal/models"
	"zyrouter/backend/internal/providers"
	"zyrouter/backend/internal/translator"
	"zyrouter/backend/internal/updater"
)

// HandleChatCompletions handles POST /v1/chat/completions (OpenAI format requests).
func (h *ChatHandler) HandleChatCompletions(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	defer r.Body.Close()

	var reqBody struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if err := json.Unmarshal(body, &reqBody); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	if reqBody.Model == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing model")
		return
	}
	modelInfo, err := h.resolveClientModel(reqBody.Model)
	if err != nil {
		handlerutil.WriteJSONError(w, modelResolutionStatus(err), err.Error())
		return
	}
	if err := h.validateRequestPolicy(r, reqBody.Model, modelInfo); err != nil {
		handlerutil.WriteJSONError(w, http.StatusForbidden, fmt.Sprintf("Forbidden: %v", err))
		return
	}
	if err := h.validateRequestRateLimit(r); err != nil {
		handlerutil.WriteJSONError(w, limitErrorStatus(err), err.Error())
		return
	}
	// Bypass synthetic requests (Claude Code naming, warmup, keepalive) after policy checks.
	if handleBypassRequest(w, body, reqBody.Model, reqBody.Stream) {
		return
	}
	ctx := context.WithValue(r.Context(), publicModelContextKey{}, reqBody.Model)
	if modelInfo.SystemPrompt != "" {
		body = applyAliasSystemPrompt(body, modelInfo.SystemPrompt, modelInfo.SystemPromptMode)
	}

	if len(modelInfo.ComboModels) > 0 {
		if modelInfo.Strategy == "fusion" {
			h.handleFusion(ctx, w, body, modelInfo.ComboModels, modelInfo.Strategy, reqBody.Stream, false, reqBody.Model, modelInfo.StickyLimit)
			return
		}
		h.handleComboFallback(ctx, w, body, modelInfo.ComboModels, modelInfo.Strategy, reqBody.Stream, false, reqBody.Model, modelInfo.StickyLimit)
		return
	}

	h.handleSingleModel(ctx, w, body, modelInfo, reqBody.Stream, false)
}

type publicModelContextKey struct{}

func publicModelFromContext(ctx context.Context) string {
	if value, ok := ctx.Value(publicModelContextKey{}).(string); ok {
		return value
	}
	return "unknown"
}

// handleSingleModel resolves a single ModelInfo and forwards the request upstream.
func (h *ChatHandler) handleSingleModel(ctx context.Context, w http.ResponseWriter, body []byte, modelInfo *ModelInfo, isStream bool, translateResponse bool) {
	cw := newCommittedResponseWriter(w)
	var upstreamBody map[string]any
	if err := json.Unmarshal(body, &upstreamBody); err != nil {
		handlerutil.WriteJSONError(cw, http.StatusBadRequest, "failed to parse request body")
		return
	}
	upstreamBody["model"] = modelInfo.Model

	upstreamJSON, err := json.Marshal(upstreamBody)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to marshal upstream request")
		return
	}

	result := h.handleAccountFallback(ctx, cw, modelInfo.Provider, modelInfo.Model, modelInfo.ConnectionID, upstreamJSON, isStream, translateResponse, "/v1/chat/completions")
	if result != nil {
		if cw.IsCommitted() {
			log.Error("chat", "upstream error after headers committed", "error", result)
			return
		}
		writeForwardError(cw, result, handlerutil.WriteJSONError)
	}
}

// HandleMessages handles POST /v1/messages (Claude format requests).
func (h *ChatHandler) HandleMessages(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		log.Error("chat", "read body failed", "error", err)
		handlerutil.WriteAnthropicJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	defer r.Body.Close()

	var reqBody struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if err := json.Unmarshal(body, &reqBody); err != nil {
		log.Error("chat", "parse JSON failed", "error", err)
		handlerutil.WriteAnthropicJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	if reqBody.Model == "" {
		handlerutil.WriteAnthropicJSONError(w, http.StatusBadRequest, "missing model")
		return
	}

	modelInfo, err := h.resolveClientModel(reqBody.Model)
	if err != nil {
		log.Error("chat", "resolve model failed", "error", err, "model", reqBody.Model)
		handlerutil.WriteAnthropicJSONError(w, modelResolutionStatus(err), err.Error())
		return
	}
	if err := h.validateRequestPolicy(r, reqBody.Model, modelInfo); err != nil {
		handlerutil.WriteAnthropicJSONError(w, http.StatusForbidden, fmt.Sprintf("Forbidden: %v", err))
		return
	}
	if err := h.validateRequestRateLimit(r); err != nil {
		handlerutil.WriteAnthropicJSONError(w, limitErrorStatus(err), err.Error())
		return
	}
	translateResponse := true
	var workingBody map[string]any
	if modelInfo.Provider == "claude" || modelInfo.Provider == "anthropic" {
		translateResponse = false
		if err := json.Unmarshal(body, &workingBody); err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	} else {
		openaiBody, err := translator.TranslateClaudeToOpenAI(body)
		if err != nil {
			log.Error("chat", "translate failed", "error", err)
			handlerutil.WriteJSONError(w, http.StatusBadRequest, fmt.Sprintf("translation error: %v", err))
			return
		}
		if err := json.Unmarshal(openaiBody, &workingBody); err != nil {
			log.Error("chat", "parse translated failed", "error", err)
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to parse translated request")
			return
		}
	}
	workingBody["stream"] = reqBody.Stream
	if modelInfo.SystemPrompt != "" {
		applyAliasSystemPromptMap(workingBody, !translateResponse, modelInfo.SystemPrompt, modelInfo.SystemPromptMode)
	}
	ctx := context.WithValue(r.Context(), publicModelContextKey{}, reqBody.Model)

	if len(modelInfo.ComboModels) > 0 {
		if modelInfo.Strategy == "fusion" {
			bodyJSON, err := json.Marshal(workingBody)
			if err != nil {
				handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to marshal request body")
				return
			}
			h.handleFusion(ctx, w, bodyJSON, modelInfo.ComboModels, modelInfo.Strategy, reqBody.Stream, translateResponse, reqBody.Model, modelInfo.StickyLimit)
			return
		}
		h.handleMessagesComboFallback(ctx, w, workingBody, modelInfo.ComboModels, modelInfo.Strategy, reqBody.Stream, reqBody.Model, modelInfo.StickyLimit)
		return
	}

	h.handleMessagesSingleModel(ctx, w, workingBody, modelInfo, reqBody.Stream, translateResponse)
}

// validateRequestPolicy validates the resolved model and every concrete model
// in a combo. Validation happens after resolution so aliases and fallback
// entries cannot bypass provider-prefix or connection restrictions.
func (h *ChatHandler) validateRequestPolicy(r *http.Request, requested string, info *ModelInfo) error {
	key := middleware.GetAuthenticatedApiKey(r)
	if key == nil || info == nil {
		return nil
	}

	effectiveAlias := requested
	if strings.Contains(requested, "/") {
		parts := strings.SplitN(requested, "/", 2)
		if subTarget, sErr := h.Repo.GetModelAlias(parts[1]); sErr == nil && strings.TrimSpace(subTarget) != "" {
			effectiveAlias = parts[1]
		} else {
			return auth.ErrProviderPrefixForbidden
		}
	}
	// All keys inherit their model access from the account type tier.
	// Administrator tier bypasses restriction; other tiers require the alias in accountTypeModels.
	// Unknown type (NULL on key and no owning user) fails closed.
	typeID, typeErr := h.effectiveAccountType(key)
	if typeErr != nil {
		return fmt.Errorf("account type lookup failed: %w", typeErr)
	}
	if typeID == "" {
		return fmt.Errorf("%w: api key has no account type assigned", auth.ErrModelNotAllowed)
	}
	if h.Repo != nil && typeID != "administrator" {
		aliasTarget, err := h.Repo.GetModelAlias(effectiveAlias)
		if err != nil {
			return fmt.Errorf("model alias lookup failed: %w", err)
		}
		if strings.TrimSpace(aliasTarget) == "" {
			return fmt.Errorf("model alias '%s' does not exist", requested)
		}
		allowed, err := h.Repo.IsAliasAllowedForAccountType(typeID, effectiveAlias)
		if err != nil {
			return fmt.Errorf("account type lookup failed: %w", err)
		}
		if !allowed {
			return fmt.Errorf("%w: model alias '%s' is not enabled for this account type", auth.ErrModelNotAllowed, requested)
		}
	}

	validateProvider := func(modelInfo *ModelInfo) error {
		providerTarget := modelInfo.ConnectionID
		if providerTarget == "" {
			providerTarget = modelInfo.Provider
		}
		providerAllowed := providerTarget == "" || key.IsProviderAllowed(providerTarget) || key.IsProviderAllowed(modelInfo.Provider)
		if !providerAllowed {
			// Never leak internal provider names or connection IDs to API clients.
			return auth.ErrProviderNotAllowed
		}
		return nil
	}

	if len(info.ComboModels) == 0 {
		if !key.IsModelAllowed(requested) {
			return fmt.Errorf("%w: '%s'", auth.ErrModelNotAllowed, requested)
		}
		return validateProvider(info)
	}
	// A composite alias is the single public policy subject. Its internal
	// provider/model members are routing targets, not client model IDs.
	if !key.IsModelAllowed(requested) {
		return fmt.Errorf("%w: '%s'", auth.ErrModelNotAllowed, requested)
	}
	for _, entry := range info.ComboModels {
		entryInfo := h.resolveModelEntry(entry)
		if entryInfo == nil {
			// Never leak internal combo member provider/model targets to API clients.
			return fmt.Errorf("%w: model '%s' has an unavailable routing target", auth.ErrModelNotAllowed, requested)
		}
		if err := validateProvider(entryInfo); err != nil {
			return err
		}
	}
	return nil
}

// effectiveAccountType resolves a key's account type (key first, then owning
// user). Empty means unknown and must be treated as no access.
func (h *ChatHandler) effectiveAccountType(key *models.APIKey) (string, error) {
	if key == nil {
		return "", nil
	}
	direct := ""
	if key.AccountTypeID != nil {
		direct = *key.AccountTypeID
	}
	if h.Repo == nil {
		return strings.TrimSpace(direct), nil
	}
	return h.Repo.ResolveKeyAccountType(key.ID, direct)
}

// minPositiveInt returns the smaller positive value; zero or negative inputs
// mean "no limit" and are ignored.
func minPositiveInt(a, b int) int {
	if a <= 0 {
		return b
	}
	if b <= 0 {
		return a
	}
	return min(a, b)
}

func minPositiveInt64(a, b int64) int64 {
	if a <= 0 {
		return b
	}
	if b <= 0 {
		return a
	}
	return min(a, b)
}

// limitErrorStatus maps a validateRequestRateLimit error to an HTTP status.
// A used-up budget is 403, not 429, so clients do not keep retrying.
func limitErrorStatus(err error) int {
	switch {
	case errors.Is(err, auth.ErrRateLimitExceeded):
		return http.StatusTooManyRequests
	case errors.Is(err, auth.ErrBudgetExhausted):
		return http.StatusForbidden
	default:
		return http.StatusInternalServerError
	}
}

func (h *ChatHandler) validateRequestRateLimit(r *http.Request) error {
	key := middleware.GetAuthenticatedApiKey(r)
	if key == nil || h.Repo == nil {
		return nil
	}

	if key.TokenBudget > 0 {
		counter, err := h.Repo.GetKeyCounter(key.ID)
		if err != nil {
			return fmt.Errorf("token budget lookup failed: %w", err)
		}
		if counter == nil {
			return errors.New("token budget has no usage counter")
		}
		if counter.TotalTokens >= key.TokenBudget {
			return auth.ErrBudgetExhausted
		}
	}

	var keyRPM int
	var keyDailyTokens int64
	if restrictions, err := key.ParseRestrictions(); err == nil && restrictions != nil && restrictions.RateLimit != nil {
		keyRPM = restrictions.RateLimit.RequestsPerMinute
		keyDailyTokens = int64(restrictions.RateLimit.TokensPerDay)
	}

	var tierRPM int
	var tierDailyTokens, tierMonthlyTokens int64
	if accountTypeID, err := h.effectiveAccountType(key); err == nil && accountTypeID != "" && accountTypeID != "administrator" {
		if typ, tErr := h.Repo.GetAccountType(accountTypeID); tErr == nil && typ != nil {
			tierRPM = typ.RequestsPerMinute
			if typ.QuotaMode == "custom" {
				tierDailyTokens = typ.DailyTokenLimit
				tierMonthlyTokens = typ.MonthlyTokenLimit
			}
		}
	}

	eff := db.EffectiveKeyLimits{
		RequestsPerMinute: minPositiveInt(tierRPM, keyRPM),
		DailyTokenLimit:   minPositiveInt64(tierDailyTokens, keyDailyTokens),
		MonthlyTokenLimit: tierMonthlyTokens,
	}
	if eff.RequestsPerMinute <= 0 && eff.DailyTokenLimit <= 0 && eff.MonthlyTokenLimit <= 0 {
		return nil
	}

	rateKey := key.ID
	if rateKey == "" {
		rateKey = key.Key
	}
	ok, err := h.Repo.AcquireAPIKeyLimits(rateKey, eff, time.Now())
	if err != nil {
		return fmt.Errorf("rate limit lookup failed: %w", err)
	}
	if !ok {
		return auth.ErrRateLimitExceeded
	}
	return nil
}

// handleMessagesSingleModel forwards a translated Claude request for a single model.
func (h *ChatHandler) handleMessagesSingleModel(ctx context.Context, w http.ResponseWriter, translatedReq map[string]any, modelInfo *ModelInfo, isStream bool, translateResponse bool) {
	cw := newCommittedResponseWriter(w)
	translatedReq["model"] = modelInfo.Model
	finalBody, err := json.Marshal(translatedReq)
	if err != nil {
		handlerutil.WriteJSONError(cw, http.StatusInternalServerError, "failed to marshal translated request")
		return
	}

	result := h.handleAccountFallback(ctx, cw, modelInfo.Provider, modelInfo.Model, modelInfo.ConnectionID, finalBody, isStream, translateResponse, "/v1/messages")
	if result != nil {
		if cw.IsCommitted() {
			log.Error("chat", "upstream error after headers committed", "error", result)
			return
		}
		writeForwardError(cw, result, handlerutil.WriteAnthropicJSONError)
	}
}

// HandleVersion responds with the proxy version details and update status.
func (h *ChatHandler) HandleVersion(w http.ResponseWriter, r *http.Request) {
	info := updater.GetCachedInfo()
	handlerutil.WriteJSON(w, http.StatusOK, info)
}

// HandleCheckUpdate fetches fresh update info from remote release server.
func (h *ChatHandler) HandleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	info, err := updater.CheckUpdate(r.Context())
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, fmt.Sprintf("check update failed: %v", err))
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, info)
}

// HandleTriggerUpdate performs immediate self-updating if an update is available.
func (h *ChatHandler) HandleTriggerUpdate(w http.ResponseWriter, r *http.Request) {
	info, err := updater.CheckUpdate(r.Context())
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, fmt.Sprintf("check update failed: %v", err))
		return
	}
	if !info.HasUpdate {
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"status":  "up_to_date",
			"message": "9router-go is already on the latest version",
			"version": info.CurrentVersion,
		})
		return
	}
	if err := updater.PerformSelfUpdate(info.DownloadURL); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, fmt.Sprintf("self-update failed: %v", err))
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"status":  "updated",
		"message": "Update installed successfully. Process is restarting...",
		"version": info.LatestVersion,
	})
}

// HandleModels responds with the admin-published public alias catalog only.
func (h *ChatHandler) HandleModels(w http.ResponseWriter, r *http.Request) {
	h.handlePublishedAliasModels(w, r)
	return
}

// PublicModel is one entry of the published model list.
type PublicModel struct {
	ID                  string `json:"id"`
	Object              string `json:"object"`
	Created             int64  `json:"created"`
	OwnedBy             string `json:"owned_by"`
	ContextLength       int    `json:"context_length,omitempty"`
	ContextWindow       int    `json:"context_window,omitempty"` // same value, the name some clients read
	MaxCompletionTokens int    `json:"max_completion_tokens,omitempty"`
}

// ListKeyModels returns the published aliases a key can use, sorted by name.
// A nil key lists every enabled alias.
func (h *ChatHandler) ListKeyModels(apiKey *models.APIKey) ([]PublicModel, error) {
	aliases, err := h.Repo.GetModelAliases()
	if err != nil {
		return nil, errors.New("failed to load published model aliases")
	}
	var allowed map[string]bool
	if apiKey != nil {
		accountType, err := h.effectiveAccountType(apiKey)
		if err != nil {
			return nil, errors.New("failed to load account model permissions")
		}
		if accountType != "administrator" {
			list, err := h.Repo.GetAccountTypeModels(accountType)
			if err != nil {
				return nil, errors.New("failed to load account model permissions")
			}
			allowed = make(map[string]bool, len(list))
			for _, alias := range list {
				allowed[alias] = true
			}
		}
	}
	ordered := make([]string, 0, len(aliases))
	for alias := range aliases {
		ordered = append(ordered, string(alias))
	}
	sort.Strings(ordered)
	data := make([]PublicModel, 0, len(ordered))
	for _, alias := range ordered {
		if allowed != nil && !allowed[alias] {
			continue
		}
		info, resolveErr := h.resolveEnabledModel(alias)
		if resolveErr != nil || info == nil {
			continue
		}
		if apiKey != nil && !h.isPublicAliasAllowed(apiKey, alias, info) {
			continue
		}
		limit := h.limitFor(info)
		data = append(data, PublicModel{ID: alias, Object: "model", Created: time.Now().Unix(), OwnedBy: "zyrouter", ContextLength: limit.Context, ContextWindow: limit.Context, MaxCompletionTokens: limit.Output})
	}
	return data, nil
}

// limitFor returns the token limits of a resolved model. A combo has the smallest
// limits among its members, because any of them can receive the request.
func (h *ChatHandler) limitFor(info *ModelInfo) modellimits.Limit {
	if len(info.ComboModels) == 0 {
		return h.Limits.Resolve(info.Provider, info.Model)
	}
	combo := modellimits.Limit{Source: "combo"}
	for i, member := range info.ComboModels {
		target := h.resolveModelEntry(member)
		if target == nil || len(target.ComboModels) > 0 {
			return modellimits.Limit{}
		}
		limit := h.Limits.Resolve(target.Provider, target.Model)
		if limit.Context == 0 {
			return modellimits.Limit{}
		}
		if i == 0 || limit.Context < combo.Context {
			combo.Context, combo.Match = limit.Context, target.Model
		}
		if i == 0 || limit.Output < combo.Output {
			combo.Output = limit.Output
		}
	}
	return combo
}

// AliasLimit returns the token limits clients see for a published alias.
func (h *ChatHandler) AliasLimit(alias string) modellimits.Limit {
	info, err := h.resolveEnabledModel(alias)
	if err != nil || info == nil {
		return modellimits.Limit{}
	}
	return h.limitFor(info)
}

// handlePublishedAliasModels exposes only the admin-published alias registry.
func (h *ChatHandler) handlePublishedAliasModels(w http.ResponseWriter, r *http.Request) {
	data, err := h.ListKeyModels(middleware.GetAuthenticatedApiKey(r))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	etagHash := sha256.New()
	for _, item := range data {
		fmt.Fprintf(etagHash, "%s:%d:%d\n", item.ID, item.ContextLength, item.MaxCompletionTokens)
	}
	etag := fmt.Sprintf(`W/"%x"`, etagHash.Sum(nil)[:8])
	w.Header().Set("ETag", etag)
	w.Header().Add("Vary", "Authorization")
	w.Header().Set("Cache-Control", "private, no-cache")
	if ifNoneMatchMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func ifNoneMatchMatches(headerVal, etag string) bool {
	if headerVal == "" || etag == "" {
		return false
	}
	norm := func(s string) string {
		return strings.TrimPrefix(strings.TrimSpace(s), "W/")
	}
	want := norm(etag)
	for _, part := range strings.Split(headerVal, ",") {
		candidate := strings.TrimSpace(part)
		if candidate == "*" || norm(candidate) == want {
			return true
		}
	}
	return false
}

func (h *ChatHandler) isPublicAliasAllowed(key *models.APIKey, alias string, info *ModelInfo) bool {
	if key == nil || info == nil || !key.IsModelAllowed(alias) {
		return false
	}
	checkProvider := func(candidate *ModelInfo) bool {
		providerTarget := candidate.ConnectionID
		if providerTarget == "" {
			providerTarget = candidate.Provider
		}
		return key.IsProviderAllowed(providerTarget) || key.IsProviderAllowed(candidate.Provider)
	}
	if len(info.ComboModels) == 0 {
		return checkProvider(info)
	}
	for _, member := range info.ComboModels {
		memberInfo := h.resolveModelEntry(member)
		if memberInfo == nil || !checkProvider(memberInfo) {
			return false
		}
	}
	return true
}

// HandleModelsInfo returns metadata for a specific model.
// GET /v1/models/info?id={modelId}
func (h *ChatHandler) HandleModelsInfo(w http.ResponseWriter, r *http.Request) {
	modelID := r.URL.Query().Get("id")
	if modelID == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing id query parameter")
		return
	}

	modelInfo, err := h.resolveClientModel(modelID)
	if err != nil {
		handlerutil.WriteJSONError(w, modelResolutionStatus(err), err.Error())
		return
	}
	if err := h.validateRequestPolicy(r, modelID, modelInfo); err != nil {
		handlerutil.WriteJSONError(w, http.StatusForbidden, fmt.Sprintf("Forbidden: %v", err))
		return
	}

	limit := h.limitFor(modelInfo)
	ctxLen, maxOut := limit.Context, limit.Output

	info := map[string]any{
		"id":       modelID,
		"object":   "model",
		"owned_by": "zyrouter",
		"endpoint": "/v1/chat/completions",
	}
	if ctxLen > 0 {
		info["context_length"] = ctxLen
		info["context_window"] = ctxLen
		info["max_input_tokens"] = ctxLen - maxOut
	}
	if maxOut > 0 {
		info["max_completion_tokens"] = maxOut
		info["max_output_tokens"] = maxOut
	}
	if len(modelInfo.ComboModels) > 0 {
		info["combo"] = true
		info["strategy"] = modelInfo.Strategy
		// Do not expose internal provider/model targets through the public
		// metadata endpoint. The public model ID is the composite alias.
		info["member_count"] = len(modelInfo.ComboModels)
	}

	handlerutil.WriteJSON(w, http.StatusOK, info)
}

// HandleModelsByKind returns models filtered by service kind.
// GET /v1/models/{kind}
func (h *ChatHandler) HandleModelsByKind(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "kind")
	if kind == "" {
		kind = r.PathValue("kind")
	}
	if kind == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing kind")
		return
	}
	if kind != "chat" {
		handlerutil.WriteJSONError(w, http.StatusNotFound, fmt.Sprintf("unsupported model kind: %s", kind))
		return
	}
	// The proxy-first runtime exposes chat models only. Media and web model
	// categories were retired together with their handlers.
	h.HandleModels(w, r)
	return
}

// HandleCountTokens estimates Anthropic-format token count.
// POST /v1/messages/count_tokens
func (h *ChatHandler) HandleCountTokens(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	defer r.Body.Close()

	inputTokens := estimateAnthropicTokens(body)
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"input_tokens": inputTokens,
	})
}

// estimateAnthropicTokens estimates input token count from Claude-format body.
// Matches JS estimateAnthropicInputTokens in count_tokens/route.js.
func estimateAnthropicTokens(body []byte) int {
	var msg struct {
		System any   `json:"system"`
		Tools  []any `json:"tools"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		return 0
	}

	var totalChars int
	if sysStr, ok := msg.System.(string); ok {
		totalChars += len(sysStr)
	} else if sysArr, ok := msg.System.([]any); ok {
		for _, item := range sysArr {
			totalChars += countValueChars(item)
		}
	}

	var req struct {
		Messages []struct {
			Content any `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err == nil {
		for _, m := range req.Messages {
			totalChars += messageContentChars(m.Content)
		}
	}

	var toolsReq struct {
		Tools []any `json:"tools"`
	}
	if err := json.Unmarshal(body, &toolsReq); err == nil {
		for _, t := range toolsReq.Tools {
			totalChars += countValueChars(t)
		}
	}

	if totalChars == 0 {
		totalChars = len(body)
	}
	return (totalChars + 3) / 4
}

// CountValueChars counts text characters in a generic JSON value.
func CountValueChars(v any) int {
	return countValueChars(v)
}

func countValueChars(v any) int {
	if v == nil {
		return 0
	}
	switch val := v.(type) {
	case string:
		return len(val)
	case []byte:
		return len(val)
	case float64:
		return len(fmt.Sprintf("%v", val))
	case bool:
		if val {
			return 4
		}
		return 5
	case []any:
		n := 0
		for _, item := range val {
			n += countValueChars(item)
		}
		return n
	case map[string]any:
		n := 0
		for k, item := range val {
			n += len(k) + countValueChars(item)
		}
		return n
	}
	return 0
}

func messageContentChars(content any) int {
	if content == nil {
		return 0
	}
	switch c := content.(type) {
	case string:
		return len(c)
	case []any:
		n := 0
		for _, block := range c {
			n += contentBlockChars(block)
		}
		return n
	}
	return countValueChars(content)
}

func contentBlockChars(block any) int {
	if block == nil {
		return 0
	}
	m, ok := block.(map[string]any)
	if !ok {
		return countValueChars(block)
	}
	switch m["type"] {
	case "text":
		return countValueChars(m["text"])
	case "tool_use":
		return countValueChars(m["name"]) + countValueChars(m["input"])
	case "tool_result":
		return countValueChars(m["content"])
	case "thinking":
		return countValueChars(m["thinking"])
	default:
		return countValueChars(block)
	}
}

// HandleOllamaChat handles Ollama-compatible /v1/api/chat endpoint.
// POST /v1/api/chat
func (h *ChatHandler) HandleOllamaChat(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	defer r.Body.Close()

	// Ollama request format is close to OpenAI — forward to chat completions.
	newReq, _ := http.NewRequestWithContext(r.Context(), "POST", "/v1/chat/completions", bytes.NewReader(body))
	newReq.Header = r.Header
	h.HandleChatCompletions(w, newReq)
}

// UpstreamTestResult captures the live ping test result of an upstream model.
type UpstreamTestResult struct {
	Status     string `json:"status"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	LatencyMs  int64  `json:"latencyMs"`
	StatusCode int    `json:"statusCode,omitempty"`
	Reply      string `json:"reply,omitempty"`
	Message    string `json:"message"`
	Error      string `json:"error,omitempty"`
}

// TestProviderModel executes a lightweight, real synthetic ping through the full gateway
// routing engine to verify connectivity, authentication, and model availability.
func (h *ChatHandler) TestProviderModel(ctx context.Context, provider, pinnedConnID, model, prompt string) (*UpstreamTestResult, error) {
	if prompt == "" {
		prompt = "ping"
	}

	// If provider is actually a connection ID, resolve it
	if conn, _ := h.Repo.GetProviderConnectionByID(provider); conn != nil {
		if pinnedConnID == "" {
			pinnedConnID = conn.ID
		}
		provider = conn.Provider
	}

	canonical := providers.ResolveAlias(provider)
	if canonical == "google" {
		canonical = "gemini"
	}

	reqBody := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "user", "content": prompt},
		},
		"max_tokens": 16,
		"stream":     false,
	}
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return &UpstreamTestResult{
			Status:   "error",
			Provider: provider,
			Model:    model,
			Error:    err.Error(),
			Message:  err.Error(),
		}, nil
	}

	rec := httptest.NewRecorder()
	start := time.Now()

	// Try both canonical and original provider name for connection matching
	targetProvider := canonical
	if pinnedConnID == "" {
		allConns, _ := h.Repo.GetProviderConnections(targetProvider, true)
		if len(allConns) == 0 && targetProvider != provider {
			if fallbackConns, _ := h.Repo.GetProviderConnections(provider, true); len(fallbackConns) > 0 {
				targetProvider = provider
			}
		}
	}

	err = h.handleAccountFallback(ctx, rec, targetProvider, model, pinnedConnID, bodyBytes, false, false, "/v1/chat/completions")
	latencyMs := time.Since(start).Milliseconds()

	if err != nil {
		var ue *upstreamError
		if errors.As(err, &ue) && ue != nil {
			errMsg := fmt.Sprintf("HTTP %d: %s", ue.StatusCode, strings.TrimSpace(string(ue.Body)))
			return &UpstreamTestResult{
				Status:     "error",
				Provider:   provider,
				Model:      model,
				StatusCode: ue.StatusCode,
				LatencyMs:  latencyMs,
				Error:      errMsg,
				Message:    errMsg,
			}, nil
		}
		return &UpstreamTestResult{
			Status:    "error",
			Provider:  provider,
			Model:     model,
			LatencyMs: latencyMs,
			Error:     err.Error(),
			Message:   err.Error(),
		}, nil
	}

	var respObj struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &respObj)
	reply := ""
	if len(respObj.Choices) > 0 {
		reply = strings.TrimSpace(respObj.Choices[0].Message.Content)
	} else if len(respObj.Content) > 0 {
		reply = strings.TrimSpace(respObj.Content[0].Text)
	}
	if reply == "" {
		reply = "OK"
	}

	return &UpstreamTestResult{
		Status:     "ok",
		Provider:   provider,
		Model:      model,
		StatusCode: http.StatusOK,
		LatencyMs:  latencyMs,
		Reply:      reply,
		Message:    fmt.Sprintf("Model responded in %dms", latencyMs),
	}, nil
}
