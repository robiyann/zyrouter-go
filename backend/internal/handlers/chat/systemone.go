package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"zyrouter/backend/internal/handlerutil"
)

// HandleSystemOne handles TypeSafe AI / Jev System One typed decision requests.
func (h *ChatHandler) HandleSystemOne(w http.ResponseWriter, r *http.Request) {
	body, err := readSystemOneBody(r)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	var input struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &input); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	rawModel := strings.TrimSpace(input.Model)
	if rawModel == "" {
		rawModel = "jev-1.13-free"
	}

	modelInfo, err := h.resolveClientModel(rawModel)
	if err != nil {
		handlerutil.WriteJSONError(w, modelResolutionStatus(err), err.Error())
		return
	}

	if len(modelInfo.ComboModels) > 0 {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "SystemOne API does not support combo models")
		return
	}

	if err := h.validateRequestPolicy(r, rawModel, modelInfo); err != nil {
		handlerutil.WriteJSONError(w, http.StatusForbidden, fmt.Sprintf("Forbidden: %v", err))
		return
	}

	if err := h.validateRequestRateLimit(r); err != nil {
		handlerutil.WriteJSONError(w, limitErrorStatus(err), err.Error())
		return
	}

	var bodyMap map[string]any
	if err := json.Unmarshal(body, &bodyMap); err == nil {
		bodyMap["model"] = modelInfo.Model
		if normalized, err := json.Marshal(bodyMap); err == nil {
			body = normalized
		}
	}

	cw := newCommittedResponseWriter(w)
	forwardErr := h.handleAccountFallback(context.WithValue(r.Context(), publicModelContextKey{}, rawModel), cw, modelInfo.Provider, modelInfo.Model, modelInfo.ConnectionID, body, false, false, "/v1/systemone")
	if forwardErr != nil {
		if !cw.IsCommitted() {
			writeForwardError(cw, forwardErr, handlerutil.WriteJSONError)
		}
		return
	}
}

func readSystemOneBody(r *http.Request) ([]byte, error) {
	var body map[string]any
	if err := handlerutil.DecodeJSON(r, &body); err != nil || body == nil {
		return nil, fmt.Errorf("invalid JSON body")
	}
	return json.Marshal(body)
}
