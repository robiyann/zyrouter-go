package db

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newLimitsRepo(t *testing.T) *Repo {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	database, err := OpenDatabase(filepath.Join(dir, "data.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	repo := NewRepo(database)
	if _, err := database.Exec(`INSERT INTO modelAliases (id, alias, provider, upstreamModel, createdAt, updatedAt) VALUES ('a1', 'free-model', 'mock', 'm', 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetAccountTypeModels("bansos_creator", []string{"free-model"}); err != nil {
		t.Fatal(err)
	}
	return repo
}

func validBansos() BansosInput {
	return BansosInput{Title: "Akhir Tahun", PublicBaseURL: "https://linkweb.com/v1/", AccountTypeID: "bansos_creator", TokenBudget: 1000}
}

func TestKeyCounterAddsConcurrentlyAndRollsOverByDay(t *testing.T) {
	repo := newLimitsRepo(t)
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	if _, err := repo.CreateApiKey("k1", "zy_counter_key_000001", "k", "", "user", nil); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddKeyUsage("k1", 5, now); err != nil {
		t.Fatal(err)
	}
	if c, err := repo.GetKeyCounter("k1"); err != nil || c != nil {
		t.Fatalf("a key without a budget must not get a counter: %+v %v", c, err)
	}
	if _, err := repo.db.Exec(`INSERT INTO usageHistory (timestamp, promptTokens, completionTokens, meta) VALUES
		('2026-12-25T01:00:00Z', 30, 10, '{"apiKeyId":"k1"}'), ('2026-12-24T23:00:00Z', 500, 0, '{"apiKeyId":"k1"}')`); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetKeyBudget("k1", 1_000_000, now); err != nil {
		t.Fatal(err)
	}
	c, _ := repo.GetKeyCounter("k1")
	if c == nil || c.TotalTokens != 0 || c.DayTokens != 40 {
		t.Fatalf("new counter must carry over only today's usage: %+v", c)
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := repo.AddKeyUsage("k1", 10, now); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err := repo.AddKeyUsage("k1", 7, now.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	c, _ = repo.GetKeyCounter("k1")
	if c.TotalTokens != 327 || c.RequestCount != 33 || c.DayTokens != 7 || c.DayKey != "2026-12-26" {
		t.Fatalf("unexpected counter: %+v", c)
	}
}

func TestBansosLifecycle(t *testing.T) {
	repo := newLimitsRepo(t)
	now := time.Now()
	b, err := repo.CreateBansos(validBansos(), "zy_public_bansos_key_1", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.ID) != 10 || b.Status != BansosActive || b.PublicBaseURL != "https://linkweb.com" {
		t.Fatalf("unexpected bansos: %+v", b)
	}
	key, err := repo.GetApiKeyByKey("zy_public_bansos_key_1")
	if err != nil || key == nil || key.BansosID != b.ID || key.TokenBudget != 1000 || key.Paused || *key.AccountTypeID != "bansos_creator" {
		t.Fatalf("unexpected key: %+v %v", key, err)
	}
	if err := repo.AddKeyUsage(b.APIKeyID, 1200, now); err != nil {
		t.Fatal(err)
	}
	if b, _ = repo.GetBansos(b.ID, now); b.Status != BansosExhausted || b.TokensUsed != 1200 {
		t.Fatalf("expected exhausted: %+v", b)
	}
	in := b.BansosInput
	in.TokenBudget, in.ExpiresAt, in.IsPaused = 5000, now.Add(time.Hour).Format(time.RFC3339), true
	if b, err = repo.UpdateBansos(b.ID, in, now); err != nil || b.Status != BansosPaused || b.TokensUsed != 1200 {
		t.Fatalf("expected paused with usage kept: %+v %v", b, err)
	}
	if later, _ := repo.GetBansos(b.ID, now.Add(2*time.Hour)); later.Status != BansosExpired {
		t.Fatalf("expected expired: %+v", later)
	}
	if key, _ = repo.GetApiKeyByKey("zy_public_bansos_key_1"); !key.Paused {
		t.Fatal("pausing must reach the key")
	}
	if err := repo.DeleteBansos(b.ID); err != nil {
		t.Fatal(err)
	}
	if key, _ = repo.GetApiKeyByKey("zy_public_bansos_key_1"); key != nil {
		t.Fatal("deleting a bansos must delete its key")
	}
	if c, _ := repo.GetKeyCounter(b.APIKeyID); c != nil {
		t.Fatal("deleting a bansos must delete its counter")
	}
	if _, err := repo.GetBansos(b.ID, now); !errors.Is(err, ErrBansosNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestBansosRejectsUnsafeSettings(t *testing.T) {
	repo := newLimitsRepo(t)
	if _, err := repo.db.Exec(`UPDATE accountTypes SET isActive = 0 WHERE id = 'paid_user'`); err != nil {
		t.Fatal(err)
	}
	for want, change := range map[string]func(*BansosInput){
		"both cannot be unlimited": func(in *BansosInput) { in.TokenBudget = 0 },
		"administrator":            func(in *BansosInput) { in.AccountTypeID = "administrator" },
		"has no models":            func(in *BansosInput) { in.AccountTypeID = "user" },
		"inactive":                 func(in *BansosInput) { in.AccountTypeID = "paid_user" },
		"choose an account type":   func(in *BansosInput) { in.AccountTypeID = "nope" },
		"title is required":        func(in *BansosInput) { in.Title = "  " },
		"negative":                 func(in *BansosInput) { in.RequestsPerMinute = -1 },
		"base URL":                 func(in *BansosInput) { in.PublicBaseURL = "javascript:alert(1)" },
		"in the future":            func(in *BansosInput) { in.ExpiresAt = "2020-01-01T00:00:00Z" },
		"valid date":               func(in *BansosInput) { in.ExpiresAt = "besok" },
	} {
		in := validBansos()
		change(&in)
		if _, err := repo.CreateBansos(in, "zy_rejected_key_00001", time.Now()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want error containing %q, got %v", want, err)
		}
	}
	var keys int
	if repo.db.QueryRow(`SELECT COUNT(*) FROM apiKeys`).Scan(&keys); keys != 0 {
		t.Fatalf("rejected input left %d keys behind", keys)
	}
}
