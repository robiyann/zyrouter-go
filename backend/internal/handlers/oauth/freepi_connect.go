package oauth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"
)

const (
	defaultFreePiBaseURL        = "https://api.freepi.ai"
	defaultFreePiConsentVersion = "4"
	defaultFreePiCLIVersion     = "0.6.28"
)

func freePiBaseURL() string {
	if v := strings.TrimSpace(os.Getenv("FREEPI_BASE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return defaultFreePiBaseURL
}

func freePiConnectStart(ctx context.Context) (map[string]any, error) {
	base := freePiBaseURL()
	payload, _ := json.Marshal(map[string]any{
		"consent_version": defaultFreePiConsentVersion,
		"client": map[string]any{
			"os":          runtime.GOOS,
			"cli_version": defaultFreePiCLIVersion,
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/auth/connect/start", strings.NewReader(string(payload)))
	if err != nil {
		return nil, fmt.Errorf("build freepi connect request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-freepi-signin-exp", "1")

	resp, err := deviceClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("freepi connect start failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("freepi connect start failed (HTTP %d): %s", resp.StatusCode, firstN(string(raw), 240))
	}

	var out struct {
		SessionID   string  `json:"session_id"`
		PollSecret  string  `json:"poll_secret"`
		ConfirmCode string  `json:"confirm_code"`
		ConnectURL  string  `json:"connect_url"`
		ExpiresIn   float64 `json:"expires_in"`
		Interval    float64 `json:"interval"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("freepi connect start invalid json: %w", err)
	}
	if out.SessionID == "" || out.ConnectURL == "" {
		return nil, fmt.Errorf("freepi connect start missing session_id or connect_url")
	}
	intervalSec := int(out.Interval)
	if intervalSec < 2 {
		intervalSec = 2
	}
	expiresIn := int(out.ExpiresIn)
	if expiresIn <= 0 {
		expiresIn = 300
	}

	return map[string]any{
		"device_code":               out.SessionID,
		"user_code":                 out.ConfirmCode,
		"verification_uri":          out.ConnectURL,
		"verification_uri_complete": out.ConnectURL,
		"expires_in":                expiresIn,
		"interval":                  intervalSec,
		"session": map[string]any{
			"session_id":  out.SessionID,
			"poll_secret": out.PollSecret,
		},
	}, nil
}

func freePiConnectPoll(ctx context.Context, sessionID string, session map[string]any) (deviceTokens, error) {
	base := freePiBaseURL()
	pollSecret := stringValue(session, "poll_secret")
	if sid := stringValue(session, "session_id"); sid != "" {
		sessionID = sid
	}
	bodyMap := map[string]any{
		"session_id": sessionID,
	}
	if pollSecret != "" {
		bodyMap["poll_secret"] = pollSecret
	}
	payload, _ := json.Marshal(bodyMap)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/auth/connect/poll", strings.NewReader(string(payload)))
	if err != nil {
		return deviceTokens{}, fmt.Errorf("build freepi poll request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := deviceClient.Do(req)
	if err != nil {
		return deviceTokens{}, fmt.Errorf("freepi poll failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var data map[string]any
	_ = json.Unmarshal(raw, &data)

	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusConflict {
		code := stringValue(data, "code")
		msg := stringValue(data, "message")
		if code == "" {
			code = msg
		}
		if code == "" {
			code = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return deviceTokens{}, fmt.Errorf("freepi login rejected (%s)", code)
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return deviceTokens{}, fmt.Errorf("authorization_pending")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return deviceTokens{}, fmt.Errorf("freepi poll failed (HTTP %d): %s", resp.StatusCode, firstN(string(raw), 240))
	}

	token := stringValue(data, "token")
	if token == "" {
		return deviceTokens{}, fmt.Errorf("authorization_pending")
	}

	email, name := fetchFreePiIdentity(ctx, base, token)
	return deviceTokens{
		access: token,
		email:  email,
		name:   name,
		extra: map[string]any{
			"clientVersion": defaultFreePiCLIVersion,
		},
	}, nil
}

func fetchFreePiIdentity(ctx context.Context, base, token string) (string, string) {
	idCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(idCtx, http.MethodGet, base+"/me", nil)
	if err != nil {
		return "", ""
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := deviceClient.Do(req)
	if err != nil {
		return "", ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", ""
	}

	var me map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&me); err != nil {
		return "", ""
	}
	email := firstNonEmptyString(
		stringValue(me, "email"),
		stringValue(me, "user_email"),
	)
	name := firstNonEmptyString(
		stringValue(me, "username"),
		stringValue(me, "github_username"),
		stringValue(me, "handle"),
		stringValue(me, "name"),
		email,
	)
	return email, name
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (h *OAuthHandler) saveFreePiConnection(email, customName string, tokenData map[string]any) error {
	if h.Repo == nil || h.Repo.RawDB() == nil {
		return fmt.Errorf("database not initialized")
	}

	token := stringValue(tokenData, "access_token")
	if token == "" {
		return fmt.Errorf("missing FreePi session JWT")
	}

	name := strings.TrimSpace(customName)
	if name == "" {
		if n := strings.TrimSpace(stringValue(tokenData, "name")); n != "" {
			name = "FreePi (" + n + ")"
		} else if email != "" {
			name = "FreePi (" + email + ")"
		} else {
			name = "FreePi Account"
		}
	}

	psd := map[string]any{
		"authMethod":    "connect",
		"clientVersion": defaultFreePiCLIVersion,
	}
	if cv := stringValue(tokenData, "clientVersion"); cv != "" {
		psd["clientVersion"] = cv
	}

	dataMap := map[string]any{
		"apiKey":               token,
		"accessToken":          token,
		"access_token":         token,
		"email":                email,
		"providerSpecificData": psd,
	}
	encoded, err := json.Marshal(dataMap)
	if err != nil {
		return fmt.Errorf("marshal FreePi connection: %w", err)
	}

	connID := "freepi-oauth-" + randomString(12)
	now := currentTimestamp()
	_, err = h.Repo.RawDB().Exec(
		"INSERT INTO providerConnections (id, provider, authType, name, email, isActive, data, createdAt, updatedAt) VALUES (?, 'freepi', 'oauth', ?, ?, 1, ?, ?, ?)",
		connID, name, email, string(encoded), now, now,
	)
	if err != nil {
		return fmt.Errorf("save FreePi OAuth connection: %w", err)
	}

	tokenData["name"] = name
	tokenData["email"] = email
	tokenData["connection"] = connID
	return nil
}
