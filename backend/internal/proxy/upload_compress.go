package proxy

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	neturl "net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"zyrouter/backend/internal/log"
)

const (
	minGzipUploadBytes     = 10 * 1024
	maxGzipUploadBytes     = 8 * 1024 * 1024
	gzipCircuitBreakerTTL  = 30 * time.Minute
	minCompactJSONBodySize = 256
)

var (
	gzipUploadSem     = make(chan struct{}, max(2, runtime.GOMAXPROCS(0)))
	gzipDisabledHosts sync.Map // map[string]time.Time
)

func resetUpstreamGzipStateForTest() {
	gzipDisabledHosts.Range(func(key, _ any) bool {
		gzipDisabledHosts.Delete(key)
		return true
	})
}

func disableUpstreamGzip(hostKey string, ttl time.Duration) {
	if hostKey == "" {
		return
	}
	gzipDisabledHosts.Store(hostKey, time.Now().Add(ttl))
	log.Warn("proxy", "upstream refused a gzip request body, sending uncompressed", "host", hostKey, "for", ttl.String())
}

func isJSONContentType(headers map[string]string) bool {
	for k, v := range headers {
		if strings.EqualFold(k, "Content-Encoding") && strings.TrimSpace(v) != "" {
			return false
		}
		if strings.EqualFold(k, "Content-Type") {
			ct := strings.ToLower(strings.TrimSpace(v))
			if ct != "" && !strings.HasPrefix(ct, "application/json") {
				return false
			}
		}
	}
	return true
}

// compactJSONBody strips pretty-print whitespace from outbound JSON request bodies.
func compactJSONBody(raw []byte) []byte {
	if len(raw) < minCompactJSONBodySize || !bytes.ContainsAny(raw, "\n\t") {
		return raw
	}
	trimmed := bytes.TrimLeft(raw, " \t\r\n")
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return raw
	}
	var buf bytes.Buffer
	buf.Grow(len(raw))
	if err := json.Compact(&buf, raw); err != nil || buf.Len() >= len(raw) {
		return raw
	}
	return buf.Bytes()
}

func isUpstreamGzipAllowed(u *neturl.URL) (string, bool) {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Host == "" {
		return "", false
	}
	allowEnv := strings.TrimSpace(os.Getenv("UPSTREAM_GZIP_HOSTS"))
	if allowEnv == "" {
		return "", false
	}
	host := strings.ToLower(u.Host)
	hostname := strings.ToLower(u.Hostname())
	allowed := false
	for _, entry := range strings.Split(allowEnv, ",") {
		item := strings.ToLower(strings.TrimSpace(entry))
		if item == "" {
			continue
		}
		if item == "*" || item == host || item == hostname {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", false
	}
	if untilVal, ok := gzipDisabledHosts.Load(host); ok {
		if until, ok := untilVal.(time.Time); ok && time.Now().Before(until) {
			return "", false
		}
		gzipDisabledHosts.Delete(host)
	}
	return host, true
}

// prepareOutboundGzip selectively compresses large HTTPS JSON uploads to allowlisted hosts.
func prepareOutboundGzip(targetURL string, headers map[string]string, raw []byte) ([]byte, string, bool) {
	if len(raw) < minGzipUploadBytes || len(raw) > maxGzipUploadBytes || !isJSONContentType(headers) {
		return raw, "", false
	}
	// Through a relay the URL is the relay's own; the real upstream decides.
	for k, v := range headers {
		if strings.EqualFold(k, "x-relay-target") && v != "" {
			targetURL = v
		}
	}
	u, err := neturl.Parse(targetURL)
	if err != nil {
		return raw, "", false
	}
	hostKey, ok := isUpstreamGzipAllowed(u)
	if !ok {
		return raw, "", false
	}
	select {
	case gzipUploadSem <- struct{}{}:
		defer func() { <-gzipUploadSem }()
	default:
		return raw, "", false
	}

	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return raw, "", false
	}
	if _, err := zw.Write(raw); err != nil {
		_ = zw.Close()
		return raw, "", false
	}
	if err := zw.Close(); err != nil {
		return raw, "", false
	}
	packed := buf.Bytes()
	if len(packed)*10 >= len(raw)*9 {
		return raw, "", false
	}
	return packed, hostKey, true
}
