package config

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestSQLSessionNormalize(t *testing.T) {
	draft := "SELECT *\nFROM \"t\"\nWHERE a = 1\n"
	s := SQLSession{
		Mode: " ADVANCED ",
		Basic: SQLSessionBasic{
			File:       "  ",
			Table:      " logs_a ",
			SelectAll:  false,
			Fields:     []string{" id ", "", "source", "id"},
			FieldOrder: []string{" source ", "id", "source"},
			Where:      " id > 1 ",
			OrderBy:    " id DESC ",
			Limit:      6000,
		},
		Advance: SQLSessionAdvance{Draft: draft},
	}
	warnings := s.Normalize()
	if s.Mode != SQLSessionModeAdvanced {
		t.Errorf("mode = %q, want advanced", s.Mode)
	}
	if s.Basic.File != "" || s.Basic.Table != "logs_a" || s.Basic.Where != "id > 1" || s.Basic.OrderBy != "id DESC" {
		t.Errorf("basic strings not trimmed: %+v", s.Basic)
	}
	if len(s.Basic.Fields) != 2 || s.Basic.Fields[0] != "id" || s.Basic.Fields[1] != "source" {
		t.Errorf("fields = %v, want [id source]", s.Basic.Fields)
	}
	if len(s.Basic.FieldOrder) != 2 || s.Basic.FieldOrder[0] != "source" || s.Basic.FieldOrder[1] != "id" {
		t.Errorf("field order = %v, want [source id]", s.Basic.FieldOrder)
	}
	if s.Basic.Limit != 0 {
		t.Errorf("invalid limit = %d, want fallback 0", s.Basic.Limit)
	}
	if s.Advance.Draft != draft {
		t.Errorf("draft was altered: %q", s.Advance.Draft)
	}
	if len(warnings) == 0 {
		t.Errorf("invalid limit should produce a warning")
	}

	selectAll := SQLSession{Mode: "bad", Basic: SQLSessionBasic{SelectAll: true, Fields: []string{"id"}}}
	warnings = selectAll.Normalize()
	if selectAll.Mode != SQLSessionModeBasic {
		t.Errorf("invalid mode = %q, want basic fallback", selectAll.Mode)
	}
	if selectAll.Basic.Fields != nil {
		t.Errorf("select-all should clear explicit fields: %v", selectAll.Basic.Fields)
	}
	if len(warnings) == 0 {
		t.Errorf("invalid mode should produce a warning")
	}

	inferred := SQLSession{Basic: SQLSessionBasic{Table: "t"}}
	if warns := inferred.Normalize(); inferred.Mode != SQLSessionModeBasic || len(warns) != 0 {
		t.Errorf("mode inference = %q warnings=%v, want basic/no warnings", inferred.Mode, warns)
	}
	empty := SQLSession{}
	if warns := empty.Normalize(); empty.Mode != "" || len(warns) != 0 {
		t.Errorf("empty session = %q warnings=%v, want empty mode/no warnings", empty.Mode, warns)
	}
}

func TestSQLSessionCloneIndependent(t *testing.T) {
	orig := &SQLSession{
		Mode: SQLSessionModeBasic,
		Basic: SQLSessionBasic{
			Fields:     []string{"id"},
			FieldOrder: []string{"id", "source"},
		},
		Advance: SQLSessionAdvance{Draft: "SELECT 1"},
	}
	cfg := Default()
	cfg.SQLSession = orig
	clone := cfg.Clone()
	if clone.SQLSession == orig {
		t.Fatalf("Clone should copy the SQLSession pointer")
	}
	clone.SQLSession.Mode = SQLSessionModeAdvanced
	clone.SQLSession.Basic.Fields[0] = "changed"
	clone.SQLSession.Basic.FieldOrder[0] = "changed"
	clone.SQLSession.Advance.Draft = "SELECT 2"
	if orig.Mode != SQLSessionModeBasic || orig.Basic.Fields[0] != "id" ||
		orig.Basic.FieldOrder[0] != "id" || orig.Advance.Draft != "SELECT 1" {
		t.Errorf("mutating the clone changed the original: %+v", orig)
	}
}

func TestSQLSessionConfigRoundTrip(t *testing.T) {
	path := configPath(t)
	cfg := Default()
	cfg.SQLSession = &SQLSession{
		Mode: SQLSessionModeAdvanced,
		Basic: SQLSessionBasic{
			File:       "logs_20261105_100000.db",
			Table:      "protocol_csv_ascii",
			SelectAll:  false,
			Fields:     []string{"id", "source"},
			FieldOrder: []string{"source", "id"},
			Where:      "id > 5",
			OrderBy:    "id DESC",
			Limit:      200,
		},
		Advance: SQLSessionAdvance{Draft: "SELECT *\nFROM t"},
	}
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, _, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.SQLSession == nil {
		t.Fatalf("sql_session missing after round trip")
	}
	s := got.SQLSession
	if s.Mode != SQLSessionModeAdvanced || s.Basic.File != cfg.SQLSession.Basic.File ||
		s.Basic.Table != cfg.SQLSession.Basic.Table || s.Basic.SelectAll ||
		len(s.Basic.Fields) != 2 || s.Basic.Fields[1] != "source" ||
		len(s.Basic.FieldOrder) != 2 || s.Basic.FieldOrder[0] != "source" ||
		s.Basic.Where != "id > 5" || s.Basic.OrderBy != "id DESC" || s.Basic.Limit != 200 ||
		s.Advance.Draft != cfg.SQLSession.Advance.Draft {
		t.Errorf("sql_session round trip mismatch: %+v", s)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"sql_session"`) {
		t.Errorf("config.json should contain sql_session")
	}
	sessionJSON, err := json.Marshal(got.SQLSession)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{`"result"`, `"results"`, `"tabs"`, `"rows"`, `"columns"`} {
		if strings.Contains(string(sessionJSON), forbidden) {
			t.Errorf("sql_session must not persist query results/tabs; found %s in %s", forbidden, sessionJSON)
		}
	}
}

func TestSQLSessionDefaultIsAbsent(t *testing.T) {
	path := configPath(t)
	if err := Save(path, Default()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"sql_session"`) {
		t.Errorf("default config should omit sql_session until a session is saved")
	}
	got, _, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.SQLSession != nil {
		t.Errorf("default loaded session = %+v, want nil", got.SQLSession)
	}
}
