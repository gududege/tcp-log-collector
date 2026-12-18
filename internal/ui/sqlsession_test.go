package ui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"tcp-log-collector/internal/config"
)

func TestSQLSessionRestoreFromConfig(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db"},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
		sqlRes: QueryResult{
			Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}, {Name: "source", Type: "TEXT"}},
			Rows:    [][]string{{"1", "alpha"}},
			Total:   1,
		},
		sqlSession: config.SQLSession{
			Mode: config.SQLSessionModeAdvanced,
			Basic: config.SQLSessionBasic{
				File:       "logs_20261105_100000.db",
				Table:      "protocol_csv_ascii",
				SelectAll:  false,
				Fields:     []string{"id"},
				FieldOrder: []string{"id", "source"},
				Where:      "id > 5",
				OrderBy:    "id ASC",
				Limit:      50,
			},
			Advance: config.SQLSessionAdvance{Draft: "SELECT id\nFROM \"protocol_csv_ascii\""},
		},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "restored SQL workspace", func() bool {
		return app.sql.loaded && !app.ensureBasicResult().running && app.sql.metaTable != ""
	})
	tt.Frame()

	if app.sql.queryMode != sqlModeAdvanced {
		t.Errorf("restored mode = %d, want Advanced", app.sql.queryMode)
	}
	if app.sql.fileSel != "logs_20261105_100000.db" || app.sql.tableSel != "protocol_csv_ascii" {
		t.Errorf("restored target = %q/%q", app.sql.fileSel, app.sql.tableSel)
	}
	if app.sql.selectAll || len(app.sql.selectedFields) != 1 || !app.sql.selectedFields["id"] {
		t.Errorf("restored fields: selectAll=%v selected=%v", app.sql.selectAll, app.sql.selectedFields)
	}
	if len(app.sql.fieldOrder) < 2 || app.sql.fieldOrder[0] != "id" || app.sql.fieldOrder[1] != "source" {
		t.Errorf("restored field order should start with saved order [id source]: %v", app.sql.fieldOrder)
	}
	if app.sql.where != "id > 5" || app.sql.orderBy != "id ASC" {
		t.Errorf("restored conditions = where %q order %q", app.sql.where, app.sql.orderBy)
	}
	if app.sql.limit != "50" || app.sql.limitApplied != 50 {
		t.Errorf("restored limit = %q/%d", app.sql.limit, app.sql.limitApplied)
	}
	if app.sql.advanceDraft != f.sqlSession.Advance.Draft {
		t.Errorf("restored draft = %q, want %q", app.sql.advanceDraft, f.sqlSession.Advance.Draft)
	}
	if len(app.sql.tabs) != 0 || app.sql.activeTab != 0 {
		t.Errorf("results/tabs must not be restored: tabs=%d active=%d", len(app.sql.tabs), app.sql.activeTab)
	}
	if got := tt.Texts(); !tt.HasText("高级") {
		t.Errorf("Advanced mode controls not shown: %v", got)
	}

	// A saved file that no longer exists falls back to following the current file.
	f2 := &fakeController{
		status: Status{Running: true, DBFile: "logs.db"},
		files:  []DBFile{{Name: "logs.db"}},
		sqlSession: config.SQLSession{
			Mode:  config.SQLSessionModeBasic,
			Basic: config.SQLSessionBasic{File: "missing.db", Table: "protocol_csv_ascii"},
		},
	}
	app2, tt2, _ := newUIForTest(t, f2)
	tt2.Frame()
	if err := tt2.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	tt2.Frame()
	if !isFollowSelection(app2.sql.fileSel) {
		t.Errorf("missing saved file did not fall back to follow-current: %q", app2.sql.fileSel)
	}
}

func TestSQLSessionSnapshotExcludesResultsAndTabs(t *testing.T) {
	app, tt, sched, _ := newSQLAdvancedFixture(t)
	// Build result state and an Advanced tab so the snapshot can prove it excludes them.
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	app.sql.advanceDraft = `SELECT id FROM "logs_a"`
	tt.Frame()
	if err := tt.Click("在新页面中查询"); err != nil {
		t.Fatalf("Query in new tab: %v", err)
	}
	pump(t, tt, sched, "advanced result", func() bool { return len(app.sql.tabs) == 1 && !app.activeSQLTab().running })

	app.sql.where = "id > 9"
	app.sql.orderBy = "id ASC"
	app.sql.limit = "250"
	app.sql.limitApplied = 250
	app.sql.selectAll = false
	app.sql.selectedFields = map[string]bool{"id": true, "source": true}
	app.sql.fieldOrder = []string{"source", "id"}
	snap := app.sqlSessionSnapshot()
	if snap.Mode != config.SQLSessionModeAdvanced {
		t.Errorf("snapshot mode = %q", snap.Mode)
	}
	if snap.Basic.File != "" {
		t.Errorf("follow-current should serialize as empty file, got %q", snap.Basic.File)
	}
	if snap.Basic.Where != "id > 9" || snap.Basic.OrderBy != "id ASC" || snap.Basic.Limit != 250 ||
		len(snap.Basic.Fields) != 2 || snap.Basic.Fields[0] != "id" || snap.Basic.Fields[1] != "source" ||
		len(snap.Basic.FieldOrder) != 2 || snap.Basic.FieldOrder[0] != "source" {
		t.Errorf("snapshot basic = %+v", snap.Basic)
	}
	if snap.Advance.Draft != app.sql.advanceDraft {
		t.Errorf("snapshot draft mismatch: %q", snap.Advance.Draft)
	}
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{`"result"`, `"results"`, `"tabs"`, `"rows"`, `"columns"`, `"page"`} {
		if strings.Contains(string(data), forbidden) {
			t.Errorf("snapshot JSON must not include %s: %s", forbidden, data)
		}
	}
	if len(app.sql.tabs) != 1 || len(app.ensureBasicResult().result.Rows) == 0 {
		t.Errorf("test fixture should have result data")
	}
}

func TestSQLSessionDebouncedSaveFlushOnLeaveAndStop(t *testing.T) {
	app, tt, sched, f := newSQLAdvancedFixture(t)
	app.sql.where = "id > 7"
	app.sql.advanceDraft = "SELECT 1"
	app.maybeSaveSQLSession() // observe change, start debounce

	f.mu.Lock()
	if len(f.savedSQLSessions) != 0 {
		f.mu.Unlock()
		t.Fatalf("debounce should not save immediately, saved=%d", len(f.savedSQLSessions))
	}
	f.mu.Unlock()

	app.sql.sessionSaveAt = time.Now().Add(-time.Millisecond)
	app.maybeSaveSQLSession()
	pump(t, tt, sched, "debounced session save", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.savedSQLSessions) == 1
	})
	f.mu.Lock()
	saved := f.savedSQLSessions[0]
	f.mu.Unlock()
	if saved.Basic.Where != "id > 7" || saved.Advance.Draft != "SELECT 1" || saved.Mode != config.SQLSessionModeBasic {
		t.Errorf("saved snapshot = %+v", saved)
	}

	// Leaving the SQL page flushes pending edits synchronously.
	app.sql.where = "id > 42"
	tt.Frame()
	if err := tt.Click("仪表盘"); err != nil {
		t.Fatalf("Click Dashboard: %v", err)
	}
	tt.Frame()
	if app.page != PageDashboard {
		t.Fatalf("page = %v, want Dashboard", app.page)
	}
	f.mu.Lock()
	count := len(f.savedSQLSessions)
	var last config.SQLSession
	if count > 0 {
		last = f.savedSQLSessions[count-1]
	}
	f.mu.Unlock()
	if count < 2 || last.Basic.Where != "id > 42" {
		t.Errorf("leaving SQL page did not flush latest session: count=%d last=%+v", count, last)
	}

	// Stop flushes pending edits before shutdown as well.
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer again: %v", err)
	}
	tt.Frame()
	app.sql.where = "id > 99"
	app.Stop()
	f.mu.Lock()
	count = len(f.savedSQLSessions)
	last = config.SQLSession{}
	if count > 0 {
		last = f.savedSQLSessions[count-1]
	}
	f.mu.Unlock()
	if count < 3 || last.Basic.Where != "id > 99" {
		t.Errorf("Stop did not flush SQL session: count=%d last=%+v", count, last)
	}
}

func TestSQLQueryInNewTabAppendsToPrefilledDraft(t *testing.T) {
	app, tt, sched, _ := newSQLAdvancedFixture(t)
	basicStmt := app.sql.stmt
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	prefill := app.sql.advanceDraft
	if !strings.Contains(prefill, "SELECT") {
		t.Fatalf("Advanced draft was not prefilled: %q", prefill)
	}
	if err := tt.Click("基础"); err != nil {
		t.Fatalf("Click Basic: %v", err)
	}
	tt.Frame()

	first := `SELECT id FROM "logs_a"`
	if err := tt.Click("SQL 语句"); err != nil {
		t.Fatalf("Click status SQL: %v", err)
	}
	tt.Frame()
	app.sql.stmtEditor.draft = first
	tt.Frame()
	if err := tt.Click("在新页面中查询"); err != nil {
		t.Fatalf("Query in new tab: %v", err)
	}
	pump(t, tt, sched, "first appended query", func() bool {
		return app.sql.queryMode == sqlModeAdvanced && len(app.sql.tabs) == 1 && !app.activeSQLTab().running
	})
	if want := prefill + "\n\n" + first; app.sql.advanceDraft != want {
		t.Errorf("draft after first new-tab query = %q, want existing prefill preserved + appended", app.sql.advanceDraft)
	}

	// Return to Basic and append a second statement: the previous content stays untouched.
	if err := tt.Click("基础"); err != nil {
		t.Fatalf("Click Basic: %v", err)
	}
	tt.Frame()
	second := `SELECT id FROM "logs_b"`
	if err := tt.Click("SQL 语句"); err != nil {
		t.Fatalf("Click status SQL again: %v", err)
	}
	tt.Frame()
	app.sql.stmtEditor.draft = second
	tt.Frame()
	if err := tt.Click("在新页面中查询"); err != nil {
		t.Fatalf("Query in second new tab: %v", err)
	}
	pump(t, tt, sched, "second appended query", func() bool {
		return app.sql.queryMode == sqlModeAdvanced && len(app.sql.tabs) == 2 && !app.activeSQLTab().running
	})
	if want := prefill + "\n\n" + first + "\n\n" + second; app.sql.advanceDraft != want {
		t.Errorf("draft after second new-tab query = %q, want all statements appended", app.sql.advanceDraft)
	}
	if app.sql.stmt != basicStmt {
		t.Errorf("Basic statement changed: %q", app.sql.stmt)
	}
}

func TestSQLAdvancedZeroTabsBlankAndCloseLast(t *testing.T) {
	app, tt, sched, _ := newSQLAdvancedFixture(t)
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	if len(app.sql.tabs) != 0 || app.activeSQLTab() != nil {
		t.Fatalf("Advanced should allow zero tabs: tabs=%d", len(app.sql.tabs))
	}
	if _, ok := tt.AccessByRole(myui.RoleButton, "SQL 语句"); ok {
		t.Errorf("zero tabs should not show a status SQL statement")
	}
	if _, ok := tt.AccessByRole(myui.RoleTable, "查询结果"); ok {
		t.Errorf("zero tabs should render a blank table card")
	}

	app.sql.advanceDraft = `SELECT id FROM "logs_a"`
	tt.Frame()
	if err := tt.Click("查询"); err != nil {
		t.Fatalf("Click Query with no tab: %v", err)
	}
	pump(t, tt, sched, "query creates tab", func() bool {
		return len(app.sql.tabs) == 1 && app.activeSQLTab() != nil && !app.activeSQLTab().running
	})
	if got := app.sql.tabs[0].name; got != "logs_a 1" {
		t.Errorf("tab name = %q, want logs_a 1", got)
	}

	// Closing the only tab is allowed and leaves the table card blank.
	if err := tt.Click("关闭 Tab logs_a 1"); err != nil {
		t.Fatalf("Close only tab: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if len(app.sql.tabs) != 0 || app.activeSQLTab() != nil {
		t.Fatalf("closing last tab should leave zero tabs: tabs=%d", len(app.sql.tabs))
	}
	if _, ok := tt.AccessByRole(myui.RoleTable, "查询结果"); ok {
		t.Errorf("blank table card should not show a table after closing the last tab")
	}
	if err := tt.Click("查询"); err != nil {
		t.Fatalf("Click Query after closing all tabs: %v", err)
	}
	pump(t, tt, sched, "query recreates tab", func() bool {
		return len(app.sql.tabs) == 1 && !app.activeSQLTab().running
	})
}

func TestSQLAutoRefreshMovedToStatusCardAndRefreshesActiveTab(t *testing.T) {
	app, tt, sched, f := newSQLAdvancedFixture(t)
	tt.Frame()
	// Auto-refresh lives in the bottom status card (below the table), not in the query card.
	if ar, ok := tt.Access("自动刷新"); ok {
		if table, ok := tt.AccessByRole(myui.RoleTable, "查询结果"); ok && ar.Bounds.Y < table.Bounds.Y+table.Bounds.H {
			t.Errorf("auto-refresh should be below the table status area: %+v", ar.Bounds)
		}
	} else {
		t.Errorf("auto-refresh control not found in status card: %v", tt.Texts())
	}
	f.mu.Lock()
	calls := len(f.sqlCalls)
	f.mu.Unlock()
	app.sql.autoRefreshEvery = time.Second
	app.sql.lastRun = time.Now().Add(-2 * time.Second)
	app.maybeAutoRefreshSQL()
	pump(t, tt, sched, "basic auto refresh", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.sqlCalls) > calls && !app.ensureBasicResult().running
	})

	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	stmt := `SELECT id FROM "logs_a"`
	f.sqlResults = map[string]QueryResult{
		stmt: {Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}}, Rows: [][]string{{"A"}}},
	}
	app.sql.advanceDraft = stmt
	tt.Frame()
	if err := tt.Click("查询"); err != nil {
		t.Fatalf("Click Advanced Query: %v", err)
	}
	pump(t, tt, sched, "advanced tab result", func() bool { return len(app.sql.tabs) == 1 && !app.activeSQLTab().running })
	f.mu.Lock()
	calls = len(f.sqlCalls)
	f.mu.Unlock()
	app.sql.lastRun = time.Now().Add(-2 * time.Second)
	app.maybeAutoRefreshSQL()
	pump(t, tt, sched, "advanced auto refresh", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.sqlCalls) > calls && !app.activeSQLTab().running
	})
	f.mu.Lock()
	last := f.sqlCalls[len(f.sqlCalls)-1]
	f.mu.Unlock()
	if last != stmt {
		t.Errorf("Advanced auto refresh ran %q, want active tab statement %q", last, stmt)
	}
}

// TestSQLSessionSavesSerializeInOrder guards the single save queue: snapshots
// written through it reach the controller in FIFO order, so an older queued
// snapshot can never overwrite a newer flush.
func TestSQLSessionSavesSerializeInOrder(t *testing.T) {
	app, _, _, f := newSQLAdvancedFixture(t)
	app.sql.where = "id > 1"
	first := app.sqlSessionSnapshot()
	app.sql.where = "id > 2"
	second := app.sqlSessionSnapshot()

	firstDone := app.enqueueSQLSessionSave(first)
	secondDone := app.enqueueSQLSessionSave(second)
	if err := <-firstDone; err != nil {
		t.Fatalf("first queued save: %v", err)
	}
	if err := <-secondDone; err != nil {
		t.Fatalf("second queued save: %v", err)
	}

	f.mu.Lock()
	saved := append([]config.SQLSession(nil), f.savedSQLSessions...)
	f.mu.Unlock()
	if len(saved) < 2 {
		t.Fatalf("saved sessions = %d, want at least 2", len(saved))
	}
	n := len(saved)
	if saved[n-2].Basic.Where != "id > 1" || saved[n-1].Basic.Where != "id > 2" {
		t.Errorf("queued saves out of order: %q then %q",
			saved[n-2].Basic.Where, saved[n-1].Basic.Where)
	}
}
