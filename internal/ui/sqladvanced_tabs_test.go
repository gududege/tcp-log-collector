package ui

import (
	"strings"
	"testing"

	myui "github.com/egoist/mygo/ui"
)

func newSQLAdvancedFixture(t *testing.T) (*App, *myui.Tester, *testScheduler, *fakeController) {
	t.Helper()
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs.db"},
		files:  []DBFile{{Name: "logs.db"}},
		sqlRes: QueryResult{
			Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}, {Name: "descr", Type: "TEXT"}},
			Rows:    [][]string{{"1", "alpha"}},
			Total:   1,
		},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "initial SQL result", func() bool {
		tab := app.activeSQLTab()
		return tab != nil && !tab.running && tab.hasResult
	})
	return app, tt, sched, f
}

func TestSQLAdvancedCompletion(t *testing.T) {
	app, tt, sched, _ := newSQLAdvancedFixture(t)
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	app.sql.advanceDraft = ""
	tt.Frame()
	editor, ok := tt.AccessByRole(myui.RoleTextField, "SQL 编辑器")
	if !ok {
		t.Fatalf("Advanced editor not found: %v", tt.Texts())
	}
	tt.ClickAt(editor.Bounds.X+editor.Bounds.W/2, editor.Bounds.Y+editor.Bounds.H/2)
	tt.Frame()
	tt.Type("SEL")
	pump(t, tt, sched, "advanced keyword completion", func() bool { return tt.HasText("SELECT") })
	tt.Key(0, myui.KeyTab)
	tt.Frame()
	tt.Frame()
	if app.sql.advanceDraft != "SELECT " {
		t.Fatalf("draft after accepting with Tab = %q", app.sql.advanceDraft)
	}
	tt.Type("X")
	tt.Frame()
	if app.sql.advanceDraft != "SELECT X" {
		t.Fatalf("draft after accepting with Tab and typing = %q", app.sql.advanceDraft)
	}
}

func TestSQLAdvancedQueriesAndTabs(t *testing.T) {
	app, tt, sched, f := newSQLAdvancedFixture(t)
	stmtA := `SELECT id FROM "logs_a"`
	stmtB := `SELECT id FROM "logs_b"`
	f.sqlResults = map[string]QueryResult{
		stmtA: {Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}}, Rows: [][]string{{"A"}}},
		stmtB: {Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}}, Rows: [][]string{{"B"}}},
	}
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()

	// Query the statement at the caret (the second one separated by a blank line) into the current tab.
	draft := stmtA + "\n\n" + stmtB
	app.sql.advanceDraft = draft
	tt.Frame()
	app.sql.advanceCaret = len([]rune(draft))
	app.runAdvancedSQL(false)
	pump(t, tt, sched, "advanced current statement result", func() bool {
		tab := app.activeSQLTab()
		return !tab.fromBasic && !tab.running && tab.hasResult && tab.table == "logs_b"
	})
	if got := app.activeSQLTab().baseStmt; got != stmtB {
		t.Errorf("executed statement = %q, want %q", got, stmtB)
	}
	if got := app.activeSQLTab().name; got != "logs_b 1" {
		t.Errorf("default tab name = %q, want logs_b 1", got)
	}
	if rows := app.activeSQLTab().result.Rows; len(rows) != 1 || rows[0][0] != "B" {
		t.Errorf("active result = %v, want B", rows)
	}

	// Query in a new tab creates and activates a new tab named after the statement table.
	app.sql.advanceDraft = stmtA
	tt.Frame()
	if err := tt.Click("在新页面中查询"); err != nil {
		t.Fatalf("Click query in new tab: %v", err)
	}
	pump(t, tt, sched, "advanced new-tab result", func() bool {
		return len(app.sql.tabs) == 2 && app.sql.activeTab == 1 && !app.activeSQLTab().running && app.activeSQLTab().hasResult
	})
	if got := app.activeSQLTab().name; got != "logs_a 1" {
		t.Errorf("new tab name = %q, want logs_a 1", got)
	}
	if rows := app.activeSQLTab().result.Rows; len(rows) != 1 || rows[0][0] != "A" {
		t.Errorf("new tab result = %v, want A", rows)
	}

	// Query all runs each statement into its own new tab and activates the last one.
	all := stmtA + ";\n" + stmtB
	app.sql.advanceDraft = all
	tt.Frame()
	if err := tt.Click("查询所有"); err != nil {
		t.Fatalf("Click query all: %v", err)
	}
	pump(t, tt, sched, "advanced query all", func() bool {
		if len(app.sql.tabs) != 4 || app.sql.activeTab != 3 {
			return false
		}
		for _, tab := range app.sql.tabs {
			if tab.running || !tab.hasResult {
				return false
			}
		}
		return true
	})
	if names := []string{app.sql.tabs[2].name, app.sql.tabs[3].name}; names[0] != "logs_a 2" || names[1] != "logs_b 2" {
		t.Errorf("query-all tab names = %v, want [logs_a 2 logs_b 2]", names)
	}
	if app.sql.tabs[2].baseStmt != stmtA || app.sql.tabs[3].baseStmt != stmtB {
		t.Errorf("query-all tab statements = %q / %q", app.sql.tabs[2].baseStmt, app.sql.tabs[3].baseStmt)
	}

	// Double-click rename commits a custom name.
	if err := tt.Click("logs_a 2"); err != nil {
		t.Fatalf("Click tab: %v", err)
	}
	tt.Frame()
	if err := tt.Click("logs_a 2"); err != nil {
		t.Fatalf("Double-click tab: %v", err)
	}
	tt.Frame()
	for range []rune("logs_a 2") {
		tt.Key(0, myui.KeyBackspace)
	}
	tt.Type("custom result")
	tt.Key(0, myui.KeyEnter)
	tt.Frame()
	if got := app.sql.tabs[2].name; got != "custom result" || !app.sql.tabs[2].customName {
		t.Errorf("renamed tab = %q custom=%v, want custom result/custom", got, app.sql.tabs[2].customName)
	}

	// Switching tabs changes the result but leaves the Advanced editor draft untouched.
	beforeDraft := app.sql.advanceDraft
	if err := tt.Click("logs_a 1"); err != nil {
		t.Fatalf("Click another tab: %v", err)
	}
	tt.Frame()
	if app.sql.activeTab != 1 {
		t.Fatalf("active tab = %d, want 1", app.sql.activeTab)
	}
	if app.sql.advanceDraft != beforeDraft {
		t.Errorf("switching tabs changed the editor draft: %q", app.sql.advanceDraft)
	}
	if rows := app.activeSQLTab().result.Rows; len(rows) != 1 || rows[0][0] != "A" {
		t.Errorf("tab 1 result = %v, want A", rows)
	}

	// Closing a tab removes it; the last remaining tab can also be closed, leaving zero tabs.
	if err := tt.Click("关闭 Tab logs_b 2"); err != nil {
		t.Fatalf("Click close tab: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if len(app.sql.tabs) != 3 {
		t.Fatalf("tabs after close = %d, want 3", len(app.sql.tabs))
	}
	if app.sql.tabs[1].name != "logs_a 1" {
		t.Errorf("active tab shifted unexpectedly: %q", app.sql.tabs[app.sql.activeTab].name)
	}
	app.removeSQLTab(app.sql.tabs[0].id)
	app.removeSQLTab(app.sql.tabs[0].id)
	if len(app.sql.tabs) != 1 {
		t.Fatalf("tabs = %d, want 1 after closing down", len(app.sql.tabs))
	}
	app.removeSQLTab(app.sql.tabs[0].id)
	if len(app.sql.tabs) != 0 || app.activeSQLTab() != nil {
		t.Errorf("closing the last tab should leave no active tab: tabs=%d active=%v", len(app.sql.tabs), app.activeSQLTab())
	}
}

func TestSQLAdvancedTabSwitchKeepsBasicWorkspace(t *testing.T) {
	app, tt, sched, _ := newSQLAdvancedFixture(t)
	basic := app.ensureBasicResult()
	basicRows := basic.result.Rows
	if _, ok := tt.AccessByRole(myui.RoleSplitter, ""); ok {
		t.Fatalf("Basic mode should not expose a drag splitter")
	}
	// Basic has no result tab strip: there is no close-tab control.
	if tt.HasText("关闭 Tab") {
		t.Fatalf("Basic mode should not show result tabs")
	}

	// Manual switch to Advanced does not implicitly seed a result tab: zero tabs shows blank.
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	if len(app.sql.tabs) != 0 || app.activeSQLTab() != nil {
		t.Fatalf("Advanced tabs after switch = %d, want none", len(app.sql.tabs))
	}

	// Create an Advanced result tab explicitly.
	app.sql.advanceDraft = `SELECT id FROM "logs_a"`
	tt.Frame()
	if err := tt.Click("在新页面中查询"); err != nil {
		t.Fatalf("Click query in new tab: %v", err)
	}
	pump(t, tt, sched, "new tab", func() bool { return len(app.sql.tabs) == 1 && !app.activeSQLTab().running })
	draft := app.sql.advanceDraft
	advID := app.activeSQLTab().id

	// Back to Basic: the fixed Basic result and query bar are restored; no tabs are shown.
	if err := tt.Click("基础"); err != nil {
		t.Fatalf("Click Basic: %v", err)
	}
	tt.Frame()
	if app.sql.activeTab < 0 || app.sql.activeTab >= len(app.sql.tabs) {
		t.Fatalf("Advanced active tab index was clamped while in Basic mode")
	}
	if _, ok := tt.AccessByRole(myui.RoleSplitter, ""); ok {
		t.Fatalf("Basic mode should not expose a drag splitter after switching back")
	}
	if tt.HasText("关闭 Tab") {
		t.Fatalf("Basic mode should hide the result tab strip after switching back")
	}
	if app.activeSQLTab() != basic {
		t.Fatalf("Basic mode did not restore its single result")
	}
	if len(basic.result.Rows) != len(basicRows) || len(basic.result.Rows) == 0 || basic.result.Rows[0][0] != "1" {
		t.Errorf("Basic result changed after Advanced queries: %v", basic.result.Rows)
	}
	if strings.Contains(app.sql.where, "logs_a") {
		t.Errorf("Advanced query leaked into Basic query bar: %q", app.sql.where)
	}

	// Returning to Advanced restores the same tabs and active tab.
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced again: %v", err)
	}
	tt.Frame()
	if len(app.sql.tabs) != 1 || app.activeSQLTab().id != advID {
		t.Fatalf("Advanced tabs/active changed after mode round trip: tabs=%d active=%d", len(app.sql.tabs), app.activeSQLTab().id)
	}
	if app.sql.advanceDraft != draft {
		t.Errorf("Advanced draft changed after mode round trip")
	}
}

func TestSQLAdvancedMetadataSwitchKeepsBasicWorkspace(t *testing.T) {
	app, tt, sched, f := newSQLAdvancedFixture(t)
	app.sql.where = "event_level = 'Warn'"
	app.sql.selectAll = false
	app.sql.selectedFields = map[string]bool{"id": true}
	app.sql.fieldOrder = []string{"id"}
	app.regenerateSQL()
	basicStmt, basicWhere := app.sql.stmt, app.sql.where
	basicFields := app.sql.selectedFields["id"]
	basicOrder := append([]string(nil), app.sql.fieldOrder...)

	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	f.mu.Lock()
	f.tables = []string{"protocol_csv_ascii", "logs_b"}
	f.mu.Unlock()

	// Switching the table in Advanced refreshes metadata only.
	app.sql.tableSel = "logs_b"
	app.sqlTableChanged()
	pump(t, tt, sched, "advanced table metadata refresh", func() bool {
		return app.sql.metaOK && app.sql.metaTable == "logs_b"
	})
	if app.sql.stmt != basicStmt || app.sql.where != basicWhere || app.sql.selectAll ||
		app.sql.selectedFields["id"] != basicFields || strings.Join(app.sql.fieldOrder, ",") != strings.Join(basicOrder, ",") {
		t.Errorf("Advanced table switch modified Basic workspace: stmt=%q where=%q selectAll=%v fields=%v order=%v",
			app.sql.stmt, app.sql.where, app.sql.selectAll, app.sql.selectedFields, app.sql.fieldOrder)
	}

	// Switching the database file in Advanced also refreshes metadata only.
	app.sql.fileSel = "logs.db"
	app.sqlFileChanged()
	pump(t, tt, sched, "advanced file metadata refresh", func() bool {
		return app.sql.metaOK && app.sql.metaTable == "logs_b"
	})
	if app.sql.stmt != basicStmt || app.sql.where != basicWhere || app.sql.selectAll ||
		app.sql.selectedFields["id"] != basicFields || strings.Join(app.sql.fieldOrder, ",") != strings.Join(basicOrder, ",") {
		t.Errorf("Advanced file switch modified Basic workspace: stmt=%q where=%q selectAll=%v fields=%v order=%v",
			app.sql.stmt, app.sql.where, app.sql.selectAll, app.sql.selectedFields, app.sql.fieldOrder)
	}
}

func TestSQLSplitterDrag(t *testing.T) {
	app, tt, _, _ := newSQLAdvancedFixture(t)
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	split, ok := tt.AccessByRole(myui.RoleSplitter, "")
	if !ok {
		t.Fatalf("SQL splitter not found")
	}
	before := app.sql.splitPercent
	x := split.Bounds.X + split.Bounds.W/2
	y := split.Bounds.Y + split.Bounds.H/2
	tt.Press(x, y)
	tt.Move(x, y-70)
	tt.Frame()
	tt.Frame()
	tt.Release(x, y-70)
	tt.Frame()
	if app.sql.splitPercent == before {
		t.Errorf("splitter drag did not change splitPercent (%v)", before)
	}
	if app.sql.splitPercent < 0 || app.sql.splitPercent > 100 {
		t.Errorf("splitPercent out of range after drag: %v", app.sql.splitPercent)
	}
}

func TestSQLAdvancedQueryCurrentButton(t *testing.T) {
	app, tt, sched, f := newSQLAdvancedFixture(t)
	stmt := `SELECT id FROM "logs_a"`
	f.sqlResults = map[string]QueryResult{
		stmt: {Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}}, Rows: [][]string{{"A"}}},
	}
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	app.sql.advanceDraft = stmt
	tt.Frame()
	if err := tt.Click("查询"); err != nil {
		t.Fatalf("Click Query: %v", err)
	}
	pump(t, tt, sched, "advanced query button result", func() bool {
		tab := app.activeSQLTab()
		return !tab.running && tab.hasResult && tab.baseStmt == stmt
	})
	if len(app.sql.tabs) != 1 {
		t.Errorf("query current should reuse the active tab, got %d tabs", len(app.sql.tabs))
	}
	if got := app.activeSQLTab().name; got != "logs_a 1" {
		t.Errorf("tab name = %q, want logs_a 1", got)
	}
	if got := app.activeSQLTab().result.Rows; len(got) != 1 || got[0][0] != "A" {
		t.Errorf("result = %v, want A", got)
	}
}
