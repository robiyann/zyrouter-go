package db

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"zyrouter/backend/internal/models"
)

func HashUserSecret(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func (r *Repo) ListAccountTypes(activeOnly bool) ([]*models.AccountType, error) {
	query := `SELECT id, name, COALESCE(description,''), isSystem, isActive, quotaMode,
		COALESCE(quotaTokens,0), COALESCE(requestsPerMinute,0), COALESCE(dailyTokenLimit,0),
		COALESCE(monthlyTokenLimit,0), COALESCE(allowRTK,0), COALESCE(allowCaveman,0),
		COALESCE(allowPonytail,0), createdAt, updatedAt FROM accountTypes`
	if activeOnly {
		query += ` WHERE isActive = 1`
	}
	query += ` ORDER BY isSystem DESC, name`
	rows, err := r.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []*models.AccountType
	for rows.Next() {
		var item models.AccountType
		var rtk, caveman, ponytail int
		if err := rows.Scan(&item.ID, &item.Name, &item.Description, &item.IsSystem, &item.IsActive,
			&item.QuotaMode, &item.QuotaTokens, &item.RequestsPerMinute, &item.DailyTokenLimit,
			&item.MonthlyTokenLimit, &rtk, &caveman, &ponytail, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		item.AllowRTK, item.AllowCaveman, item.AllowPonytail = rtk == 1, caveman == 1, ponytail == 1
		result = append(result, &item)
	}
	return result, rows.Err()
}

func (r *Repo) GetAccountType(id string) (*models.AccountType, error) {
	items, err := r.ListAccountTypes(false)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return nil, nil
}

func (r *Repo) UpsertAccountType(item *models.AccountType) error {
	if item == nil || strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.Name) == "" {
		return fmt.Errorf("account type id and name are required")
	}
	if item.QuotaMode != "unlimited" && item.QuotaMode != "custom" {
		return fmt.Errorf("quotaMode must be unlimited or custom")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := r.db.Exec(`INSERT INTO accountTypes
		(id,name,description,isSystem,isActive,quotaMode,quotaTokens,requestsPerMinute,dailyTokenLimit,monthlyTokenLimit,allowRTK,allowCaveman,allowPonytail,createdAt,updatedAt)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, description=excluded.description, isActive=excluded.isActive,
		quotaMode=excluded.quotaMode, quotaTokens=excluded.quotaTokens, requestsPerMinute=excluded.requestsPerMinute,
		dailyTokenLimit=excluded.dailyTokenLimit, monthlyTokenLimit=excluded.monthlyTokenLimit,
		allowRTK=excluded.allowRTK, allowCaveman=excluded.allowCaveman, allowPonytail=excluded.allowPonytail, updatedAt=excluded.updatedAt`,
		item.ID, item.Name, item.Description, item.IsSystem, item.IsActive, item.QuotaMode, item.QuotaTokens,
		item.RequestsPerMinute, item.DailyTokenLimit, item.MonthlyTokenLimit, boolInt(item.AllowRTK), boolInt(item.AllowCaveman), boolInt(item.AllowPonytail), now, now)
	return err
}

func (r *Repo) DeleteAccountType(id string) error {
	var system int
	if err := r.db.QueryRow(`SELECT isSystem FROM accountTypes WHERE id = ?`, id).Scan(&system); err != nil {
		return err
	}
	if system == 1 {
		return fmt.Errorf("system account type cannot be deleted")
	}
	var title string
	err := r.db.QueryRow(`SELECT b.title FROM bansos b JOIN apiKeys k ON k.id = b.apiKeyId WHERE k.accountTypeId = ? LIMIT 1`, id).Scan(&title)
	if err == nil {
		return fmt.Errorf("account type is used by the bansos %q", title)
	}
	if err != sql.ErrNoRows {
		return err
	}
	_, err = r.db.Exec(`DELETE FROM accountTypes WHERE id = ?`, id)
	return err
}

func (r *Repo) SetAccountTypeModels(accountTypeID string, aliases []string) error {
	typ, err := r.GetAccountType(accountTypeID)
	if err != nil {
		return err
	}
	if typ == nil {
		return fmt.Errorf("account type %q not found", accountTypeID)
	}
	cleanAliases := make([]string, 0, len(aliases))
	seen := make(map[string]bool)
	for _, alias := range aliases {
		alias = strings.TrimSpace(alias)
		if alias == "" || seen[strings.ToLower(alias)] {
			continue
		}
		if strings.Contains(alias, "/") {
			return fmt.Errorf("account models must use published bare aliases")
		}
		if target, err := r.GetModelAlias(alias); err != nil || strings.TrimSpace(target) == "" {
			if err != nil {
				return err
			}
			return fmt.Errorf("model alias %q is not published", alias)
		}
		seen[strings.ToLower(alias)] = true
		cleanAliases = append(cleanAliases, alias)
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM accountTypeModels WHERE accountTypeId = ?`, accountTypeID); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, alias := range cleanAliases {
		if _, err := tx.Exec(`INSERT INTO accountTypeModels (accountTypeId, alias, createdAt) VALUES (?, ?, ?)`, accountTypeID, alias, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repo) GetAccountTypeModels(accountTypeID string) ([]string, error) {
	rows, err := r.db.Query(`SELECT alias FROM accountTypeModels WHERE accountTypeId = ? ORDER BY alias`, accountTypeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	aliases := make([]string, 0)
	for rows.Next() {
		var alias string
		if err := rows.Scan(&alias); err != nil {
			return nil, err
		}
		aliases = append(aliases, alias)
	}
	return aliases, rows.Err()
}

func (r *Repo) IsAliasAllowedForAccountType(accountTypeID, alias string) (bool, error) {
	typ, err := r.GetAccountType(accountTypeID)
	if err != nil || typ == nil || typ.IsActive != 1 {
		return false, err
	}
	if typ.ID == "administrator" {
		return true, nil
	}
	var count int
	err = r.db.QueryRow(`SELECT COUNT(*) FROM accountTypeModels WHERE accountTypeId = ? AND lower(alias) = lower(?)`, accountTypeID, alias).Scan(&count)
	return count > 0, err
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func keyPrefix(key string) string { return key[:minInt(12, len(key))] }
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ResolveKeyAccountType returns the effective account type of an API key.
// A type stored on the key wins; otherwise the owning user's type is used.
// An empty result means the type is unknown and callers MUST fail closed.
func (r *Repo) ResolveKeyAccountType(keyID, direct string) (string, error) {
	if t := strings.TrimSpace(direct); t != "" {
		return t, nil
	}
	if strings.TrimSpace(keyID) == "" {
		return "", nil
	}
	var typ sql.NullString
	err := r.db.QueryRow(`SELECT u.accountTypeId FROM apiKeys k JOIN users u ON k.userId = u.id WHERE k.id = ? LIMIT 1`, keyID).Scan(&typ)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(typ.String), nil
}
