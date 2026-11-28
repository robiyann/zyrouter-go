package oauth

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"zyrouter/backend/internal/db"
)

func TestFreePiConnectFlowStartAndPoll(t *testing.T) {
	var pollCount int32
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/connect/start":
			if r.Header.Get("x-freepi-signin-exp") != "1" {
				t.Errorf("expected x-freepi-signin-exp: 1, got %q", r.Header.Get("x-freepi-signin-exp"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"session_id": "11111111-1111-1111-1111-111111111111",
				"poll_secret": "secret-xyz",
				"token": "",
				"confirm_code": "ABCD-1234",
				"connect_url": "https://freepi.ai/connect?code=ABCD-1234",
				"expires_in": 300,
				"interval": 2
			}`))
		case "/auth/connect/poll":
			n := atomic.AddInt32(&pollCount, 1)
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				_, _ = w.Write([]byte(`{"status":"pending","opened":true}`))
				return
			}
			_, _ = w.Write([]byte(`{"token":"eyJ.freepi.jwt.token"}`))
		case "/me":
			if r.Header.Get("Authorization") != "Bearer eyJ.freepi.jwt.token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"email":"tempmail@example.com","username":"tempuser"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockServer.Close()

	t.Setenv("FREEPI_BASE_URL", mockServer.URL)

	database, cleanup := setupOAuthTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	h := NewOAuthHandler(repo)

	// 1. Start connect flow
	startReq := httptest.NewRequest(http.MethodGet, "/api/oauth/freepi/device-code", nil)
	startReq.SetPathValue("provider", "freepi")
	startRec := httptest.NewRecorder()
	h.HandleOAuthDeviceCode(startRec, startReq)
	if startRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on device-code, got %d: %s", startRec.Code, startRec.Body.String())
	}
	var startResp map[string]any
	if err := json.Unmarshal(startRec.Body.Bytes(), &startResp); err != nil {
		t.Fatalf("decode startResp: %v", err)
	}
	if startResp["verification_uri"] != "https://freepi.ai/connect?code=ABCD-1234" {
		t.Fatalf("unexpected verification_uri: %#v", startResp["verification_uri"])
	}
	if startResp["user_code"] != "ABCD-1234" {
		t.Fatalf("unexpected user_code: %#v", startResp["user_code"])
	}

	// 2. First poll -> pending
	pollBody, _ := json.Marshal(map[string]any{
		"deviceCode": startResp["device_code"],
		"session":    startResp["session"],
	})
	pollReq1 := httptest.NewRequest(http.MethodPost, "/api/oauth/freepi/poll", bytes.NewReader(pollBody))
	pollReq1.SetPathValue("provider", "freepi")
	pollRec1 := httptest.NewRecorder()
	h.HandleOAuthDevicePoll(pollRec1, pollReq1)
	if pollRec1.Code != http.StatusOK {
		t.Fatalf("expected 200 on first poll, got %d", pollRec1.Code)
	}
	var pollResp1 map[string]any
	_ = json.Unmarshal(pollRec1.Body.Bytes(), &pollResp1)
	if pending, _ := pollResp1["pending"].(bool); !pending {
		t.Fatalf("expected pending=true on first poll, got %#v", pollResp1)
	}

	// 3. Second poll -> authorized & saved to DB
	pollReq2 := httptest.NewRequest(http.MethodPost, "/api/oauth/freepi/poll", bytes.NewReader(pollBody))
	pollReq2.SetPathValue("provider", "freepi")
	pollRec2 := httptest.NewRecorder()
	h.HandleOAuthDevicePoll(pollRec2, pollReq2)
	if pollRec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on second poll, got %d: %s", pollRec2.Code, pollRec2.Body.String())
	}
	var pollResp2 map[string]any
	_ = json.Unmarshal(pollRec2.Body.Bytes(), &pollResp2)
	if ok, _ := pollResp2["success"].(bool); !ok {
		t.Fatalf("expected success=true on second poll, got %#v", pollResp2)
	}
	if pollResp2["email"] != "tempmail@example.com" {
		t.Fatalf("expected email tempmail@example.com, got %#v", pollResp2["email"])
	}

	var storedAuthType, storedData string
	if err := repo.RawDB().QueryRow("SELECT authType, data FROM providerConnections WHERE provider = 'freepi' LIMIT 1").Scan(&storedAuthType, &storedData); err != nil {
		t.Fatalf("query saved freepi connection: %v", err)
	}
	if storedAuthType != "oauth" {
		t.Fatalf("expected authType=oauth, got %q", storedAuthType)
	}
	var dataMap map[string]any
	_ = json.Unmarshal([]byte(storedData), &dataMap)
	if dataMap["apiKey"] != "eyJ.freepi.jwt.token" {
		t.Fatalf("expected apiKey saved in connection data, got %#v", dataMap["apiKey"])
	}
}
