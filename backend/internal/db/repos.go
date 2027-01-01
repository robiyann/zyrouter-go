package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"zyrouter/backend/internal/models"
)

type Repo struct {
	db         *sql.DB
	rpmMu      sync.Mutex
	rpmWindows map[string][]time.Time
}

// EffectiveKeyLimits holds resolved per-API-key rate and token quotas.
type EffectiveKeyLimits struct {
	RequestsPerMinute int
	DailyTokenLimit   int64
	MonthlyTokenLimit int64
}

// NewRepo creates a new repository instance using the provided SQL database connection.
func NewRepo(db *sql.DB) *Repo {
	return &Repo{db: db}
}

// RawDB returns the underlying *sql.DB connection for direct queries.
func (r *Repo) RawDB() *sql.DB {
	return r.db
}

// API Key Methods (With Granular Restrictions)

// keyLimitColumns reads a key's budget and the bansos page that owns it.
const keyLimitColumns = `COALESCE((SELECT b.ipPerMinute FROM bansos b WHERE b.apiKeyId = apiKeys.id), 0), COALESCE((SELECT b.ipConcurrent FROM bansos b WHERE b.apiKeyId = apiKeys.id), 0), COALESCE((SELECT b.autoBan * b.autoBanPercent FROM bansos b WHERE b.apiKeyId = apiKeys.id), 0), COALESCE((SELECT b.autoBanHours FROM bansos b WHERE b.apiKeyId = apiKeys.id), 0), tokenBudget, COALESCE((SELECT b.id FROM bansos b WHERE b.apiKeyId = apiKeys.id), ''), COALESCE((SELECT b.isPaused FROM bansos b WHERE b.apiKeyId = apiKeys.id), 0)`

// ValidateApiKey checks if the given API key exists and is active.
func (r *Repo) ValidateApiKey(key string) (bool, error) {
	var active sql.NullInt64
	err := r.db.QueryRow("SELECT isActive FROM apiKeys WHERE (keyHash IS NOT NULL AND keyHash = ?) OR (keyHash IS NULL AND key = ?) LIMIT 1", HashUserSecret(key), key).Scan(&active)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return active.Int64 == 1, nil
}

// GetApiKeyByKey retrieves detailed APIKey information by key string.
func (r *Repo) GetApiKeyByKey(key string) (*models.APIKey, error) {
	var apiKey models.APIKey
	var typeID, keyHash sql.NullString
	err := r.db.QueryRow(
		"SELECT id, key, keyHash, name, machineId, isActive, restrictions, createdAt, accountTypeId, "+keyLimitColumns+" FROM apiKeys WHERE (keyHash IS NOT NULL AND keyHash = ?) OR (keyHash IS NULL AND key = ?) LIMIT 1",
		HashUserSecret(key), key,
	).Scan(&apiKey.ID, &apiKey.Key, &keyHash, &apiKey.Name, &apiKey.MachineID, &apiKey.IsActive, &apiKey.Restrictions, &apiKey.CreatedAt, &typeID, &apiKey.BansosIPPerMinute, &apiKey.BansosIPConcurrent, &apiKey.BansosAutoBanPercent, &apiKey.BansosAutoBanHours, &apiKey.TokenBudget, &apiKey.BansosID, &apiKey.Paused)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if keyHash.Valid {
		apiKey.KeyHash = &keyHash.String
	}
	if typeID.Valid {
		apiKey.AccountTypeID = &typeID.String
	}
	return &apiKey, nil
}

// GetApiKeyByID retrieves APIKey information by primary key ID.
func (r *Repo) GetApiKeyByID(id string) (*models.APIKey, error) {
	var apiKey models.APIKey
	var typeID, keyHash, encryptedKey sql.NullString
	err := r.db.QueryRow(
		"SELECT id, key, keyHash, encryptedKey, name, machineId, isActive, restrictions, createdAt, accountTypeId, "+keyLimitColumns+" FROM apiKeys WHERE id = ? LIMIT 1",
		id,
	).Scan(&apiKey.ID, &apiKey.Key, &keyHash, &encryptedKey, &apiKey.Name, &apiKey.MachineID, &apiKey.IsActive, &apiKey.Restrictions, &apiKey.CreatedAt, &typeID, &apiKey.BansosIPPerMinute, &apiKey.BansosIPConcurrent, &apiKey.BansosAutoBanPercent, &apiKey.BansosAutoBanHours, &apiKey.TokenBudget, &apiKey.BansosID, &apiKey.Paused)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if keyHash.Valid {
		apiKey.KeyHash = &keyHash.String
	}
	if encryptedKey.Valid && strings.TrimSpace(encryptedKey.String) != "" {
		apiKey.EncryptedKey = &encryptedKey.String
		apiKey.Recoverable = true
	}
	if typeID.Valid {
		apiKey.AccountTypeID = &typeID.String
	}
	return &apiKey, nil
}

// GetApiKeysPageFiltered returns masked API-key metadata with server-side
// account-type and creation-date filters.
func (r *Repo) GetApiKeysPageFiltered(page, pageSize int, scope, accountType, createdFrom, createdTo string) ([]*models.APIKey, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 25
	}
	if pageSize > 100 {
		pageSize = 100
	}
	where := " WHERE 1=1"
	args := make([]any, 0, 6)
	if accountType = strings.TrimSpace(accountType); accountType != "" && !strings.EqualFold(accountType, "all") {
		where += " AND lower(COALESCE(accountTypeId,'')) = lower(?)"
		args = append(args, accountType)
	}
	if createdFrom = strings.TrimSpace(createdFrom); createdFrom != "" {
		where += " AND createdAt >= ?"
		args = append(args, createdFrom+"T00:00:00Z")
	}
	if createdTo = strings.TrimSpace(createdTo); createdTo != "" {
		if parsed, err := time.Parse("2006-01-02", createdTo); err == nil {
			where += " AND createdAt < ?"
			args = append(args, parsed.AddDate(0, 0, 1).Format("2006-01-02")+"T00:00:00Z")
		} else {
			where += " AND createdAt <= ?"
			args = append(args, createdTo+"T23:59:59Z")
		}
	}
	var total int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM apiKeys`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	offset := (page - 1) * pageSize
	queryArgs := append(append([]any{}, args...), pageSize, offset)
	rows, err := r.db.Query(`
		SELECT id, key, keyHash, COALESCE(encryptedKey, ''), name, machineId, isActive, restrictions, createdAt, accountTypeId, `+keyLimitColumns+`,
			COALESCE((SELECT c.totalTokens FROM apiKeyCounters c WHERE c.apiKeyId = apiKeys.id), 0)
		FROM apiKeys
		`+where+` ORDER BY createdAt DESC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	keys := make([]*models.APIKey, 0, pageSize)
	for rows.Next() {
		var k models.APIKey
		var typeID, keyHash sql.NullString
		var encKey string
		if err := rows.Scan(&k.ID, &k.Key, &keyHash, &encKey, &k.Name, &k.MachineID, &k.IsActive, &k.Restrictions, &k.CreatedAt, &typeID, &k.BansosIPPerMinute, &k.BansosIPConcurrent, &k.BansosAutoBanPercent, &k.BansosAutoBanHours, &k.TokenBudget, &k.BansosID, &k.Paused, &k.TokensUsed); err != nil {
			return nil, 0, err
		}
		if keyHash.Valid {
			k.KeyHash = &keyHash.String
		}
		if strings.TrimSpace(encKey) != "" {
			k.Recoverable = true
		}
		if typeID.Valid {
			k.AccountTypeID = &typeID.String
		}
		keys = append(keys, &k)
	}
	return keys, total, rows.Err()
}

// keyUsageWhere matches rows for one key by the apiKeyId recorded in meta, and
// compares timestamps as raw strings: the column always stores RFC3339 UTC
// (see InsertUsageHistory), so lexicographic order equals chronological order
// and the query stays a pure index seek. The legacy `apiKey = ?` branch is
// gone — the column stores masked key prefixes that never equal the key ID.
const keyUsageWhere = `json_extract(meta, '$.apiKeyId') = ? AND timestamp >= ?`

// AcquireAPIKeyLimits atomically checks and reserves an RPM slot (blocking concurrent
// in-flight bursts before usageHistory is written) and enforces daily/monthly token limits.
// Token queries run outside the mutex: they only read usageHistory, never rpmWindows.
func (r *Repo) AcquireAPIKeyLimits(keyOrID string, lim EffectiveKeyLimits, now time.Time) (bool, error) {
	if lim.RequestsPerMinute <= 0 && lim.DailyTokenLimit <= 0 && lim.MonthlyTokenLimit <= 0 {
		return true, nil
	}
	nowUTC := now.UTC()

	if lim.DailyTokenLimit > 0 {
		tokens, err := r.keyTokensToday(keyOrID, nowUTC)
		if err != nil {
			return false, err
		}
		if tokens >= lim.DailyTokenLimit {
			return false, nil
		}
	}
	if lim.MonthlyTokenLimit > 0 {
		var tokens sql.NullInt64
		monthStart := time.Date(nowUTC.Year(), nowUTC.Month(), 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
		if err := r.db.QueryRow(`SELECT COALESCE(SUM(promptTokens + completionTokens), 0) FROM usageHistory WHERE `+keyUsageWhere, keyOrID, monthStart).Scan(&tokens); err != nil {
			return false, err
		}
		if tokens.Int64 >= lim.MonthlyTokenLimit {
			return false, nil
		}
	}
	if lim.RequestsPerMinute > 0 {
		r.rpmMu.Lock()
		defer r.rpmMu.Unlock()
		if r.rpmWindows == nil {
			r.rpmWindows = make(map[string][]time.Time)
		}
		cutoffTime := nowUTC.Add(-time.Minute)
		existing := r.rpmWindows[keyOrID]
		pruned := existing[:0]
		for _, ts := range existing {
			if !ts.Before(cutoffTime) {
				pruned = append(pruned, ts)
			}
		}
		var dbCount int
		if err := r.db.QueryRow(`SELECT COUNT(*) FROM usageHistory WHERE `+keyUsageWhere, keyOrID, cutoffTime.Format(time.RFC3339)).Scan(&dbCount); err != nil {
			return false, err
		}
		for len(pruned) < dbCount {
			pruned = append(pruned, nowUTC)
		}
		if len(pruned) >= lim.RequestsPerMinute {
			r.rpmWindows[keyOrID] = pruned
			return false, nil
		}
		pruned = append(pruned, nowUTC)
		r.rpmWindows[keyOrID] = pruned

		if len(r.rpmWindows) > 2048 {
			for k, win := range r.rpmWindows {
				if len(win) == 0 || win[len(win)-1].Before(cutoffTime) {
					delete(r.rpmWindows, k)
				}
			}
		}
	}
	return true, nil
}

// CreateApiKey inserts a new API key record with optional restrictions. The
// raw secret is returned once to the caller; SQLite stores only a masked display
// prefix, a one-way SHA-256 verification hash, and an AES-256-GCM sealed copy
// encrypted with a separate host key.
func (r *Repo) CreateApiKey(id, rawKey, name, machineID, accountTypeID string, restrictions *string) (*models.APIKey, error) {
	if err := validateAliasRestrictions(restrictions); err != nil {
		return nil, err
	}
	accountTypeID = strings.TrimSpace(accountTypeID)
	if accountTypeID == "" {
		accountTypeID = "administrator"
	}
	keyHash := HashUserSecret(rawKey)
	sealed, err := r.sealAPIKey(id, keyHash, rawKey)
	if err != nil {
		return nil, fmt.Errorf("seal api key: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = r.db.Exec(
		`INSERT INTO apiKeys (id, key, keyHash, encryptedKey, name, machineId, isActive, restrictions, createdAt, accountTypeId) VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`,
		id, keyPrefix(rawKey), keyHash, sealed, name, machineID, restrictions, now, accountTypeID,
	)
	if err != nil {
		return nil, fmt.Errorf("create api key: %w", err)
	}
	return &models.APIKey{
		ID:            id,
		Key:           rawKey,
		Name:          &name,
		MachineID:     &machineID,
		IsActive:      1,
		Restrictions:  restrictions,
		AccountTypeID: &accountTypeID,
		Recoverable:   true,
		CreatedAt:     now,
	}, nil
}

// RevealApiKeySecret decrypts and verifies the stored secret for an encrypted API key.
func (r *Repo) RevealApiKeySecret(id string) (string, *models.APIKey, error) {
	key, err := r.GetApiKeyByID(id)
	if err != nil {
		return "", nil, err
	}
	if key == nil {
		return "", nil, ErrAPIKeyNotFound
	}
	if key.KeyHash == nil || strings.TrimSpace(*key.KeyHash) == "" || key.EncryptedKey == nil || strings.TrimSpace(*key.EncryptedKey) == "" {
		return "", key, ErrLegacyKeyNotRecoverable
	}
	plaintext, err := r.unsealAPIKey(key.ID, *key.KeyHash, *key.EncryptedKey)
	if err != nil {
		return "", key, err
	}
	if HashUserSecret(plaintext) != *key.KeyHash {
		return "", key, fmt.Errorf("api key integrity verification failed")
	}
	return plaintext, key, nil
}

// RotateApiKey replaces an API key's secret with a newly generated, sealed secret.
func (r *Repo) RotateApiKey(id, newRawKey string) (*models.APIKey, error) {
	existing, err := r.GetApiKeyByID(id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, ErrAPIKeyNotFound
	}
	keyHash := HashUserSecret(newRawKey)
	sealed, err := r.sealAPIKey(id, keyHash, newRawKey)
	if err != nil {
		return nil, fmt.Errorf("seal rotated api key: %w", err)
	}
	res, err := r.db.Exec(
		`UPDATE apiKeys SET key = ?, keyHash = ?, encryptedKey = ? WHERE id = ?`,
		keyPrefix(newRawKey), keyHash, sealed, id,
	)
	if err != nil {
		return nil, fmt.Errorf("rotate api key: %w", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return nil, ErrAPIKeyNotFound
	}
	existing.Key = newRawKey
	existing.KeyHash = &keyHash
	existing.EncryptedKey = &sealed
	existing.Recoverable = true
	return existing, nil
}

// UpdateApiKey updates an existing API key's name, active state, account type, or restrictions.
func (r *Repo) UpdateApiKey(id string, name *string, isActive *int, accountTypeID *string, restrictions *string) error {
	if err := validateAliasRestrictions(restrictions); err != nil {
		return err
	}
	query := "UPDATE apiKeys SET "
	var args []any
	var sets []string

	if name != nil {
		sets = append(sets, "name = ?")
		args = append(args, *name)
	}
	if isActive != nil {
		sets = append(sets, "isActive = ?")
		args = append(args, *isActive)
	}
	if accountTypeID != nil && strings.TrimSpace(*accountTypeID) != "" {
		sets = append(sets, "accountTypeId = ?")
		args = append(args, strings.TrimSpace(*accountTypeID))
	}
	if restrictions != nil {
		sets = append(sets, "restrictions = ?")
		args = append(args, *restrictions)
	}

	if len(sets) == 0 {
		return nil
	}

	query += strings.Join(sets, ", ") + " WHERE id = ?"
	args = append(args, id)

	_, err := r.db.Exec(query, args...)
	return err
}

func validateAliasRestrictions(raw *string) error {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}
	var policy models.KeyRestrictions
	if err := json.Unmarshal([]byte(*raw), &policy); err != nil {
		return fmt.Errorf("invalid key restrictions: %w", err)
	}
	for _, value := range append(append([]string{}, policy.AllowedModels...), policy.BlockedModels...) {
		if strings.Contains(value, "/") {
			return fmt.Errorf("model restrictions must use public aliases; provider prefixes are forbidden")
		}
	}
	for _, value := range policy.AllowedPrefixes {
		if strings.Contains(value, "/") {
			return fmt.Errorf("alias family restrictions cannot contain provider prefixes")
		}
	}
	return nil
}

// DeleteApiKey removes an API key by primary key ID.
func (r *Repo) DeleteApiKey(id string) error {
	for _, query := range []string{
		"DELETE FROM bansosStats WHERE bansosId IN (SELECT id FROM bansos WHERE apiKeyId = ?)",
		"DELETE FROM bansos WHERE apiKeyId = ?",
		"DELETE FROM apiKeyCounters WHERE apiKeyId = ?",
		"DELETE FROM apiKeys WHERE id = ?",
	} {
		if _, err := r.db.Exec(query, id); err != nil {
			return err
		}
	}
	return nil
}

// CreateProviderConnectionFull inserts a full provider connection record.
func (r *Repo) CreateProviderConnectionFull(conn *models.ProviderConnection) error {
	now := time.Now().UTC().Format(time.RFC3339)
	conn.CreatedAt = now
	conn.UpdatedAt = now
	_, err := r.db.Exec(
		`INSERT INTO providerConnections (id, provider, authType, name, email, priority, isActive, data, createdAt, updatedAt)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		conn.ID, conn.Provider, conn.AuthType, conn.Name, conn.Email, conn.Priority, conn.IsActive, conn.Data, conn.CreatedAt, conn.UpdatedAt,
	)
	return err
}

// GetProviderConnectionByID retrieves a single provider connection by primary key.
func (r *Repo) GetProviderConnectionByID(id string) (*models.ProviderConnection, error) {
	var conn models.ProviderConnection
	err := r.db.QueryRow(
		"SELECT id, provider, authType, name, email, priority, isActive, data, createdAt, updatedAt FROM providerConnections WHERE id = ? LIMIT 1",
		id,
	).Scan(&conn.ID, &conn.Provider, &conn.AuthType, &conn.Name, &conn.Email,
		&conn.Priority, &conn.IsActive, &conn.Data, &conn.CreatedAt, &conn.UpdatedAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &conn, nil
}

// GetProviderConnections retrieves provider connections in routing order, which
// does not change when an account is used. If activeOnly is true, only returns active ones.
func (r *Repo) GetProviderConnections(provider string, activeOnly bool) ([]*models.ProviderConnection, error) {
	var query string
	var args []any

	if provider != "" {
		if activeOnly {
			query = `SELECT id, provider, authType, name, email, priority, isActive, data, createdAt, updatedAt
				FROM providerConnections
				WHERE provider = ? AND isActive = 1
				ORDER BY CASE WHEN priority IS NULL THEN 999999 ELSE priority END ASC, createdAt, rowid`
		} else {
			query = `SELECT id, provider, authType, name, email, priority, isActive, data, createdAt, updatedAt
				FROM providerConnections
				WHERE provider = ?
				ORDER BY CASE WHEN priority IS NULL THEN 999999 ELSE priority END ASC, createdAt, rowid`
		}
		args = append(args, provider)
	} else {
		if activeOnly {
			query = `SELECT id, provider, authType, name, email, priority, isActive, data, createdAt, updatedAt
				FROM providerConnections
				WHERE isActive = 1
				ORDER BY CASE WHEN priority IS NULL THEN 999999 ELSE priority END ASC, createdAt, rowid`
		} else {
			query = `SELECT id, provider, authType, name, email, priority, isActive, data, createdAt, updatedAt
				FROM providerConnections
				ORDER BY CASE WHEN priority IS NULL THEN 999999 ELSE priority END ASC, createdAt, rowid`
		}
	}

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var connections []*models.ProviderConnection
	for rows.Next() {
		var conn models.ProviderConnection
		err := rows.Scan(
			&conn.ID, &conn.Provider, &conn.AuthType, &conn.Name, &conn.Email,
			&conn.Priority, &conn.IsActive, &conn.Data, &conn.CreatedAt, &conn.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		connections = append(connections, &conn)
	}

	return connections, rows.Err()
}

// UpdateProviderConnection updates an existing provider connection.
func (r *Repo) UpdateProviderConnection(conn *models.ProviderConnection) error {
	now := time.Now().UTC().Format(time.RFC3339)
	conn.UpdatedAt = now
	_, err := r.db.Exec(
		`UPDATE providerConnections
		 SET provider = ?, authType = ?, name = ?, email = ?, priority = ?, isActive = ?, data = ?, updatedAt = ?
		 WHERE id = ?`,
		conn.Provider, conn.AuthType, conn.Name, conn.Email, conn.Priority, conn.IsActive, conn.Data, conn.UpdatedAt, conn.ID,
	)
	return err
}

// UpdateProviderConnectionOAuthTokens updates only OAuth token fields inside
// providerConnections.data. Using json_set preserves concurrent router-owned
// fields such as model locks and backoff state.
func (r *Repo) UpdateProviderConnectionOAuthTokens(id, accessToken, refreshToken, expiresAt string) error {
	if id == "" || accessToken == "" {
		return fmt.Errorf("connection id and access token are required")
	}

	now := time.Now().UTC().Format(time.RFC3339)
	query := `UPDATE providerConnections
		SET data = json_set(CASE WHEN json_valid(data) THEN data ELSE '{}' END,
			'$.accessToken', ?, '$.expiresAt', ?), updatedAt = ?
		WHERE id = ?`
	args := []any{accessToken, expiresAt, now, id}
	if refreshToken != "" {
		query = `UPDATE providerConnections
			SET data = json_set(CASE WHEN json_valid(data) THEN data ELSE '{}' END,
				'$.accessToken', ?, '$.refreshToken', ?, '$.expiresAt', ?), updatedAt = ?
			WHERE id = ?`
		args = []any{accessToken, refreshToken, expiresAt, now, id}
	}

	result, err := r.db.Exec(query, args...)
	if err != nil {
		return fmt.Errorf("update OAuth tokens for %s: %w", id, err)
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return fmt.Errorf("provider connection %s not found", id)
	}
	return nil
}

// DisableProviderConnection marks a provider connection inactive (isActive = 0).
func (r *Repo) DisableProviderConnection(id string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := r.db.Exec("UPDATE providerConnections SET isActive = 0, updatedAt = ? WHERE id = ?", now, id)
	return err
}

// DeleteProviderConnection removes a provider connection by ID.
func (r *Repo) DeleteProviderConnection(id string) error {
	_, err := r.db.Exec("DELETE FROM providerConnections WHERE id = ?", id)
	return err
}

// Combo Methods

// CreateCombo inserts a new combo.
func (r *Repo) CreateCombo(combo *models.Combo) error {
	now := time.Now().UTC().Format(time.RFC3339)
	combo.CreatedAt = now
	combo.UpdatedAt = now
	if combo.Strategy == "" {
		combo.Strategy = "fallback"
	}
	_, err := r.db.Exec(
		`INSERT INTO combos (id, name, kind, models, strategy, createdAt, updatedAt) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		combo.ID, combo.Name, combo.Kind, combo.Models, combo.Strategy, combo.CreatedAt, combo.UpdatedAt,
	)
	return err
}

// GetComboByName retrieves a combo configuration by its name.
func (r *Repo) GetComboByName(name string) (*models.Combo, error) {
	var combo models.Combo
	err := r.db.QueryRow(
		"SELECT id, name, kind, models, strategy, createdAt, updatedAt FROM combos WHERE name = ? LIMIT 1",
		name,
	).Scan(&combo.ID, &combo.Name, &combo.Kind, &combo.Models, &combo.Strategy, &combo.CreatedAt, &combo.UpdatedAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &combo, nil
}

// GetComboById retrieves a combo configuration by its ID.
func (r *Repo) GetComboById(id string) (*models.Combo, error) {
	var combo models.Combo
	err := r.db.QueryRow(
		"SELECT id, name, kind, models, strategy, createdAt, updatedAt FROM combos WHERE id = ? LIMIT 1",
		id,
	).Scan(&combo.ID, &combo.Name, &combo.Kind, &combo.Models, &combo.Strategy, &combo.CreatedAt, &combo.UpdatedAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &combo, nil
}

// GetCombos retrieves all combos from the database.
func (r *Repo) GetCombos() ([]*models.Combo, error) {
	rows, err := r.db.Query("SELECT id, name, kind, models, strategy, createdAt, updatedAt FROM combos ORDER BY createdAt ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var combos []*models.Combo
	for rows.Next() {
		var combo models.Combo
		err := rows.Scan(&combo.ID, &combo.Name, &combo.Kind, &combo.Models, &combo.Strategy, &combo.CreatedAt, &combo.UpdatedAt)
		if err != nil {
			return nil, err
		}
		combos = append(combos, &combo)
	}

	return combos, rows.Err()
}

// UpdateCombo updates an existing combo.
func (r *Repo) UpdateCombo(combo *models.Combo) error {
	now := time.Now().UTC().Format(time.RFC3339)
	combo.UpdatedAt = now
	_, err := r.db.Exec(
		`UPDATE combos SET name = ?, kind = ?, models = ?, strategy = ?, updatedAt = ? WHERE id = ?`,
		combo.Name, combo.Kind, combo.Models, combo.Strategy, combo.UpdatedAt, combo.ID,
	)
	return err
}

// DeleteCombo deletes a combo by ID.
func (r *Repo) DeleteCombo(id string) error {
	_, err := r.db.Exec("DELETE FROM combos WHERE id = ?", id)
	return err
}

// KV & Aliases Methods

// GetModelAlias retrieves the target model string for a given alias.
func (r *Repo) GetModelAlias(alias string) (string, error) {
	var rawVal string
	var provider, upstream string
	var active int
	err := r.db.QueryRow(`SELECT provider, upstreamModel, isActive FROM modelAliases WHERE alias = ? LIMIT 1`, alias).Scan(&provider, &upstream, &active)
	if err == nil {
		if active != 1 {
			return "", nil
		}
		if provider == "__combo__" {
			return "combo:" + upstream, nil
		}
		return provider + "/" + upstream, nil
	}
	if err == sql.ErrNoRows {
		err = r.db.QueryRow("SELECT value FROM kv WHERE scope = 'modelAliases' AND key = ? LIMIT 1", alias).Scan(&rawVal)
		if err == sql.ErrNoRows {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("get model alias %s: %w", alias, err)
		}
		return parseJSONString(rawVal), nil
	}
	return "", fmt.Errorf("get model alias %s: %w", alias, err)
}

// GetModelAliases returns all model aliases as a key-value map.
func (r *Repo) GetModelAliases() (map[mapKey]string, error) {
	rows, err := r.db.Query(`SELECT alias, provider, upstreamModel FROM modelAliases WHERE isActive = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	aliases := make(map[mapKey]string)
	for rows.Next() {
		var alias, provider, upstream string
		if err := rows.Scan(&alias, &provider, &upstream); err != nil {
			return nil, err
		}
		if provider == "__combo__" {
			aliases[alias] = "combo:" + upstream
		} else {
			aliases[alias] = provider + "/" + upstream
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	knownRows, err := r.db.Query(`SELECT alias FROM modelAliases`)
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool)
	for knownRows.Next() {
		var alias string
		if err := knownRows.Scan(&alias); err != nil {
			knownRows.Close()
			return nil, err
		}
		known[alias] = true
	}
	if err := knownRows.Close(); err != nil {
		return nil, err
	}
	// Keep test fixtures and older databases readable if their compatibility
	// rows have not yet been copied into the structured registry.
	legacyRows, err := r.db.Query(`SELECT key, value FROM kv WHERE scope = 'modelAliases'`)
	if err != nil {
		return nil, err
	}
	defer legacyRows.Close()
	for legacyRows.Next() {
		var alias, rawVal string
		if err := legacyRows.Scan(&alias, &rawVal); err != nil {
			return nil, err
		}
		if !known[alias] {
			target := parseJSONString(rawVal)
			if strings.Contains(target, "/") || strings.HasPrefix(strings.ToLower(strings.TrimSpace(target)), "combo:") {
				aliases[alias] = target
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return aliases, legacyRows.Err()
}

// GetModelAliasRecords returns the structured admin model registry, including
// disabled aliases. Legacy KV aliases are represented as active records until
// the startup compatibility migration has copied them into modelAliases.
func (r *Repo) GetModelAliasRecords() ([]*models.ModelAlias, error) {
	rows, err := r.db.Query(`SELECT id, alias, provider, upstreamModel, connectionId, isActive, capabilities, COALESCE(systemPrompt, ''), COALESCE(NULLIF(systemPromptMode, ''), 'append'), createdAt, updatedAt FROM modelAliases ORDER BY alias`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]*models.ModelAlias, 0)
	for rows.Next() {
		var item models.ModelAlias
		var connectionID sql.NullString
		var capabilities string
		if err := rows.Scan(&item.ID, &item.Alias, &item.Provider, &item.UpstreamModel, &connectionID, &item.IsActive, &capabilities, &item.SystemPrompt, &item.SystemPromptMode, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		if connectionID.Valid && connectionID.String != "" {
			item.ConnectionID = &connectionID.String
		}
		if capabilities != "" {
			_ = json.Unmarshal([]byte(capabilities), &item.Capabilities)
		}
		result = append(result, &item)
	}
	return result, rows.Err()
}

// GetModelAliasRecordsPage returns a bounded admin page of structured aliases.
func (r *Repo) GetModelAliasRecordsPage(page, pageSize int, search, provider string) ([]*models.ModelAlias, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 25
	}
	if pageSize > 100 {
		pageSize = 100
	}
	where := []string{"1=1"}
	args := make([]any, 0, 4)
	if search = strings.TrimSpace(search); search != "" {
		pattern := "%" + strings.NewReplacer("%", "\\%", "_", "\\_").Replace(search) + "%"
		where = append(where, `(alias LIKE ? ESCAPE '\' OR provider LIKE ? ESCAPE '\' OR upstreamModel LIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern, pattern)
	}
	if provider = strings.TrimSpace(provider); provider != "" && !strings.EqualFold(provider, "all") {
		where = append(where, "provider = ?")
		args = append(args, provider)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM modelAliases WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	queryArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, err := r.db.Query(`SELECT id, alias, provider, upstreamModel, connectionId, isActive, capabilities, COALESCE(systemPrompt, ''), COALESCE(NULLIF(systemPromptMode, ''), 'append'), createdAt, updatedAt FROM modelAliases WHERE `+clause+` ORDER BY alias LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	result := make([]*models.ModelAlias, 0, pageSize)
	for rows.Next() {
		var item models.ModelAlias
		var connectionID sql.NullString
		var capabilities string
		if err := rows.Scan(&item.ID, &item.Alias, &item.Provider, &item.UpstreamModel, &connectionID, &item.IsActive, &capabilities, &item.SystemPrompt, &item.SystemPromptMode, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, 0, err
		}
		if connectionID.Valid && connectionID.String != "" {
			item.ConnectionID = &connectionID.String
		}
		if capabilities != "" {
			_ = json.Unmarshal([]byte(capabilities), &item.Capabilities)
		}
		result = append(result, &item)
	}
	return result, total, rows.Err()
}

func (r *Repo) GetModelAliasRecord(alias string) (*models.ModelAlias, error) {
	var item models.ModelAlias
	var connectionID sql.NullString
	var capabilities string
	err := r.db.QueryRow(`SELECT id, alias, provider, upstreamModel, connectionId, isActive, capabilities, COALESCE(systemPrompt, ''), COALESCE(NULLIF(systemPromptMode, ''), 'append'), createdAt, updatedAt FROM modelAliases WHERE alias = ? LIMIT 1`, alias).
		Scan(&item.ID, &item.Alias, &item.Provider, &item.UpstreamModel, &connectionID, &item.IsActive, &capabilities, &item.SystemPrompt, &item.SystemPromptMode, &item.CreatedAt, &item.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if connectionID.Valid && connectionID.String != "" {
		item.ConnectionID = &connectionID.String
	}
	if capabilities != "" {
		_ = json.Unmarshal([]byte(capabilities), &item.Capabilities)
	}
	return &item, nil
}

// SetModelAlias stores or updates a model alias in the structured registry.
func (r *Repo) SetModelAlias(alias, target string) error {
	alias = strings.TrimSpace(alias)
	target = strings.TrimSpace(target)
	if alias == "" || strings.ContainsAny(alias, "/ \t\r\n") {
		return fmt.Errorf("model alias must be a non-empty bare ID")
	}
	if strings.HasPrefix(strings.ToLower(target), "combo:") {
		comboName := strings.TrimSpace(target[len("combo:"):])
		if comboName == "" {
			return fmt.Errorf("combo alias target must name a combo")
		}
		return r.SetModelAliasRecord(alias, "__combo__", comboName, nil, []string{"combo"}, 1)
	}
	parts := strings.SplitN(target, "/", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return fmt.Errorf("model alias target must map to one provider and one upstream model")
	}
	return r.SetModelAliasRecord(alias, parts[0], parts[1], nil, nil, 1)
}

// SetModelAliasRecord creates or updates one public alias and its internal
// provider target. The public alias remains bare and unique.
func (r *Repo) SetModelAliasRecord(alias, provider, upstreamModel string, connectionID *string, capabilities []string, isActive int) error {
	alias = strings.TrimSpace(alias)
	provider = strings.TrimSpace(provider)
	upstreamModel = strings.TrimSpace(upstreamModel)
	if alias == "" || strings.ContainsAny(alias, "/ \t\r\n") {
		return fmt.Errorf("model alias must be a non-empty bare ID")
	}
	if provider == "" || upstreamModel == "" {
		return fmt.Errorf("model alias target must map to one provider and one upstream model")
	}
	if isActive != 0 {
		isActive = 1
	}
	if capabilities == nil {
		capabilities = []string{}
	}
	capJSON, _ := json.Marshal(capabilities)
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := r.db.Exec(`INSERT INTO modelAliases (id, alias, provider, upstreamModel, connectionId, isActive, capabilities, createdAt, updatedAt)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(alias) DO UPDATE SET provider=excluded.provider, upstreamModel=excluded.upstreamModel, connectionId=excluded.connectionId, isActive=excluded.isActive, capabilities=excluded.capabilities, updatedAt=excluded.updatedAt`,
		"alias_"+HashUserSecret(alias)[:24], alias, provider, upstreamModel, connectionID, isActive, string(capJSON), now, now)
	if err != nil {
		return err
	}
	// Preserve the legacy export format while all runtime reads use the table.
	legacyTarget := provider + "/" + upstreamModel
	if provider == "__combo__" {
		legacyTarget = "combo:" + upstreamModel
	}
	valBytes, _ := json.Marshal(legacyTarget)
	_, err = r.db.Exec(`INSERT INTO kv (scope, key, value) VALUES ('modelAliases', ?, ?)
		ON CONFLICT(scope, key) DO UPDATE SET value = excluded.value`, alias, string(valBytes))
	return err
}

// UpdateModelAliasSystemPrompt updates only the opt-in system prompt and
// injection mode for an existing public alias without altering its target.
func (r *Repo) UpdateModelAliasSystemPrompt(alias, systemPrompt, mode string) error {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return fmt.Errorf("alias is required")
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "prepend" && mode != "override" {
		mode = "append"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := r.db.Exec(
		`UPDATE modelAliases SET systemPrompt = ?, systemPromptMode = ?, updatedAt = ? WHERE alias = ?`,
		strings.TrimSpace(systemPrompt), mode, now, alias,
	)
	return err
}

// CreateCompositeAlias atomically stores an admin-only combo definition and
// its single public composite alias. Combo members remain internal routing
// targets; only the outer alias belongs in the public model registry.
func (r *Repo) CreateCompositeAlias(alias string, combo *models.Combo, isActive int) error {
	alias = strings.TrimSpace(alias)
	if alias == "" || strings.ContainsAny(alias, "/ \t\r\n") {
		return fmt.Errorf("model alias must be a non-empty bare ID")
	}
	if combo == nil || strings.TrimSpace(combo.ID) == "" || strings.TrimSpace(combo.Name) == "" || strings.TrimSpace(combo.Models) == "" {
		return fmt.Errorf("composite alias requires a combo definition")
	}
	if isActive != 0 {
		isActive = 1
	}
	if combo.Strategy == "" {
		combo.Strategy = "fallback"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	combo.CreatedAt = now
	combo.UpdatedAt = now
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO combos (id, name, kind, models, strategy, createdAt, updatedAt) VALUES (?, ?, ?, ?, ?, ?, ?)`, combo.ID, combo.Name, combo.Kind, combo.Models, combo.Strategy, combo.CreatedAt, combo.UpdatedAt); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO modelAliases (id, alias, provider, upstreamModel, isActive, capabilities, createdAt, updatedAt)
		VALUES (?, ?, '__combo__', ?, ?, '["combo"]', ?, ?)`,
		"alias_"+HashUserSecret(alias)[:24], alias, combo.Name, isActive, now, now); err != nil {
		return err
	}
	legacyTarget, _ := json.Marshal("combo:" + combo.Name)
	if _, err := tx.Exec(`INSERT INTO kv (scope, key, value) VALUES ('modelAliases', ?, ?)
		ON CONFLICT(scope, key) DO UPDATE SET value = excluded.value`, alias, string(legacyTarget)); err != nil {
		return err
	}
	return tx.Commit()
}

// GetModelAliasProviderCounts returns total aliases grouped by provider across all pages.
func (r *Repo) GetModelAliasProviderCounts() (map[string]int, int, error) {
	rows, err := r.db.Query(`SELECT COALESCE(NULLIF(provider, ''), 'custom') AS prov, COUNT(*) FROM modelAliases GROUP BY prov`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	counts := make(map[string]int)
	total := 0
	for rows.Next() {
		var prov string
		var cnt int
		if err := rows.Scan(&prov, &cnt); err != nil {
			return nil, 0, err
		}
		counts[prov] += cnt
		total += cnt
	}
	return counts, total, rows.Err()
}

// DeleteModelAlias removes a model alias.
func (r *Repo) DeleteModelAlias(alias string) error {
	if _, err := r.db.Exec("DELETE FROM modelAliases WHERE alias = ?", alias); err != nil {
		return err
	}
	_, err := r.db.Exec("DELETE FROM kv WHERE scope = 'modelAliases' AND key = ?", alias)
	return err
}

// BulkDeleteModelAliases deletes multiple aliases inside a single transaction.
func (r *Repo) BulkDeleteModelAliases(aliases []string) (int, error) {
	if len(aliases) == 0 {
		return 0, nil
	}
	tx, err := r.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	deleted := 0
	for _, raw := range aliases {
		alias := strings.TrimSpace(raw)
		if alias == "" {
			continue
		}
		res, err := tx.Exec("DELETE FROM modelAliases WHERE alias = ?", alias)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			deleted += int(n)
		}
		if _, err := tx.Exec("DELETE FROM kv WHERE scope = 'modelAliases' AND key = ?", alias); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}

// DeleteAllModelAliases clears every alias in modelAliases and legacy kv registry.
func (r *Repo) DeleteAllModelAliases() (int, error) {
	tx, err := r.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec("DELETE FROM modelAliases")
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if _, err := tx.Exec("DELETE FROM kv WHERE scope = 'modelAliases'"); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int(n), nil
}

// Provider Nodes & Helpers

type ProviderNodeData struct {
	Prefix  string `json:"prefix"`
	APIType string `json:"apiType"`
	BaseURL string `json:"baseUrl"`
}

func (r *Repo) GetProviderNodeByID(id string) (*models.ProviderNode, *ProviderNodeData, error) {
	var node models.ProviderNode
	err := r.db.QueryRow(
		"SELECT id, type, name, data, createdAt, updatedAt FROM providerNodes WHERE id = ? LIMIT 1",
		id,
	).Scan(&node.ID, &node.Type, &node.Name, &node.Data, &node.CreatedAt, &node.UpdatedAt)

	if err == sql.ErrNoRows {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}

	nodeData := parseProviderNodeData(node.Data)
	return &node, nodeData, nil
}

func (r *Repo) GetProviderNodeByPrefix(prefix string) (*models.ProviderNode, *ProviderNodeData, error) {
	rows, err := r.db.Query("SELECT id, type, name, data, createdAt, updatedAt FROM providerNodes")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var node models.ProviderNode
		if err := rows.Scan(&node.ID, &node.Type, &node.Name, &node.Data, &node.CreatedAt, &node.UpdatedAt); err != nil {
			return nil, nil, err
		}
		nodeData := parseProviderNodeData(node.Data)
		if nodeData != nil && nodeData.Prefix == prefix {
			return &node, nodeData, nil
		}
	}

	return nil, nil, rows.Err()
}

func (r *Repo) GetProviderNodes() ([]*models.ProviderNode, error) {
	rows, err := r.db.Query("SELECT id, type, name, data, createdAt, updatedAt FROM providerNodes")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var nodes []*models.ProviderNode
	for rows.Next() {
		var node models.ProviderNode
		if err := rows.Scan(&node.ID, &node.Type, &node.Name, &node.Data, &node.CreatedAt, &node.UpdatedAt); err != nil {
			return nil, err
		}
		nodes = append(nodes, &node)
	}
	return nodes, rows.Err()
}

func (r *Repo) CreateProviderNode(id, nodeType, name string, data map[string]any) (*models.ProviderNode, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	dataBytes, _ := json.Marshal(data)
	dataStr := string(dataBytes)
	if id == "" {
		id = fmt.Sprintf("%s-%d", nodeType, time.Now().UnixNano())
	}
	_, err := r.db.Exec(
		`INSERT INTO providerNodes (id, type, name, data, createdAt, updatedAt) VALUES (?, ?, ?, ?, ?, ?)`,
		id, nodeType, name, dataStr, now, now,
	)
	if err != nil {
		return nil, fmt.Errorf("create provider node: %w", err)
	}
	return &models.ProviderNode{
		ID:        id,
		Type:      &nodeType,
		Name:      &name,
		Data:      dataStr,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

func (r *Repo) UpdateProviderNode(id, name string, data map[string]any) error {
	now := time.Now().UTC().Format(time.RFC3339)
	dataBytes, _ := json.Marshal(data)
	dataStr := string(dataBytes)
	_, err := r.db.Exec(
		`UPDATE providerNodes SET name = ?, data = ?, updatedAt = ? WHERE id = ?`,
		name, dataStr, now, id,
	)
	return err
}

func (r *Repo) DeleteProviderNode(id string) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Custom provider connections use the node ID as their provider value.
	// Remove them with the node so deleted nodes cannot remain routable/orphaned.
	if _, err := tx.Exec("DELETE FROM providerConnections WHERE provider = ?", id); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM providerNodes WHERE id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

func parseProviderNodeData(raw string) *ProviderNodeData {
	if raw == "" {
		return nil
	}
	var d ProviderNodeData
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return nil
	}
	return &d
}

type mapKey = string

func parseJSONString(raw string) string {
	var val string
	if strings.HasPrefix(raw, "\"") && strings.HasSuffix(raw, "\"") {
		if err := json.Unmarshal([]byte(raw), &val); err == nil {
			return val
		}
	}
	return raw
}

// GetProviderConnectionsPaginated retrieves provider connections with pagination and optional summary mode.
func (r *Repo) GetProviderConnectionsPaginated(provider string, activeOnly bool, summaryOnly bool, limit int, offset int, excludedProviders ...string) ([]*models.ProviderConnection, int, error) {
	var where []string
	var args []any

	if provider != "" {
		where = append(where, "provider = ?")
		args = append(args, provider)
	}
	if activeOnly {
		where = append(where, "isActive = 1")
	}

	clause := "1=1"
	if len(where) > 0 {
		clause = strings.Join(where, " AND ")
	}
	clause, args = excludeProviders(clause, args, excludedProviders)

	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM providerConnections WHERE %s", clause)
	var total int
	if err := r.db.QueryRow(countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	dataCol := "data"
	if summaryOnly {
		dataCol = "'' AS data"
	}

	query := fmt.Sprintf(`SELECT id, provider, authType, name, email, priority, isActive, %s, createdAt, updatedAt
		FROM providerConnections
		WHERE %s
		ORDER BY CASE WHEN priority IS NULL THEN 999999 ELSE priority END ASC, updatedAt DESC`, dataCol, clause)

	if limit > 0 {
		query += fmt.Sprintf(" LIMIT %d OFFSET %d", limit, offset)
	}

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var connections []*models.ProviderConnection
	for rows.Next() {
		var conn models.ProviderConnection
		err := rows.Scan(
			&conn.ID, &conn.Provider, &conn.AuthType, &conn.Name, &conn.Email,
			&conn.Priority, &conn.IsActive, &conn.Data, &conn.CreatedAt, &conn.UpdatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		connections = append(connections, &conn)
	}

	return connections, total, rows.Err()
}

// GetProviderConnectionStats returns aggregate counts without materializing
// every provider connection row in an admin catalog response.
func (r *Repo) GetProviderConnectionStats(provider string, activeOnly bool, excludedProviders ...string) (map[string]map[string]int, error) {
	where := "1=1"
	args := make([]any, 0, 2)
	if provider = strings.TrimSpace(provider); provider != "" {
		where += " AND provider = ?"
		args = append(args, provider)
	}
	if activeOnly {
		where += " AND isActive = 1"
	}
	where, args = excludeProviders(where, args, excludedProviders)
	rows, err := r.db.Query(`SELECT provider, COUNT(*), COALESCE(SUM(CASE WHEN isActive=1 THEN 1 ELSE 0 END),0) FROM providerConnections WHERE `+where+` GROUP BY provider`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]map[string]int)
	for rows.Next() {
		var name string
		var total, active int
		if err := rows.Scan(&name, &total, &active); err != nil {
			return nil, err
		}
		result[name] = map[string]int{"total": total, "active": active}
	}
	return result, rows.Err()
}

func excludeProviders(where string, args []any, excluded []string) (string, []any) {
	if len(excluded) == 0 {
		return where, args
	}
	for _, provider := range excluded {
		args = append(args, provider)
	}
	return where + " AND lower(trim(provider)) NOT IN (?" + strings.Repeat(",?", len(excluded)-1) + ")", args
}
