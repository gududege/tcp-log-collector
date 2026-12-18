package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestParseSQLEditor(t *testing.T) {
	tests := []struct {
		name string
		stmt string
		want sqlEditorParts
	}{
		{
			name: "quoted table name with paging tail",
			stmt: `SELECT * FROM "logs_a" WHERE a = 1 ORDER BY id DESC LIMIT 100 OFFSET 200`,
			want: sqlEditorParts{
				Table:   "logs_a",
				Select:  "*",
				Where:   "a = 1",
				OrderBy: "id DESC",
				Limit:   100,
				Offset:  200,
				Base:    `SELECT * FROM "logs_a" WHERE a = 1 ORDER BY id DESC`,
				OK:      true,
			},
		},
		{
			name: "no paging tail",
			stmt: "SELECT * FROM logs_a ORDER BY id DESC",
			want: sqlEditorParts{
				Table:   "logs_a",
				Select:  "*",
				OrderBy: "id DESC",
				Offset:  -1,
				Base:    "SELECT * FROM logs_a ORDER BY id DESC",
				OK:      true,
			},
		},
		{
			name: "LIMIT only",
			stmt: "SELECT * FROM logs_a LIMIT 50",
			want: sqlEditorParts{
				Table:  "logs_a",
				Select: "*",
				Limit:  50,
				Offset: -1,
				Base:   "SELECT * FROM logs_a",
				OK:     true,
			},
		},
		{
			name: "SQLite LIMIT offset, count form",
			stmt: "SELECT * FROM logs_a LIMIT 5, 10",
			want: sqlEditorParts{
				Table:  "logs_a",
				Select: "*",
				Limit:  10,
				Offset: 5,
				Base:   "SELECT * FROM logs_a",
				OK:     true,
			},
		},
		{
			name: "non-numeric LIMIT comma form is not mapped",
			stmt: "SELECT * FROM logs_a LIMIT 'a', 10",
			want: sqlEditorParts{
				Table:  "logs_a",
				Select: "*",
				Limit:  -1,
				Offset: -1,
				Base:   "SELECT * FROM logs_a",
			},
		},
		{
			name: "custom column list is mappable",
			stmt: "SELECT id, object FROM logs_a",
			want: sqlEditorParts{
				Table:  "logs_a",
				Select: "id, object",
				Offset: -1,
				Base:   "SELECT id, object FROM logs_a",
				OK:     true,
			},
		},
		{
			name: "function expression is not mappable",
			stmt: "SELECT count(*) FROM logs_a",
			want: sqlEditorParts{
				Table:  "logs_a",
				Select: "count(*)",
				Offset: -1,
				Base:   "SELECT count(*) FROM logs_a",
			},
		},
		{
			name: "GROUP BY is not mappable",
			stmt: "SELECT * FROM logs_a GROUP BY id",
			want: sqlEditorParts{
				Table:  "logs_a",
				Select: "*",
				Offset: -1,
				Base:   "SELECT * FROM logs_a GROUP BY id",
			},
		},
		{
			name: "multiple tables are not mappable",
			stmt: "SELECT * FROM a, b",
			want: sqlEditorParts{
				Table:  "a",
				Select: "*",
				Offset: -1,
				Base:   "SELECT * FROM a, b",
			},
		},
		{
			name: "LIMIT inside a string is not a clause",
			stmt: "SELECT * FROM logs_a WHERE note = 'LIMIT 5'",
			want: sqlEditorParts{
				Table:  "logs_a",
				Select: "*",
				Where:  "note = 'LIMIT 5'",
				Offset: -1,
				Base:   "SELECT * FROM logs_a WHERE note = 'LIMIT 5'",
				OK:     true,
			},
		},
		{
			name: "empty statement",
			stmt: "   ",
			want: sqlEditorParts{Offset: -1},
		},
	}
	for _, tt := range tests {
		got := parseSQLEditor(tt.stmt)
		if got != tt.want {
			t.Errorf("%s: parseSQLEditor(%q) = %+v, want %+v", tt.name, tt.stmt, got, tt.want)
		}
	}
}

func TestSQLStatementSuggestion(t *testing.T) {
	cols := []TableColumn{
		{Name: "event_level", Type: "TEXT"},
		{Name: "id", Type: "INTEGER"},
	}
	tests := []struct {
		name  string
		stmt  string
		stage sqlCompletionStage
		want  string
	}{
		{"empty token suggests fields", "SELECT * FROM ", sqlStageFieldsKeywords, "event_level"},
		{"empty token suggests keywords", "SELECT * FROM ", sqlStageFieldsKeywords, "SELECT"},
		{"prefix filters keywords", "SEL", sqlStageFieldsKeywords, "SELECT"},
		{"WHERE position still suggests keywords", "SELECT * FROM logs WHERE ", sqlStageFieldsKeywords, "WHERE"},
		{"WHERE position still suggests fields", "SELECT * FROM logs WHERE ", sqlStageFieldsKeywords, "id"},
	}
	for _, tt := range tests {
		caret := len([]rune(tt.stmt))
		got := sqlStatementSuggestion(tt.stmt, caret, cols)
		if got.Stage != tt.stage {
			t.Errorf("%s: stage = %v, want %v", tt.name, got.Stage, tt.stage)
			continue
		}
		if !containsString(got.Cands, tt.want) {
			t.Errorf("%s: candidates are missing %q: %v", tt.name, tt.want, got.Cands)
		}
	}
}

func TestSQLInsertAtCursor(t *testing.T) {
	text := "SELECT * FROM "
	caret := len([]rune(text))
	got, pos := sqlInsertAtCursor(text, caret, caret, "protocol_csv_ascii")
	if want := "SELECT * FROM protocol_csv_ascii "; got != want {
		t.Fatalf("inserted table name = %q, want %q", got, want)
	}
	if pos != len([]rune(got)) {
		t.Errorf("caret position = %d, want %d", pos, len([]rune(got)))
	}

	text = "SELECT * FROM logs_a WHERE id = 1 AND re"
	start := len([]rune(text)) - len([]rune("re"))
	caret = len([]rune(text))
	got, pos = sqlInsertAtCursor(text, start, caret, "receive_time")
	if want := "SELECT * FROM logs_a WHERE id = 1 AND receive_time "; got != want {
		t.Fatalf("replaced token = %q, want %q", got, want)
	}
	if pos != len([]rune(got)) {
		t.Errorf("caret position after replacement = %d, want %d", pos, len([]rune(got)))
	}
}

func TestSQLStatementOperatorsAndCaret(t *testing.T) {
	cols := []TableColumn{
		{Name: "event_level", Type: "TEXT"},
		{Name: "id", Type: "INTEGER"},
	}

	// An operator run is its own token, so typing `>` completes only the operator.
	stmt := "SELECT * FROM logs WHERE id >"
	got := sqlStatementSuggestion(stmt, len([]rune(stmt)), cols)
	if got.Partial != ">" || got.Replace != len([]rune(stmt))-1 {
		t.Fatalf("operator suggestion = partial %q replace %d, want %q at %d",
			got.Partial, got.Replace, ">", len([]rune(stmt))-1)
	}
	for _, want := range []string{">", ">="} {
		if !containsString(got.Cands, want) {
			t.Errorf("operator candidates for %q are missing %q: %v", got.Partial, want, got.Cands)
		}
	}

	// With no unfinished token, all three categories stay available.
	stmt = "SELECT * FROM logs WHERE "
	got = sqlStatementSuggestion(stmt, len([]rune(stmt)), cols)
	for _, want := range []string{"event_level", "SELECT", "=", ">=", "<>"} {
		if !containsString(got.Cands, want) {
			t.Errorf("statement candidates are missing %q: %v", want, got.Cands)
		}
	}

	// Completion in the middle of a statement replaces only the word before the caret and preserves the suffix.
	stmt = "SELECT * FROM logs WHERE ev ORDER BY id DESC"
	caret := len([]rune("SELECT * FROM logs WHERE ev"))
	got = sqlStatementSuggestion(stmt, caret, cols)
	if got.Partial != "ev" || got.Replace != len([]rune("SELECT * FROM logs WHERE ")) {
		t.Fatalf("mid-statement suggestion = partial %q replace %d", got.Partial, got.Replace)
	}
	if !containsString(got.Cands, "event_level") {
		t.Errorf("mid-statement candidates are missing event_level: %v", got.Cands)
	}
	newText, pos := sqlInsertAtCursor(stmt, got.Replace, caret, "event_level")
	if want := "SELECT * FROM logs WHERE event_level ORDER BY id DESC"; newText != want {
		t.Errorf("mid-statement insertion = %q, want %q", newText, want)
	}
	if want := len([]rune("SELECT * FROM logs WHERE event_level")); pos != want {
		t.Errorf("caret after mid-statement insertion = %d, want %d", pos, want)
	}

	// With the caret inside a word, completion replaces the whole word instead of duplicating its suffix.
	stmt = "SELECT event_level FROM logs"
	caret = len([]rune("SELECT ev"))
	got = sqlStatementSuggestion(stmt, caret, cols)
	if got.Partial != "ev" || got.Replace != len([]rune("SELECT ")) || got.ReplaceEnd != len([]rune("SELECT event_level")) {
		t.Fatalf("mid-word suggestion = partial %q replace %d..%d", got.Partial, got.Replace, got.ReplaceEnd)
	}
	newText, pos = sqlInsertAtCursor(stmt, got.Replace, got.ReplaceEnd, "event_level")
	if newText != stmt {
		t.Errorf("mid-word insertion = %q, want unchanged %q", newText, stmt)
	}
	if want := len([]rune("SELECT event_level")); pos != want {
		t.Errorf("caret after mid-word insertion = %d, want %d", pos, want)
	}

	// Next to punctuation, completion adds no extra spaces on either side.
	stmt = "SELECT count(ev) FROM logs"
	caret = len([]rune("SELECT count(ev"))
	got = sqlStatementSuggestion(stmt, caret, cols)
	newText, pos = sqlInsertAtCursor(stmt, got.Replace, caret, "event_level")
	if want := "SELECT count(event_level) FROM logs"; newText != want {
		t.Errorf("punctuation-adjacent insertion = %q, want %q", newText, want)
	}
	if want := len([]rune("SELECT count(event_level")); pos != want {
		t.Errorf("caret after punctuation-adjacent insertion = %d, want %d", pos, want)
	}
}

func TestSQLPagingKeepsCustomBody(t *testing.T) {
	app := &App{}
	app.sql.limitApplied = 100
	app.activeSQLTab().page = 3
	app.sql.stmt = "SELECT * FROM logs_a WHERE id IN (SELECT id FROM logs_a LIMIT 5) ORDER BY id DESC"

	app.rewritePagedTail()

	if !strings.Contains(app.sql.stmt, "(SELECT id FROM logs_a LIMIT 5)") {
		t.Errorf("subquery body was corrupted: %q", app.sql.stmt)
	}
	if !strings.HasSuffix(app.sql.stmt, "LIMIT 100 OFFSET 200") {
		t.Errorf("paging tail was not rewritten: %q", app.sql.stmt)
	}
	if strings.Count(app.sql.stmt, "OFFSET") != 1 {
		t.Errorf("paging tail is duplicated: %q", app.sql.stmt)
	}
}

func TestSQLEditorSyncToConditionBar(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load log table columns", func() bool { return len(app.sql.columns) > 0 })

	app.sql.stmt = "SELECT * FROM protocol_csv_ascii WHERE event_level = 'Warn' ORDER BY event_time DESC LIMIT 50 OFFSET 100"
	app.sqlEditorChanged()
	tt.Frame()

	if app.sql.where != "event_level = 'Warn'" {
		t.Errorf("WHERE = %q", app.sql.where)
	}
	if app.sql.orderBy != "event_time DESC" {
		t.Errorf("ORDER BY = %q", app.sql.orderBy)
	}
	if app.sql.limit != "50" || app.activeSQLTab().page != 3 {
		t.Errorf("LIMIT = %q page = %d, want 50 / 3", app.sql.limit, app.activeSQLTab().page)
	}
	if strings.Contains(app.sql.baseStmt, "LIMIT") {
		t.Errorf("executed statement should not include the paging tail: %q", app.sql.baseStmt)
	}
	if app.sql.parseWarn {
		t.Errorf("a well-formed statement should not be marked as a parse failure")
	}
}

func TestSQLConditionBarSyncToEditor(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load log table columns", func() bool { return len(app.sql.columns) > 0 })

	r, ok := tt.Find("WHERE")
	if !ok {
		t.Fatalf("WHERE input not found: %v", tt.Texts())
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	tt.Type("id > 5")
	tt.Frame()

	if !strings.Contains(app.sql.stmt, "WHERE id > 5") {
		t.Errorf("editor did not follow the condition bar: %q", app.sql.stmt)
	}
	if !strings.Contains(app.sql.stmt, "LIMIT ") {
		t.Errorf("editor should show the paging tail: %q", app.sql.stmt)
	}
}

func TestSQLEditorCompletionPopup(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load log table columns", func() bool { return len(app.sql.columns) > 0 })

	// The Basic statement lives in the table status bar; clicking it opens the modal editor.
	if err := tt.Click("SQL 语句"); err != nil {
		t.Fatalf("Click status SQL: %v", err)
	}
	tt.Frame()
	e := &app.sql.stmtEditor
	if !e.open {
		t.Fatalf("SQL editor dialog did not open")
	}
	e.draft = ""
	tt.Frame()
	tt.Type("SEL")
	pump(t, tt, sched, "editor keyword completion", func() bool { return tt.HasText("关键字") })
	if !tt.HasText("SELECT") {
		t.Errorf("keyword candidates are missing: %v", tt.Texts())
	}

	// Accepting with Tab writes to the draft and places the caret after the completed word.
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	tt.Frame()
	if !strings.HasPrefix(e.draft, "SELECT ") {
		t.Errorf("draft after accepting the keyword = %q", e.draft)
	}
}

// The button left of WHERE opens the advanced filter dialog directly instead of first showing a field list.
func TestSQLAdvancedFilterButtonOpensDialog(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load log table columns", func() bool { return len(app.sql.columns) > 0 })

	if tt.HasText("重新生成") {
		t.Errorf("the regenerate button should have been removed")
	}
	if tt.HasText("选择字段") {
		t.Errorf("the field selection popover should have been removed")
	}

	if err := tt.Click("高级条件"); err != nil {
		t.Fatalf("Click advanced filter: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"筛选条件", "添加条件", "应用条件"} {
		if !tt.HasText(want) {
			t.Errorf("dialog is missing %q: %v", want, tt.Texts())
		}
	}
}

// The button left of ORDER BY opens the sort panel: rows can be added or removed; applying writes ORDER BY back and rebuilds the statement.
func TestSQLSortPickerAppliesOrderBy(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load log table columns", func() bool { return len(app.sql.columns) > 0 })

	if err := tt.Click("排序"); err != nil {
		t.Fatalf("Click sort: %v", err)
	}
	tt.Frame()
	if !app.sql.sortPicker.open {
		t.Fatalf("panel did not open after clicking the sort button")
	}
	for _, want := range []string{"添加字段", "重置", "应用排序", "清空排序"} {
		if !tt.HasText(want) {
			t.Errorf("sort panel is missing %q: %v", want, tt.Texts())
		}
	}
	if len(app.sql.sortPicker.rules) != 1 {
		t.Fatalf("initial rule count = %d, want 1", len(app.sql.sortPicker.rules))
	}

	// "Add field" appends a row.
	if err := tt.Click("添加字段"); err != nil {
		t.Fatalf("Click add field: %v", err)
	}
	tt.Frame()
	if len(app.sql.sortPicker.rules) != 2 {
		t.Fatalf("rule count after adding = %d, want 2", len(app.sql.sortPicker.rules))
	}

	// Rewrite the panel selection directly (dropdowns are awkward to drive in tests), then apply.
	app.sql.sortPicker.rules = []*sqlSortRule{
		{Col: "receive_time", Dir: "ASC"},
		{Col: "id", Dir: "DESC"},
	}
	tt.Frame()
	if err := tt.Click("应用排序"); err != nil {
		t.Fatalf("Click apply sort: %v", err)
	}
	tt.Frame()
	if app.sql.sortPicker.open {
		t.Errorf("panel should close after applying")
	}
	if got, want := app.sql.orderBy, "receive_time ASC, id DESC"; got != want {
		t.Errorf("ORDER BY = %q, want %q", got, want)
	}
	if !strings.Contains(app.sql.stmt, "ORDER BY receive_time ASC, id DESC") {
		t.Errorf("statement did not sync ORDER BY: %q", app.sql.stmt)
	}
}

// parseSQLSorts and buildOrderByFromSorts are inverses and skip empty rows.
func TestSQLSortExpressionRoundTrip(t *testing.T) {
	rules := parseSQLSorts("receive_time ASC, id")
	if len(rules) != 2 {
		t.Fatalf("parsed rule count = %d, want 2", len(rules))
	}
	if rules[0].Col != "receive_time" || rules[0].Dir != "ASC" {
		t.Errorf("first row = %+v", rules[0])
	}
	if rules[1].Col != "id" || rules[1].Dir != "DESC" {
		t.Errorf("second row should default to descending: %+v", rules[1])
	}
	if got := buildOrderByFromSorts(rules); got != "receive_time ASC, id DESC" {
		t.Errorf("serialized = %q", got)
	}
	if got := buildOrderByFromSorts(nil); got != "" {
		t.Errorf("empty rule serialization = %q, want empty", got)
	}
	if got := buildOrderByFromSorts([]*sqlSortRule{{Col: "  ", Dir: "ASC"}, {Col: "id", Dir: "asc"}}); got != "id ASC" {
		t.Errorf("should skip unselected fields and normalize direction: %q", got)
	}
}

// Quoted identifiers containing spaces round-trip through parsing and serialization and produce valid SQL.
func TestSQLSortQuotedIdentifierRoundTrip(t *testing.T) {
	rules := parseSQLSorts(`"event time" DESC, id ASC`)
	if len(rules) != 2 {
		t.Fatalf("parsed rule count = %d, want 2", len(rules))
	}
	if rules[0].Col != "event time" || rules[0].Dir != "DESC" {
		t.Errorf("quoted identifier should restore its inner text: %+v", rules[0])
	}
	if rules[1].Col != "id" || rules[1].Dir != "ASC" {
		t.Errorf("second row = %+v", rules[1])
	}
	if got := buildOrderByFromSorts(rules); got != `"event time" DESC, id ASC` {
		t.Errorf("column names with spaces should be quoted during serialization: %q", got)
	}

	// A comma inside quotes is not a separator.
	rules = parseSQLSorts(`"a,b" ASC`)
	if len(rules) != 1 || rules[0].Col != "a,b" {
		t.Fatalf("a comma inside quotes should be preserved: %+v", rules)
	}
	if got := buildOrderByFromSorts(rules); got != `"a,b" ASC` {
		t.Errorf("serialized = %q", got)
	}

	// Embedded quotes in column names are doubled for escaping.
	if got := sqlSortColumnExpr(`a"b`); got != `"a""b"` {
		t.Errorf("embedded quotes should be escaped: %q", got)
	}
	if got := sqlSortColumnExpr("plain_col"); got != "plain_col" {
		t.Errorf("plain identifiers should be emitted as-is: %q", got)
	}
}
