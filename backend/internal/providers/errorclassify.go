package providers

import (
	"math"
	"strings"
)

// Error classification actions for per-provider erroring rules.
const (
	ActionCooldown = "cooldown"
	ActionBackoff  = "backoff"
	ActionDisable  = "disable"
	ActionDelete   = "delete"
	ActionIgnore   = "ignore"
)

// ProviderErrorRule defines a configurable per-provider error handling rule.
// Text is matched case-insensitively as a substring; Status 0 matches any status.
type ProviderErrorRule struct {
	ID          string `json:"id"`
	Provider    string `json:"provider,omitempty"`
	Text        string `json:"text,omitempty"`
	Status      int    `json:"status,omitempty"`
	Action      string `json:"action"`
	CooldownSec int    `json:"cooldownSec,omitempty"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
}

// ErrorRule classifies an upstream error by text match or status code.
// Checked top-to-bottom: text rules first, then status rules.
type ErrorRule struct {
	Text       string // substring match (case-insensitive); empty means not text-based
	Status     int    // HTTP status code match; 0 means not status-based
	CooldownMs int    // fixed cooldown duration; 0 means use exponential backoff
	Backoff    bool   // true = use exponential backoff (rate limit)
}

// BackoffConfig controls exponential backoff scaling.
var BackoffConfig = struct {
	BaseMs   int
	MaxMs    int
	MaxLevel int
}{
	BaseMs:   2000,          // 2 seconds base
	MaxMs:    5 * 60 * 1000, // 5 minutes cap
	MaxLevel: 15,
}

// TransientCooldownMs is the short cooldown for transient upstream/proxy
// failures. Authentication and quota errors use their dedicated rules below.
const TransientCooldownMs = 5 * 1000 // 5 seconds

// cooldown durations (ms) used by ERROR_RULES
const (
	cooldownLong  = 2 * 60 * 1000 // 2 minutes
	cooldownShort = 5 * 1000      // 5 seconds
)

// ErrorRules is the ordered list of error classification rules, matching Next.js ERROR_RULES.
// Checked top-to-bottom: text rules first (by order), then status rules.
var ErrorRules = []ErrorRule{
	// --- Text-based rules (checked first, order = priority) ---
	{Text: "no credentials", CooldownMs: cooldownLong},
	{Text: "request not allowed", CooldownMs: cooldownShort},
	{Text: "improperly formed request", CooldownMs: cooldownLong},
	{Text: "rate limit", Backoff: true},
	{Text: "too many requests", Backoff: true},
	{Text: "quota exceeded", Backoff: true},
	{Text: "capacity", Backoff: true},
	{Text: "overloaded", Backoff: true},

	// --- Status-based rules (fallback when text doesn't match) ---
	{Status: 401, CooldownMs: cooldownLong},
	{Status: 402, CooldownMs: cooldownLong},
	{Status: 403, CooldownMs: cooldownLong},
	{Status: 404, CooldownMs: cooldownLong},
	{Status: 429, Backoff: true},
}

// GetQuotaCooldown calculates exponential backoff cooldown for rate limits.
// Level 0 → 2s, Level 1 → 2s, Level 2 → 4s, Level 3 → 8s, ... capped at MaxMs.
func GetQuotaCooldown(backoffLevel int) int {
	level := max(backoffLevel-1, 0)
	cooldown := int(float64(BackoffConfig.BaseMs) * math.Pow(2, float64(level)))
	return min(cooldown, BackoffConfig.MaxMs)
}

// ErrorClassification holds the result of ClassifyError.
type ErrorClassification struct {
	ShouldFallback  bool
	Action          string // "cooldown", "backoff", "disable", "delete", "ignore"
	CooldownMs      int
	NewBackoffLevel int // only meaningful when the matched rule has Backoff=true
	MatchedRuleID   string
	MatchedRule     bool // a per-provider rule matched, not a global one
	MatchedText     bool // that rule also matched the error text
}

// DefaultProviderErrorRules returns built-in recommended error rules for a provider.
func DefaultProviderErrorRules(provider string) []ProviderErrorRule {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "freepi":
		return []ProviderErrorRule{
			{
				ID:          "freepi-concurrency-429",
				Provider:    "freepi",
				Status:      429,
				Text:        "one request at a time",
				Action:      ActionCooldown,
				CooldownSec: 3,
				Description: "FreePi 1 concurrent request per account — short 3s cooldown & failover",
				Enabled:     true,
			},
			{
				ID:          "freepi-quota-zero-429",
				Provider:    "freepi",
				Status:      429,
				Text:        "0 credits left",
				Action:      ActionCooldown,
				CooldownSec: 3600,
				Description: "Daily FreePi credits exhausted — 1 hour cooldown",
				Enabled:     true,
			},
			{
				ID:          "freepi-auth-401",
				Provider:    "freepi",
				Status:      401,
				Action:      ActionDisable,
				Description: "Expired or invalid FreePi JWT — disable connection",
				Enabled:     true,
			},
		}
	case "mistral":
		return []ProviderErrorRule{
			{
				ID:          "mistral-auth-401",
				Provider:    "mistral",
				Status:      401,
				Action:      ActionDisable,
				Description: "Invalid Mistral API key — disable connection",
				Enabled:     true,
			},
			{
				ID:          "mistral-ratelimit-429",
				Provider:    "mistral",
				Status:      429,
				Action:      ActionBackoff,
				Description: "Mistral rate limit — exponential backoff",
				Enabled:     true,
			},
		}
	default:
		return nil
	}
}

// ClassifyErrorWithRules evaluates custom per-provider rules first (text-matching
// rules prioritized before status-only rules), then falls back to global ErrorRules.
func ClassifyErrorWithRules(statusCode int, errorText string, backoffLevel int, customRules []ProviderErrorRule) ErrorClassification {
	lowerError := strings.ToLower(errorText)

	matchRule := func(r ProviderErrorRule) (ErrorClassification, bool) {
		if !r.Enabled {
			return ErrorClassification{}, false
		}
		if r.Status != 0 && r.Status != statusCode {
			return ErrorClassification{}, false
		}
		if r.Text != "" && (lowerError == "" || !containsErrorPattern(lowerError, strings.ToLower(r.Text))) {
			return ErrorClassification{}, false
		}
		if r.Text == "" && r.Status == 0 {
			return ErrorClassification{}, false
		}
		action := strings.ToLower(strings.TrimSpace(r.Action))
		if action == "" {
			action = ActionCooldown
		}
		switch action {
		case ActionBackoff:
			newLevel := min(backoffLevel+1, BackoffConfig.MaxLevel)
			return ErrorClassification{
				ShouldFallback:  true,
				Action:          ActionBackoff,
				CooldownMs:      GetQuotaCooldown(newLevel),
				NewBackoffLevel: newLevel,
				MatchedRuleID:   r.ID,
			}, true
		case ActionDisable, ActionDelete, ActionIgnore:
			return ErrorClassification{
				ShouldFallback:  true,
				Action:          action,
				CooldownMs:      0,
				NewBackoffLevel: backoffLevel,
				MatchedRuleID:   r.ID,
			}, true
		default:
			cdMs := r.CooldownSec * 1000
			if cdMs <= 0 {
				cdMs = cooldownShort
			}
			return ErrorClassification{
				ShouldFallback:  true,
				Action:          ActionCooldown,
				CooldownMs:      cdMs,
				NewBackoffLevel: backoffLevel,
				MatchedRuleID:   r.ID,
			}, true
		}
	}

	// Pass 1: custom rules with text pattern (more specific)
	for _, r := range customRules {
		if strings.TrimSpace(r.Text) == "" {
			continue
		}
		if res, ok := matchRule(r); ok {
			res.MatchedRule, res.MatchedText = true, true
			return res
		}
	}
	// Pass 2: custom rules matching status only
	for _, r := range customRules {
		if strings.TrimSpace(r.Text) != "" {
			continue
		}
		if res, ok := matchRule(r); ok {
			res.MatchedRule = true
			return res
		}
	}

	return ClassifyError(statusCode, errorText, backoffLevel)
}

func containsErrorPattern(lowerError, lowerPattern string) bool {
	if lowerPattern == "" {
		return false
	}
	idx := 0
	startsWithDigit := lowerPattern[0] >= '0' && lowerPattern[0] <= '9'
	for {
		pos := strings.Index(lowerError[idx:], lowerPattern)
		if pos < 0 {
			return false
		}
		abs := idx + pos
		if !startsWithDigit || abs == 0 {
			return true
		}
		prev := lowerError[abs-1]
		if (prev < '0' || prev > '9') && prev != ',' && prev != '.' {
			return true
		}
		idx = abs + len(lowerPattern)
		if idx >= len(lowerError) {
			return false
		}
	}
}

// ClassifyError classifies an upstream error by matching text and status against ErrorRules.
// Returns the cooldown duration and new backoff level.
// Matches Next.js checkFallbackError() in open-sse/services/accountFallback.js.
func ClassifyError(statusCode int, errorText string, backoffLevel int) ErrorClassification {
	lowerError := ""
	if errorText != "" {
		lowerError = strings.ToLower(errorText)
	}

	for _, rule := range ErrorRules {
		// Text-based match (substring, case-insensitive)
		if rule.Text != "" && lowerError != "" && strings.Contains(lowerError, rule.Text) {
			if rule.Backoff {
				newLevel := min(backoffLevel+1, BackoffConfig.MaxLevel)
				return ErrorClassification{
					ShouldFallback:  true,
					Action:          ActionBackoff,
					CooldownMs:      GetQuotaCooldown(newLevel),
					NewBackoffLevel: newLevel,
				}
			}
			return ErrorClassification{
				ShouldFallback:  true,
				Action:          ActionCooldown,
				CooldownMs:      rule.CooldownMs,
				NewBackoffLevel: backoffLevel,
			}
		}

		// Status-based match
		if rule.Status != 0 && rule.Status == statusCode {
			if rule.Backoff {
				newLevel := min(backoffLevel+1, BackoffConfig.MaxLevel)
				return ErrorClassification{
					ShouldFallback:  true,
					Action:          ActionBackoff,
					CooldownMs:      GetQuotaCooldown(newLevel),
					NewBackoffLevel: newLevel,
				}
			}
			return ErrorClassification{
				ShouldFallback:  true,
				Action:          ActionCooldown,
				CooldownMs:      rule.CooldownMs,
				NewBackoffLevel: backoffLevel,
			}
		}
	}

	// Default: transient cooldown for any unmatched error
	return ErrorClassification{
		ShouldFallback:  true,
		Action:          ActionCooldown,
		CooldownMs:      TransientCooldownMs,
		NewBackoffLevel: backoffLevel,
	}
}
