package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"zyrouter/backend/internal/providers"
	"zyrouter/backend/internal/proxy"
)

func TestForwardFreePi_ScrubsMistralParamsAndBlocksSessionID(t *testing.T) {
	var gotHeaders http.Header
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"resp-1",
			"model":"qwen/qwen3.7-flash",
			"choices":[{"index":0,"message":{"role":"assistant","content":[{"type":"thinking","text":"plan"},{"type":"text","text":"ok"}],"tool_calls":[{"id":"c1","type":"function","function":{"name":"read","arguments":{"path":"a.go"}}}]},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":10,"completion_tokens":5}
		}`))
	}))
	defer srv.Close()

	rec := httptest.NewRecorder()
	body := []byte(`{
		"model":"fp-qwen3.7-flash",
		"messages":[{"role":"user","content":"hi"}],
		"max_completion_tokens":128,
		"reasoning_effort":"high",
		"metadata":{"call_source":"vibe_code"},
		"prompt_mode":"reasoning",
		"safe_prompt":true,
		"random_seed":42
	}`)
	cfg := &providers.ProviderConfig{
		BaseURL:       srv.URL,
		AuthHeader:    "Authorization",
		AuthScheme:    "bearer",
		StaticHeaders: map[string]string{"x-client-version": "0.6.28", "x-session-id": "must-not-leak"},
	}

	err := ForwardFreePi(rec, &Request{
		Ctx:         context.Background(),
		Client:      srv.Client(),
		Config:      cfg,
		APIKey:      "jwt-secret",
		ModelName:   "qwen3.7-flash",
		PublicModel: "fp-qwen3.7-flash",
		Body:        body,
	})
	if err != nil {
		t.Fatalf("ForwardFreePi failed: %v", err)
	}
	if gotHeaders.Get("x-session-id") != "" {
		t.Fatalf("expected x-session-id to be omitted, got %q", gotHeaders.Get("x-session-id"))
	}
	if gotHeaders.Get("x-client-version") != "0.6.28" {
		t.Fatalf("expected x-client-version 0.6.28, got %q", gotHeaders.Get("x-client-version"))
	}
	if gotBody["model"] != "qwen3.7-flash" {
		t.Errorf("expected upstream model qwen3.7-flash, got %v", gotBody["model"])
	}
	if gotBody["max_tokens"] != float64(128) {
		t.Errorf("expected max_completion_tokens converted to max_tokens=128, got %v", gotBody["max_tokens"])
	}
	for _, forbidden := range []string{"reasoning_effort", "metadata", "prompt_mode", "safe_prompt", "random_seed"} {
		if _, ok := gotBody[forbidden]; ok {
			t.Errorf("expected Mistral param %q stripped for FreePi", forbidden)
		}
	}

	var respObj map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &respObj); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if respObj["model"] != "fp-qwen3.7-flash" {
		t.Errorf("expected response model rewritten to PublicModel, got %v", respObj["model"])
	}
	choices := respObj["choices"].([]any)
	choice := choices[0].(map[string]any)
	if choice["finish_reason"] != "tool_calls" {
		t.Errorf("expected finish_reason=tool_calls, got %v", choice["finish_reason"])
	}
	msg := choice["message"].(map[string]any)
	if msg["content"] != "ok" || msg["reasoning_content"] != "plan" {
		t.Errorf("unexpected normalized message: %+v", msg)
	}
	tc := msg["tool_calls"].([]any)[0].(map[string]any)
	fn := tc["function"].(map[string]any)
	if fn["arguments"] != `{"path":"a.go"}` {
		t.Errorf("expected object arguments marshaled to string, got %#v", fn["arguments"])
	}
}

func TestForwardMistral_StripsReasoningContentFromMessages(t *testing.T) {
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp-2","model":"deepseek-v4-1-flash-1017","choices":[{"index":0,"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	rec := httptest.NewRecorder()
	body := []byte(`{
		"model":"deepseek-v4-1-flash",
		"messages":[
			{"role":"developer","content":"be concise"},
			{"role":"user","content":"do you have camoufox?"},
			{"role":"assistant","content":"","reasoning_content":"User asks about camoufox","refusal":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"bash","arguments":"{\"cmd\":\"which camoufox\"}"}}]},
			{"role":"tool","tool_call_id":"call_1","content":"not found"}
		]
	}`)
	cfg := &providers.ProviderConfig{
		BaseURL:    srv.URL,
		AuthHeader: "Authorization",
		AuthScheme: "bearer",
	}

	if err := ForwardMistral(rec, &Request{
		Ctx:       context.Background(),
		Client:    srv.Client(),
		Config:    cfg,
		APIKey:    "sk-mistral",
		ModelName: "deepseek-v4-1-flash",
		Body:      body,
	}); err != nil {
		t.Fatalf("ForwardMistral failed: %v", err)
	}

	msgs, ok := gotBody["messages"].([]any)
	if !ok || len(msgs) != 4 {
		t.Fatalf("expected 4 messages, got %#v", gotBody["messages"])
	}
	if msgs[0].(map[string]any)["role"] != "system" {
		t.Errorf("expected developer role mapped to system, got %v", msgs[0].(map[string]any)["role"])
	}
	assistant := msgs[2].(map[string]any)
	if _, hasReasoning := assistant["reasoning_content"]; hasReasoning {
		t.Errorf("expected reasoning_content stripped from assistant message")
	}
	if _, hasRefusal := assistant["refusal"]; hasRefusal {
		t.Errorf("expected refusal stripped from assistant message")
	}
	if _, hasTools := assistant["tool_calls"]; !hasTools {
		t.Errorf("expected tool_calls preserved on assistant message")
	}
}

func TestForwardFreePi_RejectsSilentFallbackNonStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp","model":"deepseek-v4-flash-0731","choices":[{"message":{"role":"assistant","content":"wrong"}}]}`))
	}))
	defer srv.Close()

	rec := httptest.NewRecorder()
	err := ForwardFreePi(rec, &Request{
		Ctx:         context.Background(),
		Client:      srv.Client(),
		Config:      &providers.ProviderConfig{BaseURL: srv.URL},
		APIKey:      "jwt",
		ModelName:   "qwen3.7-flash",
		PublicModel: "fp-qwen3.7-flash",
		Body:        []byte(`{"model":"qwen3.7-flash","messages":[{"role":"user","content":"hi"}]}`),
	})
	var ue *proxy.UpstreamError
	if !errors.As(err, &ue) || ue.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 UpstreamError on silent fallback, got %v", err)
	}
	if !strings.Contains(string(ue.Body), "upstream_fallback") {
		t.Errorf("expected upstream_fallback error body, got %s", ue.Body)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("expected zero bytes written to client on fallback, got %s", rec.Body.String())
	}
}

func TestForwardFreePi_StreamPreflightRejectsBeforeHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"1\",\"model\":\"deepseek-v4-flash-0731\",\"choices\":[{\"delta\":{\"content\":\"wrong\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()

	rec := httptest.NewRecorder()
	err := ForwardFreePi(rec, &Request{
		Ctx:         context.Background(),
		Client:      srv.Client(),
		Config:      &providers.ProviderConfig{BaseURL: srv.URL},
		APIKey:      "jwt",
		ModelName:   "qwen3.7-flash",
		PublicModel: "fp-qwen3.7-flash",
		IsStream:    true,
		Body:        []byte(`{"model":"qwen3.7-flash","messages":[{"role":"user","content":"hi"}],"stream":true}`),
	})
	var ue *proxy.UpstreamError
	if !errors.As(err, &ue) || ue.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 UpstreamError on stream silent fallback, got %v", err)
	}
	if rec.Header().Get("Content-Type") != "" || rec.Body.Len() != 0 {
		t.Fatalf("expected zero headers/bytes written before preflight check, got ct=%q body=%q", rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

func TestForwardFreePi_StreamNormalizesChunks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"1\",\"model\":\"qwen/qwen3.7-flash\",\"p\":\"extra\",\"choices\":[{\"delta\":{\"content\":[{\"type\":\"thinking\",\"text\":\"hmm\"},{\"type\":\"text\",\"text\":\"hi\"}]}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()

	rec := httptest.NewRecorder()
	var buf bytes.Buffer
	err := ForwardFreePi(rec, &Request{
		Ctx:         context.Background(),
		Client:      srv.Client(),
		Config:      &providers.ProviderConfig{BaseURL: srv.URL},
		APIKey:      "jwt",
		ModelName:   "qwen3.7-flash",
		PublicModel: "fp-qwen3.7-flash",
		IsStream:    true,
		ResponseBuf: &buf,
		Body:        []byte(`{"model":"qwen3.7-flash","messages":[{"role":"user","content":"hi"}],"stream":true}`),
	})
	if err != nil {
		t.Fatalf("ForwardFreePi stream failed: %v", err)
	}
	out := rec.Body.String()
	if !strings.Contains(out, `"model":"fp-qwen3.7-flash"`) {
		t.Errorf("expected rewritten model in SSE chunk, got %s", out)
	}
	if strings.Contains(out, `"p":`) {
		t.Errorf("expected field p stripped from SSE chunk, got %s", out)
	}
	if !strings.Contains(out, `"reasoning_content":"hmm"`) || !strings.Contains(out, `"content":"hi"`) {
		t.Errorf("expected thinking/text split in SSE chunk, got %s", out)
	}
}

func TestForwardMistral_VibeMetadataAndEffortNormalization(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"m1","model":"deepseek-v4-1-flash-1017","choices":[{"message":{"role":"assistant","content":"yo"}}]}`))
	}))
	defer srv.Close()

	rec := httptest.NewRecorder()
	err := ForwardMistral(rec, &Request{
		Ctx:         context.Background(),
		Client:      srv.Client(),
		Config:      &providers.ProviderConfig{BaseURL: srv.URL, AuthHeader: "Authorization", AuthScheme: "bearer"},
		APIKey:      "mistral-key",
		ModelName:   "deepseek-v4-1-flash",
		PublicModel: "ds-mistral",
		ConnData:    map[string]any{"poolMode": "vibe", "sessionId": "sess-123"},
		Body:        []byte(`{"model":"deepseek-v4-1-flash","messages":[{"role":"user","content":"hi"}],"reasoning":{"effort":"medium"},"metadata":{"rogue":true}}`),
	})
	if err != nil {
		t.Fatalf("ForwardMistral failed: %v", err)
	}
	if gotBody["model"] != "deepseek-v4-1-flash-1017" {
		t.Errorf("expected upstream model deepseek-v4-1-flash-1017, got %v", gotBody["model"])
	}
	if gotBody["reasoning_effort"] != "high" {
		t.Errorf("expected medium effort normalized to high, got %v", gotBody["reasoning_effort"])
	}
	meta, ok := gotBody["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("expected vibe metadata injected, got %#v", gotBody["metadata"])
	}
	if meta["call_source"] != "vibe_code" || meta["session_id"] != "sess-123" || meta["rogue"] != nil {
		t.Errorf("unexpected vibe metadata: %#v", meta)
	}

	var respObj map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &respObj)
	if respObj["model"] != "ds-mistral" {
		t.Errorf("expected public model ds-mistral in response, got %v", respObj["model"])
	}
}

func TestForwardMistral_APIKeyStripsMetadataAndNormalizes422(t *testing.T) {
	resetMistralPoolCooldowns()
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":"bad"}`))
	}))
	defer srv.Close()

	rec := httptest.NewRecorder()
	err := ForwardMistral(rec, &Request{
		Ctx:       context.Background(),
		Client:    srv.Client(),
		Config:    &providers.ProviderConfig{BaseURL: srv.URL, AuthHeader: "Authorization", AuthScheme: "bearer"},
		APIKey:    "mistral-key",
		ModelName: "zai-glm-5-3-flash",
		ConnData:  map[string]any{"poolMode": "apikey"},
		Body:      []byte(`{"model":"zai-glm-5-3-flash","messages":[{"role":"user","content":"hi"}],"metadata":{"bad":1}}`),
	})
	if _, ok := gotBody["metadata"]; ok {
		t.Errorf("expected client metadata stripped in explicit apikey mode, got %v", gotBody["metadata"])
	}
	if _, ok := gotBody["reasoning_effort"]; ok {
		t.Errorf("expected zai-glm-5-3-flash with empty default to omit reasoning_effort, got %v", gotBody["reasoning_effort"])
	}
	var ue *proxy.UpstreamError
	if !errors.As(err, &ue) || ue.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 422 normalized to 400 UpstreamError, got %v", err)
	}
}

func TestForwardMistral_DefaultsToVibe314WithPersistentSessionAndDualPoolFailover(t *testing.T) {
	resetMistralPoolCooldowns()

	var calls []map[string]any
	failVibe := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		calls = append(calls, body)
		_, hasVibeMeta := body["metadata"].(map[string]any)
		if failVibe && hasVibeMeta {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"Monthly allowance exceeded for Vibe & Studio"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"m-ok","model":"zai-glm-5-3-flash","choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer srv.Close()

	cfg := &providers.ProviderConfig{BaseURL: srv.URL, AuthHeader: "Authorization", AuthScheme: "bearer"}

	// 1. Default connection (ConnData == nil) MUST inject Vibe 3.1.4 metadata so $300 Vibe quota is billed, NOT $30 Studio/API.
	rec1 := httptest.NewRecorder()
	if err := ForwardMistral(rec1, &Request{
		Ctx:          context.Background(),
		Client:       srv.Client(),
		Config:       cfg,
		APIKey:       "mstrl_default_acc",
		ConnectionID: "conn-mistral-vibe-test",
		ModelName:    "glm-5-3-flash",
		PublicModel:  "glm-flash",
		Body:         []byte(`{"model":"glm-5-3-flash","messages":[{"role":"user","content":"ping 1"}]}`),
	}); err != nil {
		t.Fatalf("call 1 failed: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("expected 1 upstream call, got %d", len(calls))
	}
	meta1, ok := calls[0]["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("expected default Mistral request to inject Vibe metadata, got %#v", calls[0]["metadata"])
	}
	if meta1["call_source"] != "vibe_code" || meta1["version"] != "3.1.4" || meta1["os"] != "windows" || meta1["arch"] != "amd64" {
		t.Fatalf("unexpected Vibe metadata fields: %#v", meta1)
	}
	sid1, _ := meta1["session_id"].(string)
	if sid1 == "" {
		t.Fatal("expected non-empty session_id")
	}

	// 2. Second call on same ConnectionID MUST reuse the exact same persistent session_id.
	rec2 := httptest.NewRecorder()
	if err := ForwardMistral(rec2, &Request{
		Ctx:          context.Background(),
		Client:       srv.Client(),
		Config:       cfg,
		APIKey:       "mstrl_default_acc",
		ConnectionID: "conn-mistral-vibe-test",
		ModelName:    "glm",
		PublicModel:  "glm-flash",
		Body:         []byte(`{"model":"glm","messages":[{"role":"user","content":"ping 2"}]}`),
	}); err != nil {
		t.Fatalf("call 2 failed: %v", err)
	}
	meta2, _ := calls[1]["metadata"].(map[string]any)
	if meta2["session_id"] != sid1 {
		t.Fatalf("expected persistent session_id %q across requests, got %q", sid1, meta2["session_id"])
	}

	// 3. When $300 Vibe allowance is exhausted (429 quota error), default vibe,apikey mode
	// automatically fails over to $30 apikey pool AND cools down vibe for 900s.
	calls = nil
	failVibe = true
	rec3 := httptest.NewRecorder()
	if err := ForwardMistral(rec3, &Request{
		Ctx:          context.Background(),
		Client:       srv.Client(),
		Config:       cfg,
		APIKey:       "mstrl_default_acc",
		ConnectionID: "conn-mistral-vibe-test",
		ModelName:    "zai-glm-5-3-flash",
		Body:         []byte(`{"model":"zai-glm-5-3-flash","messages":[{"role":"user","content":"ping 3"}]}`),
	}); err != nil {
		t.Fatalf("expected dual-pool failover vibe -> apikey to succeed, got %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("expected 2 upstream attempts (vibe 429 -> apikey 200), got %d", len(calls))
	}
	if _, hasMeta := calls[0]["metadata"]; !hasMeta {
		t.Fatal("attempt 1 should have tried vibe pool with metadata")
	}
	if _, hasMeta := calls[1]["metadata"]; hasMeta {
		t.Fatal("attempt 2 should have fallen back to apikey pool without metadata")
	}

	// 4. Subsequent request while vibe is in 900s quota cooldown skips vibe directly to apikey (1 upstream call).
	calls = nil
	rec4 := httptest.NewRecorder()
	if err := ForwardMistral(rec4, &Request{
		Ctx:          context.Background(),
		Client:       srv.Client(),
		Config:       cfg,
		APIKey:       "mstrl_default_acc",
		ConnectionID: "conn-mistral-vibe-test",
		ModelName:    "zai-glm-5-3-flash",
		Body:         []byte(`{"model":"zai-glm-5-3-flash","messages":[{"role":"user","content":"ping 4"}]}`),
	}); err != nil {
		t.Fatalf("call 4 during vibe cooldown failed: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("expected vibe cooldown to skip straight to apikey in 1 call, got %d", len(calls))
	}
	if _, hasMeta := calls[0]["metadata"]; hasMeta {
		t.Fatal("expected apikey pool (no metadata) while vibe pool is in cooldown")
	}

	// 5. Strict poolMode="vibe" NEVER falls back to $30 Studio/API quota even when Vibe returns 429.
	resetMistralPoolCooldowns()
	calls = nil
	rec5 := httptest.NewRecorder()
	err := ForwardMistral(rec5, &Request{
		Ctx:          context.Background(),
		Client:       srv.Client(),
		Config:       cfg,
		APIKey:       "mstrl_strict_vibe",
		ConnectionID: "conn-mistral-strict-vibe",
		ConnData:     map[string]any{"poolMode": "vibe"},
		ModelName:    "zai-glm-5-3-flash",
		Body:         []byte(`{"model":"zai-glm-5-3-flash","messages":[{"role":"user","content":"ping 5"}]}`),
	})
	if err == nil || len(calls) != 1 {
		t.Fatalf("expected strict vibe mode to fail in 1 call without touching apikey pool, err=%v calls=%d", err, len(calls))
	}
}
