package ui

import (
	"strings"
	"testing"
	"time"
)

func testSQLColumns() []TableColumn {
	return []TableColumn{
		{Name: "id", Type: "INTEGER", PK: true},
		{Name: "receive_time", Type: "TEXT"},
		{Name: "event_time", Type: "TEXT"},
		{Name: "event_level", Type: "TEXT"},
		{Name: "object", Type: "TEXT"},
		{Name: "description", Type: "TEXT"},
	}
}

func TestBuildSQLQuery(t *testing.T) {
	cases := []struct {
		table, selectExpr, where, order, want string
	}{
		{"protocol_csv_ascii", "*", "", "", "SELECT * FROM \"protocol_csv_ascii\" ORDER BY id DESC"},
		{"protocol_csv_ascii", "*", "object = 'PLC1'", "id DESC", "SELECT * FROM \"protocol_csv_ascii\" WHERE object = 'PLC1' ORDER BY id DESC"},
		{"protocol_csv_ascii", "*", "  ", " id DESC ", "SELECT * FROM \"protocol_csv_ascii\" ORDER BY id DESC"},
		{"protocol_csv_ascii", `"id", "object"`, "", "", "SELECT \"id\", \"object\" FROM \"protocol_csv_ascii\" ORDER BY id DESC"},
		{`we"ird`, "", "", "", "SELECT * FROM \"we\"\"ird\" ORDER BY id DESC"},
	}
	for _, tc := range cases {
		if got := buildSQLQuery(tc.table, tc.selectExpr, tc.where, tc.order); got != tc.want {
			t.Errorf("buildSQLQuery(%q,%q,%q,%q) = %q, want %q", tc.table, tc.selectExpr, tc.where, tc.order, got, tc.want)
		}
	}
}

func TestBuildPagedSQL(t *testing.T) {
	base := `SELECT * FROM "protocol_csv_ascii" ORDER BY id DESC`
	if got, want := buildPagedSQL(base, 100, 1), base+" LIMIT 100 OFFSET 0"; got != want {
		t.Errorf("page 1 = %q, want %q", got, want)
	}
	if got, want := buildPagedSQL(base, 100, 3), base+" LIMIT 100 OFFSET 200"; got != want {
		t.Errorf("page 3 = %q, want %q", got, want)
	}
	// Invalid arguments fall back to defaults.
	if got, want := buildPagedSQL(base, 0, 0), base+" LIMIT 100 OFFSET 0"; got != want {
		t.Errorf("invalid arguments = %q, want %q", got, want)
	}
	// The editor statement stays on one line (single-line input); clauses are no longer separated by newlines.
	if got := buildPagedSQL(base, 100, 2); strings.Contains(got, "\n") {
		t.Errorf("paged statement should not contain newlines: %q", got)
	}

	a := &App{sql: sqlExplorerState{
		tableSel:     "protocol_csv_ascii",
		orderBy:      "id DESC",
		limitApplied: 100,
	}}
	a.activeSQLTab().page = 2
	a.regenerateSQL()
	if !strings.Contains(a.sql.stmt, "LIMIT 100 OFFSET 100") {
		t.Errorf("editor SQL does not show paging: %q", a.sql.stmt)
	}
	if strings.Contains(a.sql.baseStmt, "LIMIT") {
		t.Errorf("executed statement should not include a paging suffix: %q", a.sql.baseStmt)
	}
}

// Auto-refresh dropdown: 0s/preset seconds/custom seconds parse to an interval; invalid input means off.
func TestSQLAutoRefreshInterval(t *testing.T) {
	cases := []struct {
		sel, custom string
		want        time.Duration
	}{
		{sqlAutoRefreshOff, "", 0},
		{"2s", "", 2 * time.Second},
		{"300s", "", 300 * time.Second},
		{Label_Option_Custom, "7", 7 * time.Second},
		{"自定义", "90", 90 * time.Second},
		{Label_Option_Custom, "", 0},
		{Label_Option_Custom, "-1", 0},
		{"bogus", "", 0},
	}
	for _, tc := range cases {
		if got := sqlAutoRefreshInterval(tc.sel, tc.custom); got != tc.want {
			t.Errorf("sqlAutoRefreshInterval(%q,%q) = %v, want %v", tc.sel, tc.custom, got, tc.want)
		}
	}
}

func TestSQLCompletionStages(t *testing.T) {
	cols := testSQLColumns()
	cases := []struct {
		kind    string
		expr    string
		stage   sqlCompletionStage
		partial string
	}{
		{"where", "", sqlStageField, ""},
		{"where", "re", sqlStageField, "re"},
		{"where", "object ", sqlStageOperator, ""},
		{"where", "object = ", sqlStageValue, ""},
		{"where", "object = 'PLC1' ", sqlStageConnector, ""},
		{"where", "object = 'PLC1' AND ev", sqlStageField, "ev"},
		{"where", "object IS NULL ", sqlStageConnector, ""},
		{"where", "object IS NOT NULL ", sqlStageConnector, ""},
		{"where", "id BETWEEN 1 AND 5 ", sqlStageConnector, ""},
		{"where", "id BETWEEN 1 AND ", sqlStageValue, ""},
		{"order", "id ", sqlStageDirection, ""},
		{"order", "id DESC, ev", sqlStageField, "ev"},
	}
	for _, tc := range cases {
		got := sqlCompletionContext(tc.kind, tc.expr, cols)
		if got.Stage != tc.stage || got.Partial != tc.partial {
			t.Errorf("%s %q: stage=%v partial=%q, want %v/%q",
				tc.kind, tc.expr, got.Stage, got.Partial, tc.stage, tc.partial)
		}
	}
}

func TestSQLCompletionCandidates(t *testing.T) {
	cols := testSQLColumns()

	got := sqlExpressionSuggestion("where", "ev", cols).Cands
	if len(got) < 2 || !containsString(got, "event_level") || !containsString(got, "event_time") {
		t.Fatalf("field prefix completion should include event_level / event_time: %v", got)
	}

	got = sqlExpressionSuggestion("where", "object ", cols).Cands
	if len(got) == 0 || !containsString(got, "LIKE") || !containsString(got, "IS NOT NULL") {
		t.Fatalf("unexpected operator candidates: %v", got)
	}

	got = sqlExpressionSuggestion("where", "object = ", cols).Cands
	if len(got) == 0 || got[0] != "''" {
		t.Fatalf("unexpected TEXT value sample: %v", got)
	}

	got = sqlExpressionSuggestion("where", "receive_time = ", cols).Cands
	if len(got) == 0 || got[0] != "'2026-11-05T00:00:00.000'" {
		t.Fatalf("unexpected time column value sample: %v", got)
	}

	got = sqlExpressionSuggestion("where", "object IN ", cols).Cands
	if len(got) == 0 || got[0] != "('a','b')" {
		t.Fatalf("unexpected IN value sample: %v", got)
	}

	got = sqlExpressionSuggestion("where", "object = 'PLC1' ", cols).Cands
	if len(got) != 2 || got[0] != "AND" || got[1] != "OR" {
		t.Fatalf("unexpected connector candidates: %v", got)
	}

	got = sqlExpressionSuggestion("order", "id ", cols).Cands
	if len(got) != 2 || got[0] != "ASC" || got[1] != "DESC" {
		t.Fatalf("unexpected sort direction candidates: %v", got)
	}

	got = sqlExpressionSuggestion("order", "DESC, ev", cols).Cands
	if len(got) == 0 || got[0] != "event_time" && got[0] != "event_level" {
		t.Fatalf("unexpected ORDER BY field candidates: %v", got)
	}
}

func TestSQLInsertCompletion(t *testing.T) {
	cases := []struct{ text, partial, choice, want string }{
		{"", "", "object", "object "},
		{"obj", "obj", "object", "object "},
		{"object = 'PLC1' AND ", "", "event_level", "object = 'PLC1' AND event_level "},
		{"object = 'PL", "'PL", "''", "object = '' "},
		{"object ", "", "=", "object = "},
		{"date(", "", "receive_time", "date(receive_time "},
	}
	for _, tc := range cases {
		if got := sqlInsertCompletion(tc.text, tc.partial, tc.choice); got != tc.want {
			t.Errorf("sqlInsertCompletion(%q,%q,%q) = %q, want %q",
				tc.text, tc.partial, tc.choice, got, tc.want)
		}
	}
}

func TestBuildWhereFromRules(t *testing.T) {
	rules := []*sqlFilterRule{
		{Column: "object", Op: "=", Value: "PLC1"},
		{Join: "AND", Column: "event_level", Op: "LIKE", Value: "Warn"},
		{Join: "OR", Column: "id", Op: ">=", Value: "3"},
	}
	expr, bad, problem := buildWhereFromRules(rules)
	if problem != sqlFilterOK || bad != -1 {
		t.Fatalf("serialization failed: %v %d", problem, bad)
	}
	want := "object = 'PLC1' AND event_level LIKE 'Warn' OR id >= 3"
	if expr != want {
		t.Errorf("WHERE = %q, want %q", expr, want)
	}

	// Values already quoted, numeric, or parenthesized are kept as-is; IN lists escape each item.
	cases := []struct {
		rules []*sqlFilterRule
		want  string
	}{
		{[]*sqlFilterRule{{Column: "object", Op: "IN", Value: "a,b"}}, "object IN ('a','b')"},
		{[]*sqlFilterRule{{Column: "id", Op: "BETWEEN", Value: "1 AND 5"}}, "id BETWEEN 1 AND 5"},
		{[]*sqlFilterRule{{Column: "object", Op: "IS NULL"}}, "object IS NULL"},
		{[]*sqlFilterRule{{Column: "object", Op: "=", Value: "'quoted'"}}, "object = 'quoted'"},
	}
	for _, tc := range cases {
		got, _, problem := buildWhereFromRules(tc.rules)
		if problem != sqlFilterOK || got != tc.want {
			t.Errorf("WHERE = %q (problem %v), want %q", got, problem, tc.want)
		}
	}

	// Missing value / BETWEEN missing its second value.
	if _, bad, problem := buildWhereFromRules([]*sqlFilterRule{{Column: "object", Op: "="}}); problem != sqlFilterIncomplete || bad != 0 {
		t.Errorf("missing value should report incomplete, got %v/%d", problem, bad)
	}
	if _, bad, problem := buildWhereFromRules([]*sqlFilterRule{{Column: "id", Op: "BETWEEN", Value: "1"}}); problem != sqlFilterBetween || bad != 0 {
		t.Errorf("BETWEEN missing its second value should fail, got %v/%d", problem, bad)
	}
}

func TestParseWhereToRulesParentheses(t *testing.T) {
	cols := testSQLColumns()
	// Redundant parentheses are flattened losslessly; the result serializes without them.
	cases := []struct{ expr, want string }{
		{"(object = 'PLC1')", "object = 'PLC1'"},
		{"(object = 'PLC1') AND (event_level = 'Warn')", "object = 'PLC1' AND event_level = 'Warn'"},
		{"(object = 'PLC1' OR id >= 3)", "object = 'PLC1' OR id >= 3"},
		{"((object = 'PLC1' AND id >= 3) OR event_level = 'Warn')", "object = 'PLC1' AND id >= 3 OR event_level = 'Warn'"},
		{"(id BETWEEN 1 AND 5) AND object = 'PLC1'", "id BETWEEN 1 AND 5 AND object = 'PLC1'"},
		{"(object IN ('PLC1','PLC2')) OR id < 10", "object IN ('PLC1','PLC2') OR id < 10"},
		{"object = 'PLC1' OR (id >= 3 AND event_level = 'Warn')", "object = 'PLC1' OR id >= 3 AND event_level = 'Warn'"},
	}
	for _, tc := range cases {
		rules, ok := parseWhereToRules(tc.expr, cols)
		if !ok {
			t.Errorf("parse failed for parenthesized WHERE %q", tc.expr)
			continue
		}
		back, bad, problem := buildWhereFromRules(rules)
		if problem != sqlFilterOK || bad != -1 || back != tc.want {
			t.Errorf("flatten mismatch:\n got %q (problem %v/%d)\nwant %q", back, problem, bad, tc.want)
		}
	}

	// Parentheses that determine an OR group inside AND cannot be flattened; the parser declines them.
	for _, expr := range []string{
		"(object = 'PLC1' OR event_level = 'Warn') AND description = 'NULL'",
		"object = 'PLC1' AND (id >= 3 OR event_level = 'Warn')",
		"object = 'PLC1' OR (id >= 3 OR event_level = 'Warn') AND description = 'x'",
	} {
		if _, ok := parseWhereToRules(expr, cols); ok {
			t.Errorf("non-flattenable grouping %q should not parse", expr)
		}
	}

	for _, expr := range []string{
		"(object = 'PLC1'",
		"object = 'PLC1')",
		"()",
		"(object = 'PLC1') AND",
		"object = 'PLC1' AND ()",
	} {
		if _, ok := parseWhereToRules(expr, cols); ok {
			t.Errorf("malformed WHERE %q should not parse", expr)
		}
	}
}

func TestOpenSQLFilterParsesParenthesizedWhere(t *testing.T) {
	app := &App{sql: sqlExplorerState{
		where:   "(object = 'PLC1') OR (id >= 3)",
		columns: testSQLColumns(),
	}}
	app.openSQLFilter()
	f := &app.sql.filter
	if !f.open || len(f.rules) != 2 {
		t.Fatalf("openSQLFilter rules = %d, want 2", len(f.rules))
	}
	if f.rules[0].Join != "" || f.rules[1].Join != "OR" {
		t.Errorf("unexpected connectors: %+v", f.rules)
	}
	expr, bad, problem := buildWhereFromRules(f.rules)
	if problem != sqlFilterOK || bad != -1 || expr != "object = 'PLC1' OR id >= 3" {
		t.Errorf("flattened WHERE = %q (problem %v/%d)", expr, problem, bad)
	}

	// Complex grouping does not flatten: the dialog falls back to one blank default rule.
	app.sql.where = "(object = 'PLC1' OR id >= 3) AND event_level = 'Warn'"
	app.openSQLFilter()
	if len(f.rules) != 1 || f.rules[0].Column != "id" || f.rules[0].Op != "=" {
		t.Errorf("complex grouping should fall back to a blank rule, got %+v", f.rules)
	}
}

func TestFormatSQLStatement(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{`SELECT * FROM "logs_a"`, "SELECT *\nFROM \"logs_a\""},
		{
			`SELECT * FROM "logs_a" WHERE event_level = 'Warn' AND id > 10 ORDER BY id DESC LIMIT 100 OFFSET 0`,
			"SELECT *\nFROM \"logs_a\"\nWHERE event_level = 'Warn' AND id > 10\nORDER BY id DESC\nLIMIT 100\nOFFSET 0",
		},
		{
			`select id, object from "logs_a" where id in (1,2) order by id desc`,
			"SELECT id, object\nFROM \"logs_a\"\nWHERE id in (1, 2)\nORDER BY id desc",
		},
		{
			"SELECT *\n  FROM t\n  WHERE a = 'x  y'",
			"SELECT *\nFROM t\nWHERE a = 'x  y'",
		},
	}
	for _, tc := range cases {
		if got := formatSQLStatement(tc.in); got != tc.want {
			t.Errorf("formatSQLStatement(%q):\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
}

func TestCollapseSQLStatement(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{
			"SELECT *\nFROM \"logs_a\"\nWHERE a = 'x  y'\nORDER BY id DESC\nLIMIT 100\nOFFSET 0",
			`SELECT * FROM "logs_a" WHERE a = 'x  y' ORDER BY id DESC LIMIT 100 OFFSET 0`,
		},
		{
			"SELECT date(receive_time) FROM t WHERE a IN (1,2) AND b = 3",
			"SELECT date(receive_time) FROM t WHERE a IN (1, 2) AND b = 3",
		},
	}
	for _, tc := range cases {
		if got := collapseSQLStatement(tc.in); got != tc.want {
			t.Errorf("collapseSQLStatement(%q):\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
}

func TestParseWhereToRules(t *testing.T) {
	cols := testSQLColumns()
	expr := "object = 'PLC1' AND event_level = 'Warn' OR id >= 3"
	rules, ok := parseWhereToRules(expr, cols)
	if !ok || len(rules) != 3 {
		t.Fatalf("parse failed: ok=%v rules=%d", ok, len(rules))
	}
	if rules[1].Join != "AND" || rules[2].Join != "OR" {
		t.Errorf("unexpected connectors: %+v", rules)
	}
	back, _, problem := buildWhereFromRules(rules)
	if problem != sqlFilterOK || back != expr {
		t.Errorf("round-trip mismatch: %q vs %q", back, expr)
	}

	if _, ok := parseWhereToRules("date(receive_time) > 1", cols); ok {
		t.Errorf("complex expressions should not parse")
	}
	if rules, ok := parseWhereToRules("", cols); !ok || len(rules) != 0 {
		t.Errorf("an empty WHERE should return no rules")
	}
}

func TestSQLPagingHelpers(t *testing.T) {
	a := &App{sql: sqlExplorerState{limitApplied: 100, basicResult: &sqlResultTab{id: 1, total: 250, page: 1}}}
	if got := a.sqlPageSize(); got != 100 {
		t.Errorf("sqlPageSize = %d, want 100", got)
	}
	if got := a.sqlTotalPagesFor(a.activeSQLTab()); got != 3 {
		t.Errorf("sqlTotalPagesFor = %d, want 3", got)
	}

	a.sql.limitApplied = 0
	if got := a.sqlPageSize(); got != defaultSQLLimit {
		t.Errorf("unset LIMIT should fall back to the default, got %d", got)
	}
	a.activeSQLTab().total = 0
	if got := a.sqlTotalPagesFor(a.activeSQLTab()); got != 1 {
		t.Errorf("total pages should be 1 when there is no data, got %d", got)
	}

	for _, tc := range []struct {
		in   string
		want int
		ok   bool
	}{
		{"100", 100, true},
		{" 200 ", 200, true},
		{"0", 0, false},
		{"5001", 0, false},
		{"abc", 0, false},
	} {
		got, err := sqlParseLimit(tc.in)
		if (err == nil) != tc.ok || (tc.ok && got != tc.want) {
			t.Errorf("sqlParseLimit(%q) = %d, %v", tc.in, got, err)
		}
	}

}
