package translator

import (
	"encoding/json"
	"testing"
)

func TestAntigravityOutputLimit(t *testing.T) {
	limit := func(config string) float64 {
		t.Helper()
		raw, err := WrapForAntigravity([]byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]`+config+`}`), "p", "gemini-3.8-flash-high")
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Request struct {
				GenerationConfig struct {
					MaxOutputTokens float64 `json:"maxOutputTokens"`
				} `json:"generationConfig"`
			} `json:"request"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out.Request.GenerationConfig.MaxOutputTokens
	}
	if got := limit(``); got != 65536 {
		t.Errorf("default output limit = %v, want the model maximum 65536", got)
	}
	if got := limit(`,"generationConfig":{"maxOutputTokens":3000}`); got != 3000 {
		t.Errorf("client limit changed to %v", got)
	}
}
