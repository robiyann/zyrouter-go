package chat

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

const rejectedParamTTL = time.Hour

// droppableParams only tune a request, so it still means the same without them.
// Fields such as tools or response_format are left out on purpose: dropping
// those would silently change what the client asked for.
var droppableParams = []string{
	"thinking", "reasoning", "reasoning_effort", "enable_thinking", "chat_template_kwargs", "verbosity",
	"stream_options", "parallel_tool_calls", "seed", "logprobs", "top_logprobs", "logit_bias",
	"top_k", "min_p", "repetition_penalty", "store", "metadata", "user", "service_tier",
	"prompt_cache_key", "prompt_cache_retention", "safety_identifier",
}

// namedRejectedParams returns the droppable fields a 400 names as unsupported.
// explicit means the provider rejects the field itself and not just its value.
func namedRejectedParams(err error) (names []string, explicit bool) {
	var ue *upstreamError
	if !errors.As(err, &ue) || ue == nil || ue.StatusCode != http.StatusBadRequest {
		return nil, false
	}
	var parsed struct {
		Error json.RawMessage `json:"error"`
	}
	var detail struct {
		Param string `json:"param"`
		Code  any    `json:"code"`
	}
	if json.Unmarshal(ue.Body, &parsed) == nil {
		_ = json.Unmarshal(parsed.Error, &detail)
	}
	explicit = detail.Code == "unsupported_parameter" || detail.Code == "unknown_parameter"
	text := strings.ToLower(extractErrorText(ue.Body))
	if !explicit && !strings.Contains(text, "unsupported") && !strings.Contains(text, "not supported") {
		return nil, false
	}
	for _, name := range droppableParams {
		// Without param, the name must be quoted: "user" and "store" are also plain words.
		if detail.Param == name || (detail.Param == "" &&
			(strings.Contains(text, `"`+name+`"`) || strings.Contains(text, "'"+name+"'") || strings.Contains(text, "`"+name+"`"))) {
			names = append(names, name)
		}
	}
	return names, explicit
}

// dropParams removes top-level fields and reports which ones were present.
func dropParams(body []byte, names []string) ([]byte, []string) {
	if len(names) == 0 {
		return body, nil
	}
	var request map[string]json.RawMessage
	if json.Unmarshal(body, &request) != nil {
		return body, nil
	}
	var dropped []string
	for _, name := range names {
		if _, ok := request[name]; ok {
			delete(request, name)
			dropped = append(dropped, name)
		}
	}
	if len(dropped) == 0 {
		return body, nil
	}
	out, err := json.Marshal(request)
	if err != nil {
		return body, nil
	}
	return out, dropped
}

func rejectedParamKey(provider, model, name string) string {
	return provider + "\x00" + model + "\x00" + name
}

// rememberRejectedParams spares later requests the failed first attempt.
func (h *ChatHandler) rememberRejectedParams(provider, model string, names []string) {
	for _, name := range names {
		h.rejectedParams.Store(rejectedParamKey(provider, model, name), time.Now().Add(rejectedParamTTL))
	}
}

func (h *ChatHandler) knownRejectedParams(provider, model string) []string {
	var names []string
	for _, name := range droppableParams {
		key := rejectedParamKey(provider, model, name)
		if until, ok := h.rejectedParams.Load(key); ok {
			if time.Now().Before(until.(time.Time)) {
				names = append(names, name)
			} else {
				h.rejectedParams.Delete(key)
			}
		}
	}
	return names
}
