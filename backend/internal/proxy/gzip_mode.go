package proxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	neturl "net/url"
	"strings"
)

type gzipAllowedKey struct{}
type gzipProbeKey struct{}

// WithGzipAllowed applies a provider's own gzip setting to its requests. It
// takes precedence over UPSTREAM_GZIP_HOSTS.
func WithGzipAllowed(ctx context.Context, allowed bool) context.Context {
	return context.WithValue(ctx, gzipAllowedKey{}, allowed)
}

// GzipProbe records how the provider answered a gzip request body.
type GzipProbe struct {
	Sent   bool
	Status int // 0 when the connection failed
}

// WithGzipProbe makes DoRequest try gzip first, whatever the size or settings.
// Any failure is followed by the normal request, which tells a provider that
// refuses gzip apart from one that is failing anyway.
func WithGzipProbe(ctx context.Context) (context.Context, *GzipProbe) {
	probe := &GzipProbe{}
	return context.WithValue(ctx, gzipProbeKey{}, probe), probe
}

// run returns the provider's response if it accepted gzip, and nil otherwise.
func (p *GzipProbe) run(url string, headers map[string]string, body []byte, send func([]byte, bool) (*http.Response, error)) *http.Response {
	packed, err := gzipBody(body, gzip.BestSpeed)
	if err != nil {
		return nil
	}
	p.Sent, p.Status = true, 0
	resp, err := send(packed, true)
	if err != nil {
		return nil
	}
	p.Status = resp.StatusCode
	if resp.StatusCode == http.StatusOK {
		if u, err := neturl.Parse(upstreamURL(url, headers)); err == nil {
			gzipDisabledHosts.Delete(strings.ToLower(u.Host))
		}
		return resp
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	resp.Body.Close()
	return nil
}

// upstreamURL returns the real provider address. Through a relay the URL is
// the relay's own.
func upstreamURL(url string, headers map[string]string) string {
	for k, v := range headers {
		if strings.EqualFold(k, "x-relay-target") && v != "" {
			return v
		}
	}
	return url
}

func gzipBody(body []byte, level int) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, level)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(body); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
