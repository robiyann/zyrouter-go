package proxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// vercelRelayClient sends every request to srv, whatever host the URL names.
func vercelRelayClient(srv *httptest.Server) *http.Client {
	target, _ := url.Parse(srv.URL)
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(r)
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonOfSize(n int) []byte {
	return []byte(`{"model":"demo","input":"` + strings.Repeat("a", n) + `"}`)
}

func TestDoRequest_PacksLargeBodiesForVercelRelays(t *testing.T) {
	const relayURL = "https://demo.vercel.app"
	relayHeaders := map[string]string{"x-relay-target": "https://api.example.com"}
	for name, tc := range map[string]struct {
		url     string
		headers map[string]string
		size    int
		packed  bool
	}{
		"large body, vercel relay": {relayURL, relayHeaders, vercelRelayBodyLimit + 1, true},
		"small body, vercel relay": {relayURL, relayHeaders, 1000, false},
		"large body, other relay":  {"https://demo.workers.dev", relayHeaders, vercelRelayBodyLimit + 1, false},
		"large body, no relay":     {relayURL, nil, vercelRelayBodyLimit + 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			payload := jsonOfSize(tc.size)
			var encoding, contentEncoding string
			var got []byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				encoding, contentEncoding = r.Header.Get("x-relay-encoding"), r.Header.Get("Content-Encoding")
				got, _ = io.ReadAll(r.Body)
				w.Header().Set("x-relay-gzip", "1")
			}))
			defer srv.Close()
			resp, err := DoRequest(context.Background(), vercelRelayClient(srv), http.MethodPost, tc.url, tc.headers, payload)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if (encoding == "gzip") != tc.packed || contentEncoding != "" {
				t.Fatalf("x-relay-encoding = %q, Content-Encoding = %q, want packed = %v", encoding, contentEncoding, tc.packed)
			}
			if tc.packed {
				zr, err := gzip.NewReader(bytes.NewReader(got))
				if err != nil {
					t.Fatal(err)
				}
				got, _ = io.ReadAll(zr)
			}
			if !bytes.Equal(got, payload) {
				t.Fatal("relay received a different body")
			}
		})
	}
}

// A relay deployed before gzip support hands the packed bytes to the provider,
// whose 400 would hide the real cause.
func TestDoRequest_ReportsRelaysWithoutGzipSupport(t *testing.T) {
	for name, tc := range map[string]struct {
		unpacks bool
		status  int
		want    int
	}{
		"old relay":                     {false, 400, 413},
		"new relay, provider 400":       {true, 400, 400},
		"old relay, provider key limit": {false, 429, 429},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if tc.unpacks {
					w.Header().Set("x-relay-gzip", "1")
				}
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()
			_, err := DoRequest(context.Background(), vercelRelayClient(srv), http.MethodPost, "https://demo.vercel.app",
				map[string]string{"x-relay-target": "https://api.example.com"}, jsonOfSize(vercelRelayBodyLimit+1))
			var ue *UpstreamError
			if !errors.As(err, &ue) || ue.StatusCode != tc.want {
				t.Fatalf("err = %v, want status %d", err, tc.want)
			}
		})
	}
}
