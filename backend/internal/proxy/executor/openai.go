package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/proxy"
	"zyrouter/backend/internal/shutdown"
	"zyrouter/backend/internal/translator"
)

func ForwardZCodePass(w http.ResponseWriter, req *Request) error {
	request := *req
	request.anthropicSSE = req.TranslateResp
	return ForwardOpenAI(w, &request)
}

// ForwardMagpie applies the bridge's GPT-6.2 latency default.
func ForwardMagpie(w http.ResponseWriter, req *Request) error {
	request := *req
	request.anthropicSSE = req.TranslateResp
	model := strings.ToLower(path.Base(req.ModelName))
	if model == "gpt-6.2" || strings.HasPrefix(model, "gpt-6.2-") {
		var body map[string]any
		if err := json.Unmarshal(req.Body, &body); err != nil {
			return err
		}
		if _, explicit := body["reasoning_effort"]; !explicit && body != nil {
			body["reasoning_effort"] = "low"
			encoded, err := json.Marshal(body)
			if err != nil {
				return err
			}
			request.Body = encoded
		}
	}
	return ForwardOpenAI(w, &request)
}

// ForwardOpenAI sends an OpenAI-format request and writes the response.
func ForwardOpenAI(w http.ResponseWriter, req *Request) error {
	resp, err := proxy.ForwardOpenAI(req.Ctx, req.Client, req.Config, req.APIKey, req.Body, req.IsStream)
	if err != nil {
		return fmt.Errorf("ForwardOpenAI upstream: %w", err)
	}

	var bodyCloser io.Closer = resp.Body
	defer func() {
		if bodyCloser != nil {
			bodyCloser.Close()
		}
	}()

	if req.IsStream {
		stallReader := proxy.NewStallReader(resp.Body, 0, "openai")
		bodyCloser = stallReader
		return execSSEStream(w, stallReader, req)
	}
	return jsonResponse(req.Ctx, w, resp.Body, req.TranslateResp, req.ResponseBuf)
}

func execSSEStream(w http.ResponseWriter, upstream io.Reader, req *Request) error {
	startTime := req.StartTime
	if startTime.IsZero() {
		startTime = time.Now()
	}
	return sseStream(w, upstream, req.TranslateResp, req.anthropicSSE, startTime, req.TTFT, req.ResponseBuf, req.Ctx)
}

// sseStream pipes SSE chunks to client with optional format translation.
func sseStream(w http.ResponseWriter, upstream io.Reader, translate, anthropicSSE bool, startTime time.Time, ttft *int64, buf io.Writer, ctx context.Context) error {
	flusher := proxy.WriteSSEHeaders(w)

	if !translate {
		return proxy.SSECopy(w, upstream, flusher, func(chunk []byte) {
			if ttft != nil && *ttft == 0 {
				*ttft = time.Since(startTime).Milliseconds()
			}
			if buf != nil {
				buf.Write(chunk)
			}
		})
	}

	sessionKey := fmt.Sprintf("stream-%d", time.Now().UnixNano())
	defer translator.ClearStreamState(sessionKey)
	translateChunk := translator.TranslateOpenAIToClaudeStreamSession
	if anthropicSSE {
		translateChunk = translator.TranslateOpenAIToAnthropicStreamSession
	}
	writeChunk := func(chunk []byte) {
		if len(chunk) == 0 {
			return
		}
		if ttft != nil && *ttft == 0 {
			*ttft = time.Since(startTime).Milliseconds()
		}
		if buf != nil {
			buf.Write(chunk)
		}
		w.Write(chunk)
		if flusher != nil {
			flusher.Flush()
		}
	}
	finished := false
	streamError := false
	writeStreamError := func() {
		streamError = true
		frame := proxy.SafeSSEErrorFrame()
		if anthropicSSE {
			frame = []byte("event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"api_error\",\"message\":\"Upstream service unavailable.\"}}\n\n")
		}
		writeChunk(frame)
	}
	err := proxy.ScanStream(upstream, func(chunk []byte) {
		if streamError || (anthropicSSE && finished) {
			return
		}
		if proxy.IsErrorPayload(chunk) {
			writeStreamError()
			return
		}
		translated, err := translateChunk(sessionKey, chunk)
		if err != nil {
			log.Error("executor", "translate error", "error", err)
			return
		}
		if (anthropicSSE && bytes.Contains(translated, []byte("event: message_stop\n"))) ||
			(!anthropicSSE && bytes.Equal(translated, []byte("data: [DONE]\n\n"))) {
			finished = true
		}
		writeChunk(translated)
	})
	if anthropicSSE && !finished && !streamError {
		if final := translator.FinishAnthropicStream(sessionKey); len(final) > 0 {
			writeChunk(final)
		} else {
			writeStreamError()
		}
	}
	if !anthropicSSE && shutdown.Fired() && !finished {
		w.Write([]byte("data: [DONE]\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}
	if streamError {
		return &proxy.UpstreamError{StatusCode: http.StatusBadGateway, Body: []byte(`{"error":{"message":"upstream stream error"}}`)}
	}
	// Pull actual accumulated usage (incl. cached tokens) out of the session so
	// the log sees real numbers instead of the fallback estimate.
	if usage := translator.GetStreamUsage(sessionKey); usage != nil {
		translator.SetUsage(ctx, usage)
	}
	return err
}

// jsonResponse writes the upstream JSON response with optional translation.
func jsonResponse(ctx context.Context, w http.ResponseWriter, upstream io.Reader, translate bool, buf io.Writer) error {
	body, err := io.ReadAll(io.LimitReader(upstream, 10*1024*1024))
	if err != nil {
		return fmt.Errorf("read upstream response: %w", err)
	}

	if buf != nil {
		buf.Write(body)
	}
	if proxy.IsErrorPayload(body) {
		return &proxy.UpstreamError{StatusCode: http.StatusBadGateway, Body: body}
	}
	if !json.Valid(body) {
		return &proxy.UpstreamError{StatusCode: http.StatusBadGateway, Body: body}
	}

	if translate {
		translated, usage, err := translator.TranslateOpenAIToClaude(body)
		if err == nil && usage != nil {
			if ctx != nil {
				translator.SetUsage(ctx, usage)
			} else {
				translator.SetLastUsage(usage)
			}
		}
		if err != nil || translated == nil {
			log.Error("executor", "json translate error", "error", err)
			return &proxy.UpstreamError{StatusCode: http.StatusBadGateway, Body: []byte(`{"error":{"message":"response translation failed"}}`)}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write(translated)
		return nil
	}

	if usage := translator.ParseResponseUsage(body); usage != nil {
		if ctx != nil {
			translator.SetUsage(ctx, usage)
		} else {
			translator.SetLastUsage(usage)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write(body)
	return nil
}
