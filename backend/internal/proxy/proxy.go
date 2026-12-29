package proxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// UpstreamError captures a non-200 upstream response.
type UpstreamError struct {
	StatusCode int
	Body       []byte
	Header     http.Header
	ReadErr    error
}

// UpstreamFailure builds an error that an unusable or failed upstream response is reported as.
func UpstreamFailure(code int, message string) error {
	return &UpstreamError{
		StatusCode: code,
		Body:       []byte(fmt.Sprintf(`{"error":{"message":%q,"type":"upstream_error","code":%d}}`, message, code)),
	}
}

func (e *UpstreamError) Error() string {
	if len(e.Body) == 0 {
		return fmt.Sprintf("upstream returned %d", e.StatusCode)
	}
	msg := extractErrorFromBody(e.Body)
	if msg != "" {
		return fmt.Sprintf("upstream returned %d: %s", e.StatusCode, msg)
	}
	return fmt.Sprintf("upstream returned %d", e.StatusCode)
}

func extractErrorFromBody(body []byte) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal(trimmed, &obj) == nil {
		if errVal, ok := obj["error"]; ok {
			if errMap, ok := errVal.(map[string]any); ok {
				if msg, ok := errMap["message"].(string); ok && strings.TrimSpace(msg) != "" {
					return strings.TrimSpace(msg)
				}
			} else if errMsg, ok := errVal.(string); ok && strings.TrimSpace(errMsg) != "" {
				return strings.TrimSpace(errMsg)
			}
		}
		if msg, ok := obj["message"].(string); ok && strings.TrimSpace(msg) != "" {
			return strings.TrimSpace(msg)
		}
		if detail, ok := obj["detail"].(string); ok && strings.TrimSpace(detail) != "" {
			return strings.TrimSpace(detail)
		}
		if detailArr, ok := obj["detail"].([]any); ok && len(detailArr) > 0 {
			if first, ok := detailArr[0].(map[string]any); ok {
				if msg, ok := first["msg"].(string); ok && strings.TrimSpace(msg) != "" {
					if loc, ok := first["loc"].([]any); ok && len(loc) > 0 {
						parts := make([]string, 0, len(loc))
						for _, p := range loc {
							parts = append(parts, fmt.Sprintf("%v", p))
						}
						return fmt.Sprintf("%s (%s)", strings.TrimSpace(msg), strings.Join(parts, "."))
					}
					return strings.TrimSpace(msg)
				}
			}
		}
		if msg, ok := obj["msg"].(string); ok && strings.TrimSpace(msg) != "" {
			return strings.TrimSpace(msg)
		}
	}
	if len(trimmed) > 0 && len(trimmed) <= 300 && !bytes.HasPrefix(trimmed, []byte("<")) {
		return string(trimmed)
	}
	return ""
}

// DoRequest sends an HTTP POST to url with body and auth, returns the raw response.
// Caller must close resp.Body.
func DoRequest(ctx context.Context, client *http.Client, method, url string, headers map[string]string, body []byte) (*http.Response, error) {
	if (method == http.MethodPost || method == http.MethodPut) && isJSONContentType(headers) {
		body = compactJSONBody(body)
	}
	sendBody, hostKey, compressed := body, "", false
	if method == http.MethodPost || method == http.MethodPut {
		sendBody, hostKey, compressed = prepareOutboundGzip(ctx, url, headers, body)
	}

	relayPacked := false
	sendOnce := func(payload []byte, useGzip bool) (*http.Response, error) {
		relayPacked = !useGzip && needsRelayGzip(url, headers, payload)
		if relayPacked {
			packed, err := gzipBody(payload, gzip.DefaultCompression)
			if err != nil {
				return nil, fmt.Errorf("compress request for relay: %w", err)
			}
			payload = packed
		}
		req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("create request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if useGzip {
			req.Header.Set("Content-Encoding", "gzip")
		}
		if relayPacked {
			req.Header.Set("x-relay-encoding", "gzip")
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("upstream request: %w", err)
		}
		return resp, nil
	}

	if probe, ok := ctx.Value(gzipProbeKey{}).(*GzipProbe); ok && method == http.MethodPost && isJSONContentType(headers) {
		if resp := probe.run(url, headers, body, sendOnce); resp != nil {
			return resp, nil
		}
		sendBody, compressed = body, false
	}

	resp, err := sendOnce(sendBody, compressed)
	if err != nil {
		return nil, err
	}
	if compressed && (resp.StatusCode == http.StatusUnsupportedMediaType || resp.StatusCode == http.StatusBadRequest) {
		// A 400 may mean unreadable gzip or a bad request. Only the uncompressed
		// retry tells them apart, so gzip stays on when the retry fails as well.
		refused := resp.StatusCode == http.StatusUnsupportedMediaType
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
		resp.Body.Close()
		if refused {
			disableUpstreamGzip(hostKey, gzipCircuitBreakerTTL)
		}
		resp, err = sendOnce(body, false)
		if err != nil {
			return nil, err
		}
		if !refused && resp.StatusCode < http.StatusBadRequest {
			disableUpstreamGzip(hostKey, gzipCircuitBreakerTTL)
		}
	}
	if relayPacked && relayLacksGzip(resp) {
		resp.Body.Close()
		return nil, &UpstreamError{StatusCode: http.StatusRequestEntityTooLarge, Body: []byte(relayOutdatedBody)}
	}
	if resp.StatusCode != http.StatusOK {
		errBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 1*1024*1024))
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("upstream returned %d and body read failed: %w", resp.StatusCode, readErr)
		}
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Body: errBody}
	}
	return resp, nil
}
