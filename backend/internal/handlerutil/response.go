package handlerutil

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"zyrouter/backend/internal/constants"
)

// DecodeJSON decodes exactly one JSON value. Rejecting trailing values avoids
// ambiguous request parsing while preserving forward compatibility for fields
// that individual handlers do not use.
func DecodeJSON(r *http.Request, dst any) error {
	if r == nil || r.Body == nil {
		return io.EOF
	}
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("request contains multiple JSON values")
		}
		return err
	}
	return nil
}

// errorTypes maps HTTP status codes to OpenAI-compatible error types and codes.
var errorTypes = map[int]struct {
	errType string
	errCode string
}{
	http.StatusBadRequest:          {errType: "invalid_request_error", errCode: "bad_request"},
	http.StatusUnauthorized:        {errType: "authentication_error", errCode: "invalid_api_key"},
	http.StatusPaymentRequired:     {errType: "billing_error", errCode: "payment_required"},
	http.StatusForbidden:           {errType: "permission_error", errCode: "insufficient_quota"},
	http.StatusNotFound:            {errType: "invalid_request_error", errCode: "model_not_found"},
	http.StatusMethodNotAllowed:    {errType: "invalid_request_error", errCode: "method_not_allowed"},
	http.StatusNotAcceptable:       {errType: "invalid_request_error", errCode: "model_not_supported"},
	http.StatusTooManyRequests:     {errType: "rate_limit_error", errCode: "rate_limit_exceeded"},
	http.StatusInternalServerError: {errType: "server_error", errCode: "internal_server_error"},
	http.StatusBadGateway:          {errType: "server_error", errCode: "bad_gateway"},
	http.StatusServiceUnavailable:  {errType: "server_error", errCode: "service_unavailable"},
	http.StatusGatewayTimeout:      {errType: "server_error", errCode: "gateway_timeout"},
}

// UpstreamPausedMessage starts the one 503 message that clients may read: it
// carries no upstream detail and says when to come back.
const UpstreamPausedMessage = "the upstream provider is not responding"

func buildJSONErrorPayload(status int, message string) (string, string, string) {
	paused := status == http.StatusServiceUnavailable && strings.HasPrefix(message, UpstreamPausedMessage)
	if status >= http.StatusInternalServerError && !paused {
		message = "Internal server error."
	}
	errType := "invalid_request_error"
	errCode := fmt.Sprintf("%d", status)
	if t, ok := errorTypes[status]; ok {
		errType = t.errType
		errCode = t.errCode
	}
	if paused {
		errCode = "upstream_paused"
	}
	lowerMsg := strings.ToLower(message)
	if strings.Contains(message, "provider_prefix_forbidden") {
		errCode = "provider_prefix_forbidden"
	} else if strings.Contains(message, "model_alias_required") {
		errCode = "model_alias_required"
	} else if strings.HasPrefix(strings.TrimSpace(lowerMsg), "user_banned:") {
		errCode = "user_banned"
		message = strings.TrimSpace(strings.TrimSpace(message[len("user_banned:"):]))
	} else if status == http.StatusTooManyRequests && strings.Contains(lowerMsg, "accounts are busy") {
		errCode = "accounts_busy"
	} else if status == http.StatusForbidden && strings.Contains(lowerMsg, "api key has expired") {
		errCode = "key_expired"
	} else if status == http.StatusForbidden && strings.Contains(lowerMsg, "api key token budget is used up") {
		errCode = "budget_exhausted"
	} else if status == http.StatusForbidden && strings.Contains(lowerMsg, "api key is paused") {
		errCode = "key_paused"
	} else if status == http.StatusForbidden {
		if strings.Contains(lowerMsg, "not permitted to access this model") || strings.Contains(lowerMsg, "not enabled for this account type") || strings.Contains(lowerMsg, "no account type assigned") {
			errCode = "model_not_allowed"
		} else if !strings.Contains(lowerMsg, "quota") {
			errCode = "permission_denied"
		}
	}
	return message, errType, errCode
}

// WriteJSONError writes a standardized JSON error response with status-code-aware
// error types matching OpenAI API conventions.
func WriteJSONError(w http.ResponseWriter, status int, message string) {
	// Never expose implementation details (database paths, SQL errors, provider
	// responses, or stack traces) through a server error. Detailed diagnostics
	// belong in server logs with the request ID.
	message, errType, errCode := buildJSONErrorPayload(status, message)
	w.Header().Set(constants.HeaderContentType, constants.ContentTypeJSON)
	w.WriteHeader(status)

	errResp := map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    errType,
			"code":    errCode,
		},
	}
	jsonBytes, err := json.Marshal(errResp)
	if err != nil {
		w.Write([]byte(`{"error":{"message":"internal error","type":"server_error","code":"internal_server_error"}}`))
		return
	}
	w.Write(jsonBytes)
}

// WriteAnthropicJSONError writes an Anthropic Messages API compatible error
// envelope (top-level "type": "error") while keeping error.code for callers.
func WriteAnthropicJSONError(w http.ResponseWriter, status int, message string) {
	message, errType, errCode := buildJSONErrorPayload(status, message)
	if errType == "server_error" {
		errType = "api_error"
	}
	w.Header().Set(constants.HeaderContentType, constants.ContentTypeJSON)
	w.WriteHeader(status)

	errResp := map[string]any{
		"type": "error",
		"error": map[string]any{
			"type":    errType,
			"message": message,
			"code":    errCode,
		},
	}
	jsonBytes, err := json.Marshal(errResp)
	if err != nil {
		w.Write([]byte(`{"type":"error","error":{"type":"api_error","message":"internal error","code":"internal_server_error"}}`))
		return
	}
	w.Write(jsonBytes)
}

// WriteUpstreamError writes the only public error shape allowed for provider
// failures. Provider status codes, bodies, messages, error types, and retry
// metadata must never cross the gateway boundary.
func WriteUpstreamError(w http.ResponseWriter) {
	w.Header().Set(constants.HeaderContentType, constants.ContentTypeJSON)
	w.WriteHeader(http.StatusBadGateway)
	_, _ = w.Write([]byte(`{"error":{"message":"Upstream service unavailable.","type":"server_error","code":"upstream_unavailable"}}`))
}

// WriteJSON writes a JSON response with the given status code and body.
func WriteJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set(constants.HeaderContentType, constants.ContentTypeJSON)
	w.WriteHeader(status)
	jsonBytes, err := json.Marshal(data)
	if err != nil {
		w.Write([]byte(`{"error":{"message":"internal error","type":"invalid_request_error","code":500}}`))
		return
	}
	w.Write(jsonBytes)
}

// UpdateModelInBody returns a copy of body with the "model" field set to modelName.
func UpdateModelInBody(body []byte, modelName string) []byte {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil || m == nil {
		return body
	}
	m["model"] = modelName
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// SetAuthHeader applies the provider's auth scheme to the request.
func SetAuthHeader(req *http.Request, apiKey, authHeader, authScheme string) {
	if authHeader == "" {
		authHeader = "Authorization"
	}
	switch authScheme {
	case "bearer":
		req.Header.Set(authHeader, "Bearer "+apiKey)
	case "raw":
		req.Header.Set(authHeader, apiKey)
	default:
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
}

// GetString safely extracts a string value from a map[string]any by key.
func GetString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}
