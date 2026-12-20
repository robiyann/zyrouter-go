package middleware

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"strings"

	"zyrouter/backend/internal/handlerutil"
)

// DecompressRequest decodes gzip-compressed HTTP request bodies while enforcing
// maxBytes on both compressed input and decompressed output to prevent zip bombs.
// Unsupported Content-Encoding values are rejected with HTTP 415.
func DecompressRequest(maxBytes int64) func(http.Handler) http.Handler {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBodySize
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawEnc := strings.TrimSpace(strings.Join(r.Header.Values("Content-Encoding"), ","))
			if rawEnc == "" {
				next.ServeHTTP(w, r)
				return
			}
			enc := strings.ToLower(rawEnc)
			if enc == "identity" {
				r.Header.Del("Content-Encoding")
				next.ServeHTTP(w, r)
				return
			}
			if enc != "gzip" && enc != "x-gzip" {
				handlerutil.WriteJSONError(w, http.StatusUnsupportedMediaType, "unsupported Content-Encoding; supported: gzip, identity")
				return
			}
			if r.Body == nil || r.Body == http.NoBody {
				r.Header.Del("Content-Encoding")
				next.ServeHTTP(w, r)
				return
			}

			origBody := r.Body
			defer origBody.Close()
			compressedReader := http.MaxBytesReader(w, origBody, maxBytes)

			gz, err := gzip.NewReader(compressedReader)
			if err != nil {
				var maxErr *http.MaxBytesError
				if errors.As(err, &maxErr) {
					handlerutil.WriteJSONError(w, http.StatusRequestEntityTooLarge, "compressed request body exceeds maximum size")
					return
				}
				handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid gzip request body")
				return
			}

			decoded, err := io.ReadAll(io.LimitReader(gz, maxBytes+1))
			closeErr := gz.Close()
			if err != nil {
				var maxErr *http.MaxBytesError
				if errors.As(err, &maxErr) {
					handlerutil.WriteJSONError(w, http.StatusRequestEntityTooLarge, "compressed request body exceeds maximum size")
					return
				}
				handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid gzip request body")
				return
			}
			if int64(len(decoded)) > maxBytes {
				handlerutil.WriteJSONError(w, http.StatusRequestEntityTooLarge, "decompressed request body exceeds maximum size")
				return
			}
			if closeErr != nil {
				handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid gzip request body")
				return
			}

			r.Header.Del("Content-Encoding")
			r.ContentLength = int64(len(decoded))
			r.Body = io.NopCloser(bytes.NewReader(decoded))
			next.ServeHTTP(w, r)
		})
	}
}
