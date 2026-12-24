package db

import (
	"database/sql"
	"fmt"
	"time"
)

const counterDayFormat = "2006-01-02"

// KeyCounter is the running usage of one API key. Reading it is a primary-key
// lookup, so budget checks stay fast no matter how long usageHistory grows.
type KeyCounter struct {
	TotalTokens  int64
	RequestCount int64
	DayKey       string
	DayTokens    int64
}

type rowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
	Exec(query string, args ...any) (sql.Result, error)
}

// EnsureKeyCounter creates the counter of a key if it has none. Total usage
// starts at zero; today's usage is carried over so a daily limit cannot be
// reset by adding a budget.
func (r *Repo) EnsureKeyCounter(keyID string, now time.Time) error {
	return ensureKeyCounter(r.db, keyID, now)
}

func ensureKeyCounter(q rowQuerier, keyID string, now time.Time) error {
	day := now.UTC().Format(counterDayFormat)
	if _, err := q.Exec(`INSERT INTO apiKeyCounters (apiKeyId, dayKey, dayTokens)
		SELECT ?, ?, COALESCE((SELECT SUM(promptTokens + completionTokens) FROM usageHistory WHERE `+keyUsageWhere+`), 0)
		WHERE NOT EXISTS (SELECT 1 FROM apiKeyCounters WHERE apiKeyId = ?)`,
		keyID, day, keyID, day+"T00:00:00Z", keyID); err != nil {
		return fmt.Errorf("create api key counter: %w", err)
	}
	return nil
}

// AddKeyUsage adds one finished request to a key's counter. Keys without a
// counter are left alone.
func (r *Repo) AddKeyUsage(keyID string, tokens int64, now time.Time) error {
	if keyID == "" {
		return nil
	}
	day := now.UTC().Format(counterDayFormat)
	_, err := r.db.Exec(`UPDATE apiKeyCounters SET
		totalTokens = totalTokens + ?, requestCount = requestCount + 1,
		dayTokens = CASE WHEN dayKey = ? THEN dayTokens + ? ELSE ? END, dayKey = ?
		WHERE apiKeyId = ?`, tokens, day, tokens, tokens, day, keyID)
	return err
}

// GetKeyCounter returns nil when the key has no counter.
func (r *Repo) GetKeyCounter(keyID string) (*KeyCounter, error) {
	var c KeyCounter
	err := r.db.QueryRow(`SELECT totalTokens, requestCount, dayKey, dayTokens FROM apiKeyCounters WHERE apiKeyId = ?`, keyID).
		Scan(&c.TotalTokens, &c.RequestCount, &c.DayKey, &c.DayTokens)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// SetKeyBudget sets the lifetime token budget of a key; 0 removes the limit.
func (r *Repo) SetKeyBudget(keyID string, budget int64, now time.Time) error {
	if budget < 0 {
		return fmt.Errorf("token budget cannot be negative")
	}
	if budget > 0 {
		if err := r.EnsureKeyCounter(keyID, now); err != nil {
			return err
		}
	}
	_, err := r.db.Exec(`UPDATE apiKeys SET tokenBudget = ? WHERE id = ?`, budget, keyID)
	return err
}

func (r *Repo) keyTokensToday(keyID string, nowUTC time.Time) (int64, error) {
	counter, err := r.GetKeyCounter(keyID)
	if err != nil {
		return 0, err
	}
	day := nowUTC.Format(counterDayFormat)
	if counter != nil {
		if counter.DayKey != day {
			return 0, nil
		}
		return counter.DayTokens, nil
	}
	var tokens int64
	err = r.db.QueryRow(`SELECT COALESCE(SUM(promptTokens + completionTokens), 0) FROM usageHistory WHERE `+keyUsageWhere, keyID, day+"T00:00:00Z").Scan(&tokens)
	return tokens, err
}
