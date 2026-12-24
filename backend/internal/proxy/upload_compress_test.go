package proxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDoRequest_CompactsIndentedJSONByDefault(t *testing.T) {
	var received []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	indented := []byte("{\n  \"model\": \"demo\",\n  \"messages\": [\n    {\n      \"role\": \"user\",\n      \"content\": \"" + strings.Repeat("hello ", 120) + "\"\n    }\n  ]\n}\n")
	resp, err := DoRequest(context.Background(), srv.Client(), http.MethodPost, srv.URL, nil, indented)
	if err != nil {
		t.Fatalf("DoRequest: %v", err)
	}
	resp.Body.Close()

	if len(received) >= len(indented) {
		t.Fatalf("expected compacted JSON (< %d bytes), got %d bytes", len(indented), len(received))
	}
	if bytes.Contains(received, []byte("\n")) {
		t.Fatalf("expected newlines stripped from compacted JSON, got: %s", string(received))
	}
}

func TestDoRequest_SelectiveHTTPSGzipForAllowlistedHost(t *testing.T) {
	resetUpstreamGzipStateForTest()
	defer resetUpstreamGzipStateForTest()

	var gotEncoding string
	var gotRawLen int
	var gotDecoded []byte
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEncoding = r.Header.Get("Content-Encoding")
		raw, _ := io.ReadAll(r.Body)
		gotRawLen = len(raw)
		if gotEncoding == "gzip" {
			gz, err := gzip.NewReader(bytes.NewReader(raw))
			if err != nil {
				t.Errorf("upstream gunzip: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			gotDecoded, _ = io.ReadAll(gz)
			_ = gz.Close()
		} else {
			gotDecoded = raw
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer tlsSrv.Close()

	host := strings.TrimPrefix(tlsSrv.URL, "https://")
	t.Setenv("UPSTREAM_GZIP_HOSTS", host)

	payload := []byte(`{"model":"demo","messages":[{"role":"user","content":"` + strings.Repeat("context block ", 1200) + `"}]}`)
	resp, err := DoRequest(context.Background(), tlsSrv.Client(), http.MethodPost, tlsSrv.URL+"/v1/chat/completions", nil, payload)
	if err != nil {
		t.Fatalf("DoRequest: %v", err)
	}
	resp.Body.Close()

	if gotEncoding != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", gotEncoding)
	}
	if gotRawLen*2 >= len(payload) {
		t.Fatalf("expected >50%% wire reduction, compressed=%d raw=%d", gotRawLen, len(payload))
	}
	if !bytes.Equal(gotDecoded, payload) {
		t.Fatalf("decoded payload mismatch: len=%d want=%d", len(gotDecoded), len(payload))
	}
}

func TestDoRequest_CircuitBreakerDisablesGzipOn415AndFallsBack(t *testing.T) {
	resetUpstreamGzipStateForTest()
	defer resetUpstreamGzipStateForTest()

	var calls int32
	var encodings []string
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		enc := r.Header.Get("Content-Encoding")
		encodings = append(encodings, enc)
		if enc == "gzip" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			_, _ = w.Write([]byte(`{"error":"gzip not supported"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer tlsSrv.Close()

	host := strings.TrimPrefix(tlsSrv.URL, "https://")
	t.Setenv("UPSTREAM_GZIP_HOSTS", host)

	payload := []byte(`{"model":"demo","messages":[{"role":"user","content":"` + strings.Repeat("prompt text ", 1200) + `"}]}`)

	// First request attempts gzip, gets 415, trips circuit breaker, and retries uncompressed once.
	resp1, err := DoRequest(context.Background(), tlsSrv.Client(), http.MethodPost, tlsSrv.URL+"/v1/chat/completions", nil, payload)
	if err != nil {
		t.Fatalf("first DoRequest failed after 415 fallback: %v", err)
	}
	resp1.Body.Close()

	// Second request skips gzip immediately because circuit breaker is open.
	resp2, err := DoRequest(context.Background(), tlsSrv.Client(), http.MethodPost, tlsSrv.URL+"/v1/chat/completions", nil, payload)
	if err != nil {
		t.Fatalf("second DoRequest failed: %v", err)
	}
	resp2.Body.Close()

	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Fatalf("upstream calls = %d, want 3 (1 gzip 415 + 1 fallback + 1 direct identity)", got)
	}
	if len(encodings) != 3 || encodings[0] != "gzip" || encodings[1] != "" || encodings[2] != "" {
		t.Fatalf("encodings sequence = %v, want [gzip \"\" \"\"]", encodings)
	}
}

// Some upstreams answer a gzip body they cannot read with 400 instead of 415.
func TestDoRequest_RetriesUncompressedOn400(t *testing.T) {
	payload := []byte(`{"model":"demo","messages":[{"role":"user","content":"` + strings.Repeat("context block ", 1200) + `"}]}`)
	for _, tc := range []struct {
		name          string
		plainStatus   int
		wantErr       bool
		wantGzipAgain bool
	}{
		{"gzip is the problem", http.StatusOK, false, false},
		{"the request itself is invalid", http.StatusBadRequest, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetUpstreamGzipStateForTest()
			defer resetUpstreamGzipStateForTest()
			var encodings []string
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				encodings = append(encodings, r.Header.Get("Content-Encoding"))
				body, _ := io.ReadAll(r.Body)
				if r.Header.Get("Content-Encoding") == "gzip" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if !bytes.Equal(body, payload) {
					t.Error("the retry must carry the original body")
				}
				w.WriteHeader(tc.plainStatus)
				_, _ = w.Write([]byte(`{"from":"plain"}`))
			}))
			defer srv.Close()
			t.Setenv("UPSTREAM_GZIP_HOSTS", strings.TrimPrefix(srv.URL, "https://"))

			for range 2 {
				resp, err := DoRequest(context.Background(), srv.Client(), http.MethodPost, srv.URL, nil, payload)
				if (err != nil) != tc.wantErr {
					t.Fatalf("error = %v, want error %v", err, tc.wantErr)
				}
				if err != nil {
					if !strings.Contains(string(err.(*UpstreamError).Body), "plain") {
						t.Errorf("the caller must see the answer to the readable request, got %v", err)
					}
					continue
				}
				resp.Body.Close()
			}
			want := "gzip,,"
			if tc.wantGzipAgain {
				want = "gzip,,gzip,"
			}
			if got := strings.Join(encodings, ","); got != want {
				t.Errorf("encodings = %q, want %q", got, want)
			}
		})
	}
}

// Requests sent through a relay carry the real upstream in x-relay-target.
func TestDoRequest_GzipFollowsTheRelayTarget(t *testing.T) {
	payload := []byte(`{"model":"demo","messages":[{"role":"user","content":"` + strings.Repeat("context block ", 1200) + `"}]}`)
	for target, want := range map[string]string{
		"https://api.example.com":   "gzip",
		"https://other.example.com": "",
		"http://api.example.com":    "",
	} {
		resetUpstreamGzipStateForTest()
		var got string
		relay := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r.Header.Get("Content-Encoding")
		}))
		t.Setenv("UPSTREAM_GZIP_HOSTS", "api.example.com")
		resp, err := DoRequest(context.Background(), relay.Client(), http.MethodPost, relay.URL, map[string]string{"x-relay-target": target}, payload)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		relay.Close()
		if got != want {
			t.Errorf("%s: Content-Encoding = %q, want %q", target, got, want)
		}
	}
	resetUpstreamGzipStateForTest()
}
