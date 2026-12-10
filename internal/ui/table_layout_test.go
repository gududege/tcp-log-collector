package ui

import (
	"testing"

	myui "github.com/egoist/mygo/ui"
)

// TestSQLResultColumnsFreezeFirstColumn guards the 0.11 table optimization:
// every result column carries a width (required by VirtualColumns) and only
// the leading column is pinned while the rest scrolls sideways.
func TestSQLResultColumnsFreezeFirstColumn(t *testing.T) {
	app := &App{}
	app.sql.result.Columns = []QueryColumn{{Name: "id"}, {Name: "descr"}, {Name: "extra"}}

	cols := app.sqlResultColumns()
	if len(cols) != 3 {
		t.Fatalf("columns = %d, want 3", len(cols))
	}
	for i, col := range cols {
		if col.Width <= 0 {
			t.Errorf("column %d (%q) has no width; VirtualColumns needs one for every column", i, col.Title)
		}
		if got, want := col.Frozen, i == 0; got != want {
			t.Errorf("column %d (%q) Frozen = %v, want %v", i, col.Title, got, want)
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
