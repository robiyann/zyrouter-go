package shared

import "testing"

func TestResponseBuf_EmitsLiveOutputTokens(t *testing.T) {
	var emitted int
	buf := &ResponseBuf{
		OnOutputTokens: func(delta int) {
			emitted += delta
		},
	}

	// OpenAI/Mistral SSE delta chunk (20 bytes inside "content" -> 5 tokens)
	_, _ = buf.Write([]byte(`data: {"choices":[{"delta":{"content":"Hello realtime world"}}]}` + "\n\n"))
	// Reasoning delta chunk (16 bytes inside "reasoning_content" -> 4 tokens)
	_, _ = buf.Write([]byte(`data: {"choices":[{"delta":{"reasoning_content":"Thinking step 01"}}]}` + "\n\n"))
	// Terminal sentinel
	_, _ = buf.Write([]byte("data: [DONE]\n\n"))

	if emitted != 9 || buf.LiveTokensEmitted() != 9 {
		t.Fatalf("expected 9 live output tokens, got emitted=%d recorded=%d", emitted, buf.LiveTokensEmitted())
	}
	if !buf.SawTerminalSentinel() {
		t.Fatal("expected SawTerminalSentinel() to be true")
	}
}
