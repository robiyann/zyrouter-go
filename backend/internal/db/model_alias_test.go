package db

import "testing"

func TestModelAliasRegistryStoresOnePublicMapping(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)
	connectionID := "conn-google-1"
	if err := repo.SetModelAliasRecord("fast-gemini", "google", "gemini-2.5-pro", &connectionID, []string{"chat", "vision"}, 1); err != nil {
		t.Fatal(err)
	}

	target, err := repo.GetModelAlias("fast-gemini")
	if err != nil || target != "google/gemini-2.5-pro" {
		t.Fatalf("unexpected alias target: %q err=%v", target, err)
	}
	records, err := repo.GetModelAliasRecords()
	if err != nil || len(records) != 1 || records[0].ConnectionID == nil || *records[0].ConnectionID != connectionID || len(records[0].Capabilities) != 2 {
		t.Fatalf("unexpected alias records: %+v err=%v", records, err)
	}

	if err := repo.SetModelAliasRecord("fast-gemini", "google", "gemini-2.5-pro", nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	target, err = repo.GetModelAlias("fast-gemini")
	if err != nil || target != "" {
		t.Fatalf("disabled alias is still active: %q err=%v", target, err)
	}
	aliases, err := repo.GetModelAliases()
	if err != nil || len(aliases) != 0 {
		t.Fatalf("disabled alias leaked into public map: %+v err=%v", aliases, err)
	}
	if err := repo.SetModelAlias("bad/alias", "google/model"); err == nil {
		t.Fatal("provider-prefixed public alias was accepted")
	}
}

func TestBulkDeleteAndProviderInventory(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)

	for _, name := range []string{"a1", "a2", "a3"} {
		if err := repo.SetModelAliasRecord(name, "antigravity", "gemini-3-flash", nil, nil, 1); err != nil {
			t.Fatal(err)
		}
	}
	counts, total, err := repo.GetModelAliasProviderCounts()
	if err != nil || total != 3 || counts["antigravity"] != 3 {
		t.Fatalf("unexpected counts: counts=%v total=%d err=%v", counts, total, err)
	}
	deleted, err := repo.BulkDeleteModelAliases([]string{"a1", "a2"})
	if err != nil || deleted != 2 {
		t.Fatalf("expected 2 deleted, got %d err=%v", deleted, err)
	}
	if _, rem, err := repo.GetModelAliasProviderCounts(); err != nil || rem != 1 {
		t.Fatalf("expected 1 remaining, got %d err=%v", rem, err)
	}
	if deletedAll, err := repo.DeleteAllModelAliases(); err != nil || deletedAll != 1 {
		t.Fatalf("expected 1 deletedAll, got %d err=%v", deletedAll, err)
	}

	if err := repo.SetProviderFetchedInventory("antigravity", []string{"m1", "m2"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteProviderFetchedInventoryModel("antigravity", "m1"); err != nil {
		t.Fatal(err)
	}
	saved, ok, err := repo.GetProviderFetchedInventory("antigravity")
	if err != nil || !ok || len(saved) != 1 || saved[0] != "m2" {
		t.Fatalf("unexpected inventory: saved=%v ok=%v err=%v", saved, ok, err)
	}
}
