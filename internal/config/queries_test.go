package config

import (
	"errors"
	"strings"
	"testing"
)

func TestSavedQuerySaveListAndRoundTrip(t *testing.T) {
	path := configPath(t)
	cfg := Default()

	if err := cfg.AddSavedQuery(" 最近告警 ", "  SELECT * FROM logs_a WHERE event_level = 'Warn'  "); err != nil {
		t.Fatalf("AddSavedQuery: %v", err)
	}
	if err := cfg.AddSavedQuery("Top objects", "SELECT object, COUNT(*) FROM logs_a GROUP BY object"); err != nil {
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
	if err := cfg.AddSavedQuery("Recent", "SELECT 1"); err != nil {
		t.Fatalf("AddSavedQuery: %v", err)
	}
	if err := cfg.AddSavedQuery("All rows", "SELECT 2"); err != nil {
		t.Fatalf("AddSavedQuery: %v", err)
	}
	if err := cfg.RemoveSavedQuery(" recent "); err != nil {
		t.Fatalf("RemoveSavedQuery: %v", err)
	}
	list := cfg.SavedQueryList()
	if len(list) != 1 || list[0].Name != "All rows" {
		t.Errorf("after removal list = %+v, want only All rows", list)
	}
	if err := cfg.RemoveSavedQuery("missing"); !errors.Is(err, ErrQueryNotFound) {
		t.Errorf("missing name should return ErrQueryNotFound, got %v", err)
	}
}

func TestSavedQueryRejectsDuplicateName(t *testing.T) {
	cfg := Default()
	if err := cfg.AddSavedQuery("Recent", "SELECT 1"); err != nil {
		t.Fatalf("AddSavedQuery: %v", err)
	}
	// Names are unique and case-insensitive; saving a duplicate does not overwrite the original SQL.
	err := cfg.AddSavedQuery("recent", "SELECT 2")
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
		if err := cfg.AddSavedQuery(tc.name, tc.stmt); !errors.Is(err, tc.want) {
			t.Errorf("AddSavedQuery(%q) = %v, want %v", tc.name, err, tc.want)
		}
	}

	// A name at the maximum allowed length can be saved.
	if err := cfg.AddSavedQuery(strings.Repeat("名", MaxQueryNameLen), "SELECT 1"); err != nil {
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

	clean := []SavedQuery{{Name: "a", SQL: "SELECT 1"}}
	_, warnings, changed = NormalizeSavedQueries(clean)
	if changed || len(warnings) != 0 {
		t.Errorf("a clean list should not change: changed=%v warnings=%v", changed, warnings)
	}
}
