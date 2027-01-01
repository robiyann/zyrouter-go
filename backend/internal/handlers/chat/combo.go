package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"sort"
	"strings"
	"time"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/providers"
)

// detectNewTurn reports whether the request body starts a new conversation
// turn. A turn boundary is the most recent plain-text user message; a request
// whose last user-type message is a tool result continues the current turn,
// and the combo must not switch providers mid-turn (Gemini thinking models
// require a thought_signature on every current-turn functionCall, which only
// the model that made the call can provide).
func detectNewTurn(body []byte) bool {
	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return true
	}
	for i := len(req.Messages) - 1; i >= 0; i-- {
		msg := req.Messages[i]
		if msg.Role == "tool" {
			return false
		}
		if msg.Role != "user" {
			continue
		}
		return contentHasText(msg.Content)
	}
	return true
}

// contentHasText reports whether OpenAI message content contains plain text.
func contentHasText(content json.RawMessage) bool {
	var s string
	if err := json.Unmarshal(content, &s); err == nil {
		return s != ""
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(content, &parts); err == nil {
		for _, p := range parts {
			if p.Text != "" {
				return true
			}
		}
	}
	return false
}

// modelHasCapability checks if a model (from a "provider/model" entry) supports
// the given capability. Returns true when uncertain (optimistic default).
func modelHasCapability(modelEntry string, cap string) bool {
	provider := modelEntry
	if idx := strings.Index(modelEntry, "/"); idx >= 0 {
		provider = modelEntry[:idx]
	}

	caps := providers.GetCapabilitiesForModel(provider, modelEntry)

	switch cap {
	case "vision":
		return caps.Vision
	case "pdf":
		return caps.PDF
	case "audioInput":
		return caps.AudioInput
	case "videoInput":
		return caps.VideoInput
	case "imageOutput":
		return caps.ImageOutput
	case "audioOutput":
		return caps.AudioOutput
	case "search":
		return caps.Search
	case "tools":
		return caps.Tools
	case "reasoning":
		return caps.Reasoning
	default:
		return true
	}
}

// DetectRequiredCapabilities extracts capabilities requested by the client
func DetectRequiredCapabilities(body []byte) map[string]bool {
	required := make(map[string]bool)

	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return required
	}

	// Scan messages (OpenAI / Claude format) - ONLY trailing user turn
	if msgs, ok := m["messages"].([]any); ok {
		for i := len(msgs) - 1; i >= 0; i-- {
			msg, ok := msgs[i].(map[string]any)
			if ok && msg["role"] == "user" {
				scanMessageContent(msgs[i], required)
				break
			}
		}
	}

	// Scan input (Responses API format) - ONLY trailing user turn
	if input, ok := m["input"].([]any); ok {
		for i := len(input) - 1; i >= 0; i-- {
			msg, ok := input[i].(map[string]any)
			if ok && msg["role"] == "user" {
				scanMessageContent(input[i], required)
				break
			}
		}
	}

	return required
}

// scanMessageContent checks a single message for capability requirements.
func scanMessageContent(msg any, required map[string]bool) {
	m, ok := msg.(map[string]any)
	if !ok {
		return
	}
	content := m["content"]
	if content == nil {
		return
	}

	switch c := content.(type) {
	case string:
		// No modality detection from plain text
	case []any:
		for _, block := range c {
			scanContentBlock(block, required)
		}
	}
}

// scanContentBlock checks a single content block for capability requirements.
func scanContentBlock(block any, required map[string]bool) {
	b, ok := block.(map[string]any)
	if !ok {
		return
	}
	typ, _ := b["type"].(string)
	switch typ {
	case "image_url", "image", "input_image":
		required["vision"] = true
	case "file", "document", "input_file":
		required["pdf"] = true
	case "audio_url", "audio", "input_audio":
		required["audioInput"] = true
	case "video_url", "video", "input_video":
		required["videoInput"] = true
	}
	// Check mime type for inlineData/fileData (Gemini format)
	if mime, ok := b["mimeType"].(string); ok {
		if strings.HasPrefix(mime, "image/") {
			required["vision"] = true
		} else if strings.HasPrefix(mime, "audio/") {
			required["audioInput"] = true
		} else if strings.HasPrefix(mime, "video/") {
			required["videoInput"] = true
		} else if mime == "application/pdf" {
			required["pdf"] = true
		}
	}
	// Also check nested inlineData / fileData
	for _, key := range []string{"inlineData", "fileData"} {
		if fd, ok := b[key].(map[string]any); ok {
			if mime, ok := fd["mimeType"].(string); ok {
				if strings.HasPrefix(mime, "image/") {
					required["vision"] = true
				} else if strings.HasPrefix(mime, "audio/") {
					required["audioInput"] = true
				} else if strings.HasPrefix(mime, "video/") {
					required["videoInput"] = true
				} else if mime == "application/pdf" {
					required["pdf"] = true
				}
			}
		}
	}
}

// ReorderByCapabilities stably floats models satisfying constraints to the front
func ReorderByCapabilities(comboModels []string, required map[string]bool) []string {
	if len(required) == 0 || len(comboModels) <= 1 {
		return comboModels
	}

	var tier0, tier1 []string
	for _, m := range comboModels {
		allMatch := true
		for cap := range required {
			if !modelHasCapability(m, cap) {
				allMatch = false
				break
			}
		}
		if allMatch {
			tier0 = append(tier0, m)
		} else {
			tier1 = append(tier1, m)
		}
	}

	result := make([]string, 0, len(comboModels))
	result = append(result, tier0...)
	result = append(result, tier1...)
	return result
}

// ApplyComboStrategy rotates the array of models based on the selected strategy.
// It treats every call as a new turn (backward-compatible wrapper).
func (h *ChatHandler) ApplyComboStrategy(strategy string, models []string, comboName string, stickyLimit int) []string {
	return h.applyComboStrategy(strategy, models, comboName, stickyLimit, true)
}

// applyComboStrategy is ApplyComboStrategy with turn awareness: the rotation
// index advances only on a new turn (newTurn=true), so a mid-turn tool-use
// sequence stays on the same provider/model.
func (h *ChatHandler) applyComboStrategy(strategy string, models []string, comboName string, stickyLimit int, newTurn bool) []string {
	if len(models) <= 1 {
		return models
	}

	switch strategy {
	case "round-robin":
		// Round-robin is just sticky with limit=1
		stickyLimit = 1
		fallthrough
	case "sticky":
		if stickyLimit <= 1 {
			stickyLimit = 1
		}
		h.stickyMu.Lock()
		defer h.stickyMu.Unlock()
		if h.stickyState == nil {
			h.stickyState = make(map[string]*comboStickyState)
		}

		key := comboName
		if key == "" {
			key = "__default__"
		}
		state, exists := h.stickyState[key]
		if !exists {
			state = &comboStickyState{Index: 0, ConsecutiveUseCount: 0}
			h.stickyState[key] = state
		}

		// The model owning this turn. A new turn starts from the rotation
		// pointer; a mid-turn request reuses the model serving the turn even
		// after the pointer has advanced for the next turn.
		servingIndex := state.Index % len(models)
		if newTurn {
			// Advance the rotation pointer at the turn boundary.
			state.ConsecutiveUseCount++
			if state.ConsecutiveUseCount >= stickyLimit {
				state.Index = (servingIndex + 1) % len(models)
				state.ConsecutiveUseCount = 0
			}
			state.ServingIndex = servingIndex
		} else {
			servingIndex = state.ServingIndex % len(models)
			if servingIndex < 0 {
				servingIndex = 0
			}
		}

		rotated := make([]string, len(models))
		for i := 0; i < len(models); i++ {
			rotated[i] = models[(servingIndex+i)%len(models)]
		}

		return rotated
	case "capacity":
		fallthrough
	default:
		out := make([]string, len(models))
		copy(out, models)
		return out
	}
}

// keysString returns a comma-separated list of map keys.
func keysString(m map[string]bool) string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

// handleComboFallback iterates through combo model entries, trying each one.
func (h *ChatHandler) handleComboFallback(ctx context.Context, w http.ResponseWriter, body []byte, comboModels []string, strategy string, isStream bool, translateResponse bool, comboName string, stickyLimit int) {
	var request map[string]any
	if err := json.Unmarshal(body, &request); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to parse request body")
		return
	}
	h.runCombo(ctx, w, comboRun{
		request: request, detect: body, models: comboModels, strategy: strategy, name: comboName, stickyLimit: stickyLimit,
		stream: isStream, translate: translateResponse, endpoint: "/v1/chat/completions", writeError: handlerutil.WriteJSONError,
	})
}

// handleMessagesComboFallback is handleComboFallback for the Claude endpoint.
func (h *ChatHandler) handleMessagesComboFallback(ctx context.Context, w http.ResponseWriter, translatedReq map[string]any, comboModels []string, strategy string, isStream bool, comboName string, stickyLimit int) {
	detect, _ := json.Marshal(translatedReq)
	h.runCombo(ctx, w, comboRun{
		request: translatedReq, detect: detect, models: comboModels, strategy: strategy, name: comboName, stickyLimit: stickyLimit,
		stream: isStream, translate: true, endpoint: "/v1/messages", writeError: handlerutil.WriteAnthropicJSONError,
	})
}

type comboRun struct {
	request     map[string]any
	detect      []byte // the request as JSON, to find the capabilities it needs
	models      []string
	strategy    string
	name        string
	stickyLimit int
	stream      bool
	translate   bool
	endpoint    string
	writeError  func(http.ResponseWriter, int, string)
}

// runCombo tries each model of a combo, and each usable account of a model.
func (h *ChatHandler) runCombo(ctx context.Context, w http.ResponseWriter, run comboRun) {
	cw := newCommittedResponseWriter(w)
	var lastErr error
	var pause *pausedError // the pause that ends first
	var earliestRetryAfter string
	busy := false
	// Accounts that failed during this request; the remaining combo models must
	// not use them again (same account = same quota).
	var excludeIDs []string

	comboModels := h.applyComboStrategy(run.strategy, run.models, run.name, run.stickyLimit, detectNewTurn(run.detect))
	// Models that can handle the request (vision, pdf) go first.
	if required := DetectRequiredCapabilities(run.detect); len(required) > 0 {
		reordered := ReorderByCapabilities(comboModels, required)
		if reordered[0] != comboModels[0] {
			log.Info("combo", "auto-switch", "caps", keysString(required), "model", reordered[0])
		}
		comboModels = reordered
	}
	skip := func(err error) {
		var p *pausedError
		if errors.As(err, &p) && (pause == nil || p.Until.Before(pause.Until)) {
			pause = p
		}
	}

	// If every model fails, retry the whole pass once after a bounded
	// Retry-After wait so a short provider blip does not reach the client.
	for pass := 0; pass < 2; pass++ {
		if pass > 0 {
			wait := comboRetryAfter(earliestRetryAfter)
			if wait == 0 {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			lastErr, pause, earliestRetryAfter, excludeIDs = nil, nil, "", nil
		}

		for _, entry := range comboModels {
			info := h.resolveModelEntry(entry)
			if info == nil || !providers.IsProviderEnabled(info.Provider) {
				continue
			}
			if readyAt, ok := h.Repo.ProviderReadyAt(info.Provider, info.Model); !ok {
				log.Warn("combo", "skip, all accounts are resting", "provider", info.Provider, "model", info.Model)
				skip(h.pool.allResting(info.Provider, info.Model, readyAt))
				continue
			}
			release, err := h.pool.admit(info.Provider, info.Model)
			if err != nil {
				log.Warn("combo", "skip, paused", "provider", info.Provider, "model", info.Model)
				skip(err)
				continue
			}
			request := maps.Clone(run.request)
			request["model"] = info.Model
			body, err := json.Marshal(request)
			if err != nil {
				release()
				continue
			}
			res := h.runComboModel(ctx, cw, run, info, body, &excludeIDs)
			release()
			if res.done || ctx.Err() != nil {
				return
			}
			busy = busy || res.busy
			if res.err == nil {
				continue
			}
			lastErr = h.routeError(info.Provider, info.Model, res.err)
			skip(lastErr)
			var ue *upstreamError
			if errors.As(res.err, &ue) && ue != nil {
				if ra := extractRetryAfter(ue.Body); isEarlierRetryAfter(ra, earliestRetryAfter) {
					earliestRetryAfter = ra
				}
			}
		}
		if lastErr == nil || ctx.Err() != nil {
			break
		}
	}

	if cw.IsCommitted() {
		return
	}
	switch {
	case pause != nil && !busy:
		writeForwardError(cw, pause, run.writeError)
	case lastErr == nil && busy:
		writeForwardError(cw, errAccountsBusy, run.writeError)
	default:
		writeForwardError(cw, lastErr, run.writeError)
	}
}

type comboResult struct {
	done bool // answered, or nothing more may be written
	busy bool
	err  error
}

// runComboModel tries the accounts of one combo model.
func (h *ChatHandler) runComboModel(ctx context.Context, cw *committedResponseWriter, run comboRun, info *ModelInfo, body []byte, excludeIDs *[]string) (res comboResult) {
	attempt := h.newAttempt(info.Provider, info.Model)
	cfg, known := providers.KnownProviders[info.Provider]
	noAuth := known && (cfg.NoAuth || cfg.DefaultAPIKey != "")
	for try := 0; try < maxFallbackAttempts; try++ {
		var exclude []string
		if !noAuth {
			exclude = *excludeIDs
		}
		connID, connData := "", &ConnectionData{APIKey: cfg.DefaultAPIKey}
		if conn, data, err := h.getBestConnection(info.Provider, "", exclude, info.Model); err == nil && conn != nil && data != nil {
			connID, connData = conn.ID, data
		} else if !noAuth {
			return res
		}

		started := h.pool.now()
		var err error
		if info.Provider == "mimo-free" && run.endpoint == "/v1/chat/completions" {
			if err = h.MimoFreeChat(ctx, cw, body, run.stream, &streamMetrics{}); err == nil {
				h.accountSucceeded(info.Provider, info.Model, connID, started)
			}
		} else {
			err = h.tryForwardWithConnection(ctx, cw, info.Provider, info.Model, connID, connData, body, run.stream, run.translate, run.endpoint)
		}
		if errors.Is(err, errAccountsBusy) {
			// Another account or model may be free; a full one is not at fault.
			res.busy = true
			if noAuth {
				return res
			}
			*excludeIDs = append(*excludeIDs, connID)
			continue
		}
		if err == nil || cw.IsCommitted() || clientGone(ctx, err) {
			res.done = true
			return res
		}
		res.err = err
		more := attempt.accountCount() > len(*excludeIDs)+1
		next := attempt.fail(connID, connData, err, started, more)
		var ue *upstreamError
		if errors.As(err, &ue) && ue != nil && !h.isAccountError(info.Provider, ue) {
			return res // the request is at fault, so the account stays usable
		}
		if connID != "" {
			*excludeIDs = append(*excludeIDs, connID)
		}
		if !next || noAuth {
			return res
		}
	}
	return res
}

// soonestPause returns the pause that ends first when a pause kept a panel
// model from answering, and otherwise any failure.
func soonestPause(settled []*fusionResult) error {
	var pause *pausedError
	var other error
	for _, res := range settled {
		if res == nil || res.err == nil {
			continue
		}
		var p *pausedError
		if errors.As(res.err, &p) {
			if pause == nil || p.Until.Before(pause.Until) {
				pause = p
			}
			continue
		}
		other = res.err
	}
	if pause != nil {
		return pause
	}
	return other
}

// mustParseTime parses an RFC3339 timestamp. Returns zero time on error.
func mustParseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// comboRetryWaitCap bounds how long a fully-failed combo pass will hold the
// request before retrying. Longer upstream Retry-After values are surfaced via
// the Retry-After header instead so the client decides.
const comboRetryWaitCap = 8 * time.Second

// comboRetryAfter returns how long to wait before retrying a fully-failed
// combo pass. It honors the earliest upstream Retry-After, capped at
// comboRetryWaitCap. Returns 0 (no retry) when there is no usable Retry-After
// or the wait would exceed the cap.
func comboRetryAfter(retryAfter string) time.Duration {
	if retryAfter == "" {
		return 0
	}
	until := mustParseTime(retryAfter)
	if until.IsZero() {
		return 0
	}
	sec := int((time.Until(until) + time.Second - 1) / time.Second)
	if sec < 1 {
		sec = 1
	}
	if sec > int(comboRetryWaitCap/time.Second) {
		return 0
	}
	return time.Duration(sec) * time.Second
}

// isEarlierRetryAfter compares RFC3339 retryAfter timestamps chronologically
// rather than lexicographically (so timezone offsets and fractional seconds compare accurately).
func isEarlierRetryAfter(candidate, current string) bool {
	if candidate == "" {
		return false
	}
	if current == "" {
		return true
	}
	candTime := mustParseTime(candidate)
	currTime := mustParseTime(current)
	if !candTime.IsZero() && !currTime.IsZero() {
		return candTime.Before(currTime)
	}
	if !candTime.IsZero() {
		return true
	}
	return candidate < current
}

// ---- Fusion (parallel fan-out + judge synthesis) ----

// fusionResult holds a single panel model's response.
type fusionResult struct {
	model string
	body  []byte
	ok    bool
	err   error
}

// FusionTuning tunes parallel-collection behavior of combo fusion.
// Matches JS FUSION_DEFAULTS in open-sse/services/combo.js.
type FusionTuning struct {
	MinPanel           int `json:"minPanel"`
	StragglerGraceMs   int `json:"stragglerGraceMs"`
	PanelHardTimeoutMs int `json:"panelHardTimeoutMs"`
}

var fusionDefaults = FusionTuning{
	MinPanel:           2,
	StragglerGraceMs:   8000,
	PanelHardTimeoutMs: 90000,
}

// handleFusion implements combo fusion: parallel model fan-out + judge synthesis.
// Matches JS handleFusionChat in combo.js.
func (h *ChatHandler) handleFusion(ctx context.Context, w http.ResponseWriter, body []byte, comboModels []string, strategy string, isStream bool, translateResponse bool, comboName string, stickyLimit int) {
	cw := newCommittedResponseWriter(w)
	panel := h.ApplyComboStrategy(strategy, comboModels, comboName, stickyLimit)
	if len(panel) == 0 {
		handlerutil.WriteJSONError(cw, http.StatusBadRequest, "fusion combo has no models")
		return
	}
	if len(panel) == 1 {
		h.handleComboFallback(ctx, cw, body, panel, "fallback", isStream, translateResponse, comboName, stickyLimit)
		return
	}

	// Build panel body: strip tools → prose, force non-streaming
	var panelBody map[string]any
	if err := json.Unmarshal(body, &panelBody); err != nil {
		handlerutil.WriteJSONError(cw, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if msgs, ok := panelBody["messages"].([]any); ok {
		panelBody["messages"] = flattenToolHistory(msgs)
	}
	panelBody["stream"] = false
	delete(panelBody, "tools")
	delete(panelBody, "tool_choice")
	panelJSON, err := json.Marshal(panelBody)
	if err != nil {
		handlerutil.WriteJSONError(cw, http.StatusInternalServerError, "failed to marshal panel body")
		return
	}

	// Fan-out panel calls with cancellation so stragglers stop consuming quota once settled.
	ft := fusionDefaults
	panelCtx, cancelPanel := context.WithCancel(ctx)
	calls := make([]func() *fusionResult, len(panel))
	for i, entry := range panel {
		calls[i] = h.makePanelCall(panelCtx, panelJSON, entry)
	}

	settled := collectPanel(panelCtx, calls, ft)
	cancelPanel()

	var answers []fusionAnswer
	judgeModel := ""
	for i, res := range settled {
		if res == nil || !res.ok {
			continue
		}
		text := extractPanelText(res.body)
		if text == "" {
			continue
		}
		if judgeModel == "" {
			judgeModel = panel[i]
		}
		answers = append(answers, fusionAnswer{model: panel[i], text: text})
	}
	if judgeModel == "" {
		judgeModel = panel[0]
	}

	// Degradation
	if len(answers) == 0 {
		write := handlerutil.WriteJSONError
		if translateResponse {
			write = handlerutil.WriteAnthropicJSONError
		}
		writeForwardError(cw, soonestPause(settled), write)
		return
	}
	if len(answers) == 1 {
		h.handleComboFallback(ctx, cw, body, []string{answers[0].model}, "fallback", isStream, translateResponse, comboName, stickyLimit)
		return
	}

	// Judge synthesizes final answer
	judgeBody := appendUserTurn(body, buildJudgePrompt(answers))

	var ub map[string]any
	if err := json.Unmarshal(judgeBody, &ub); err != nil {
		log.Error("fusion", "unmarshal judge body failed", "error", err)
		handlerutil.WriteJSONError(cw, http.StatusInternalServerError, "failed to parse judge request")
		return
	}
	ub["model"] = judgeModel
	if isStream {
		ub["stream"] = true
	} else {
		delete(ub, "stream")
	}
	judgeJSON, err := json.Marshal(ub)
	if err != nil {
		log.Error("combo", "marshal judge body failed", "error", err)
		handlerutil.WriteJSONError(cw, http.StatusInternalServerError, "failed to marshal judge request")
		return
	}

	modelInfo := h.resolveModelEntry(judgeModel)
	if modelInfo == nil {
		handlerutil.WriteJSONError(cw, http.StatusBadGateway, fmt.Sprintf("unresolved judge model: %s", judgeModel))
		return
	}
	h.handleSingleModel(ctx, cw, judgeJSON, modelInfo, isStream, translateResponse)
}

// ResetComboState clears the sticky state for combos
func (h *ChatHandler) ResetComboState(comboName string) {
	h.stickyMu.Lock()
	defer h.stickyMu.Unlock()
	if h.stickyState == nil {
		h.stickyState = make(map[string]*comboStickyState)
	}
	if comboName != "" {
		delete(h.stickyState, comboName)
	} else {
		h.stickyState = make(map[string]*comboStickyState)
	}
}
