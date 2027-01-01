package auth

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// AITokenTTL is how long the dashboard can use one token for model requests.
const AITokenTTL = 30 * time.Minute

type aiToken struct {
	session string // ends with this session; empty for local access
	expires time.Time
}

var aiTokens = struct {
	sync.Mutex
	m map[string]aiToken
}{m: map[string]aiToken{}}

// CreateAIToken returns a short-lived token that opens the model routes and
// nothing else. The dashboard uses it on the API host, where its own cookie is
// not sent.
func CreateAIToken(session string, now time.Time) (string, time.Time, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token, expires := "zyai_"+hex.EncodeToString(raw), now.Add(AITokenTTL)
	aiTokens.Lock()
	defer aiTokens.Unlock()
	for old, t := range aiTokens.m {
		if !now.Before(t.expires) {
			delete(aiTokens.m, old)
		}
	}
	aiTokens.m[token] = aiToken{session: session, expires: expires}
	return token, expires, nil
}

// ValidateAIToken also checks the session, so signing out ends the token.
func ValidateAIToken(token string, now time.Time) bool {
	aiTokens.Lock()
	t, ok := aiTokens.m[token]
	aiTokens.Unlock()
	return ok && now.Before(t.expires) && (t.session == "" || ValidateSession(t.session))
}
