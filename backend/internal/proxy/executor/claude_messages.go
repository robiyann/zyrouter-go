package executor

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"time"

	"zyrouter/backend/internal/constants"
	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/proxy"
	"zyrouter/backend/internal/translator"
)

// handleClaudeMessagesStream pipes a Claude Messages SSE stream from upstream,
// translating chunks to OpenAI SSE format when the downstream client is an OpenAI client.
func handleClaudeMessagesStream(w http.ResponseWriter, req *Request, upstream io.Reader) error {
	if req.ClaudeClient {
		startTime := req.StartTime
		if startTime.IsZero() {
			startTime = time.Now()
		}
		hw := proxy.NewHeartbeatWriter(req.Ctx, w, 0)
		defer hw.Close()
		flusher := proxy.WriteSSEHeaders(hw)
		var streamUsage *translator.OpenAIUsage
		writeFrame := func(evType string, payload []byte) {
			markTTFT(req, startTime)
			var frame []byte
			if evType != "" {
				frame = append([]byte("event: "+evType+"\ndata: "), payload...)
			} else {
				frame = append([]byte("data: "), payload...)
			}
			frame = append(frame, '\n', '\n')
			if req.ResponseBuf != nil {
				_, _ = req.ResponseBuf.Write(frame)
			}
			_, _ = hw.Write(frame)
			if flusher != nil {
				flusher.Flush()
			}
			if acc := translator.AccumulateClaudeStreamUsage(streamUsage, payload); acc != nil {
				streamUsage = acc
				translator.SetUsage(req.Ctx, streamUsage)
			}
		}
		return proxy.ScanStreamEvents(upstream, func(upstreamEv proxy.SSEEvent) bool {
			if len(upstreamEv.Data) == 0 {
				return true
			}
			writeFrame(upstreamEv.Event, upstreamEv.Data)
			return true
		})
	}

	// Client requested OpenAI format (/v1/chat/completions) but upstream is Claude Messages SSE.
	// Translate each Claude SSE event into standard OpenAI chunk SSE (choices[0].delta).
	hw := proxy.NewHeartbeatWriter(req.Ctx, w, 0)
	defer hw.Close()
	flusher := proxy.WriteSSEHeaders(hw)

	model := req.ModelName
	if model == "" {
		model = "claude-3-5-sonnet"
	}
	state := &translator.ClaudeToOpenAIStreamState{
		Model: model,
	}
	doneSeen := false
	sawTerminal := false // saw message_delta (with stop_reason) or message_stop
	var writeErr error
	emit := func(payload []byte) {
		if doneSeen || writeErr != nil {
			return
		}
		if bytes.Contains(payload, []byte(`"message_delta"`)) || bytes.Contains(payload, []byte(`"message_stop"`)) {
			sawTerminal = true
		}
		trimmed := bytes.TrimSpace(payload)
		if string(trimmed) == "[DONE]" {
			doneSeen = true
			_, _ = hw.Write([]byte("data: [DONE]\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			return
		}

		out, terr := translator.TranslateClaudeChunkToOpenAI(payload, state)
		if terr != nil {
			log.Error("executor", "translate claude chunk to openai", "error", terr)
			return
		}
		if len(out) == 0 {
			return
		}

		markTTFT(req, req.StartTime)
		if req.ResponseBuf != nil {
			_, _ = req.ResponseBuf.Write(out)
		}
		if _, werr := hw.Write(out); werr != nil {
			writeErr = werr
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
		if bytes.Contains(out, []byte("[DONE]")) {
			doneSeen = true
		}
	}
	err := proxy.ScanStream(upstream, func(payload []byte) {
		if doneSeen || writeErr != nil {
			return
		}
		emit(payload)
	})
	if state.Usage != nil {
		translator.SetUsage(req.Ctx, state.Usage)
	}
	if writeErr != nil {
		return fmt.Errorf("write to client: %w", writeErr)
	}

	if !doneSeen {
		if err != nil || !sawTerminal {
			term := []byte(`data: {"id":` + mustJSONString(state.MessageID) + `,"object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"network_error"}]}` + "\n\n")
			if _, werr := hw.Write(term); werr == nil && flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = hw.Write([]byte("data: [DONE]\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}
	return err
}

// handleClaudeMessagesNonStream handles non-streaming Claude Messages responses,
// translating Claude JSON to OpenAI JSON when the downstream client is an OpenAI client.
func handleClaudeMessagesNonStream(w http.ResponseWriter, req *Request, upstream io.Reader) error {
	body, err := io.ReadAll(io.LimitReader(upstream, constants.MaxUpstreamBodyBytes))
	if err != nil {
		return fmt.Errorf("read claude response body: %w", err)
	}

	if req.ClaudeClient {
		// Client requested Claude format, upstream is Claude format: pass through
		return jsonResponse(req.Ctx, w, bytes.NewReader(body), false, req.ResponseBuf)
	}

	// Client requested OpenAI format, upstream is Claude format: translate!
	converted, err := translator.TranslateClaudeResponseToOpenAI(body)
	if err != nil {
		return fmt.Errorf("translate claude response to openai: %w", err)
	}
	return jsonResponse(req.Ctx, w, bytes.NewReader(converted), false, req.ResponseBuf)
}
