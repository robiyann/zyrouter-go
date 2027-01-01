package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"zyrouter/backend/internal/constants"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/translator"
	"zyrouter/backend/internal/usagetracker"
)

func TestLogUsageSharesStableRequestIDWithHistory(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	const requestID = "cross-stream-request-id"
	NewChatHandler(repo).LogUsage(&UsageLogInfo{
		Provider: "deepseek", Model: "deepseek-chat", ConnectionID: "conn-1",
		APIKey: "test-upstream-key", Endpoint: "/v1/chat/completions", RequestID: requestID,
	}, &translator.OpenAIUsage{PromptTokens: 1, CompletionTokens: 1}, 1, []byte(`{"messages":[]}`), nil)

	var historyID string
	if err := database.QueryRow(`SELECT json_extract(meta, '$.requestId') FROM usageHistory ORDER BY id DESC LIMIT 1`).Scan(&historyID); err != nil {
		t.Fatalf("read history request ID: %v", err)
	}
	if historyID != requestID {
		t.Fatalf("history ID = %q, want %q", historyID, requestID)
	}
	for _, recent := range usagetracker.GetTracker().GetActiveState(nil).RecentRequests {
		if recent.ID == requestID {
			return
		}
	}
	t.Fatalf("live tracker did not publish request ID %q", requestID)
}

func TestExtractContent(t *testing.T) {
	tests := []struct {
		name    string
		content any
		want    string
	}{
		{"string content", "hello world", "hello world"},
		{
			"array of text blocks",
			[]any{
				map[string]any{"text": "first"},
				map[string]any{"text": "second"},
			},
			"first second",
		},
		{"empty array", []any{}, ""},
		{"non-string non-array (number)", 42, "42"},
		{"nil content", nil, "<nil>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractContent(tt.content)
			if got != tt.want {
				t.Errorf("extractContent() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMaskAPIKeyPure(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want string
	}{
		{"short key (< 8 chars)", "abc", "***"},
		{"exact 8 chars", "12345678", "***"},
		{"long key", "sk-1234567890abcdef12345678", "sk-1***5678"},
		{"empty key", "", "***"},
		{"7 chars", "1234567", "***"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := maskAPIKey(tt.key)
			if got != tt.want {
				t.Errorf("maskAPIKey(%q) = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}

func TestExtractRequestMessages(t *testing.T) {
	t.Run("valid messages", func(t *testing.T) {
		body := buildRequestBody([]translator.OpenAIMessage{
			{Role: "user", Content: "hello"},
			{Role: "assistant", Content: "world"},
		})
		msgs := extractRequestMessages(body)
		if len(msgs) != 2 {
			t.Fatalf("expected 2 messages, got %d", len(msgs))
		}
		if msgs[0]["role"] != "user" || msgs[0]["content"] != "hello" {
			t.Errorf("first message mismatch: %v", msgs[0])
		}
		if msgs[1]["role"] != "assistant" || msgs[1]["content"] != "world" {
			t.Errorf("second message mismatch: %v", msgs[1])
		}
	})

	t.Run("truncated content", func(t *testing.T) {
		longContent := strings.Repeat("a", constants.MaxMessageContentLen+100)
		body := buildRequestBody([]translator.OpenAIMessage{
			{Role: "user", Content: longContent},
		})
		msgs := extractRequestMessages(body)
		if len(msgs) != 1 {
			t.Fatalf("expected 1 message, got %d", len(msgs))
		}
		expected := longContent[:constants.MaxMessageContentLen] + "..."
		if msgs[0]["content"] != expected {
			t.Errorf("content truncated: got %d chars, want %d",
				len(msgs[0]["content"]), len(expected))
		}
	})

	t.Run("exceeds max logged messages", func(t *testing.T) {
		msgs := make([]translator.OpenAIMessage, constants.MaxLoggedMessages+5)
		for i := range msgs {
			msgs[i] = translator.OpenAIMessage{
				Role:    "user",
				Content: "msg",
			}
		}
		body := buildRequestBody(msgs)
		result := extractRequestMessages(body)
		if len(result) != constants.MaxLoggedMessages {
			t.Fatalf("expected %d messages, got %d", constants.MaxLoggedMessages, len(result))
		}
		// Keep last MaxLoggedMessages
		if result[0]["content"] != "msg" {
			t.Errorf("expected last messages, got %v", result[0])
		}
	})

	t.Run("empty body", func(t *testing.T) {
		msgs := extractRequestMessages([]byte{})
		if msgs != nil {
			t.Errorf("expected nil for empty body, got %v", msgs)
		}
	})

	t.Run("malformed JSON", func(t *testing.T) {
		msgs := extractRequestMessages([]byte("not json"))
		if msgs != nil {
			t.Errorf("expected nil for malformed JSON, got %v", msgs)
		}
	})

	t.Run("no messages in valid JSON", func(t *testing.T) {
		body := buildRequestBody([]translator.OpenAIMessage{})
		msgs := extractRequestMessages(body)
		if msgs != nil {
			t.Errorf("expected nil for empty messages, got %v", msgs)
		}
	})
}

func buildRequestBody(msgs []translator.OpenAIMessage) []byte {
	req := translator.OpenAIRequest{
		Model:    "test-model",
		Messages: msgs,
	}
	b, _ := json.Marshal(req)
	return b
}
