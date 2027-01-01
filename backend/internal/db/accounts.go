package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const modelLockPrefix = "modelLock_"

// modelLockDataKey builds the JSON key used to store a model lock in the
// providerConnections.data blob. Matches Next.js flat field key format
// so dashboard can read modelLock_* fields across shared DB.
func modelLockDataKey(model string) string {
	// Quote the path segment so a model containing '.', '"', '[', ']' etc.
	// is treated as a literal key name, not JSON path syntax.
	return "$.\"" + modelLockPrefix + model + "\""
}

// LockConnectionModel stores a per-connection model lock in the
// providerConnections.data JSON blob using SQLite json_set().
// Also stores backoffLevel. Matches Next.js markAccountUnavailable.
// The stored data is readable by the shared Next.js dashboard.
func (r *Repo) LockConnectionModel(connID, model string, durationSec int, backoffLevel int) error {
	lockedUntil := time.Now().UTC().Add(time.Duration(durationSec) * time.Second).Format(time.RFC3339)
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := r.db.Exec(
		`UPDATE providerConnections SET data = json_set(data, ?, ?, '$.backoffLevel', ?), updatedAt = ? WHERE id = ?`,
		modelLockDataKey(model), lockedUntil, backoffLevel, now, connID,
	)
	if err != nil {
		return fmt.Errorf("lock connection model %s/%s: %w", connID, model, err)
	}
	return nil
}

// IsConnectionModelLocked checks whether the given connection has an active
// modelLock_<model> field in its data JSON blob. Returns true when the
// timestamp is in the future.
func (r *Repo) IsConnectionModelLocked(connID, model string) (bool, error) {
	var rawData string
	err := r.db.QueryRow("SELECT data FROM providerConnections WHERE id = ?", connID).Scan(&rawData)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get connection data %s: %w", connID, err)
	}

	var raw map[string]any
	if err := json.Unmarshal([]byte(rawData), &raw); err != nil {
		return false, nil // malformed data — treat as unlocked
	}

	key := modelLockPrefix + model
	val, ok := raw[key]
	if !ok {
		return false, nil
	}
	str, ok := val.(string)
	if !ok || str == "" {
		return false, nil
	}
	t, err := time.Parse(time.RFC3339, str)
	if err != nil {
		return false, nil
	}
	return time.Now().UTC().Before(t), nil
}

// UnlockConnectionModel removes a per-connection model lock by setting
// modelLock_<model> to null and resetting backoffLevel to 0.
// Matches Next.js clearAccountError behavior. Nothing is written when there is
// nothing to clear.
func (r *Repo) UnlockConnectionModel(connID, model string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	key := modelLockDataKey(model)
	_, err := r.db.Exec(
		`UPDATE providerConnections SET data = json_set(data, ?, json('null'), '$.backoffLevel', 0), updatedAt = ?
		 WHERE id = ? AND json_valid(data) AND (json_extract(data, ?) IS NOT NULL OR COALESCE(json_extract(data, '$.backoffLevel'), 0) <> 0)`,
		key, now, connID, key,
	)
	if err != nil {
		return fmt.Errorf("unlock connection model %s/%s: %w", connID, model, err)
	}
	return nil
}

// GetConnectionBackoffLevel reads the backoffLevel from a connection's data.
// Returns 0 when not set or on error.
func (r *Repo) GetConnectionBackoffLevel(connID string) int {
	var rawData string
	err := r.db.QueryRow("SELECT data FROM providerConnections WHERE id = ?", connID).Scan(&rawData)
	if err != nil {
		return 0
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(rawData), &raw); err != nil {
		return 0
	}
	level, ok := raw["backoffLevel"].(float64)
	if !ok {
		return 0
	}
	return int(level)
}

// ConnectionModelLockedData reports whether a connection's already-loaded
// data blob carries an unexpired modelLock_<model> field. Semantics mirror
// IsConnectionModelLocked exactly — missing, empty, unparseable or malformed
// values mean unlocked — without the per-check row fetch: the rotation loop
// and the combo failure loop both hold the blob in memory already, so
// re-reading it from SQLite per connection cost a query and a full-blob
// unmarshal to learn something the request already had.
func ConnectionModelLockedData(rawData, model string) bool {
	return !ModelLockedUntil(rawData, model).IsZero()
}

// ActiveModelLocks returns the running cooldowns of an account by model.
func ActiveModelLocks(rawData string) map[string]time.Time {
	locks := map[string]time.Time{}
	for _, key := range listModelLockJSONKeys(rawData) {
		model := strings.TrimPrefix(key, modelLockPrefix)
		if until := ModelLockedUntil(rawData, model); !until.IsZero() {
			locks[model] = until
		}
	}
	return locks
}

// ModelLockedUntil returns the end of an active cooldown, or the zero time.
func ModelLockedUntil(rawData, model string) time.Time {
	if model == "" {
		return time.Time{}
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(rawData), &raw); err != nil {
		return time.Time{} // malformed data — treat as unlocked
	}
	str, ok := raw[modelLockPrefix+model].(string)
	if !ok || str == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, str)
	if err != nil || !time.Now().Before(t) {
		return time.Time{}
	}
	return t
}

// IsProviderAvailable returns true if at least one active connection for the
// given provider has no active modelLock_<model>. This is the connection-based
// replacement for the old kv-based IsProviderHealthy, matching Next.js's
// isModelLockActive + filterAvailableAccounts flow.
// Returns true when no connections exist (optimistic default for no-auth providers).
//
// One statement over (data) instead of GetProviderConnections plus a
// per-connection lock fetch: the health pre-check ran on every combo
// candidate per pass, so an eight-connection pool paid 1 + 8 queries and 8
// full-blob unmarshals to answer a question one scan answers. Lock fields
// are parsed in Go — not json_extract — so a malformed blob stays "unlocked"
// exactly as before instead of becoming a SQL error.
func (r *Repo) IsProviderAvailable(provider, model string) bool {
	_, ok := r.ProviderReadyAt(provider, model)
	return ok
}

// ProviderReadyAt is IsProviderAvailable plus the time at which the first
// account finishes its cooldown when none is available.
func (r *Repo) ProviderReadyAt(provider, model string) (readyAt time.Time, available bool) {
	if provider == "" {
		return time.Time{}, true
	}
	rows, err := r.db.Query(
		`SELECT data FROM providerConnections WHERE provider = ? AND isActive = 1`,
		provider,
	)
	if err != nil {
		return time.Time{}, true // fail open, as before
	}
	defer func() { _ = rows.Close() }()

	rowsSeen := false
	for rows.Next() {
		rowsSeen = true
		var rawData string
		if err := rows.Scan(&rawData); err != nil {
			return time.Time{}, true // fail open on scan trouble, as before
		}
		until := ModelLockedUntil(rawData, model)
		if until.IsZero() {
			return time.Time{}, true // one unlocked connection is all the answer needs
		}
		if readyAt.IsZero() || until.Before(readyAt) {
			readyAt = until
		}
	}
	if err := rows.Err(); err != nil {
		return time.Time{}, true
	}
	return readyAt, !rowsSeen
}

// ResetProviderHealth clears modelLock_* fields on connections, matching
// Next.js clearAccountError semantics.
//   - provider="" and model="" → all connections
//   - model="" → all connections for provider
//   - both set → specific provider + model on all its connections
func (r *Repo) ResetProviderHealth(provider, model string) error {
	if provider == "" && model == "" {
		return r.clearAllModelLocks()
	}
	if model == "" {
		return r.clearProviderModelLocks(provider)
	}
	return r.clearSpecificModelLock(provider, model)
}

// UpdateConnectionData updates only the data payload and updatedAt.
func (r *Repo) UpdateConnectionData(id string, data string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := r.db.Exec(
		`UPDATE providerConnections SET data = ?, updatedAt = ? WHERE id = ?`,
		data, now, id,
	); err != nil {
		return fmt.Errorf("update connection data %s: %w", id, err)
	}
	return nil
}

// ClearConnectionRateLimit resets the rateLimitedUntil and error state for a connection.
func (r *Repo) ClearConnectionRateLimit(connID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := r.db.Exec(
		`UPDATE providerConnections
		 SET data = json_set(data,
		   '$.rateLimitedUntil', NULL,
		   '$.lastError', NULL,
		   '$.status', 'active',
		   '$.backoffLevel', 0),
		     updatedAt = ?
		 WHERE id = ?`,
		now, connID,
	)
	if err != nil {
		return fmt.Errorf("clear connection rate limit %s: %w", connID, err)
	}
	return nil
}

// ClearConnectionModelLocks removes all model locks from a specific connection.
func (r *Repo) ClearConnectionModelLocks(ctx context.Context, connID string) error {
	var rawData string
	if err := r.db.QueryRowContext(ctx, "SELECT data FROM providerConnections WHERE id = ?", connID).Scan(&rawData); err != nil {
		return fmt.Errorf("clear connection model locks %s: %w", connID, err)
	}
	return r.clearConnectionModelLocks(connID, rawData)
}

func (r *Repo) clearAllModelLocks() error {
	rows, err := r.db.Query("SELECT id, data FROM providerConnections")
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			return err
		}
		if err := r.clearConnectionModelLocks(id, data); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (r *Repo) clearProviderModelLocks(provider string) error {
	rows, err := r.db.Query("SELECT id, data FROM providerConnections WHERE provider = ?", provider)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			return err
		}
		if err := r.clearConnectionModelLocks(id, data); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (r *Repo) clearSpecificModelLock(provider, model string) error {
	key := modelLockDataKey(model)
	rows, err := r.db.Query("SELECT id, data FROM providerConnections WHERE provider = ?", provider)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			return err
		}
		locked := checkConnectionModelLock(data, model)
		if !locked {
			continue
		}
		if _, err := r.db.Exec(
			`UPDATE providerConnections SET data = json_set(data, ?, json('null'), '$.backoffLevel', 0), updatedAt = datetime('now') WHERE id = ?`,
			key, id,
		); err != nil {
			return fmt.Errorf("clear lock %s on %s: %w", key, id, err)
		}
	}
	return rows.Err()
}

func (r *Repo) clearConnectionModelLocks(id, data string) error {
	fields := listModelLockJSONKeys(data)
	if len(fields) == 0 {
		return nil
	}
	q := "UPDATE providerConnections SET data = json_set(data"
	args := make([]any, 0, len(fields)*2+2)
	for _, f := range fields {
		q += ", ?, json('null')"
		args = append(args, `$."`+strings.ReplaceAll(f, `"`, `""`)+`"`)
	}
	q += ", '$.backoffLevel', 0), updatedAt = datetime('now') WHERE id = ?"
	args = append(args, id)
	_, err := r.db.Exec(q, args...)
	return err
}

// checkConnectionModelLock parses connection data to check if modelLock_<model> is active.
func checkConnectionModelLock(data string, model string) bool {
	var raw map[string]any
	if err := json.Unmarshal([]byte(data), &raw); err != nil {
		return false
	}
	key := modelLockPrefix + model
	val, ok := raw[key]
	if !ok {
		return false
	}
	str, ok := val.(string)
	if !ok || str == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, str)
	if err != nil {
		return false
	}
	return time.Now().UTC().Before(t)
}

// listModelLockJSONKeys returns all top-level JSON keys starting with modelLockPrefix.
func listModelLockJSONKeys(data string) []string {
	var raw map[string]any
	if err := json.Unmarshal([]byte(data), &raw); err != nil {
		return nil
	}
	var keys []string
	for k := range raw {
		if len(k) > len(modelLockPrefix) && k[:len(modelLockPrefix)] == modelLockPrefix {
			keys = append(keys, k)
		}
	}
	return keys
}
