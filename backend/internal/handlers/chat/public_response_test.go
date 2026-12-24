package chat

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicResponseHidesUpstreamIdentity(t *testing.T) {
	for name, tc := range map[string]struct {
		contentType string
		writes      []string
		keep        []string
	}{
		"json": {"application/json", []string{`{"id":"x","object":"chat.completion","model":"SECRET-m","provider":"SECRET-p","x_meta":{"acc":"SECRET"},`,
			`"choices":[{"message":{"content":"the model said \"provider\""}}],"usage":{"total_tokens":3,"cost":0.5}}`},
			[]string{`"model":"alias"`, `the model said \"provider\"`, `"total_tokens":3`}},
		"sse split inside a frame": {"text/event-stream", []string{"data: {\"model\":\"SEC", "RET-m\",\"provider\":\"SECRET-p\",\"choices\":[{\"delta\":{\"content\":\"hai\"}}]}\n\ndata: [DO", "NE]\n\n"},
			[]string{`"model":"alias"`, `"content":"hai"`, "\n\ndata: [DONE]\n\n"}},
		"anthropic": {"text/event-stream", []string{"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"SECRET-m\",\"role\":\"assistant\"}}\n\n"},
			[]string{"event: message_start\ndata: ", `"model":"alias"`, `"role":"assistant"`}},
		"unterminated last line": {"text/event-stream", []string{`data: {"model":"SECRET-m","choices":[]}`}, []string{`"model":"alias"`}},
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			w := newPublicResponseWriter(rec, "alias")
			w.Header().Set("Content-Type", tc.contentType)
			w.Header().Set("Content-Length", "999")
			w.WriteHeader(http.StatusOK)
			for _, part := range tc.writes {
				if n, err := w.Write([]byte(part)); err != nil || n != len(part) {
					t.Fatalf("Write returned %d, %v", n, err)
				}
			}
			w.finish()
			got := rec.Body.String()
			if strings.Contains(got, "SECRET") || strings.Contains(got, "cost") || rec.Header().Get("Content-Length") != "" {
				t.Fatalf("upstream identity or stale length left in %q", got)
			}
			for _, want := range tc.keep {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q in %q", want, got)
				}
			}
		})
	}
}

func TestPublicResponseLeavesOtherContentAlone(t *testing.T) {
	rec := httptest.NewRecorder()
	w := newPublicResponseWriter(rec, "alias")
	w.Header().Set("Content-Type", "audio/mpeg")
	_, _ = w.Write([]byte(`{"model":"x"}`))
	w.finish()
	if rec.Body.String() != `{"model":"x"}` {
		t.Fatalf("body changed: %q", rec.Body.String())
	}
}

func BenchmarkPublicSSELine(b *testing.B) {
	line := []byte(`data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"up","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}` + "\n")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		publicSSELine(line, "alias")
	}
}
