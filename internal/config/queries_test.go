package config

import (
	"errors"
	"strings"
	"testing"
)

func TestSavedQuerySaveListAndRoundTrip(t *testing.T) {
	path := configPath(t)
	cfg := Default()

	if err := cfg.AddSavedQuery(SavedQueryKindBasic, " 最近告警 ", "  SELECT * FROM logs_a WHERE event_level = 'Warn'  "); err != nil {
		t.Fatalf("AddSavedQuery: %v", err)
	}
	if err := cfg.AddSavedQuery(SavedQueryKindBasic, "Top objects", "SELECT object, COUNT(*) FROM logs_a GROUP BY object"); err != nil {
		t.Fatalf("AddSavedQuery: %v", err)
	}

	list := cfg.SavedQueryList()
	if len(list) != 2 {
		t.Fatalf("List = %+v, want 2", list)
	}
	if list[0].Name != "Top objects" || list[1].Name != "最近告警" {
		t.Errorf("sort order/names mismatch: %+v", list)
	}
	if list[1].SQL != "SELECT * FROM logs_a WHERE event_level = 'Warn'" {
		t.Errorf("SQL was not trimmed: %q", list[1].SQL)
	}

	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, _, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got.SavedQueries) != 2 || got.SavedQueries[1].Name != "最近告警" {
		t.Errorf("data mismatch after reopening: %+v", got.SavedQueries)
	}
}

func TestSavedQueryRemove(t *testing.T) {
	cfg := Default()
	if err := cfg.AddSavedQuery(SavedQueryKindBasic, "Recent", "SELECT 1"); err != nil {
		t.Fatalf("AddSavedQuery: %v", err)
	}
	if err := cfg.AddSavedQuery(SavedQueryKindBasic, "All rows", "SELECT 2"); err != nil {
		t.Fatalf("AddSavedQuery: %v", err)
	}
	if err := cfg.RemoveSavedQuery(SavedQueryKindBasic, " recent "); err != nil {
		t.Fatalf("RemoveSavedQuery: %v", err)
	}
	list := cfg.SavedQueryList()
	if len(list) != 1 || list[0].Name != "All rows" {
		t.Errorf("after removal list = %+v, want only All rows", list)
	}
	if err := cfg.RemoveSavedQuery(SavedQueryKindBasic, "missing"); !errors.Is(err, ErrQueryNotFound) {
		t.Errorf("missing name should return ErrQueryNotFound, got %v", err)
	}
}

func TestSavedQueryRejectsDuplicateName(t *testing.T) {
	cfg := Default()
	if err := cfg.AddSavedQuery(SavedQueryKindBasic, "Recent", "SELECT 1"); err != nil {
		t.Fatalf("AddSavedQuery: %v", err)
	}
	// Names are unique and case-insensitive; saving a duplicate does not overwrite the original SQL.
	err := cfg.AddSavedQuery(SavedQueryKindBasic, "recent", "SELECT 2")
	if !errors.Is(err, ErrQueryExists) {
		t.Fatalf("a duplicate name should return ErrQueryExists, got %v", err)
	}
	list := cfg.SavedQueryList()
	if len(list) != 1 || list[0].SQL != "SELECT 1" {
		t.Errorf("saving a duplicate should not overwrite: %+v", list)
	}
}

func TestSavedQueryValidatesInput(t *testing.T) {
	cfg := Default()
	cases := []struct {
		name, stmt string
		want       error
	}{
		{"   ", "SELECT 1", ErrQueryNameEmpty},
		{strings.Repeat("名", MaxQueryNameLen+1), "SELECT 1", ErrQueryNameTooLong},
		{"ok", "   ", ErrQuerySQLEmpty},
	}
	for _, tc := range cases {
		if err := cfg.AddSavedQuery(SavedQueryKindBasic, tc.name, tc.stmt); !errors.Is(err, tc.want) {
			t.Errorf("AddSavedQuery(%q) = %v, want %v", tc.name, err, tc.want)
		}
	}

	// A name at the maximum allowed length can be saved.
	if err := cfg.AddSavedQuery(SavedQueryKindBasic, strings.Repeat("名", MaxQueryNameLen), "SELECT 1"); err != nil {
		t.Errorf("a maximum-length name should be saveable: %v", err)
	}
}

func TestNormalizeSavedQueriesDropsInvalidAndDuplicates(t *testing.T) {
	list := []SavedQuery{
		{Name: " ok ", SQL: " SELECT 1 "},
		{Name: "OK", SQL: "SELECT 2"},
		{Name: "", SQL: "SELECT 3"},
		{Name: "bad", SQL: "  "},
	}
	got, warnings, changed := NormalizeSavedQueries(list)
	if !changed {
		t.Fatalf("should be marked as changed")
	}
	if len(warnings) != 3 {
		t.Errorf("warning count = %d, want 3: %v", len(warnings), warnings)
	}
	if len(got) != 1 || got[0].Name != "ok" || got[0].SQL != "SELECT 1" {
		t.Errorf("normalized result mismatch: %+v", got)
	}

	clean := []SavedQuery{{Name: "a", SQL: "SELECT 1", Kind: SavedQueryKindBasic}}
	_, warnings, changed = NormalizeSavedQueries(clean)
	if changed || len(warnings) != 0 {
		t.Errorf("a clean list should not change: changed=%v warnings=%v", changed, warnings)
	}
}

func TestSavedQueryKindsHaveIndependentNamespaces(t *testing.T) {
	cfg := Default()
	if err := cfg.AddSavedQuery(SavedQueryKindBasic, "Recent", "SELECT 1"); err != nil {
		t.Fatalf("Add basic: %v", err)
	}
	if err := cfg.AddSavedQuery(SavedQueryKindAdvanced, "recent", "SELECT 2"); err != nil {
		t.Fatalf("same name in the other kind should be allowed: %v", err)
	}
	if err := cfg.AddSavedQuery(SavedQueryKindAdvanced, "RECENT", "SELECT 3"); !errors.Is(err, ErrQueryExists) {
		t.Fatalf("duplicate within the same kind should be rejected, got %v", err)
	}
	list := cfg.SavedQueryList()
	if len(list) != 2 {
		t.Fatalf("list = %+v, want 2", list)
	}
	if list[0].Kind != SavedQueryKindBasic || list[1].Kind != SavedQueryKindAdvanced {
		t.Errorf("sort should list basic before advanced: %+v", list)
	}
	if err := cfg.RemoveSavedQuery(SavedQueryKindAdvanced, "recent"); err != nil {
		t.Fatalf("remove advanced: %v", err)
	}
	if _, ok := cfg.FindSavedQuery(SavedQueryKindBasic, "Recent"); !ok {
		t.Errorf("removing the advanced query must keep the basic one")
	}
}

func TestNormalizeSavedQueriesMigratesKindPerItem(t *testing.T) {
	list := []SavedQuery{
		{Name: "legacy", SQL: "SELECT 1"},
		{Name: "adv", SQL: "SELECT 2", Kind: SavedQueryKindAdvanced},
		{Name: "basic", SQL: "SELECT 3", Kind: SavedQueryKindBasic},
		{Name: "bogus", SQL: "SELECT 4", Kind: "weird"},
		{Name: "legacy", SQL: "SELECT 5", Kind: SavedQueryKindAdvanced},
		{Name: "LEGACY", SQL: "SELECT 6", Kind: SavedQueryKindBasic},
	}
	got, warnings, changed := NormalizeSavedQueries(list)
	if !changed {
		t.Fatalf("legacy/invalid kinds should mark the list changed")
	}
	if len(warnings) != 2 {
		t.Errorf("warnings = %v, want invalid-kind and duplicate warnings", warnings)
	}
	if len(got) != 5 {
		t.Fatalf("normalized = %+v, want 5 entries", got)
	}
	// Legacy entries migrate to basic; same-name entries across kinds both remain;
	// duplicate within basic is dropped.
	want := []SavedQuery{
		{Name: "basic", SQL: "SELECT 3", Kind: SavedQueryKindBasic},
		{Name: "bogus", SQL: "SELECT 4", Kind: SavedQueryKindBasic},
		{Name: "legacy", SQL: "SELECT 1", Kind: SavedQueryKindBasic},
		{Name: "adv", SQL: "SELECT 2", Kind: SavedQueryKindAdvanced},
		{Name: "legacy", SQL: "SELECT 5", Kind: SavedQueryKindAdvanced},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}
