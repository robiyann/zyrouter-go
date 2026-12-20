package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestScanStreamChunks(t *testing.T) {
	streamData := []byte("data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n")
	buf := bytes.NewBuffer(streamData)

	var chunks [][]byte
	err := ScanStream(buf, func(chunk []byte) {
		chunks = append(chunks, chunk)
	})

	if err != nil {
		t.Fatalf("ScanStream failed: %v", err)
	}

	if len(chunks) != 2 {
		t.Errorf("expected 2 chunks, got %d", len(chunks))
	}
	if !bytes.Equal(chunks[1], []byte("[DONE]")) {
		t.Errorf("expected last chunk to be [DONE], got %s", string(chunks[1]))
	}
}

func TestScanStreamAccumulatesEvents(t *testing.T) {
	// Multi-line data payload, keep-alive, comment, and CRLF endings.
	streamData := []byte(": keep-alive\r\n" +
		"data: {\"a\":1,\r\n" +
		"data: \"b\":2}\r\n" +
		"\r\n" +
		"data: \r\n" +
		"\r\n" +
		"data: [DONE]\r\n")
	buf := bytes.NewBuffer(streamData)

	var chunks [][]byte
	err := ScanStream(buf, func(chunk []byte) {
		chunks = append(chunks, chunk)
	})

	if err != nil {
		t.Fatalf("ScanStream failed: %v", err)
	}
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d: %q", len(chunks), chunks)
	}
	// Multi-line payload is joined with a newline.
	want := "{\"a\":1,\n\"b\":2}"
	if string(chunks[0]) != want {
		t.Errorf("expected %q, got %q", want, string(chunks[0]))
	}
	if string(chunks[1]) != "[DONE]" {
		t.Errorf("expected last chunk [DONE], got %q", string(chunks[1]))
	}
}

type mockFlusher struct {
	bytes.Buffer
	flushed bool
}

func (f *mockFlusher) Flush() {
	f.flushed = true
}

func TestStreamWriterAndWriteChunk(t *testing.T) {
	// Test StreamWriter with a flusher
	flusher := &mockFlusher{}
	sw := NewStreamWriter(flusher)

	n, err := sw.WriteChunk([]byte("hello"))
	if err != nil {
		t.Fatalf("WriteChunk failed: %v", err)
	}
	expected := "data: hello\n\n"
	if flusher.String() != expected {
		t.Errorf("expected output %q, got %q", expected, flusher.String())
	}
	if n != len(expected) {
		t.Errorf("expected length %d, got %d", len(expected), n)
	}
	if !flusher.flushed {
		t.Errorf("expected flusher to be called")
	}

	// Test WriteChunk directly
	flusher2 := &mockFlusher{}
	n2, err2 := WriteChunk(flusher2, []byte("world"))
	if err2 != nil {
		t.Fatalf("WriteChunk failed: %v", err2)
	}
	expected2 := "data: world\n\n"
	if flusher2.String() != expected2 {
		t.Errorf("expected output %q, got %q", expected2, flusher2.String())
	}
	if n2 != len(expected2) {
		t.Errorf("expected length %d, got %d", len(expected2), n2)
	}
	if !flusher2.flushed {
		t.Errorf("expected flusher to be called")
	}
}

type errorWriter struct{}

func (ew *errorWriter) Write(p []byte) (n int, err error) {
	return 0, errors.New("write error")
}

func TestStreamWriterErrors(t *testing.T) {
	ew := &errorWriter{}
	sw := NewStreamWriter(ew)

	_, err := sw.WriteChunk([]byte("hello"))
	if err == nil {
		t.Error("expected error, got nil")
	}

	_, err2 := WriteChunk(ew, []byte("hello"))
	if err2 == nil {
		t.Error("expected error, got nil")
	}
}

type trailingErrorReader struct {
	data   []byte
	offset int
	err    error
}

func (r *trailingErrorReader) Read(p []byte) (n int, err error) {
	if r.offset < len(r.data) {
		n = copy(p, r.data[r.offset:])
		r.offset += n
		return n, nil
	}
	return 0, r.err
}

func TestSSECopy_CompletesOnDone(t *testing.T) {
	// Stream contains data: [DONE], followed by trailing context.Canceled error.
	// SSECopy should return nil because [DONE] marks clean completion.
	streamData := []byte("data: {\"choices\":[{\"delta\":{\"content\":\"test\"}}]}\n\ndata: [DONE]\n\n")
	upstream := &trailingErrorReader{
		data: streamData,
		err:  context.Canceled,
	}
	rec := httptest.NewRecorder()
	var collected []byte
	err := SSECopy(rec, upstream, rec, func(chunk []byte) {
		collected = append(collected, chunk...)
	})
	if err != nil {
		t.Fatalf("expected nil error on [DONE] stream, got: %v", err)
	}
	if !bytes.Contains(collected, []byte("[DONE]")) {
		t.Fatalf("expected collected bytes to contain [DONE]")
	}
}

func TestSSECopy_ReturnsErrorWhenInterruptedBeforeDone(t *testing.T) {
	// Stream interrupted before [DONE] is reached.
	streamData := []byte("data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
	upstream := &trailingErrorReader{
		data: streamData,
		err:  context.Canceled,
	}
	rec := httptest.NewRecorder()
	err := SSECopy(rec, upstream, rec, nil)
	if err == nil {
		t.Fatalf("expected error when stream interrupted before [DONE], got nil")
	}
}

func TestSSECopy_SanitizesProviderErrorEvent(t *testing.T) {
	upstream := strings.NewReader("data: {\"error\":{\"message\":\"account banned\",\"type\":\"auth_error\"}}\n\n")
	rec := httptest.NewRecorder()
	if err := SSECopy(rec, upstream, rec, nil); err != nil {
		t.Fatalf("SSECopy: %v", err)
	}
	if strings.Contains(rec.Body.String(), "account banned") || strings.Contains(rec.Body.String(), "auth_error") {
		t.Fatalf("provider error leaked through SSE: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "upstream_unavailable") {
		t.Fatalf("missing safe SSE error: %s", rec.Body.String())
	}
}

func TestWriteSSEHeaders_IncludesNoTransformAndNoAccelBuffering(t *testing.T) {
	rec := httptest.NewRecorder()
	_ = WriteSSEHeaders(rec)
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache, no-transform" {
		t.Fatalf("Cache-Control = %q, want %q", cc, "no-cache, no-transform")
	}
	if xab := rec.Header().Get("X-Accel-Buffering"); xab != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want %q", xab, "no")
	}
}

func TestSSECopy_CoalescesBatchedTextDeltasPreservingExactText(t *testing.T) {
	parts := []string{"Hel", "lo ", "band", "width ", "sav", "er!"}
	var rawBuf strings.Builder
	for i, part := range parts {
		roleField := ""
		if i == 0 {
			roleField = `"role":"assistant",`
		}
		rawBuf.WriteString(`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":1700000000,"model":"demo","choices":[{"index":0,"delta":{` + roleField + `"content":"` + part + `"},"finish_reason":null}]}` + "\n\n")
	}
	rawBuf.WriteString(`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":1700000000,"model":"demo","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n")
	rawBuf.WriteString("data: [DONE]\n\n")
	raw := rawBuf.String()

	rec := httptest.NewRecorder()
	if err := SSECopy(rec, strings.NewReader(raw), rec, nil); err != nil {
		t.Fatalf("SSECopy: %v", err)
	}
	out := rec.Body.String()
	if len(out) >= (len(raw)*3)/4 {
		t.Fatalf("expected coalesced SSE output to shrink by >25%%, got %d bytes vs %d raw bytes:\n%s", len(out), len(raw), out)
	}

	var gotText strings.Builder
	sawStop := false
	sawDone := false
	for _, block := range strings.Split(strings.TrimSpace(out), "\n\n") {
		line := strings.TrimSpace(block)
		if line == "data: [DONE]" {
			sawDone = true
			continue
		}
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &chunk); err != nil {
			t.Fatalf("unmarshal emitted chunk %q: %v", line, err)
		}
		if len(chunk.Choices) == 1 {
			gotText.WriteString(chunk.Choices[0].Delta.Content)
			if chunk.Choices[0].FinishReason != nil && *chunk.Choices[0].FinishReason == "stop" {
				sawStop = true
			}
		}
	}
	if gotText.String() != "Hello bandwidth saver!" {
		t.Fatalf("reconstructed text = %q, want %q", gotText.String(), "Hello bandwidth saver!")
	}
	if !sawStop || !sawDone {
		t.Fatalf("missing terminal markers: sawStop=%v sawDone=%v", sawStop, sawDone)
	}
}

func TestSSECopy_CoalescesSeparateRapidReadsAfterInstantFirstToken(t *testing.T) {
	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		tokens := []string{"First ", "sec", "ond ", "thi", "rd ", "fou", "rth!"}
		for i, tok := range tokens {
			if i > 0 {
				time.Sleep(3 * time.Millisecond)
			}
			_, _ = pw.Write([]byte(`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"` + tok + `"},"finish_reason":null}]}` + "\n\n"))
		}
		_, _ = pw.Write([]byte("data: [DONE]\n\n"))
	}()

	rec := httptest.NewRecorder()
	var emitted int
	if err := SSECopy(rec, pr, rec, func(chunk []byte) {
		if !bytes.Contains(chunk, []byte("[DONE]")) {
			emitted++
		}
	}); err != nil {
		t.Fatalf("SSECopy: %v", err)
	}
	// 7 separate token writes at 3ms intervals must coalesce into fewer than 7 SSE frames.
	if emitted >= 7 {
		t.Fatalf("expected rapid 3ms token writes to coalesce (< 7 frames), got %d frames", emitted)
	}
}
