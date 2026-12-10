package ui

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestMoveFieldOrder pins the index math of a dragged row: the rows move before
// the row at to, len(order) appending them, as MyGo's ListState.Reorder reports.
func TestMoveFieldOrder(t *testing.T) {
	order := []string{"a", "b", "c", "d", "e", "f"}
	for _, tc := range []struct {
		name  string
		rows  []int
		to    int
		want  []string
		moved bool
	}{
		{"one row down", []int{1}, 4, []string{"a", "c", "d", "b", "e", "f"}, true},
		{"one row to the front", []int{4}, 0, []string{"e", "a", "b", "c", "d", "f"}, true},
		{"two rows together", []int{1, 2}, 5, []string{"a", "d", "e", "b", "c", "f"}, true},
		{"to the end", []int{0}, 6, []string{"b", "c", "d", "e", "f", "a"}, true},
		{"in place", []int{2}, 2, []string{"a", "b", "c", "d", "e", "f"}, false},
		{"nothing dragged", nil, 3, []string{"a", "b", "c", "d", "e", "f"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, moved := moveFieldOrder(order, tc.rows, tc.to)
			if moved != tc.moved {
				t.Errorf("moved = %v, want %v", moved, tc.moved)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("order = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestMoveSQLFieldsRebuildsSelect covers dragging while SELECT * is on: the fields
// are held explicitly, as unchecking one does, and the statement lists them in the
// dragged order.
func TestMoveSQLFieldsRebuildsSelect(t *testing.T) {
	app := &App{sql: sqlExplorerState{
		selectAll: true,
		tableSel:  "protocol_csv_ascii",
		columns:   testSQLColumns(), // default: id, description, event_level, event_time, object, receive_time
	}}

	app.moveSQLFields([]int{1}, 0) // description before id

	if app.sql.selectAll || len(app.sql.selectedFields) == 0 {
		t.Fatalf("dragging should hold every field explicitly: all=%v selected=%v", app.sql.selectAll, app.sql.selectedFields)
	}
	if len(app.sql.selectedFields) != len(app.sql.columns) {
		t.Errorf("selected = %d fields, want all %d", len(app.sql.selectedFields), len(app.sql.columns))
	}
	if got, want := app.sql.fieldOrder[0], "description"; got != want {
		t.Errorf("order starts with %q, want %q", got, want)
	}
	want := `SELECT "description", "id", "event_level", "event_time", "object", "receive_time" FROM "protocol_csv_ascii" ORDER BY id DESC`
	if got := app.sql.baseStmt; got != want {
		t.Errorf("base statement = %q\nwant %q", got, want)
	}
}

// TestSQLStatementOrderSyncsFieldOrder checks the reverse direction: the column
// order typed in the editor becomes the picker's order, while the editor text
// itself is left as written.
func TestSQLStatementOrderSyncsFieldOrder(t *testing.T) {
	const typed = `SELECT "object", "id" FROM "protocol_csv_ascii" ORDER BY id DESC`
	app := &App{sql: sqlExplorerState{
		tableSel:  "protocol_csv_ascii",
		metaTable: "protocol_csv_ascii",
		metaOK:    true,
		columns:   testSQLColumns(),
		stmt:      typed + " LIMIT 100 OFFSET 0",
	}}

	app.sqlEditorChanged()

	if app.sql.baseStmt != typed {
		t.Errorf("base statement = %q, want the typed %q", app.sql.baseStmt, typed)
	}
	want := []string{"object", "id", "description", "event_level", "event_time", "receive_time"}
	got := make([]string, 0, len(app.sql.fieldOrder))
	got = append(got, app.sql.fieldOrder...)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("field order = %v, want %v", got, want)
	}
	// The picker lists them in that order, and a rebuild keeps the selection order.
	if names := columnNamesOf(app.sqlFieldOrder()); names[0] != "object" || names[1] != "id" {
		t.Errorf("picker order = %v, want object first", names)
	}
	app.regenerateSQL()
	if !strings.HasPrefix(app.sql.baseStmt, `SELECT "object", "id" FROM `) {
		t.Errorf("rebuilt statement = %q, want the typed column order", app.sql.baseStmt)
	}
}

// TestSQLFieldReorderSurvivesRefresh drags a field to the front, then checks the
// executed statement keeps that order — on the debounced run and on a refresh.
func TestSQLFieldReorderSurvivesRefresh(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
		sqlRes: QueryResult{
			Columns: []QueryColumn{{Name: "source", Type: "TEXT"}, {Name: "id", Type: "INTEGER"}},
			Rows:    [][]string{{"c1", "7"}},
			Elapsed: time.Millisecond,
		},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load log table columns", func() bool { return len(app.sql.columns) > 0 })

	// The fake table's default order ends with source: drag it to the front.
	last := len(app.sql.columns) - 1
	if names := columnNamesOf(app.sqlFieldOrder()); names[last] != "source" {
		t.Fatalf("default order = %v, expected source last", names)
	}
	app.moveSQLFields([]int{last}, 0)
	pump(t, tt, sched, "reordered query", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return strings.HasPrefix(f.lastSQLStmt, `SELECT "source", "id"`)
	})

	f.mu.Lock()
	before := f.lastSQLStmt
	f.mu.Unlock()
	if err := tt.Click("刷新"); err != nil {
		t.Fatalf("Click Refresh: %v", err)
	}
	pump(t, tt, sched, "refresh after reorder", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.lastSQLStmt != before || strings.HasPrefix(f.lastSQLStmt, `SELECT "source", "id"`)
	})

	f.mu.Lock()
	after := f.lastSQLStmt
	f.mu.Unlock()
	if !strings.HasPrefix(after, `SELECT "source", "id"`) {
		t.Errorf("statement after refresh = %q, want the dragged column order", after)
	}
}

func columnNamesOf(cols []TableColumn) []string {
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		out = append(out, c.Name)
	}
	return out
}

// TestSQLFieldsPickerDragReorders drags a row in the open picker onto another and
// checks that both the field order and the SELECT list follow.
func TestSQLFieldsPickerDragReorders(t *testing.T) {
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
		t.Fatalf("open fields picker: %v", err)
	}
	tt.Frame()
	if !app.sql.fieldsOpen {
		t.Fatalf("fields picker did not open: %v", tt.Texts())
	}
	src, ok := tt.Find("description  (TEXT)")
	if !ok {
		t.Fatalf("description row not found: %v", tt.Texts())
	}
	dst, ok := tt.Find("id  (INTEGER)")
	if !ok {
		t.Fatalf("id row not found: %v", tt.Texts())
	}

	// Press the row, move a few DIPs (a press that does not move is a click), and
	// let go over the top half of the first row: rows drop before the one whose
	// middle is below the pointer.
	dropX, dropY := dst.X+dst.W/2, dst.Y+dst.H*0.25
	tt.Press(src.X+src.W/2, src.Y+src.H/2)
	tt.Move(dropX, dropY)
	tt.Frame()
	tt.Move(dropX, dropY)
	tt.Frame()
	tt.Release(dropX, dropY)
	tt.Frame()

	if len(app.sql.fieldOrder) == 0 {
		t.Fatalf("drag did not reorder: order is empty")
	}
	if app.sql.fieldOrder[0] != "description" {
		t.Fatalf("field order after drag = %v, want description first", app.sql.fieldOrder)
	}
	if !strings.HasPrefix(app.sql.baseStmt, `SELECT "description", "id", `) {
		t.Errorf("statement after drag = %q, want description first", app.sql.baseStmt)
	}
	// The drag moved the row, it did not toggle the field: every field stays selected.
	if len(app.sql.selectedFields) != len(app.sql.columns) || app.sql.selectAll {
		t.Errorf("selection after drag: all=%v selected=%d", app.sql.selectAll, len(app.sql.selectedFields))
	}
}
