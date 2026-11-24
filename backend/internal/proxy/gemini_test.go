package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"zyrouter/backend/internal/providers"
)

func TestForwardGemini_Bare429PromptRejectionRecoveryAnd400Fallback(t *testing.T) {
	t.Run("recovers when retry without systemInstruction succeeds", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			body, _ := io.ReadAll(r.Body)
			var env struct {
				Request struct {
					SystemInstruction any `json:"system_instruction"`
				} `json:"request"`
			}
			_ = json.Unmarshal(body, &env)

			if n == 1 {
				if env.Request.SystemInstruction == nil {
					t.Errorf("expected systemInstruction on first attempt")
				}
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"code":429,"message":"Resource has been exhausted (e.g. check quota).","status":"RESOURCE_EXHAUSTED"}}`))
				return
			}
			if env.Request.SystemInstruction != nil {
				t.Errorf("expected systemInstruction moved out on retry")
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]}}]}}`))
		}))
		defer srv.Close()

		cfg := &providers.ProviderConfig{BaseURL: srv.URL}
		reqBody := `{"model":"gemini-3-flash","messages":[{"role":"system","content":"be helpful"},{"role":"user","content":"hi"}]}`
		resp, err := ForwardGemini(context.Background(), srv.Client(), cfg, "tok", reqBody, false, "proj-1", "gemini-3-flash")
		if err != nil {
			t.Fatalf("expected recovery on retry, got err: %v", err)
		}
		resp.Body.Close()
		if calls.Load() != 2 {
			t.Errorf("expected 2 upstream calls, got %d", calls.Load())
		}
	})

	t.Run("classifies persistent bare 429 as 400 request-scoped", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":429,"message":"Resource has been exhausted (e.g. check quota).","status":"RESOURCE_EXHAUSTED"}}`))
		}))
		defer srv.Close()

		cfg := &providers.ProviderConfig{BaseURL: srv.URL}
		reqBody := `{"model":"gemini-3-flash","messages":[{"role":"system","content":"be helpful"},{"role":"user","content":"hi"}]}`
		_, err := ForwardGemini(context.Background(), srv.Client(), cfg, "tok", reqBody, false, "proj-1", "gemini-3-flash")
		var upErr *UpstreamError
		if !errors.As(err, &upErr) {
			t.Fatalf("expected *UpstreamError, got %v", err)
		}
		if upErr.StatusCode != http.StatusBadRequest {
			t.Errorf("expected status 400 for persistent bare 429, got %d", upErr.StatusCode)
		}
	})
}
