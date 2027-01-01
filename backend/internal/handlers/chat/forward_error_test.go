package chat

import (
	"net/http/httptest"
	"strings"
	"testing"

	"zyrouter/backend/internal/handlerutil"
)

func TestWriteForwardErrorKeepsTooLarge(t *testing.T) {
	for upstream, want := range map[int]int{413: 413, 400: 400, 422: 400, 500: 502} {
		rec := httptest.NewRecorder()
		writeForwardError(rec, &upstreamError{StatusCode: upstream, Body: []byte("private")}, handlerutil.WriteJSONError)
		if strings.Contains(rec.Body.String(), "private") {
			t.Errorf("upstream %d: its text reached the client", upstream)
		}
		if rec.Code != want {
			t.Errorf("upstream %d: client status = %d, want %d", upstream, rec.Code, want)
		}
	}
}
