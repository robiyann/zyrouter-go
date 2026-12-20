package middleware

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		t.Fatalf("gzip writer: %v", err)
	}
	if _, err := zw.Write(raw); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestDecompressRequest_DecodesValidGzipAndStripsHeader(t *testing.T) {
	want := `{"model":"demo","messages":[{"role":"user","content":"hello world"}]}`
	packed := gzipBytes(t, []byte(want))

	var gotBody string
	var gotEncoding string
	var gotLen int64
	h := DecompressRequest(1024)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		gotBody = string(b)
		gotEncoding = r.Header.Get("Content-Encoding")
		gotLen = r.ContentLength
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(packed))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if gotBody != want {
		t.Fatalf("decoded body = %q, want %q", gotBody, want)
	}
	if gotEncoding != "" {
		t.Fatalf("Content-Encoding should be stripped after decode, got %q", gotEncoding)
	}
	if gotLen != int64(len(want)) {
		t.Fatalf("ContentLength = %d, want %d", gotLen, len(want))
	}
}

func TestDecompressRequest_PassesThroughIdentityAndEmptyEncoding(t *testing.T) {
	for _, enc := range []string{"", "identity", "IDENTITY"} {
		want := `{"ok":true}`
		h := DecompressRequest(1024)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if string(b) != want {
				t.Errorf("enc=%q body = %q, want %q", enc, string(b), want)
			}
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(want))
		if enc != "" {
			req.Header.Set("Content-Encoding", enc)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("enc=%q status = %d, want 200", enc, rec.Code)
		}
	}
}

func TestDecompressRequest_RejectsUnsupportedEncodingWith415(t *testing.T) {
	for _, enc := range []string{"br", "deflate", "zstd", "gzip, br"} {
		called := false
		h := DecompressRequest(1024)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
		}))

		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("payload"))
		req.Header.Set("Content-Encoding", enc)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if called {
			t.Fatalf("enc=%q downstream handler should not be called", enc)
		}
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("enc=%q status = %d, want 415", enc, rec.Code)
		}
	}
}

func TestDecompressRequest_RejectsCorruptGzipWith400(t *testing.T) {
	called := false
	h := DecompressRequest(1024)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("not-valid-gzip-bytes"))
	req.Header.Set("Content-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if called {
		t.Fatal("downstream handler should not be called on corrupt gzip")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestDecompressRequest_RejectsGzipBombExceedingDecompressedLimitWith413(t *testing.T) {
	// 16 KiB of repeated text compresses to < 200 bytes, exceeding the 1024-byte decompressed cap.
	bomb := bytes.Repeat([]byte("A"), 16*1024)
	packed := gzipBytes(t, bomb)
	if len(packed) >= 1024 {
		t.Fatalf("compressed fixture too large (%d bytes)", len(packed))
	}

	called := false
	h := DecompressRequest(1024)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(packed))
	req.Header.Set("Content-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if called {
		t.Fatal("downstream handler should not be called when decompressed size exceeds limit")
	}
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
}
