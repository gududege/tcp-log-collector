package ui

import (
	"testing"

	myui "github.com/egoist/mygo/ui"
)

// TestSQLResultColumnsLeadWithRowNumber guards the 0.11 table constraints: a leading "#" row-header
// column numbers the rows, every column carries a width (required by VirtualColumns and by frozen
// columns), and only a leading run of columns is frozen.
func TestSQLResultColumnsLeadWithRowNumber(t *testing.T) {
	app := &App{}
	app.activeSQLTab().result.Columns = []QueryColumn{{Name: "id"}, {Name: "descr"}, {Name: "extra"}}

	cols := app.sqlResultColumns()
	if len(cols) != 4 {
		t.Fatalf("columns = %d, want 4 (\"#\" plus the three result columns)", len(cols))
	}
	first := cols[0]
	if first.ID != sqlRowNumberID || !first.RowHeader || !first.Fixed || !first.Frozen {
		t.Errorf("first column = %+v, want the fixed, frozen row-number column", first)
	}
	if first.Align != myui.Start {
		t.Errorf("row numbers align = %v, want Start", first.Align)
	}
	for i, col := range cols {
		if col.Width <= 0 {
			t.Errorf("column %d (%q) has no width; VirtualColumns and Frozen need one for every column", i, col.ID)
		}
		if got, want := col.Frozen, i == 0; got != want {
			t.Errorf("column %d (%q) Frozen = %v, want %v", i, col.ID, got, want)
		}
	}

	// Freezing pins a leading run: the "#" column and the first two data columns.
	app.activeSQLTab().frozenCols = 2
	cols = app.sqlResultColumns()
	for i, col := range cols {
		if got, want := col.Frozen, i <= 2; got != want {
			t.Errorf("with frozenCols=2, column %d (%q) Frozen = %v, want %v", i, col.ID, got, want)
		}
	}
}

// TestRawLogTableColumns covers the Log Viewer table columns: the timestamp
// leads, every column that is not the flexible one has a width, and no column
// is Frozen — MyGo 0.11.1 panics when a Frozen column sits beside one sharing
// the room left, and the flexible Message removes the sideways scroll anyway.
func TestRawLogTableColumns(t *testing.T) {
	f := &fakeController{
		status:   Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		settings: Settings{Language: "en"},
	}
	app, _, _ := newUIForTest(t, f)

	var cols []myui.TableColumn
	tt := myui.NewTester(func(c *myui.Context) {
		cols = app.rawTableColumns(c)
	}, 320, 200)
	tt.Frame()

	if len(cols) == 0 {
		t.Fatal("raw log table has no columns")
	}
	if cols[0].ID != "time" {
		t.Errorf("first column = %q, want time", cols[0].ID)
	}
	for i, col := range cols {
		if col.Frozen {
			t.Errorf("column %d (%q) is Frozen; it cannot be combined with the flexible Message column in MyGo 0.11.1", i, col.Title)
		}
		if col.ID == "message" {
			continue // shares the room the fixed columns leave; see TestRawLogMessageColumnSharesWidth
		}
		if col.Width <= 0 {
			t.Errorf("column %d (%q) has no width", i, col.Title)
		}
	}
}

// TestRawLogMessageColumnSharesWidth verifies Message is the flexible column:
// with no width it takes whatever the fixed columns leave, so a wide window
// widens the message instead of leaving the table short.
func TestRawLogMessageColumnSharesWidth(t *testing.T) {
	f := &fakeController{
		status:   Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		settings: Settings{Language: "en"},
	}
	app, _, _ := newUIForTest(t, f)

	var cols []myui.TableColumn
	tt := myui.NewTester(func(c *myui.Context) {
		cols = app.rawTableColumns(c)
	}, 320, 200)
	tt.Frame()

	msg := -1
	for i, col := range cols {
		if col.ID == "message" {
			msg = i
		}
	}
	if msg < 0 {
		t.Fatalf("no message column in %d columns", len(cols))
	}
	if cols[msg].Width != 0 {
		t.Errorf("message Width = %v, want 0 so it shares the room left", cols[msg].Width)
	}
	if cols[msg].MinWidth <= 0 {
		t.Errorf("message MinWidth = %v, want a lower bound to keep it usable when the window is narrow", cols[msg].MinWidth)
	}
}

// TestRawLogTableKeepsSelectionAccent verifies the 0.11 selection setting that
// preserves the copy target's accent when the filter or detail pane has focus.
func TestRawLogTableKeepsSelectionAccent(t *testing.T) {
	f := &fakeController{
		status:   Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		settings: Settings{Language: "en"},
	}
	app, _, _ := newUIForTest(t, f)
	for _, table := range []bool{false, true} {
		var state myui.ListState
		app.bindRawListState(&state, table)
		if !state.KeepAccent {
			t.Errorf("bindRawListState(table=%v) did not set KeepAccent", table)
		}
		if state.Key == nil {
			t.Errorf("bindRawListState(table=%v) lost the row identity key", table)
		}
	}
}
