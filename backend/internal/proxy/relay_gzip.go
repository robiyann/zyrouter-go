package proxy

import (
	"bytes"
	"compress/gzip"
	"net/http"
	neturl "net/url"
	"strings"
)

// vercelRelayBodyLimit sits just under the 4.5 MB request body limit of Vercel
// Functions. Vercel answers larger bodies with 413 before the relay code runs.
const vercelRelayBodyLimit = 4_400_000

const relayOutdatedBody = `{"error":{"message":"request exceeds the Vercel body limit and this relay cannot unpack gzip; redeploy the relay","type":"invalid_request_error","code":413}}`

// needsRelayGzip reports whether body only fits through a Vercel relay when
// compressed. The relay unpacks it, so the provider never sees the encoding.
func needsRelayGzip(relayURL string, headers map[string]string, body []byte) bool {
	if len(body) <= vercelRelayBodyLimit {
		return false
	}
	u, err := neturl.Parse(relayURL)
	if err != nil || !strings.HasSuffix(strings.ToLower(u.Hostname()), ".vercel.app") {
		return false
	}
	for k, v := range headers {
		if strings.EqualFold(k, "x-relay-target") && v != "" {
			return true
		}
	}
	return false
}

func gzipForRelay(body []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(body); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// relayLacksGzip spots relays deployed before gzip support. They pass the
// packed bytes on, and the provider rejects them as malformed.
func relayLacksGzip(resp *http.Response) bool {
	if resp.Header.Get("x-relay-gzip") != "" {
		return false
	}
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return true
	}
	return false
}
