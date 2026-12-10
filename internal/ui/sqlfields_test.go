package ui

import (
	"reflect"
	"strings"
	"testing"
)

func TestSQLFieldOptionsSortsPrimaryKeyFirst(t *testing.T) {
	cols := []TableColumn{
		{Name: "zeta"},
		{Name: "id", PK: true},
		{Name: "alpha"},
		{Name: "beta", PK: true},
	}
	got := sqlFieldOptionNames(cols)
	want := []string{"beta", "id", "alpha", "zeta"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("field order = %v, want %v", got, want)
	}
}

// Each field dropdown row left-aligns the field name and right-aligns the type; the whole row toggles the checkbox when clicked.
func TestSQLFieldsPickerNameTypeLayout(t *testing.T) {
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

	if err := tt.Click("*"); err != nil {
		t.Fatalf("Click field picker: %v", err)
	}
	tt.Frame()
	if !app.sql.fieldsOpen {
		t.Fatalf("field dropdown did not open")
	}
	for _, want := range []string{"INTEGER", "TEXT"} {
		if !tt.HasText(want) {
			t.Errorf("dropdown is missing a separate type text %q: %v", want, tt.Texts())
		}
	}
	name, ok := tt.Find("event_level")
	if !ok {
		t.Fatalf("field name event_level not found: %v", tt.Texts())
	}
	typ, ok := tt.Find("INTEGER")
	if !ok {
		t.Fatalf("type INTEGER not found")
	}
	if typ.X <= name.X {
		t.Errorf("type should be to the right of the field name: name.X=%.1f type.X=%.1f", name.X, typ.X)
	}
	// Different types have different widths, but their right edges should align (that is, they hug the right side).
	text, ok := tt.Find("TEXT")
	if !ok {
		t.Fatalf("type TEXT not found")
	}
	if d := (typ.X + typ.W) - (text.X + text.W); d > 1 || d < -1 {
		t.Errorf("type right edges should align: INTEGER=%.1f TEXT=%.1f",
			typ.X+typ.W, text.X+text.W)
	}

	if err := tt.Click("event_level"); err != nil {
		t.Fatalf("Click event_level: %v", err)
	}
	tt.Frame()
	if app.sql.selectAll || app.sql.selectedFields["event_level"] {
		t.Errorf("clicking a field row should uncheck that field: all=%v selected=%v",
			app.sql.selectAll, app.sql.selectedFields)
	}
}

func TestParseSQLSelectColumns(t *testing.T) {
	cases := []struct {
		body string
		want []string
		ok   bool
	}{
		{"*", nil, true},
		{"id", []string{"id"}, true},
		{"id, object", []string{"id", "object"}, true},
		{`"id", "object"`, []string{"id", "object"}, true},
		{`"weird name"`, []string{"weird name"}, true},
		{"count(*)", nil, false},
		{"id AS x", nil, false},
		{"id,", nil, false},
		{"", nil, false},
	}
	for _, tc := range cases {
		got, ok := parseSQLSelectColumns(tc.body)
		if ok != tc.ok || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseSQLSelectColumns(%q) = %v,%v; want %v,%v", tc.body, got, ok, tc.want, tc.ok)
		}
	}
}

func TestParseSQLSelectState(t *testing.T) {
	all, fields, order, ok := parseSQLSelectState("*")
	if !ok || !all || fields != nil || order != nil {
		t.Fatalf("parseSQLSelectState(*) = %v,%v,%v,%v", all, fields, order, ok)
	}
	all, fields, order, ok = parseSQLSelectState(`"object", "id"`)
	if !ok || all || !reflect.DeepEqual(fields, map[string]bool{"id": true, "object": true}) {
		t.Fatalf("parseSQLSelectState(list) = %v,%v,%v,%v", all, fields, order, ok)
	}
	// The written order is kept, and repeats collapse to their first place.
	if want := []string{"object", "id"}; !reflect.DeepEqual(order, want) {
		t.Errorf("parseSQLSelectState order = %v, want %v", order, want)
	}
	if _, _, order, _ := parseSQLSelectState(`"id", "object", "id"`); !reflect.DeepEqual(order, []string{"id", "object"}) {
		t.Errorf("parseSQLSelectState repeated order = %v, want [id object]", order)
	}
	if _, _, _, ok := parseSQLSelectState("count(*)"); ok {
		t.Fatalf("function expressions should not parse successfully")
	}
}

func TestSQLSelectExpressionUsesFieldOrder(t *testing.T) {
	app := &App{sql: sqlExplorerState{
		columns:        testSQLColumns(),
		selectedFields: map[string]bool{"receive_time": true, "object": true, "id": true},
	}}
	if got, want := app.sqlSelectExpression(), `"id", "object", "receive_time"`; got != want {
		t.Fatalf("sqlSelectExpression = %q, want %q", got, want)
	}
	app.sql.selectAll = true
	app.sql.selectedFields = nil
	if got := app.sqlSelectExpression(); got != "*" {
		t.Fatalf("select-all expression = %q, want *", got)
	}
}

func TestToggleSQLFieldUpdatesExpression(t *testing.T) {
	app := &App{sql: sqlExplorerState{
		tableSel:  "protocol_csv_ascii",
		columns:   testSQLColumns(),
		selectAll: true,
	}}
	app.toggleSQLField("description", false)
	if app.sql.selectAll {
		t.Fatalf("unchecking one field should no longer mean select-all")
	}
	if got := app.sqlSelectExpression(); strings.Contains(got, `"description"`) || !strings.Contains(got, `"id"`) {
		t.Fatalf("unexpected expression after unchecking a field: %q", got)
	}
	// Rechecking the last field returns to `*`.
	app.toggleSQLField("description", true)
	if !app.sql.selectAll || app.sqlSelectExpression() != "*" {
		t.Fatalf("rechecking all fields should return to *: all=%v expr=%q", app.sql.selectAll, app.sqlSelectExpression())
	}
}
