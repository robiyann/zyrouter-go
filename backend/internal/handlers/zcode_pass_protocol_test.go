package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/db"
)

func TestZCodePassClientProtocols(t *testing.T) {
	const gatewayKey = "zy_mock_protocol_gateway_key"
	const usage = `{"prompt_tokens":10,"completion_tokens":7,"prompt_tokens_details":{"cached_tokens":3}}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/coding/paas/v4/chat/completions" || r.Header.Get("Authorization") != "Bearer mock-coding-plan" {
			t.Error("request did not use the Z.ai Coding Plan path and upstream bearer credential")
		}
		var body struct {
			Model    string
			Stream   bool
			TopP     float64 `json:"top_p"`
			Stop     []string
			Messages []struct {
				Role      string
				Content   json.RawMessage
				Reasoning string            `json:"reasoning_content"`
				ToolID    string            `json:"tool_call_id"`
				ToolCalls []json.RawMessage `json:"tool_calls"`
			}
			Tools []struct {
				Type     string
				Function struct{ Name string }
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		if body.Model != "glm-5.3-flash" || len(body.Messages) == 0 {
			t.Errorf("wrong upstream model %q", body.Model)
			http.Error(w, "invalid chat request", http.StatusBadRequest)
			return
		}
		last := body.Messages[len(body.Messages)-1]
		if last.Role == "tool" {
			if len(body.Messages) < 2 {
				t.Error("tool result arrived without the preceding assistant message")
				http.Error(w, "missing tool history", http.StatusBadRequest)
				return
			}
			assistant := body.Messages[len(body.Messages)-2]
			if last.ToolID != "call_test" || len(assistant.ToolCalls) != 1 || assistant.Reasoning != "checking" {
				t.Error("Anthropic tool result and prior reasoning did not survive translation")
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"id":"chatcmpl-test","model":"glm-5.3-flash","choices":[{"message":{"role":"assistant","content":"tool result received"},"finish_reason":"stop"}],"usage":`+usage+`}`)
			return
		}
		if len(body.Tools) > 0 && (body.Tools[0].Type != "function" || body.Tools[0].Function.Name != "lookup" || body.TopP != 0.8 || len(body.Stop) != 1 || body.Stop[0] != "END") {
			t.Errorf("unexpected translated tool or sampling parameters: %+v", body)
		}
		if body.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			if string(last.Content) == `"stream error"` {
				fmt.Fprint(w, "event: error\ndata: {\"error\":{\"message\":\"private provider detail\"}}\n\n")
				return
			}
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-test\",\"model\":\"glm-5.3-flash\",\"choices\":[{\"delta\":{\"reasoning_content\":\"checking\"}}]}\n\n")
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-test\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_test\",\"type\":\"function\",\"function\":{\"name\":\"lookup\",\"arguments\":\"{\\\"id\\\":\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-test\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"1}\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-test\",\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n")
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-test\",\"choices\":[],\"usage\":"+usage+"}\n\n")
			if string(last.Content) != `"stream EOF"` {
				fmt.Fprint(w, "data: [DONE]\n\n")
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"chatcmpl-test","model":"glm-5.3-flash","choices":[{"message":{"role":"assistant","reasoning_content":"checking","tool_calls":[{"id":"call_test","type":"function","function":{"name":"lookup","arguments":"{\"id\":1}"}}]},"finish_reason":"tool_calls"}],"usage":`+usage+`}`)
	}))
	defer upstream.Close()
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	data, err := json.Marshal(map[string]string{
		"apiKey": "mock-coding-plan", "baseUrl": upstream.URL + "/api/coding/paas/v4/chat/completions",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, isActive, data, createdAt, updatedAt)
		VALUES ('coding-plan', 'zcode-pass', 'apikey', 1, ?, '2026-01-01', '2026-01-01')`, string(data)); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetModelAliasRecord("coding", "zcode-pass", "glm-5.3-flash", nil, nil, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateApiKey("protocol-key", gatewayKey, "Protocol test", "", "administrator", nil); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	SetupServerRouter(router, repo, nil)

	const openAI = `"model":"coding","messages":[{"role":"user","content":"look up ID 1"}]`
	const messages = openAI + `,"max_tokens":64,"top_p":0.8,"stop_sequences":["END"],"tools":[{"name":"lookup","input_schema":{"type":"object","properties":{"id":{"type":"integer"}}}}]`
	for _, tc := range []struct {
		name, url, body string
		stream          bool
		want, absent    []string
	}{
		{"OpenAI JSON", "/v1/chat/completions", openAI, false, []string{`"tool_calls"`, `"finish_reason":"tool_calls"`}, []string{`"tool_use"`}},
		{"OpenAI SSE", "/v1/chat/completions", openAI, true, []string{`"tool_calls"`, "data: [DONE]"}, []string{"event: message_stop"}},
		{"Anthropic JSON", "/v1/messages", messages, false, []string{`"type":"message"`, `"stop_reason":"tool_use"`, `"input":{"id":1}`, `"input_tokens":7`, `"cache_read_input_tokens":3`}, []string{`"tool_calls"`}},
		{"Anthropic SSE", "/v1/messages", messages, true, []string{"event: message_start", "event: content_block_start", `"type":"thinking_delta"`, `"partial_json":"{\"id\":1}"`, `"stop_reason":"tool_use"`, `"output_tokens":7`, `"cache_read_input_tokens":3`, "event: message_stop"}, []string{"data: [DONE]"}},
		{"Anthropic SSE without sentinel", "/v1/messages", strings.Replace(messages, "look up ID 1", "stream EOF", 1), true, []string{`"output_tokens":7`, "event: message_stop"}, []string{"data: [DONE]"}},
		{"Anthropic stream error", "/v1/messages", strings.Replace(messages, "look up ID 1", "stream error", 1), true, []string{"event: error", `"type":"api_error"`}, []string{"data: [DONE]", "private provider detail", "event: message_stop"}},
		{"Anthropic tool result", "/v1/messages", `"model":"coding","max_tokens":64,"messages":[{"role":"user","content":"look up ID 1"},{"role":"assistant","content":[{"type":"thinking","thinking":"checking","signature":""},{"type":"tool_use","id":"call_test","name":"lookup","input":{"id":1}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_test","content":"found"}]}]`, false, []string{"tool result received", `"stop_reason":"end_turn"`}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf("{%s,\"stream\":%t}", tc.body, tc.stream)
			req := httptest.NewRequest(http.MethodPost, tc.url, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			if tc.url == "/v1/messages" {
				req.Header.Set("X-API-Key", gatewayKey)
				req.Header.Set("Anthropic-Version", "2023-06-01")
			} else {
				req.Header.Set("Authorization", "Bearer "+gatewayKey)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			contentType := "application/json"
			if tc.stream {
				contentType = "text/event-stream"
			}
			if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), contentType) {
				t.Fatalf("unexpected response: %d %v %s", rec.Code, rec.Header(), rec.Body)
			}
			for _, want := range tc.want {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("response lacks %q: %s", want, rec.Body)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(rec.Body.String(), absent) {
					t.Errorf("unexpected protocol marker %q in %s", absent, rec.Body)
				}
			}
			if tc.url == "/v1/messages" && tc.stream && tc.name != "Anthropic stream error" {
				last := strings.LastIndex(rec.Body.String(), "event: ")
				if last < 0 || !strings.HasPrefix(rec.Body.String()[last:], "event: message_stop\n") || strings.Count(rec.Body.String(), "event: message_stop\n") != 1 {
					t.Fatalf("expected one terminal message_stop event: %s", rec.Body)
				}
			}
		})
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens", strings.NewReader("{"+messages+"}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", gatewayKey)
	req.Header.Set("Anthropic-Version", "2023-06-01")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var tokens struct {
		Input int `json:"input_tokens"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tokens); err != nil || rec.Code != http.StatusOK || tokens.Input <= 0 {
		t.Fatalf("unexpected token count response: %d %s", rec.Code, rec.Body)
	}
}
