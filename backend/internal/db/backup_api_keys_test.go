package db

import (
	"encoding/json"
	"testing"

	"zyrouter/backend/internal/models"
)

// roundTripBackup sends a backup through JSON, as a downloaded file would be.
func roundTripBackup(t *testing.T, repo *Repo) *DatabaseBackup {
	t.Helper()
	backup, err := repo.ExportDB()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(backup)
	if err != nil {
		t.Fatal(err)
	}
	var out DatabaseBackup
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return &out
}

func keyType(t *testing.T, repo *Repo, secret string) string {
	t.Helper()
	key, err := repo.GetApiKeyByKey(secret)
	if err != nil {
		t.Fatal(err)
	}
	if key == nil {
		return "<no key>"
	}
	if key.AccountTypeID == nil {
		return ""
	}
	return *key.AccountTypeID
}

const backupTestSecret = "zy_ABCDEFGHIJKLMNOPQRSTUVWXYZ012345"

func TestBackupRestoresAPIKeysWithTheirAccountType(t *testing.T) {
	source, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(source)
	if err := repo.SetModelAliasRecord("fast-chat", "openai", "gpt-4.1", nil, []string{"chat"}, 1); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertAccountType(&models.AccountType{ID: "tim", Name: "Tim", IsActive: 1, QuotaMode: "custom", RequestsPerMinute: 7}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetAccountTypeModels("tim", []string{"fast-chat"}); err != nil {
		t.Fatal(err)
	}
	restrictions := `{"expiresAt":"2030-01-01T00:00:00Z"}`
	if _, err := repo.CreateApiKey("k1", backupTestSecret, "tim key", "machine", "tim", &restrictions); err != nil {
		t.Fatal(err)
	}
	backup := roundTripBackup(t, repo)

	other, cleanupOther := setupTestDB(t)
	defer cleanupOther()
	for name, target := range map[string]*Repo{"same database": repo, "new database": NewRepo(other)} {
		t.Run(name, func(t *testing.T) {
			summary, err := target.ImportDB(backup)
			if err != nil {
				t.Fatal(err)
			}
			if summary.APIKeysRestored != 1 || len(summary.APIKeysSkipped) != 0 {
				t.Fatalf("summary = %+v", summary)
			}
			if got := keyType(t, target, backupTestSecret); got != "tim" {
				t.Fatalf("original key type = %q, want tim", got)
			}
			if got := keyType(t, target, backupTestSecret[:12]); got != "<no key>" {
				t.Fatalf("displayed key prefix became a working key of type %q", got)
			}
			key, _ := target.GetApiKeyByKey(backupTestSecret)
			if key.Restrictions == nil || *key.Restrictions != restrictions {
				t.Fatalf("restrictions = %v", key.Restrictions)
			}
			typ, err := target.GetAccountType("tim")
			if err != nil || typ == nil || typ.RequestsPerMinute != 7 {
				t.Fatalf("account type = %+v err=%v", typ, err)
			}
			allowed, err := target.GetAccountTypeModels("tim")
			if err != nil || len(allowed) != 1 || allowed[0] != "fast-chat" {
				t.Fatalf("allowed models = %v err=%v", allowed, err)
			}
		})
	}
	if secret, _, err := repo.RevealApiKeySecret("k1"); err != nil || secret != backupTestSecret {
		t.Fatalf("key is no longer revealable on the same database: %v", err)
	}
}

// Backups made before key hashes were exported hold only a 12-character prefix.
func TestOldBackupNeverTurnsKeyPrefixIntoAKey(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)
	if _, err := repo.CreateApiKey("k1", backupTestSecret, "kept", "", "user", nil); err != nil {
		t.Fatal(err)
	}
	old := &DatabaseBackup{APIKeys: []map[string]any{
		{"id": "k1", "key": backupTestSecret[:12], "name": "kept", "isActive": true},
		{"id": "k2", "key": "zy_123456789", "name": "lost", "isActive": true},
		{"id": "k3", "key": "zy_123456789~1", "name": "lost too", "isActive": true},
	}}
	summary, err := repo.ImportDB(old)
	if err != nil {
		t.Fatal(err)
	}
	if got := keyType(t, repo, backupTestSecret); got != "user" {
		t.Fatalf("existing key type = %q, want user", got)
	}
	for _, prefix := range []string{backupTestSecret[:12], "zy_123456789", "zy_123456789~1"} {
		if got := keyType(t, repo, prefix); got != "<no key>" {
			t.Fatalf("prefix %q became a working key of type %q", prefix, got)
		}
	}
	if summary.APIKeysRestored != 1 || len(summary.APIKeysSkipped) != 2 {
		t.Fatalf("summary = %+v", summary)
	}
}

func TestBackupWithFullKeysHonoursAccountType(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)
	if _, err := repo.ImportDB(&DatabaseBackup{APIKeys: []map[string]any{
		{"id": "typed", "key": "sk-typed-0123456789abcdef", "accountTypeId": "user"},
		{"id": "9router", "key": "sk-plain-0123456789abcdef"},
		{"id": "untyped", "key": "zy_untyped00", "keyHash": HashUserSecret("zy_untyped00-full-secret")},
	}}); err != nil {
		t.Fatal(err)
	}
	for secret, want := range map[string]string{
		"sk-typed-0123456789abcdef": "user",
		"sk-plain-0123456789abcdef": "administrator", // 9router has no account types
		"zy_untyped00-full-secret":  "user",
	} {
		if got := keyType(t, repo, secret); got != want {
			t.Errorf("%s: type = %q, want %q", secret, got, want)
		}
	}
}
