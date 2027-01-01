package shared

import (
	"zyrouter/backend/internal/bansos"

	"bytes"

	"zyrouter/backend/internal/proxy"
)

// ModelInfo holds the resolved provider and model identifiers.
// ConnectionID, when set, pins a specific connection found during resolution
// so getBestConnection can skip the DB lookup.
// ComboModels, when non-empty, lists all "provider/model" entries from a combo.
// The handler iterates through them on upstream failure.
type ModelInfo struct {
	Provider         string
	Model            string
	ConnectionID     string   // optional — set when the resolver already found a connection
	ComboModels      []string // non-empty when resolved from a combo; each entry is "provider/model"
	Strategy         string   // combo routing strategy: "fallback", "round-robin", "sticky", "fusion"
	StickyLimit      int      // sticky round-robin: consecutive requests per model before rotating (default 1)
	SystemPrompt     string   // optional — opt-in custom model system prompt from modelAliases
	SystemPromptMode string   // "append" (default), "prepend", or "override"
}

// ConnectionData holds parsed fields from the providerConnections.data JSON blob.
type ConnectionData struct {
	APIKey                 string                 `json:"apiKey"`
	AccessToken            string                 `json:"accessToken"`
	BaseURL                string                 `json:"baseUrl,omitempty"`
	ProxyPoolID            string                 `json:"proxyPoolId,omitempty"`
	ConnectionProxyEnabled bool                   `json:"connectionProxyEnabled,omitempty"`
	ConnectionProxyURL     string                 `json:"connectionProxyUrl,omitempty"`
	ConnectionNoProxy      string                 `json:"connectionNoProxy,omitempty"`
	StrictProxy            bool                   `json:"strictProxy,omitempty"`
	ProviderSpecificData   map[string]interface{} `json:"providerSpecificData,omitempty"`
}

// UsageLogInfo holds request context needed to log a usage record.
type UsageLogInfo struct {
	Provider     string
	Model        string
	PublicModel  string
	RequestID    string
	ConnectionID string
	ProxyPoolID  string
	APIKey       string
	// ClientAPIKey is the inbound Zyrouter key, distinct from APIKey which is
	// the selected upstream provider credential.
	ClientAPIKey   string
	APIKeyID       string
	ClientIdentity string
	ClientUser     string
	ClientIP       string
	ClientSource   string
	Endpoint       string
	// Status is the recorded outcome; empty means "200".
	Status string
	// ErrorMessage explains a request that failed after output was sent.
	ErrorMessage string
	// BansosID marks a public key, whose chat content must never be stored.
	BansosID string
	// Visit counts the request for the public page; nil for other keys.
	Visit *bansos.Visit
}

// ResponseCaptureMax is the maximum response content retained for token
// estimation. Content beyond this is dropped — a huge upstream response must
// not balloon per-request memory just to estimate tokens.
const ResponseCaptureMax = 100_000

// ResponseBuf is a size-capped buffer for captured response content.
// It implements io.Writer and keeps only the first ResponseCaptureMax bytes,
// while continuing to observe terminal SSE sentinels past the capture cap.
type ResponseBuf struct {
	buf                    []byte
	done                   bool
	sawTerminal            bool
	sawUpstreamUnavailable bool
	OnOutputTokens         func(delta int)
	remOutputBytes         int
	liveTokensEmitted      int
}

// Write appends p up to the cap, dropping anything beyond it, while tracking
// terminal SSE completion markers ([DONE] / message_stop) and emitting live
// output token estimates across the full stream.
func (b *ResponseBuf) Write(p []byte) (int, error) {
	if len(p) > 0 {
		if bytes.Contains(p, []byte("upstream_unavailable")) {
			b.sawUpstreamUnavailable = true
			b.sawTerminal = false
		} else if !b.sawUpstreamUnavailable && !b.sawTerminal &&
			(bytes.Contains(p, []byte("[DONE]")) || bytes.Contains(p, []byte("message_stop"))) {
			b.sawTerminal = true
		}
		if b.OnOutputTokens != nil {
			if deltaBytes := estimateSSEOutputBytes(p); deltaBytes > 0 {
				b.remOutputBytes += deltaBytes
				toks := b.remOutputBytes / 4
				if toks == 0 && b.liveTokensEmitted == 0 {
					toks = 1
					b.remOutputBytes = 0
				} else {
					b.remOutputBytes %= 4
				}
				if toks > 0 {
					b.liveTokensEmitted += toks
					b.OnOutputTokens(toks)
				}
			}
		}
	}
	if b.done {
		return len(p), nil
	}
	room := ResponseCaptureMax - len(b.buf)
	if room <= 0 {
		b.done = true
		return len(p), nil
	}
	if len(p) > room {
		b.buf = append(b.buf, p[:room]...)
		b.done = true
	} else {
		b.buf = append(b.buf, p...)
	}
	return len(p), nil
}

// LiveTokensEmitted reports how many streaming output tokens were already pushed live.
func (b *ResponseBuf) LiveTokensEmitted() int {
	return b.liveTokensEmitted
}

var sseDeltaKeys = [][]byte{
	[]byte(`"content"`),
	[]byte(`"reasoning_content"`),
	[]byte(`"thinking"`),
	[]byte(`"text"`),
	[]byte(`"arguments"`),
}

// estimateSSEOutputBytes performs a fast allocation-free scan of SSE JSON chunks
// to count generated text bytes inside output delta string fields.
func estimateSSEOutputBytes(p []byte) int {
	total := 0
	for _, key := range sseDeltaKeys {
		rest := p
		for len(rest) > 0 {
			idx := bytes.Index(rest, key)
			if idx < 0 {
				break
			}
			rest = rest[idx+len(key):]
			i := 0
			for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
				i++
			}
			if i >= len(rest) || rest[i] != ':' {
				continue
			}
			i++
			for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
				i++
			}
			if i >= len(rest) || rest[i] != '"' {
				continue
			}
			i++
			start := i
			escaped := false
			for i < len(rest) {
				c := rest[i]
				if escaped {
					escaped = false
					i++
					continue
				}
				if c == '\\' {
					escaped = true
					i++
					continue
				}
				if c == '"' {
					total += i - start
					i++
					break
				}
				i++
			}
			rest = rest[i:]
		}
	}
	return total
}

// SawTerminalSentinel reports whether a terminal SSE sentinel ([DONE] or
// message_stop) was delivered without an upstream_unavailable error frame,
// even when the stream exceeded ResponseCaptureMax.
func (b *ResponseBuf) SawTerminalSentinel() bool {
	if b.sawUpstreamUnavailable {
		return false
	}
	if b.sawTerminal {
		return true
	}
	return (bytes.Contains(b.buf, []byte("[DONE]")) || bytes.Contains(b.buf, []byte("message_stop"))) &&
		!bytes.Contains(b.buf, []byte("upstream_unavailable"))
}

// String returns the captured content.
func (b *ResponseBuf) String() string {
	return string(b.buf)
}

// Bytes returns a slice of the captured content bytes.
func (b *ResponseBuf) Bytes() []byte {
	return b.buf
}

// StreamMetrics captures timing and content during a proxied stream.
type StreamMetrics struct {
	TTFT        int64       // ms from request start to first chunk
	ResponseBuf ResponseBuf // accumulated response content (capped)
}

// UpstreamError is an alias for proxy.UpstreamError.
type UpstreamError = proxy.UpstreamError
