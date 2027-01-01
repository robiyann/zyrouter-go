package db

import (
	"encoding/json"
	"fmt"
	"strings"
)

// CustomModelEntry represents a custom model registered for a specific provider.
type CustomModelEntry struct {
	ProviderAlias string `json:"providerAlias"`
	ID            string `json:"id"`
	Type          string `json:"type"`
	Name          string `json:"name"`
}

// GetCustomModels retrieves all custom model entries from the kv table.
func (r *Repo) GetCustomModels() ([]CustomModelEntry, error) {
	rows, err := r.db.Query("SELECT value FROM kv WHERE scope = 'customModels'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []CustomModelEntry
	for rows.Next() {
		var rawVal string
		if err := rows.Scan(&rawVal); err == nil {
			var entry CustomModelEntry
			if json.Unmarshal([]byte(rawVal), &entry) == nil && entry.ID != "" {
				list = append(list, entry)
			}
		}
	}
	return list, nil
}

// GetCustomModelsByProvider returns all custom model IDs for a provider.
func (r *Repo) GetCustomModelsByProvider(provider string) ([]string, error) {
	all, err := r.GetCustomModels()
	if err != nil {
		return nil, err
	}
	var res []string
	pLower := strings.ToLower(provider)
	for _, m := range all {
		if strings.ToLower(m.ProviderAlias) == pLower {
			res = append(res, m.ID)
		}
	}
	return res, nil
}

// AddCustomModel saves a custom model under scope 'customModels'.
func (r *Repo) AddCustomModel(provider, modelID, modelType, name string) error {
	if modelType == "" {
		modelType = "llm"
	}
	if name == "" {
		name = modelID
	}
	k := fmt.Sprintf("%s|%s|%s", provider, modelID, modelType)
	entry := CustomModelEntry{
		ProviderAlias: provider,
		ID:            modelID,
		Type:          modelType,
		Name:          name,
	}
	valBytes, _ := json.Marshal(entry)
	_, err := r.db.Exec(
		`INSERT INTO kv (scope, key, value) VALUES ('customModels', ?, ?)
		 ON CONFLICT(scope, key) DO UPDATE SET value = excluded.value`,
		k, string(valBytes),
	)
	return err
}

func (r *Repo) CustomModelExists(provider, modelID, modelType string) (bool, error) {
	if modelType == "" {
		modelType = "llm"
	}
	var count int
	err := r.db.QueryRow(`SELECT COUNT(*) FROM kv WHERE scope='customModels' AND lower(key)=lower(?)`, fmt.Sprintf("%s|%s|%s", provider, modelID, modelType)).Scan(&count)
	return count > 0, err
}

// DeleteCustomModel removes a custom model from scope 'customModels'.
func (r *Repo) DeleteCustomModel(provider, modelID, modelType string) error {
	if modelType == "" {
		modelType = "llm"
	}
	k := fmt.Sprintf("%s|%s|%s", provider, modelID, modelType)
	_, err := r.db.Exec("DELETE FROM kv WHERE scope = 'customModels' AND lower(key) = lower(?)", k)
	return err
}

// GetKVScope returns every key and value stored under a scope.
func (r *Repo) GetKVScope(scope string) (map[string]string, error) {
	rows, err := r.db.Query("SELECT key, value FROM kv WHERE scope = ?", scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		out[key] = value
	}
	return out, rows.Err()
}

// SetKV stores one value under a scope, replacing the previous one.
func (r *Repo) SetKV(scope, key, value string) error {
	_, err := r.db.Exec(`INSERT INTO kv (scope, key, value) VALUES (?, ?, ?)
		ON CONFLICT(scope, key) DO UPDATE SET value = excluded.value`, scope, key, value)
	return err
}

func (r *Repo) DeleteKV(scope, key string) error {
	_, err := r.db.Exec(`DELETE FROM kv WHERE scope = ? AND key = ?`, scope, key)
	return err
}

// GetProviderFetchedInventory returns persisted upstream model IDs for a provider.
func (r *Repo) GetProviderFetchedInventory(provider string) ([]string, bool, error) {
	key := strings.ToLower(strings.TrimSpace(provider))
	if key == "" {
		return nil, false, nil
	}
	var rawVal string
	err := r.db.QueryRow("SELECT value FROM kv WHERE scope = 'providerInventory' AND key = ?", key).Scan(&rawVal)
	if err != nil {
		return nil, false, nil
	}
	var modelsList []string
	if err := json.Unmarshal([]byte(rawVal), &modelsList); err != nil {
		return nil, false, err
	}
	return modelsList, true, nil
}

// SetProviderFetchedInventory stores fetched upstream model IDs for a provider in kv.
func (r *Repo) SetProviderFetchedInventory(provider string, modelsList []string) error {
	key := strings.ToLower(strings.TrimSpace(provider))
	if key == "" {
		return fmt.Errorf("provider is required")
	}
	if modelsList == nil {
		modelsList = []string{}
	}
	valBytes, err := json.Marshal(modelsList)
	if err != nil {
		return err
	}
	_, err = r.db.Exec(
		`INSERT INTO kv (scope, key, value) VALUES ('providerInventory', ?, ?)
		 ON CONFLICT(scope, key) DO UPDATE SET value = excluded.value`,
		key, string(valBytes),
	)
	return err
}

// DeleteProviderFetchedInventoryModel removes a single model ID from persisted upstream inventory.
func (r *Repo) DeleteProviderFetchedInventoryModel(provider, modelID string) error {
	return r.DeleteProviderFetchedInventoryModels(provider, []string{modelID})
}

// DeleteProviderFetchedInventoryModels removes model IDs from persisted
// upstream inventory with one write.
func (r *Repo) DeleteProviderFetchedInventoryModels(provider string, modelIDs []string) error {
	existing, ok, err := r.GetProviderFetchedInventory(provider)
	if err != nil || !ok {
		return err
	}
	targets := make(map[string]bool, len(modelIDs))
	for _, id := range modelIDs {
		targets[strings.TrimSpace(id)] = true
	}
	filtered := make([]string, 0, len(existing))
	changed := false
	for _, m := range existing {
		if targets[m] {
			changed = true
			continue
		}
		filtered = append(filtered, m)
	}
	if !changed {
		return nil
	}
	return r.SetProviderFetchedInventory(provider, filtered)
}
