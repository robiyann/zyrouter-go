package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"zyrouter/backend/internal/translator"
)

const safeUpstreamErrorMessage = "Upstream service unavailable."

// SafeUpstreamErrorMessage is the public-safe message used for provider
// failures after the response has already entered streaming mode.
func SafeUpstreamErrorMessage() string { return safeUpstreamErrorMessage }

// SafeSSEErrorFrame returns a provider-agnostic terminal SSE error frame.
func SafeSSEErrorFrame() []byte {
	return []byte("data: {\"error\":{\"message\":\"Upstream service unavailable.\",\"type\":\"server_error\",\"code\":\"upstream_unavailable\"}}\n\ndata: [DONE]\n\n")
}

// IsErrorPayload reports whether a decoded upstream JSON payload represents an
// error response, including providers that incorrectly return it with HTTP 200.
func IsErrorPayload(payload []byte) bool {
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	// Fast-path: skip JSON unmarshaling on normal token deltas that contain no "error" token.
	if !bytes.Contains(trimmed, []byte("error")) && !bytes.Contains(trimmed, []byte("Error")) && !bytes.Contains(trimmed, []byte("ERROR")) {
		return false
	}
	var obj map[string]any
	if json.Unmarshal(trimmed, &obj) != nil || obj == nil {
		return false
	}
	if _, ok := obj["error"]; ok {
		return true
	}
	if nested, ok := obj["response"].(map[string]any); ok {
		if _, ok := nested["error"]; ok {
			return true
		}
	}
	if typ, ok := obj["type"].(string); ok && strings.EqualFold(typ, "error") {
		return true
	}
	return false
}

// CaptureSSEUsage inspects a passthrough SSE frame and records OpenAI-compatible
// usage fields into ctx when present, avoiding inaccurate raw-byte token estimation.
func CaptureSSEUsage(ctx context.Context, frame []byte) {
	if ctx == nil || !bytes.Contains(frame, []byte(`"usage"`)) {
		return
	}
	for _, rawLine := range bytes.Split(frame, []byte("\n")) {
		line := bytes.TrimSpace(rawLine)
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if len(payload) == 0 || payload[0] != '{' || !bytes.Contains(payload, []byte(`"usage"`)) {
			continue
		}
		var env struct {
			Usage *translator.OpenAIUsage `json:"usage"`
		}
		if err := json.Unmarshal(payload, &env); err == nil && env.Usage != nil &&
			(env.Usage.PromptTokens > 0 || env.Usage.CompletionTokens > 0) {
			translator.SetUsage(ctx, env.Usage)
		}
	}
}

func sanitizeSSEEvent(lines []string) ([]byte, bool) {
	eventType := ""
	var dataLines []string
	for _, line := range lines {
		if strings.HasPrefix(line, "event:") {
			eventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data := strings.TrimPrefix(line, "data:")
			if strings.HasPrefix(data, " ") {
				data = data[1:]
			}
			dataLines = append(dataLines, data)
		}
	}
	if strings.EqualFold(eventType, "error") || IsErrorPayload([]byte(strings.Join(dataLines, "\n"))) {
		return SafeSSEErrorFrame(), true
	}
	return []byte(strings.Join(lines, "\n") + "\n\n"), false
}

const (
	sseCoalesceWindow   = 16 * time.Millisecond
	sseCoalesceMaxBytes = 512
)

type openAIDeltaAcc struct {
	id                  string
	hasID               bool
	object              string
	hasObject           bool
	created             any
	hasCreated          bool
	model               string
	hasModel            bool
	systemFingerprint   any
	hasSystemFP         bool
	serviceTier         any
	hasServiceTier      bool
	index               int
	hasIndex            bool
	hasFinishReasonKey  bool
	role                string
	hasRole             bool
	content             string
	hasContent          bool
	reasoningContent    string
	hasReasoningContent bool
	reasoning           string
	hasReasoning        bool
}

func (a *openAIDeltaAcc) textLen() int {
	return len(a.content) + len(a.reasoningContent) + len(a.reasoning)
}

func (a *openAIDeltaAcc) canMerge(next *openAIDeltaAcc) bool {
	return a != nil && next != nil &&
		a.id == next.id &&
		a.object == next.object &&
		a.model == next.model &&
		a.index == next.index &&
		a.hasContent == next.hasContent &&
		a.hasReasoningContent == next.hasReasoningContent &&
		a.hasReasoning == next.hasReasoning &&
		(next.role == "" || a.role == "" || a.role == next.role)
}

func (a *openAIDeltaAcc) merge(next *openAIDeltaAcc) {
	if a.role == "" && next.role != "" {
		a.role = next.role
		a.hasRole = true
	}
	a.content += next.content
	a.reasoningContent += next.reasoningContent
	a.reasoning += next.reasoning
}

func (a *openAIDeltaAcc) encodeFrame() []byte {
	delta := make(map[string]any, 4)
	if a.hasRole {
		delta["role"] = a.role
	}
	if a.hasContent {
		delta["content"] = a.content
	}
	if a.hasReasoningContent {
		delta["reasoning_content"] = a.reasoningContent
	}
	if a.hasReasoning {
		delta["reasoning"] = a.reasoning
	}
	choice := make(map[string]any, 3)
	if a.hasIndex {
		choice["index"] = a.index
	}
	choice["delta"] = delta
	if a.hasFinishReasonKey {
		choice["finish_reason"] = nil
	}
	root := make(map[string]any, 7)
	if a.hasID {
		root["id"] = a.id
	}
	if a.hasObject {
		root["object"] = a.object
	}
	if a.hasCreated {
		root["created"] = a.created
	}
	if a.hasModel {
		root["model"] = a.model
	}
	if a.hasSystemFP {
		root["system_fingerprint"] = a.systemFingerprint
	}
	if a.hasServiceTier {
		root["service_tier"] = a.serviceTier
	}
	root["choices"] = []any{choice}
	encoded, err := json.Marshal(root)
	if err != nil {
		return nil
	}
	out := make([]byte, 0, len(encoded)+8)
	out = append(out, "data: "...)
	out = append(out, encoded...)
	out = append(out, "\n\n"...)
	return out
}

func parseMergeableOpenAIDelta(lines []string) (*openAIDeltaAcc, bool) {
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "data:") {
		return nil, false
	}
	raw := strings.TrimSpace(strings.TrimPrefix(lines[0], "data:"))
	if len(raw) < 2 || raw[0] != '{' {
		return nil, false
	}
	for _, skip := range []string{`"tool_calls"`, `"function_call"`, `"error"`, `"audio"`, `"annotations"`} {
		if strings.Contains(raw, skip) {
			return nil, false
		}
	}
	var root map[string]any
	if json.Unmarshal([]byte(raw), &root) != nil || root == nil {
		return nil, false
	}
	acc := &openAIDeltaAcc{}
	var choicesRaw []any
	for k, v := range root {
		switch k {
		case "id":
			s, ok := v.(string)
			if v != nil && !ok {
				return nil, false
			}
			acc.id, acc.hasID = s, v != nil
		case "object":
			s, ok := v.(string)
			if v != nil && (!ok || s != "chat.completion.chunk") {
				return nil, false
			}
			acc.object, acc.hasObject = s, v != nil
		case "created":
			acc.created, acc.hasCreated = v, true
		case "model":
			s, ok := v.(string)
			if v != nil && !ok {
				return nil, false
			}
			acc.model, acc.hasModel = s, v != nil
		case "system_fingerprint":
			acc.systemFingerprint, acc.hasSystemFP = v, true
		case "service_tier":
			acc.serviceTier, acc.hasServiceTier = v, true
		case "usage":
			if v != nil {
				return nil, false
			}
		case "choices":
			arr, ok := v.([]any)
			if !ok || len(arr) != 1 {
				return nil, false
			}
			choicesRaw = arr
		default:
			return nil, false
		}
	}
	if len(choicesRaw) != 1 {
		return nil, false
	}
	choiceMap, ok := choicesRaw[0].(map[string]any)
	if !ok {
		return nil, false
	}
	var deltaMap map[string]any
	for k, v := range choiceMap {
		switch k {
		case "index":
			num, ok := v.(float64)
			if !ok {
				return nil, false
			}
			acc.index, acc.hasIndex = int(num), true
		case "finish_reason":
			if v != nil {
				return nil, false
			}
			acc.hasFinishReasonKey = true
		case "logprobs":
			if v != nil {
				return nil, false
			}
		case "delta":
			dm, ok := v.(map[string]any)
			if !ok {
				return nil, false
			}
			deltaMap = dm
		default:
			return nil, false
		}
	}
	if len(deltaMap) == 0 {
		return nil, false
	}
	for k, v := range deltaMap {
		if v == nil {
			continue
		}
		s, ok := v.(string)
		if !ok {
			return nil, false
		}
		switch k {
		case "role":
			acc.role, acc.hasRole = s, true
		case "content":
			acc.content, acc.hasContent = s, true
		case "reasoning_content":
			acc.reasoningContent, acc.hasReasoningContent = s, true
		case "reasoning":
			acc.reasoning, acc.hasReasoning = s, true
		default:
			return nil, false
		}
	}
	if !acc.hasContent && !acc.hasReasoningContent && !acc.hasReasoning {
		return nil, false
	}
	return acc, true
}

// WriteSSEHeaders sets standard SSE headers on the response and writes HTTP 200.
// Returns the http.Flusher if the ResponseWriter supports it.
func WriteSSEHeaders(w http.ResponseWriter) http.Flusher {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	f, _ := w.(http.Flusher)
	return f
}

// SSECopy reads from upstream, sanitizes provider errors, and coalesces burst
// OpenAI text delta events while keeping first-token delivery immediate.
func SSECopy(w http.ResponseWriter, upstream io.Reader, flusher http.Flusher, onChunk func([]byte)) error {
	var sawDone bool
	var eventLines []string
	sawSSEField := false
	firstChunkSent := false
	var acc *openAIDeltaAcc
	var coalesceTimer *time.Timer
	var coalesceCh <-chan time.Time

	stopCoalesceTimer := func() {
		if coalesceTimer != nil {
			if !coalesceTimer.Stop() {
				select {
				case <-coalesceTimer.C:
				default:
				}
			}
		}
		coalesceCh = nil
	}
	defer stopCoalesceTimer()

	writeOut := func(out []byte) error {
		if len(out) == 0 {
			return nil
		}
		firstChunkSent = true
		if onChunk != nil {
			onChunk(out)
		}
		if _, err := w.Write(out); err != nil {
			if sawDone {
				return nil
			}
			return fmt.Errorf("write stream to client: %w", err)
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	}

	flushAcc := func() error {
		stopCoalesceTimer()
		if acc == nil {
			return nil
		}
		frame := acc.encodeFrame()
		acc = nil
		return writeOut(frame)
	}

	flushEvent := func() error {
		if len(eventLines) == 0 {
			return nil
		}
		lines := eventLines
		eventLines = nil
		if parsed, ok := parseMergeableOpenAIDelta(lines); ok {
			if acc == nil {
				acc = parsed
			} else if acc.canMerge(parsed) {
				acc.merge(parsed)
			} else {
				if err := flushAcc(); err != nil {
					return err
				}
				acc = parsed
			}
			if acc.textLen() >= sseCoalesceMaxBytes {
				return flushAcc()
			}
			return nil
		}
		if err := flushAcc(); err != nil {
			return err
		}
		out, isError := sanitizeSSEEvent(lines)
		if bytes.Contains(out, []byte("[DONE]")) {
			sawDone = true
		}
		if err := writeOut(out); err != nil {
			return err
		}
		if isError {
			return io.EOF
		}
		return nil
	}

	type readResult struct {
		data []byte
		err  error
	}
	readCh := make(chan readResult, 2)
	doneCh := make(chan struct{})
	defer close(doneCh)

	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := upstream.Read(buf)
			var chunk []byte
			if n > 0 {
				chunk = make([]byte, n)
				copy(chunk, buf[:n])
			}
			select {
			case readCh <- readResult{data: chunk, err: err}:
			case <-doneCh:
				return
			}
			if err != nil {
				return
			}
		}
	}()

	var pending []byte
	for {
		select {
		case <-coalesceCh:
			if err := flushAcc(); err != nil {
				return err
			}
		case res := <-readCh:
			if len(res.data) > 0 {
				pending = append(pending, res.data...)
				for {
					idx := bytes.IndexByte(pending, '\n')
					if idx < 0 {
						break
					}
					line := strings.TrimSuffix(string(pending[:idx]), "\r")
					if idx+1 == len(pending) {
						pending = pending[:0]
					} else {
						pending = pending[idx+1:]
					}
					if line == "" {
						flushErr := flushEvent()
						if flushErr == io.EOF || sawDone {
							_ = flushAcc()
							return nil
						}
						if flushErr != nil {
							return flushErr
						}
						continue
					}
					if strings.HasPrefix(line, "data:") || strings.HasPrefix(line, "event:") || strings.HasPrefix(line, ":") {
						sawSSEField = true
					}
					eventLines = append(eventLines, line)
				}
				if acc != nil {
					if !firstChunkSent {
						if err := flushAcc(); err != nil {
							return err
						}
					} else if coalesceCh == nil {
						if coalesceTimer == nil {
							coalesceTimer = time.NewTimer(sseCoalesceWindow)
						} else {
							coalesceTimer.Reset(sseCoalesceWindow)
						}
						coalesceCh = coalesceTimer.C
					}
				}
			}
			if res.err != nil {
				if err := flushAcc(); err != nil {
					return err
				}
				if !sawSSEField && len(pending) > 0 {
					raw := pending
					pending = nil
					if IsErrorPayload(raw) {
						raw = SafeSSEErrorFrame()
						sawDone = true
					}
					if err := writeOut(raw); err != nil {
						return err
					}
					if sawDone || res.err == io.EOF {
						return nil
					}
					return fmt.Errorf("read upstream stream: %w", res.err)
				}
				if len(pending) > 0 {
					eventLines = append(eventLines, strings.TrimSuffix(string(pending), "\r"))
					pending = nil
				}
				if flushErr := flushEvent(); flushErr != nil && flushErr != io.EOF {
					return flushErr
				}
				if flushErr := flushAcc(); flushErr != nil {
					return flushErr
				}
				if res.err == io.EOF || sawDone {
					return nil
				}
				return fmt.Errorf("read upstream stream: %w", res.err)
			}
		}
	}
}

// DefaultHeartbeatInterval is the default period for sending SSE keep-alive ping comments.
const DefaultHeartbeatInterval = 15 * time.Second

// HeartbeatWriter wraps an http.ResponseWriter to periodically emit SSE keep-alive
// comments (": keep-alive\n\n") when no data has been written for the interval.
type HeartbeatWriter struct {
	w         http.ResponseWriter
	flusher   http.Flusher
	interval  time.Duration
	lastWrite time.Time
	mu        sync.Mutex
	stopCh    chan struct{}
	done      bool
}

// NewHeartbeatWriter starts a background ticker that emits ": keep-alive\n\n"
// every interval if no writes occurred since the last interval.
func NewHeartbeatWriter(ctx context.Context, w http.ResponseWriter, interval time.Duration) *HeartbeatWriter {
	if interval <= 0 {
		interval = DefaultHeartbeatInterval
	}
	flusher, _ := w.(http.Flusher)
	hw := &HeartbeatWriter{
		w:         w,
		flusher:   flusher,
		interval:  interval,
		lastWrite: time.Now(),
		stopCh:    make(chan struct{}),
	}
	go func() {
		ticker := time.NewTicker(hw.interval)
		defer ticker.Stop()
		for {
			if ctx != nil && ctx.Done() != nil {
				select {
				case <-hw.stopCh:
					return
				case <-ctx.Done():
					_ = hw.Close()
					return
				case <-ticker.C:
					hw.mu.Lock()
					if hw.done {
						hw.mu.Unlock()
						return
					}
					if time.Since(hw.lastWrite) >= hw.interval {
						if _, err := hw.w.Write([]byte(": keep-alive\n\n")); err == nil {
							if hw.flusher != nil {
								hw.flusher.Flush()
							}
						}
					}
					hw.mu.Unlock()
				}
			} else {
				select {
				case <-hw.stopCh:
					return
				case <-ticker.C:
					hw.mu.Lock()
					if hw.done {
						hw.mu.Unlock()
						return
					}
					if time.Since(hw.lastWrite) >= hw.interval {
						if _, err := hw.w.Write([]byte(": keep-alive\n\n")); err == nil {
							if hw.flusher != nil {
								hw.flusher.Flush()
							}
						}
					}
					hw.mu.Unlock()
				}
			}
		}
	}()
	return hw
}

func (hw *HeartbeatWriter) Header() http.Header {
	return hw.w.Header()
}

func (hw *HeartbeatWriter) WriteHeader(statusCode int) {
	hw.mu.Lock()
	defer hw.mu.Unlock()
	hw.w.WriteHeader(statusCode)
}

func (hw *HeartbeatWriter) Write(b []byte) (int, error) {
	hw.mu.Lock()
	defer hw.mu.Unlock()
	if hw.done {
		return 0, io.ErrClosedPipe
	}
	hw.lastWrite = time.Now()
	n, err := hw.w.Write(b)
	return n, err
}

func (hw *HeartbeatWriter) Flush() {
	hw.mu.Lock()
	defer hw.mu.Unlock()
	if hw.flusher != nil && !hw.done {
		hw.flusher.Flush()
	}
}

func (hw *HeartbeatWriter) Close() error {
	hw.mu.Lock()
	defer hw.mu.Unlock()
	if !hw.done {
		hw.done = true
		close(hw.stopCh)
	}
	return nil
}
