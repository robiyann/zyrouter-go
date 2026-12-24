package executor

import (
	"encoding/json"
	"testing"
)

func TestExecutorsDoNotShortenAnswers(t *testing.T) {
	decode := func(raw []byte) map[string]any {
		t.Helper()
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	const messages = `"messages":[{"role":"user","content":"hi"}]`

	qoder := func(extra string) any {
		body := decode(prepareQoderFullPayload([]byte(`{"model":"m",`+messages+extra+`}`), "m"))
		return body["parameters"].(map[string]any)["max_tokens"]
	}
	if got := qoder(`,"max_tokens":20000`); got != float64(20000) {
		t.Errorf("qoder ignored the client's max_tokens: %v", got)
	}
	if got := qoder(`,"max_completion_tokens":21000`); got != float64(21000) {
		t.Errorf("qoder ignored the client's max_completion_tokens: %v", got)
	}
	if got := qoder(``); got != float64(defaultOutputTokens) {
		t.Errorf("qoder default = %v", got)
	}

	zcode := func(extra string) any {
		raw, err := zcodeShapePlanBody([]byte(`{"model":"glm-5.3-flash",`+messages+extra+`}`), "s", "d", "a")
		if err != nil {
			t.Fatal(err)
		}
		return decode(raw)["max_tokens"]
	}
	if got := zcode(``); got != float64(defaultOutputTokens) {
		t.Errorf("zcode default = %v", got)
	}
	if got := zcode(`,"max_tokens":100`); got != float64(100) {
		t.Errorf("zcode changed the client's limit: %v", got)
	}

	raw, err := chatToResponsesBody([]byte(`{"model":"muse",` + messages + `}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, exists := decode(raw)["max_output_tokens"]; exists {
		t.Errorf("muse added a limit the client did not ask for: %v", got)
	}
}
