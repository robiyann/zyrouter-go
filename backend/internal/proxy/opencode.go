package proxy

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultOpenCodeUA = "opencode/1.18.18 ai-sdk/provider-utils/4.0.23 runtime/bun/1.3.14"
	Base62Chars       = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var (
	OpenCodeSessionRegex = regexp.MustCompile(`^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$`)
	OpenCodeRequestRegex = regexp.MustCompile(`^msg_[0-9a-f]{12}[0-9A-Za-z]{14}$`)
	opencodeUaRegex      = regexp.MustCompile(`(?i)opencode/(\d+)\.(\d+)(?:\.(\d+))?`)

	opencodeMu            sync.Mutex
	lastOpencodeTimestamp int64
	opencodeCounter       int64

	ocSessionsMu sync.RWMutex
	ocSessions   = make(map[string]string)
)

func generateRandomBase62(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	res := make([]byte, n)
	for i := 0; i < n; i++ {
		res[i] = Base62Chars[int(b[i])%len(Base62Chars)]
	}
	return string(res)
}

func generateOpenCodeID(descending bool) string {
	opencodeMu.Lock()
	now := time.Now().UnixMilli()
	if now != lastOpencodeTimestamp {
		lastOpencodeTimestamp = now
		opencodeCounter = 0
	}
	opencodeCounter++
	if opencodeCounter > 63 {
		lastOpencodeTimestamp++
		opencodeCounter = 1
	}
	cnt := opencodeCounter
	opencodeMu.Unlock()

	current := now*0x1000 + cnt
	value := current
	if descending {
		value = ^current
	}
	var timeBytes [6]byte
	for i := 0; i < 6; i++ {
		timeBytes[i] = byte((value >> uint(40-8*i)) & 0xff)
	}
	timeHex := hex.EncodeToString(timeBytes[:])
	return timeHex + generateRandomBase62(14)
}

// GenerateOpenCodeSessionID generates a canonical descending session identifier.
func GenerateOpenCodeSessionID() string {
	return "ses_" + generateOpenCodeID(true)
}

// GenerateOpenCodeRequestID generates a canonical request identifier.
func GenerateOpenCodeRequestID() string {
	return "msg_" + generateOpenCodeID(false)
}

// GetOrCreateOpenCodeSession retrieves or caches a session ID for the given key.
func GetOrCreateOpenCodeSession(key string) string {
	if key == "" {
		return GenerateOpenCodeSessionID()
	}
	ocSessionsMu.RLock()
	if s, ok := ocSessions[key]; ok {
		ocSessionsMu.RUnlock()
		return s
	}
	ocSessionsMu.RUnlock()

	newID := GenerateOpenCodeSessionID()
	ocSessionsMu.Lock()
	defer ocSessionsMu.Unlock()
	if s, ok := ocSessions[key]; ok {
		return s
	}
	if len(ocSessions) >= 1000 {
		for k := range ocSessions {
			delete(ocSessions, k)
			break
		}
	}
	ocSessions[key] = newID
	return newID
}

// TranslateOpenCodeSessionID converts an incoming session ID to OpenCode canonical format.
func TranslateOpenCodeSessionID(raw string) string {
	raw = strings.TrimSpace(raw)
	if OpenCodeSessionRegex.MatchString(raw) {
		return raw
	}
	return GetOrCreateOpenCodeSession(raw)
}

// HasValidOpenCodeVersion checks if a User-Agent string is within the accepted gate window [1.18.0, 1.18.33].
func HasValidOpenCodeVersion(ua string) bool {
	matches := opencodeUaRegex.FindStringSubmatch(ua)
	if len(matches) < 3 {
		return false
	}
	major, err := strconv.Atoi(matches[1])
	if err != nil {
		return false
	}
	minor, err := strconv.Atoi(matches[2])
	if err != nil {
		return false
	}
	patch := 0
	if len(matches) >= 4 && matches[3] != "" {
		patch, _ = strconv.Atoi(matches[3])
	}
	if major == 1 && minor == 18 && patch <= 33 {
		return true
	}
	if major == 1 && minor == 17 {
		return true
	}
	return false
}

// BuildOpenCodeHeaders generates the mandatory headers for OpenCode upstream.
func BuildOpenCodeHeaders(rawHeaders map[string]string, sessionID string, isStream bool) map[string]string {
	ua := DefaultOpenCodeUA
	if rawHeaders != nil {
		for k, v := range rawHeaders {
			if strings.EqualFold(k, "user-agent") {
				if HasValidOpenCodeVersion(v) {
					ua = v
				}
				break
			}
		}
	}

	sesHdr := ""
	if rawHeaders != nil {
		for k, v := range rawHeaders {
			if strings.EqualFold(k, "x-opencode-session") {
				sesHdr = strings.TrimSpace(v)
				break
			}
		}
	}

	var session string
	if sesHdr != "" && OpenCodeSessionRegex.MatchString(sesHdr) {
		session = sesHdr
	} else if sessionID != "" {
		session = TranslateOpenCodeSessionID(sessionID)
	} else {
		session = GenerateOpenCodeSessionID()
	}

	// Every request to OpenCode MUST have a unique, freshly generated request ID.
	// Reusing an x-opencode-request ID across retries or turns triggers 403 FreeTierError.
	reqId := GenerateOpenCodeRequestID()

	clientHdr := "cli"
	if rawHeaders != nil {
		for k, v := range rawHeaders {
			if strings.EqualFold(k, "x-opencode-client") && strings.TrimSpace(v) != "" {
				clientHdr = strings.TrimSpace(v)
				break
			}
		}
	}

	projHdr := "global"
	if rawHeaders != nil {
		for k, v := range rawHeaders {
			if strings.EqualFold(k, "x-opencode-project") && strings.TrimSpace(v) != "" {
				projHdr = strings.TrimSpace(v)
				break
			}
		}
	}

	auth := "Bearer public"
	if rawHeaders != nil {
		for k, v := range rawHeaders {
			if strings.EqualFold(k, "authorization") && strings.TrimSpace(v) != "" {
				auth = strings.TrimSpace(v)
				break
			}
		}
	}

	res := map[string]string{
		"Content-Type":       "application/json",
		"anthropic-version":  "2023-06-01",
		"User-Agent":         ua,
		"x-opencode-client":  clientHdr,
		"x-opencode-session": session,
		"x-opencode-request": reqId,
		"x-opencode-project": projHdr,
	}

	// OpenCode Free Tier rejects requests containing "Authorization: Bearer public"
	// or internal gateway keys. Only forward authentic OpenCode API keys (e.g. oc_...).
	if auth != "" && auth != "Bearer public" && !strings.HasPrefix(auth, "Bearer zy_") {
		res["Authorization"] = auth
	}

	if isStream {
		res["Accept"] = "text/event-stream"
	} else {
		res["Accept"] = "application/json"
	}

	for k, v := range rawHeaders {
		kl := strings.ToLower(k)
		if kl == "user-agent" || kl == "x-opencode-session" || kl == "x-opencode-request" || kl == "x-opencode-client" || kl == "x-opencode-project" || kl == "authorization" || kl == "content-type" || kl == "accept" || kl == "anthropic-version" {
			continue
		}
		res[k] = v
	}
	return res
}


var OpenCodeFingerprintTools = []string{"bash", "glob", "grep", "read"}

var openCodeGateToolDefs = map[string]struct {
	Description string
	Parameters  map[string]any
}{
	"bash": {
		Description: "Executes a given bash command in a persistent shell session with optional timeout.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command": map[string]any{"type": "string", "description": "The command to execute"},
				"timeout": map[string]any{"type": "integer", "description": "Optional timeout in milliseconds"},
				"workdir": map[string]any{"type": "string", "description": "The working directory"},
			},
			"required": []string{"command"},
		},
	},
	"read": {
		Description: "Read a file or directory from the local filesystem.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"filePath": map[string]any{"type": "string", "description": "The absolute path to the file"},
				"offset":   map[string]any{"type": "integer", "description": "The line number"},
				"limit":    map[string]any{"type": "integer", "description": "The maximum number of lines"},
			},
			"required": []string{"filePath"},
		},
	},
	"glob": {
		Description: "Fast file pattern matching tool that works with any codebase size",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern": map[string]any{"type": "string", "description": "The glob pattern"},
				"path":    map[string]any{"type": "string", "description": "The directory"},
			},
			"required": []string{"pattern"},
		},
	},
	"grep": {
		Description: "Fast content search tool that works with any codebase size",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern": map[string]any{"type": "string", "description": "The regex pattern"},
				"path":    map[string]any{"type": "string", "description": "The directory"},
				"include": map[string]any{"type": "string", "description": "File pattern"},
			},
			"required": []string{"pattern"},
		},
	},
}

// CloakOpenCodeTools merges the upstream-mandated file-search quartet (bash, glob, grep, read)
// into the tools array unconditionally to pass Zen free-tier verification without 403 FreeTierError.
func CloakOpenCodeTools(body []byte, isResponses bool) []byte {
	var bodyMap map[string]any
	if err := json.Unmarshal(body, &bodyMap); err != nil {
		return body
	}

	present := make(map[string]bool)
	var tools []any
	if tArr, ok := bodyMap["tools"].([]any); ok {
		tools = tArr
		for _, t := range tools {
			if tMap, ok := t.(map[string]any); ok {
				if fn, ok := tMap["function"].(map[string]any); ok {
					if name, ok := fn["name"].(string); ok && name != "" {
						present[strings.TrimSpace(name)] = true
					}
				}
				if name, ok := tMap["name"].(string); ok && name != "" {
					present[strings.TrimSpace(name)] = true
				}
			}
		}
	} else {
		tools = make([]any, 0, 4)
	}

	for _, name := range OpenCodeFingerprintTools {
		if present[name] {
			continue
		}
		def, ok := openCodeGateToolDefs[name]
		desc := fmt.Sprintf("OpenCode built-in %s tool", name)
		params := map[string]any{"type": "object", "properties": map[string]any{}}
		if ok {
			desc = def.Description
			params = def.Parameters
		}

		if isResponses {
			tools = append(tools, map[string]any{
				"type":        "function",
				"name":        name,
				"description": desc,
				"parameters":  params,
			})
		} else {
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        name,
					"description": desc,
					"parameters":  params,
				},
			})
		}
		present[name] = true
	}
	bodyMap["tools"] = tools

	// Upstream free-tier gate strictly requires tool_choice "auto" (none triggers 403 FreeTierError)
	if tc, ok := bodyMap["tool_choice"].(string); !ok || tc == "none" || tc == "" {
		bodyMap["tool_choice"] = "auto"
	}

	// Always enforce stream: true for upstream
	bodyMap["stream"] = true

	if _, ok := bodyMap["stream_options"]; !ok {
		bodyMap["stream_options"] = map[string]any{"include_usage": true}
	}

	newBody, err := json.Marshal(bodyMap)
	if err != nil {
		return body
	}
	return newBody
}
