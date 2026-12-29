package chat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestUnsupportedParamIsDroppedAndRemembered(t *testing.T) {
	calls := 0
	var last map[string]any
	h, _ := limitedHandler(t, 0, func(w http.ResponseWriter, r *http.Request) {
		calls++
		raw, _ := io.ReadAll(r.Body)
		last = nil
		_ = json.Unmarshal(raw, &last)
		w.Header().Set("Content-Type", "application/json")
		if _, ok := last["thinking"]; ok {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"code":400,"message":"parameter \"thinking\" is not supported","error":{"message":"parameter \"thinking\" is not supported","param":"thinking","code":"unsupported_parameter"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hi"}}]}`))
	})
	send := func(model string) int {
		t.Helper()
		calls = 0
		body := []byte(`{"model":"` + model + `","thinking":{"type":"enabled"},"temperature":0.5,"messages":[{"role":"user","content":"hi"}]}`)
		if err := h.handleAccountFallback(context.Background(), httptest.NewRecorder(), "bn", model, "", body, false, false, "/v1/chat/completions"); err != nil {
			t.Fatal(err)
		}
		if last["temperature"] != 0.5 || last["messages"] == nil {
			t.Errorf("other fields must stay: %v", last)
		}
		return calls
	}
	for i, want := range []int{2, 1} {
		if got := send("m"); got != want {
			t.Errorf("request %d used %d upstream calls, want %d", i+1, got, want)
		}
	}
	if got := send("other"); got != 2 {
		t.Errorf("another model must be tried on its own, got %d calls", got)
	}
}

func TestNamedRejectedParams(t *testing.T) {
	for _, tc := range []struct {
		body     string
		want     []string
		explicit bool
	}{
		{`{"error":{"message":"parameter 'reasoning_effort' is not supported"}}`, []string{"reasoning_effort"}, false},
		{`{"error":{"message":"value not supported","param":"reasoning_effort","code":"invalid_value"}}`, []string{"reasoning_effort"}, false},
		{`{"error":{"message":"Unknown parameter: 'seed'.","param":"seed","code":"unknown_parameter"}}`, []string{"seed"}, true},
		{`{"error":{"message":"this user cannot store images, not supported"}}`, nil, false},
		{`{"error":{"message":"no tools","param":"tools","code":"unsupported_parameter"}}`, nil, true},
		{`{"error":{"message":"\"thinking\" budget is too large"}}`, nil, false},
	} {
		got, explicit := namedRejectedParams(&upstreamError{StatusCode: 400, Body: []byte(tc.body)})
		if !slices.Equal(got, tc.want) || explicit != tc.explicit {
			t.Errorf("%s: got %v %v", tc.body, got, explicit)
		}
	}
	if got, _ := namedRejectedParams(&upstreamError{StatusCode: 500, Body: []byte(`{"error":"\"thinking\" not supported"}`)}); got != nil {
		t.Errorf("only a 400 counts, got %v", got)
	}
}
