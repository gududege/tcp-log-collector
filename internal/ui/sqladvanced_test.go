package ui

import (
	"strings"
	"testing"

	myui "github.com/egoist/mygo/ui"
)

func TestSplitSQLStatements(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "semicolons",
			in:   "SELECT 1;\nSELECT 2;",
			want: []string{"SELECT 1", "SELECT 2"},
		},
		{
			name: "blank line like screenshot",
			in:   "SELECT *\nFROM \"protocol_csv_ascii\"\nWHERE description LIKE '%S01%'\nORDER BY id DESC\nLIMIT 100\nOFFSET 0\n\nSELECT id FROM \"protocol_csv_ascii\"",
			want: []string{
				"SELECT *\nFROM \"protocol_csv_ascii\"\nWHERE description LIKE '%S01%'\nORDER BY id DESC\nLIMIT 100\nOFFSET 0",
				"SELECT id FROM \"protocol_csv_ascii\"",
			},
		},
		{
			name: "quotes and comments and parens do not split",
			in:   "SELECT ';' AS a, 'x\n\ny' AS b FROM t\n\nSELECT (SELECT 1; SELECT 2) FROM u;\n/* block\n\ncomment */ SELECT 3 FROM v",
			want: []string{
				"SELECT ';' AS a, 'x\n\ny' AS b FROM t",
				"SELECT (SELECT 1; SELECT 2) FROM u",
				"/* block\n\ncomment */ SELECT 3 FROM v",
			},
		},
		{
			name: "leading comment and blank lines",
			in:   "\n\n-- note; here\n\nSELECT 1 FROM t\n\n\n",
			want: []string{"SELECT 1 FROM t"},
		},
	}
	for _, tc := range cases {
		spans := splitSQLStatements(tc.in)
		if len(spans) != len(tc.want) {
			t.Errorf("%s: got %d statements %+v, want %d", tc.name, len(spans), spans, len(tc.want))
			continue
		}
		for i, sp := range spans {
			if sp.Text != tc.want[i] {
				t.Errorf("%s: statement %d = %q, want %q", tc.name, i, sp.Text, tc.want[i])
			}
		}
	}
}

func TestSQLStatementAtCaret(t *testing.T) {
	text := "SELECT 1 FROM a\n\nSELECT 2 FROM b"
	first := "SELECT 1 FROM a"
	second := "SELECT 2 FROM b"
	cases := []struct {
		name  string
		caret int
		want  string
	}{
		{"inside first", 3, first},
		{"at end of first", len([]rune(first)), first},
		{"blank separator chooses previous", len([]rune(first)) + 1, first},
		{"inside second", len([]rune(first)) + 3, second},
		{"after last chooses last", len([]rune(text)) + 5, second},
		{"negative chooses first", -1, first},
	}
	for _, tc := range cases {
		got, ok := sqlStatementAtCaret(text, tc.caret)
		if !ok || got.Text != tc.want {
			t.Errorf("%s: got %q ok=%v, want %q", tc.name, got.Text, ok, tc.want)
		}
	}
	if _, ok := sqlStatementAtCaret("   \n\n", 2); ok {
		t.Errorf("empty text should have no statement")
	}
}

func TestSQLStatementTable(t *testing.T) {
	cases := map[string]string{
		`SELECT * FROM "protocol_csv_ascii" WHERE id > 1`:            "protocol_csv_ascii",
		`SELECT id FROM logs_a AS l JOIN logs_b ON l.id = logs_b.id`: "logs_a",
		`SELECT id FROM logs_a`:                                      "logs_a",
		`SELECT 1`:                                                   "",
	}
	for stmt, want := range cases {
		if got := sqlStatementTable(stmt); got != want {
			t.Errorf("sqlStatementTable(%q) = %q, want %q", stmt, got, want)
		}
	}
}

func TestSQLResultTabNames(t *testing.T) {
	app := &App{sql: sqlExplorerState{tabs: []*sqlResultTab{
		{id: 1, name: "logs 1"},
		{id: 2, name: "logs 3"},
	}}}
	if got := app.nextSQLTabName("logs", 0); got != "logs 2" {
		t.Errorf("next tab name = %q, want logs 2", got)
	}
	if got := app.nextSQLTabName("logs", 1); got != "logs 1" {
		t.Errorf("next tab name excluding id 1 = %q, want logs 1", got)
	}
	if got := app.nextSQLTabName("logs", 2); got != "logs 2" {
		t.Errorf("next tab name excluding id 2 = %q, want logs 2", got)
	}
}

func TestSQLAdvancedModeSwitchLayout(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs.db"},
		files:  []DBFile{{Name: "logs.db"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "initial SQL result", func() bool { return !app.activeSQLTab().running && app.activeSQLTab().hasResult })
	if app.sql.queryMode != sqlModeBasic {
		t.Fatalf("default mode = %d, want Basic", app.sql.queryMode)
	}
	if !tt.HasText("FIELDS") || !tt.HasText("WHERE") {
		t.Errorf("Basic query controls missing: %v", tt.Texts())
	}
	if tt.HasText("在新页面中查询") {
		t.Errorf("Advanced buttons should not show in Basic mode")
	}

	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	if app.sql.queryMode != sqlModeAdvanced {
		t.Fatalf("mode = %d, want Advanced", app.sql.queryMode)
	}
	for _, label := range []string{"查询", "在新页面中查询", "查询所有"} {
		if !tt.HasText(label) {
			t.Errorf("Advanced button %q missing: %v", label, tt.Texts())
		}
	}
	if app.sql.advanceDraft == "" || !strings.Contains(app.sql.advanceDraft, "SELECT") {
		t.Errorf("Advanced editor was not prefilled from the Basic statement: %q", app.sql.advanceDraft)
	}
	if _, ok := tt.AccessByRole(myui.RoleTextField, "ORDER BY"); ok {
		t.Errorf("Basic ORDER BY input should be hidden in Advanced mode")
	}

	if err := tt.Click("基础"); err != nil {
		t.Fatalf("Click Basic: %v", err)
	}
	tt.Frame()
	if app.sql.queryMode != sqlModeBasic {
		t.Fatalf("mode = %d, want Basic after switching back", app.sql.queryMode)
	}
	if !tt.HasText("FIELDS") || !tt.HasText("WHERE") {
		t.Errorf("Basic controls should return: %v", tt.Texts())
	}
	if tt.HasText("在新页面中查询") {
		t.Errorf("Advanced buttons should hide after switching back")
	}
}
