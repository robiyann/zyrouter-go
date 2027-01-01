package bansos

import (
	"path/filepath"
	"testing"
	"time"

	"zyrouter/backend/internal/db"
)

func TestSuccessCoversTheLast100RequestsAndSurvivesARestart(t *testing.T) {
	database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	repo := db.NewRepo(database)
	if err := repo.SetModelAlias("m", "openai/gpt-4o"); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetAccountTypeModels("bansos_creator", []string{"m"}); err != nil {
		t.Fatal(err)
	}
	b, err := repo.CreateBansos(db.BansosInput{Title: "t", PublicBaseURL: "https://api.example.com", AccountTypeID: "bansos_creator", TokenBudget: 1000}, "zy_recent-test-key-0123456789", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := NewStats(repo)
	send := func(n int, ok int64) {
		for range n {
			s.add(b.ID, "m", "", db.BansosStat{Requests: 1, OK: ok}, time.Now())
		}
	}
	check := func(wantOK, want int) {
		t.Helper()
		if ok, n := s.Recent(b.ID); ok != wantOK || n != want {
			t.Fatalf("%d of %d, want %d of %d", ok, n, wantOK, want)
		}
	}
	send(50, 0)
	check(0, 50)
	send(70, 1)
	check(70, 100)
	s.add(b.ID, "m", "", db.BansosStat{}, time.Now()) // a visitor who hung up
	check(70, 100)
	s.Flush()
	s = NewStats(repo)
	check(70, 100)
	send(30, 1)
	check(100, 100)
	if err := repo.DeleteBansos(b.ID); err != nil {
		t.Fatal(err)
	}
	s.Flush()
	if left, _ := repo.BansosRecent(); len(left) != 0 {
		t.Fatalf("results of a deleted bansos stay: %v", left)
	}
}
