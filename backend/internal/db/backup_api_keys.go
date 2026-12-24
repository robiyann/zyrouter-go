package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ImportSummary reports what a restore could not bring back.
type ImportSummary struct {
	APIKeysRestored int      `json:"apiKeysRestored"`
	APIKeysSkipped  []string `json:"apiKeysSkipped"`
}

type importedAPIKey struct {
	id, display, secret, keyHash, createdAt string
	accountTypeID, userID                   string
	name, machineID, restrictions           *string
	encryptedKey                            *string
	isActive                                int
	tokenBudget, tokensUsed                 int64
}

// maskedAPIKey matches the display values written by uniqueMaskedAPIKey and
// keyPrefix. They identify a key but are not its secret.
var maskedAPIKey = regexp.MustCompile(`^(.{0,12}|legacy_[0-9a-f]{12}|.{12}~\d+|legacy_[0-9a-f]{12}~\d+)$`)

func (r *Repo) exportAPIKeys(out *DatabaseBackup) error {
	types, err := r.ListAccountTypes(false)
	if err != nil {
		return fmt.Errorf("export account types: %w", err)
	}
	out.AccountTypes = types
	out.AccountTypeModels = make(map[string][]string, len(types))
	for _, typ := range types {
		aliases, err := r.GetAccountTypeModels(typ.ID)
		if err != nil {
			return fmt.Errorf("export account type models: %w", err)
		}
		out.AccountTypeModels[typ.ID] = aliases
	}

	// Bansos keys are public, so an old backup must never bring one back.
	rows, err := r.db.Query(`SELECT id, key, name, machineId, restrictions, COALESCE(isActive, 1), createdAt, accountTypeId, userId, keyHash, encryptedKey,
		tokenBudget, COALESCE((SELECT totalTokens FROM apiKeyCounters WHERE apiKeyId = apiKeys.id), 0)
		FROM apiKeys WHERE id NOT IN (SELECT apiKeyId FROM bansos)`)
	if err != nil {
		return fmt.Errorf("export api keys: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, key, createdAt string
		var name, machineID, restrictions, accountTypeID, userID, keyHash, encryptedKey sql.NullString
		var isActive int
		var tokenBudget, tokensUsed int64
		if err := rows.Scan(&id, &key, &name, &machineID, &restrictions, &isActive, &createdAt, &accountTypeID, &userID, &keyHash, &encryptedKey, &tokenBudget, &tokensUsed); err != nil {
			return fmt.Errorf("export api key: %w", err)
		}
		entry := map[string]any{"id": id, "key": key, "isActive": isActive == 1, "createdAt": createdAt, "tokenBudget": tokenBudget, "tokensUsed": tokensUsed}
		for field, value := range map[string]sql.NullString{
			"name": name, "machineId": machineID, "accountTypeId": accountTypeID,
			"userId": userID, "keyHash": keyHash, "encryptedKey": encryptedKey,
		} {
			if value.Valid && value.String != "" {
				entry[field] = value.String
			}
		}
		if restrictions.Valid && restrictions.String != "" {
			// Keep unparsable restrictions as text: they must keep failing closed.
			entry["restrictions"] = restrictions.String
			var parsed any
			if json.Unmarshal([]byte(restrictions.String), &parsed) == nil {
				entry["restrictions"] = parsed
			}
		}
		out.APIKeys = append(out.APIKeys, entry)
	}
	return rows.Err()
}

// prepareAPIKeyImport resolves the credential and access of every key in the
// backup. It runs before the restore transaction because it reads the current
// keys and the seal key through the shared connection pool.
func (r *Repo) prepareAPIKeyImport(entries []map[string]any) ([]importedAPIKey, *ImportSummary, error) {
	summary := &ImportSummary{APIKeysSkipped: []string{}}
	keys := make([]importedAPIKey, 0, len(entries))
	for _, entry := range entries {
		text := func(field string) string {
			value, _ := entry[field].(string)
			return strings.TrimSpace(value)
		}
		optional := func(field string) *string {
			if value, _ := entry[field].(string); value != "" {
				return &value
			}
			return nil
		}
		key := importedAPIKey{
			id: text("id"), display: text("key"), keyHash: text("keyHash"), createdAt: text("createdAt"),
			accountTypeID: text("accountTypeId"), userID: text("userId"),
			name: optional("name"), machineID: optional("machineId"), encryptedKey: optional("encryptedKey"),
			isActive: 1,
		}
		if key.id == "" || key.display == "" {
			continue
		}
		if active, ok := entry["isActive"].(bool); ok && !active {
			key.isActive = 0
		}
		if err := r.readImportedBudget(&key, entry); err != nil {
			return nil, nil, err
		}
		switch value := entry["restrictions"].(type) {
		case nil:
		case string:
			key.restrictions = &value
		default:
			raw, err := json.Marshal(value)
			if err != nil {
				return nil, nil, fmt.Errorf("read restrictions of api key %s: %w", key.id, err)
			}
			encoded := string(raw)
			key.restrictions = &encoded
		}

		switch {
		case key.keyHash != "":
			// A secret sealed by another installation cannot be opened here.
			if key.encryptedKey != nil {
				if secret, err := r.unsealAPIKey(key.id, key.keyHash, *key.encryptedKey); err != nil || HashUserSecret(secret) != key.keyHash {
					key.encryptedKey = nil
				}
			}
		case maskedAPIKey.MatchString(key.display):
			restored, err := r.adoptCurrentAPIKey(&key)
			if err != nil {
				return nil, nil, err
			}
			if !restored {
				label := key.display
				if key.name != nil {
					label = *key.name
				}
				summary.APIKeysSkipped = append(summary.APIKeysSkipped, label)
				continue
			}
		default:
			key.secret = key.display
			key.keyHash = HashUserSecret(key.secret)
			sealed, err := r.sealAPIKey(key.id, key.keyHash, key.secret)
			if err != nil {
				return nil, nil, fmt.Errorf("seal api key %s: %w", key.id, err)
			}
			key.encryptedKey = &sealed
			if key.accountTypeID == "" && key.userID == "" {
				// 9router backups predate account types; its keys were unrestricted.
				key.accountTypeID = "administrator"
			}
		}
		if key.accountTypeID == "" {
			if key.userID != "" {
				var userType sql.NullString
				err := r.db.QueryRow(`SELECT accountTypeId FROM users WHERE id = ?`, key.userID).Scan(&userType)
				if err != nil && err != sql.ErrNoRows {
					return nil, nil, fmt.Errorf("resolve owner of api key %s: %w", key.id, err)
				}
				if err == sql.ErrNoRows {
					key.userID = ""
				}
			}
			if key.userID == "" {
				key.accountTypeID = "user"
			}
		}
		keys = append(keys, key)
	}
	summary.APIKeysRestored = len(keys)
	return keys, summary, nil
}

// readImportedBudget takes the budget from the backup. Backups made before
// budgets existed keep the current one, and usage never goes down, so a restore
// cannot hand out tokens that were already used.
func (r *Repo) readImportedBudget(key *importedAPIKey, entry map[string]any) error {
	var budget, used int64
	err := r.db.QueryRow(`SELECT k.tokenBudget, COALESCE(c.totalTokens, 0) FROM apiKeys k LEFT JOIN apiKeyCounters c ON c.apiKeyId = k.id WHERE k.id = ?`, key.id).Scan(&budget, &used)
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("read current budget of api key %s: %w", key.id, err)
	}
	if value, ok := entry["tokenBudget"].(float64); ok {
		budget = max(0, int64(value))
	}
	if value, ok := entry["tokensUsed"].(float64); ok {
		used = max(used, int64(value))
	}
	key.tokenBudget, key.tokensUsed = budget, used
	return nil
}

// adoptCurrentAPIKey keeps the credential and access of a key that still exists
// in this database when the backup only holds its display prefix.
func (r *Repo) adoptCurrentAPIKey(key *importedAPIKey) (bool, error) {
	var keyHash, encryptedKey, accountTypeID, userID sql.NullString
	err := r.db.QueryRow(`SELECT keyHash, encryptedKey, accountTypeId, userId FROM apiKeys WHERE id = ? AND key = ?`, key.id, key.display).
		Scan(&keyHash, &encryptedKey, &accountTypeID, &userID)
	if err == sql.ErrNoRows || (err == nil && keyHash.String == "") {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read current api key %s: %w", key.id, err)
	}
	key.keyHash, key.accountTypeID, key.userID = keyHash.String, accountTypeID.String, userID.String
	if encryptedKey.String != "" {
		key.encryptedKey = &encryptedKey.String
	}
	return true, nil
}

func importAccountTypes(tx *sql.Tx, backup *DatabaseBackup, now string) error {
	for _, typ := range backup.AccountTypes {
		if typ == nil || strings.TrimSpace(typ.ID) == "" || strings.TrimSpace(typ.Name) == "" {
			continue
		}
		name := typ.Name
		var taken int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM accountTypes WHERE name = ? AND id <> ?`, name, typ.ID).Scan(&taken); err != nil {
			return fmt.Errorf("restore account type %s: %w", typ.ID, err)
		}
		if taken > 0 {
			name = fmt.Sprintf("%s (%s)", name, typ.ID)
		}
		quotaMode := typ.QuotaMode
		if quotaMode != "unlimited" {
			quotaMode = "custom"
		}
		createdAt := typ.CreatedAt
		if createdAt == "" {
			createdAt = now
		}
		if _, err := tx.Exec(`INSERT INTO accountTypes
			(id,name,description,isSystem,isActive,quotaMode,quotaTokens,requestsPerMinute,dailyTokenLimit,monthlyTokenLimit,allowRTK,allowCaveman,allowPonytail,createdAt,updatedAt)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET name=excluded.name, description=excluded.description, isActive=excluded.isActive,
			quotaMode=excluded.quotaMode, quotaTokens=excluded.quotaTokens, requestsPerMinute=excluded.requestsPerMinute,
			dailyTokenLimit=excluded.dailyTokenLimit, monthlyTokenLimit=excluded.monthlyTokenLimit,
			allowRTK=excluded.allowRTK, allowCaveman=excluded.allowCaveman, allowPonytail=excluded.allowPonytail, updatedAt=excluded.updatedAt`,
			typ.ID, name, typ.Description, typ.IsSystem, typ.IsActive, quotaMode, typ.QuotaTokens,
			typ.RequestsPerMinute, typ.DailyTokenLimit, typ.MonthlyTokenLimit,
			boolInt(typ.AllowRTK), boolInt(typ.AllowCaveman), boolInt(typ.AllowPonytail), createdAt, now); err != nil {
			return fmt.Errorf("restore account type %s: %w", typ.ID, err)
		}
		if _, err := tx.Exec(`DELETE FROM accountTypeModels WHERE accountTypeId = ?`, typ.ID); err != nil {
			return fmt.Errorf("restore models of account type %s: %w", typ.ID, err)
		}
		for _, alias := range backup.AccountTypeModels[typ.ID] {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO accountTypeModels (accountTypeId, alias, createdAt) VALUES (?, ?, ?)`, typ.ID, alias, now); err != nil {
				return fmt.Errorf("restore models of account type %s: %w", typ.ID, err)
			}
		}
	}
	return nil
}

func insertImportedAPIKeys(tx *sql.Tx, keys []importedAPIKey, now string) error {
	nullable := func(value string) any {
		if value == "" {
			return nil
		}
		return value
	}
	for _, key := range keys {
		display := key.display
		if key.secret != "" {
			masked, err := uniqueMaskedAPIKey(tx, key.id, key.secret)
			if err != nil {
				return fmt.Errorf("restore apiKey %s: %w", key.id, err)
			}
			display = masked
		}
		createdAt := key.createdAt
		if createdAt == "" {
			createdAt = now
		}
		if _, err := tx.Exec(`INSERT INTO apiKeys (id, key, keyHash, encryptedKey, name, machineId, restrictions, isActive, createdAt, accountTypeId, userId, tokenBudget)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, key.id, display, key.keyHash, key.encryptedKey, key.name, key.machineID,
			key.restrictions, key.isActive, createdAt, nullable(key.accountTypeID), nullable(key.userID), key.tokenBudget); err != nil {
			return fmt.Errorf("restore apiKey %s: %w", key.id, err)
		}
		if key.tokenBudget > 0 || key.tokensUsed > 0 {
			if err := ensureKeyCounter(tx, key.id, time.Now()); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE apiKeyCounters SET totalTokens = ? WHERE apiKeyId = ?`, key.tokensUsed, key.id); err != nil {
				return fmt.Errorf("restore usage of api key %s: %w", key.id, err)
			}
		}
	}
	return nil
}
