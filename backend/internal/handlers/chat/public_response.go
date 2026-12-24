package chat

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
)

// publicResponseWriter removes upstream identity from successful responses. It
// is the one place every provider passes through, so clients only see the model
// ID they asked for and never the upstream model, provider, or account fields.
type publicResponseWriter struct {
	http.ResponseWriter
	model   string
	mode    int
	pending []byte
}

const (
	publicUndecided = iota
	publicSSE
	publicJSON
	publicRaw
)

func newPublicResponseWriter(w http.ResponseWriter, model string) *publicResponseWriter {
	return &publicResponseWriter{ResponseWriter: w, model: model}
}

func (p *publicResponseWriter) decide() {
	if p.mode != publicUndecided {
		return
	}
	contentType := strings.ToLower(p.Header().Get("Content-Type"))
	switch {
	case strings.HasPrefix(contentType, "text/event-stream"):
		p.mode = publicSSE
	case strings.Contains(contentType, "json"):
		p.mode = publicJSON
	default:
		p.mode = publicRaw
		return
	}
	// The rewritten body has a different length.
	p.Header().Del("Content-Length")
}

func (p *publicResponseWriter) WriteHeader(status int) {
	p.decide()
	p.ResponseWriter.WriteHeader(status)
}

func (p *publicResponseWriter) Write(b []byte) (int, error) {
	p.decide()
	switch p.mode {
	case publicJSON:
		p.pending = append(p.pending, b...)
		return len(b), nil
	case publicSSE:
		p.pending = append(p.pending, b...)
		end := bytes.LastIndexByte(p.pending, '\n')
		if end < 0 {
			return len(b), nil
		}
		out := make([]byte, 0, end+64)
		for _, line := range bytes.SplitAfter(p.pending[:end+1], []byte("\n")) {
			out = append(out, publicSSELine(line, p.model)...)
		}
		p.pending = append(p.pending[:0], p.pending[end+1:]...)
		if _, err := p.ResponseWriter.Write(out); err != nil {
			return 0, err
		}
		return len(b), nil
	default:
		return p.ResponseWriter.Write(b)
	}
}

func (p *publicResponseWriter) Flush() {
	if f, ok := p.ResponseWriter.(http.Flusher); ok && p.mode != publicJSON {
		f.Flush()
	}
}

// finish writes what is still buffered. It must run once forwarding ends.
func (p *publicResponseWriter) finish() {
	if len(p.pending) == 0 {
		return
	}
	out := p.pending
	p.pending = nil
	if p.mode == publicSSE {
		out = publicSSELine(out, p.model)
	} else {
		out = publicPayload(out, p.model)
	}
	_, _ = p.ResponseWriter.Write(out)
}

func publicSSELine(line []byte, model string) []byte {
	data, found := bytes.CutPrefix(line, []byte("data:"))
	if !found {
		return line
	}
	payload := bytes.TrimSpace(data)
	if len(payload) == 0 || payload[0] != '{' {
		return line
	}
	clean := publicPayload(payload, model)
	out := make([]byte, 0, len(clean)+8)
	out = append(out, "data: "...)
	out = append(out, clean...)
	return append(out, line[len(bytes.TrimRight(line, "\r\n")):]...)
}

// openAIResponseFields are the top-level fields a chat completion may show.
var openAIResponseFields = map[string]bool{
	"id": true, "object": true, "created": true, "model": true, "choices": true,
	"usage": true, "system_fingerprint": true, "service_tier": true,
	"citations": true, "search_results": true, "error": true,
}

func publicPayload(raw []byte, model string) []byte {
	var root map[string]json.RawMessage
	if json.Unmarshal(raw, &root) != nil || root == nil {
		return raw
	}
	publicName, err := json.Marshal(model)
	if err != nil {
		return raw
	}
	if _, isCompletion := root["choices"]; isCompletion {
		for field := range root {
			if !openAIResponseFields[field] {
				delete(root, field)
			}
		}
	}
	delete(root, "provider")
	if _, ok := root["model"]; ok {
		root["model"] = publicName
	}
	// Anthropic and Responses streams nest the model one level down.
	for _, field := range []string{"message", "response"} {
		editObject(root, field, func(nested map[string]json.RawMessage) bool {
			_, hasModel := nested["model"]
			_, hasProvider := nested["provider"]
			if hasModel {
				nested["model"] = publicName
			}
			delete(nested, "provider")
			return hasModel || hasProvider
		})
	}
	// Some gateways report what the request cost the account owner.
	editObject(root, "usage", func(usage map[string]json.RawMessage) bool {
		before := len(usage)
		for _, field := range []string{"cost", "cost_details", "is_byok"} {
			delete(usage, field)
		}
		return len(usage) != before
	})
	out, err := json.Marshal(root)
	if err != nil {
		return raw
	}
	return out
}

func editObject(root map[string]json.RawMessage, field string, edit func(map[string]json.RawMessage) bool) {
	raw, ok := root[field]
	if !ok {
		return
	}
	var nested map[string]json.RawMessage
	if json.Unmarshal(raw, &nested) != nil || nested == nil || !edit(nested) {
		return
	}
	if encoded, err := json.Marshal(nested); err == nil {
		root[field] = encoded
	}
}
