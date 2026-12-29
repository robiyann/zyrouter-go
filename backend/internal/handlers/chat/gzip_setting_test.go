package chat

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"zyrouter/backend/internal/db"
	internalproxy "zyrouter/backend/internal/proxy"
)

func TestProviderGzipSettingAndProbe(t *testing.T) {
	var encodings []string
	accepts := true
	failing := false
	h, repo := limitedHandler(t, 0, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		enc := r.Header.Get("Content-Encoding")
		encodings = append(encodings, enc)
		if failing || (enc == "gzip" && !accepts) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hi"}}]}`))
	})
	send := func(ctx context.Context, prompt string) string {
		t.Helper()
		encodings = nil
		res, err := h.TestProviderModel(ctx, "bn", "slot-1", "m", prompt)
		if err != nil {
			t.Fatal(err)
		}
		return res.Status + ":" + strings.Join(encodings, ",")
	}
	set := func(on bool) {
		t.Helper()
		settings, _ := repo.GetSettings()
		settings.ProviderStrategies = map[string]db.ProviderStrategy{"bn": {GzipRequests: &on}}
		if err := repo.UpdateSettingsData(settings); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(name, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	large := strings.Repeat("context block ", 1200)

	expect("no setting", send(context.Background(), large), "ok:")
	set(true)
	expect("on", send(context.Background(), large), "ok:gzip")
	expect("on, small request", send(context.Background(), "ping"), "ok:")
	set(false)
	expect("off", send(context.Background(), large), "ok:")

	probe := func(name, want string, sent bool, status int) {
		t.Helper()
		ctx, p := internalproxy.WithGzipProbe(context.Background())
		expect(name, send(ctx, "ping"), want)
		if p.Sent != sent || p.Status != status {
			t.Errorf("%s: probe = %+v, want sent=%v status=%d", name, *p, sent, status)
		}
	}
	probe("probe accepted", "ok:gzip", true, 200)
	accepts = false
	probe("probe refused", "ok:gzip,", true, 400)
	failing = true
	probe("provider failing anyway", "error:gzip,", true, 400)

	failing = false
	set(true)
	expect("refused gzip still succeeds", send(context.Background(), large), "ok:gzip,")
	expect("then gzip pauses", send(context.Background(), large), "ok:")
	accepts = true
	probe("a passing test", "ok:gzip", true, 200)
	expect("ends the pause", send(context.Background(), large), "ok:gzip")
}
