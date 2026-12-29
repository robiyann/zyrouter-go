package db

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	recentErrorWindow = 7 * 24 * time.Hour
	recentErrorScan   = 1000
	recentErrorGroups = 12
)

// ProviderErrorGroup is one kind of error a provider returned recently.
type ProviderErrorGroup struct {
	Status   int    `json:"status"`
	Text     string `json:"text"` // latest example, as error rules see it
	Pattern  string `json:"pattern"`
	Count    int    `json:"count"`
	Accounts int    `json:"accounts"`
	// Recovered counts accounts that served a request after this error, so the
	// error did not mean the key was dead.
	Recovered int    `json:"recovered"`
	LastAt    string `json:"lastAt"`
}

var digitRun = regexp.MustCompile(`\d+`)

// RecentProviderErrors groups a provider's errors of the last week, latest
// first. Messages that differ only in numbers count as one kind.
func (r *Repo) RecentProviderErrors(provider string) ([]ProviderErrorGroup, error) {
	since := time.Now().UTC().Add(-recentErrorWindow).Format("2006-01-02T15:04:05")
	rows, err := r.db.Query(`SELECT timestamp, COALESCE(connectionId, ''), data FROM requestDetails
		WHERE provider = ? AND status = 'error' AND timestamp >= ? ORDER BY timestamp DESC LIMIT ?`, provider, since, recentErrorScan)
	if err != nil {
		return nil, fmt.Errorf("recent provider errors: %w", err)
	}
	defer rows.Close()

	type group struct {
		ProviderErrorGroup
		first map[string]string // account -> its earliest error of this kind
	}
	groups := map[string]*group{}
	for rows.Next() {
		var at, conn, raw string
		if err := rows.Scan(&at, &conn, &raw); err != nil {
			return nil, fmt.Errorf("recent provider errors: %w", err)
		}
		var d struct {
			StatusCode int    `json:"statusCode"`
			Error      string `json:"error"`
		}
		if json.Unmarshal([]byte(raw), &d) != nil || d.StatusCode == 0 || d.StatusCode == 499 {
			continue // 499: the client left, which says nothing about the account
		}
		text := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(d.Error, fmt.Sprintf("HTTP %d", d.StatusCode)), ":"))
		key := fmt.Sprintf("%d %s", d.StatusCode, digitRun.ReplaceAllString(strings.ToLower(text), "#"))
		g := groups[key]
		if g == nil {
			g = &group{ProviderErrorGroup{Status: d.StatusCode, Text: text, Pattern: errorPattern(text), LastAt: at}, map[string]string{}}
			groups[key] = g
		}
		g.Count++
		if conn != "" {
			g.first[conn] = at
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("recent provider errors: %w", err)
	}
	if len(groups) == 0 {
		return []ProviderErrorGroup{}, nil
	}

	lastOK, err := r.lastSuccessByAccount(provider, since)
	if err != nil {
		return nil, err
	}
	out := make([]ProviderErrorGroup, 0, len(groups))
	for _, g := range groups {
		g.Accounts = len(g.first)
		for conn, at := range g.first {
			if ok := lastOK[conn]; len(ok) >= 19 && len(at) >= 19 && ok[:19] > at[:19] {
				g.Recovered++
			}
		}
		out = append(out, g.ProviderErrorGroup)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastAt > out[j].LastAt })
	return out[:min(len(out), recentErrorGroups)], nil
}

func (r *Repo) lastSuccessByAccount(provider, since string) (map[string]string, error) {
	rows, err := r.db.Query(`SELECT connectionId, MAX(timestamp) FROM usageHistory
		WHERE provider = ? AND timestamp >= ? AND status IN ('200', 'ok', 'success') AND connectionId IS NOT NULL
		GROUP BY connectionId`, provider, since)
	if err != nil {
		return nil, fmt.Errorf("last success by account: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var conn, at string
		if err := rows.Scan(&conn, &at); err != nil {
			return nil, fmt.Errorf("last success by account: %w", err)
		}
		out[conn] = at
	}
	return out, rows.Err()
}

// errorPattern suggests rule text: the part before the first number, which
// stays the same between requests, or the whole message if that is too short.
func errorPattern(text string) string {
	pattern := text
	if loc := digitRun.FindStringIndex(text); loc != nil && len(strings.TrimSpace(text[:loc[0]])) >= 12 {
		pattern = text[:loc[0]]
	}
	if runes := []rune(pattern); len(runes) > 120 {
		pattern = string(runes[:120])
	}
	return strings.TrimSpace(pattern)
}
