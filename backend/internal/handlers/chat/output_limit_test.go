package chat

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestRetryLowersOnlyTheRouterOutputLimit(t *testing.T) {
	rejected := &upstreamError{StatusCode: http.StatusBadRequest, Body: []byte(`{"error":"max_tokens is too large"}`)}
	body, ok := retryUnsupportedParameters(rejected, []byte(`{"model":"m"}`))
	var request map[string]any
	if !ok || json.Unmarshal(body, &request) != nil || request["max_tokens"] != float64(8192) {
		t.Fatalf("expected a retry with 8192, got %v %s", ok, body)
	}
	for _, sent := range []string{`{"max_tokens":50000}`, `{"max_completion_tokens":50000}`} {
		if body, ok := retryUnsupportedParameters(rejected, []byte(sent)); ok {
			t.Errorf("client limit was replaced: %s", body)
		}
	}
}
