package chat

import (
	"net/http/httptest"
	"testing"

	"zyrouter/backend/internal/handlerutil"
)

func TestWriteForwardErrorKeepsTooLarge(t *testing.T) {
	for upstream, want := range map[int]int{413: 413, 400: 502, 500: 502} {
		rec := httptest.NewRecorder()
		writeForwardError(rec, &upstreamError{StatusCode: upstream, Body: []byte("private")}, handlerutil.WriteJSONError)
		if rec.Code != want {
			t.Errorf("upstream %d: client status = %d, want %d", upstream, rec.Code, want)
		}
	}
}
