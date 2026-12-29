package admin

import (
	"testing"

	"zyrouter/backend/internal/proxy"
)

func TestGzipVerdict(t *testing.T) {
	for _, tc := range []struct {
		probe  proxy.GzipProbe
		status string
		want   string
	}{
		{proxy.GzipProbe{Sent: true, Status: 200}, "ok", "supported"},
		{proxy.GzipProbe{Sent: true, Status: 400}, "ok", "unsupported"},
		{proxy.GzipProbe{Sent: true, Status: 415}, "ok", "unsupported"},
		{proxy.GzipProbe{Sent: true, Status: 429}, "ok", "unknown"},
		{proxy.GzipProbe{Sent: true}, "ok", "unknown"},
		{proxy.GzipProbe{}, "ok", "unknown"},
		{proxy.GzipProbe{Sent: true, Status: 401}, "error", "unknown"},
	} {
		if got, _ := gzipVerdict(&tc.probe, &ProviderTestResult{Status: tc.status}); got != tc.want {
			t.Errorf("%+v, %s: got %s, want %s", tc.probe, tc.status, got, tc.want)
		}
	}
}
