package ui

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

// metaProbeController counts schema requests and can make TableColumns fail;
// it verifies two metadata behaviors: failure-retry throttling and table-list auto-correction.
type metaProbeController struct {
	*fakeController
	tableCalls  int32
	columnCalls int32
	columnErr   error
}

func (p *metaProbeController) Tables(ctx context.Context, file string) ([]string, error) {
	atomic.AddInt32(&p.tableCalls, 1)
	return p.fakeController.Tables(ctx, file)
}

func (p *metaProbeController) TableColumns(ctx context.Context, file, table string) ([]TableColumn, error) {
	atomic.AddInt32(&p.columnCalls, 1)
	if p.columnErr != nil {
		return nil, p.columnErr
	}
	return p.fakeController.TableColumns(ctx, file, table)
}

// newSQLMetaApp opens the SQL Explorer page and returns the App, Tester, and scheduler.
func newSQLMetaApp(t *testing.T, p *metaProbeController) (*App, *myui.Tester, *testScheduler) {
	t.Helper()
	p.settings = Settings{
		QueueSize: 10000, BatchSize: 500, BatchIntervalMS: 500, WALAutoCheckpoint: 1000,
		Cron: "0 0 1 * *", MaxSizeMB: 0, LogLevel: "info", LogKeepDays: 14,
		SQLTimeoutSeconds: 30, SQLMaxRows: 10000, LogViewerRows: 500, Language: "zh",
		UI: UIPreferences{
			Appearance: "light", Density: "standard", ZebraRows: true,
			TableView: false, TabularNumbers: true, StatusBarMode: "standard",
		},
	}
	app := New(p)
	sched := &testScheduler{}
	app.SetUpdateFunc(sched.Post)
	tt := myui.NewTester(app.View, 1280, 800)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("open SQL Explorer page: %v", err)
	}
	return app, tt, sched
}

// TestSQLTableSwitchRunsQuery covers the data table dropdown: after selecting a
// new table, the table name, the statement, and the actually executed SQL must all follow.
func TestSQLTableSwitchRunsQuery(t *testing.T) {
	f := &fakeController{
		status:  Status{Running: true, DBFile: "logs.db"},
		files:   []DBFile{{Name: "logs.db"}},
		tables:  []string{"logs_a", "logs_b"},
		columns: []TableColumn{{Name: "id", Type: "INTEGER", PK: true}},
	}
	p := &metaProbeController{fakeController: f}
	app, tt, sched := newSQLMetaApp(t, p)
	for i := 0; i < 10; i++ {
		sched.Drain()
		tt.Frame()
	}
	if _, ok := tt.Find("TABLE"); !ok {
		t.Fatalf("data table dropdown not found: %v", tt.Texts())
	}
	if err := tt.Click("logs_a"); err != nil {
		t.Fatalf("expand table dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click("logs_b"); err != nil {
		t.Fatalf("select logs_b: %v", err)
	}
	pump(t, tt, sched, "query the new table after switching", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return strings.Contains(f.lastSQLStmt, "logs_b")
	})
	f.mu.Lock()
	last := f.lastSQLStmt
	f.mu.Unlock()
	if app.sql.tableSel != "logs_b" {
		t.Errorf("tableSel = %q, want logs_b", app.sql.tableSel)
	}
	if !strings.Contains(app.sql.stmt, "logs_b") {
		t.Errorf("statement did not follow the table switch: %q", app.sql.stmt)
	}
	if !strings.Contains(last, "logs_b") {
		t.Errorf("executed SQL did not follow the table switch: %q", last)
	}
	if app.activeSQLTab().page != 1 {
		t.Errorf("should return to page 1 after switching tables, page = %d", app.activeSQLTab().page)
	}
}

// TestSQLMetadataRetryIsThrottled covers a schema load failure: it must not
// retry every frame; a new request is allowed only after the backoff expires.
func TestSQLMetadataRetryIsThrottled(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db"}, files: []DBFile{{Name: "logs.db"}}}
	p := &metaProbeController{fakeController: f, columnErr: errors.New("table not found: logs_a")}
	app, tt, sched := newSQLMetaApp(t, p)
	for i := 0; i < 60; i++ {
		sched.Drain()
		tt.Frame()
	}
	if got := atomic.LoadInt32(&p.tableCalls); got != 1 {
		t.Errorf("Tables calls within 60 frames = %d, want 1 (failures should back off)", got)
	}
	if got := atomic.LoadInt32(&p.columnCalls); got != 1 {
		t.Errorf("TableColumns calls within 60 frames = %d, want 1 (failures should back off)", got)
	}
	if app.sql.metaErr == "" {
		t.Errorf("a column load failure should be recorded as an error")
	}
	// Backoff expired (move the deadline into the past to avoid depending on real time).
	app.sql.metaRetry = time.Now().Add(-time.Second)
	tt.Frame()
	pump(t, tt, sched, "retry after backoff expires", func() bool {
		return atomic.LoadInt32(&p.columnCalls) >= 2
	})
}

// TestSQLTableAutoCorrectRunsQuery covers the case where the current table is
// not in the file's table list: it automatically selects the first table and reruns the query against it.
func TestSQLTableAutoCorrectRunsQuery(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs.db"},
		files:  []DBFile{{Name: "logs.db"}},
		tables: []string{"logs_b"},
	}
	p := &metaProbeController{fakeController: f}
	app, tt, sched := newSQLMetaApp(t, p)
	pump(t, tt, sched, "rerun query after auto-correcting the table name", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return strings.Contains(f.lastSQLStmt, "logs_b")
	})
	if app.sql.tableSel != "logs_b" {
		t.Errorf("tableSel = %q, want it corrected to logs_b", app.sql.tableSel)
	}
	if app.sql.metaErr != "" {
		t.Errorf("no stale table error should remain after correcting the table name: %q", app.sql.metaErr)
	}
}

// TestSQLRunQueuesWhileRunning ensures that runs triggered while a query is in
// flight (table switch, paging) are not dropped but rerun after the current query finishes.
func TestSQLRunQueuesWhileRunning(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db"}, files: []DBFile{{Name: "logs.db"}}}
	p := &metaProbeController{fakeController: f}
	app, _, _ := newSQLMetaApp(t, p)
	app.activeSQLTab().running = true
	app.activeSQLTab().page = 3
	app.runSQL(false)
	if app.sql.filterDue.IsZero() {
		t.Fatalf("calling runSQL while a query is running should schedule a follow-up run")
	}
	if app.activeSQLTab().page != 3 {
		t.Errorf("queuing should not change the page number, page = %d", app.activeSQLTab().page)
	}
	app.activeSQLTab().page = 3
	app.runSQL(true)
	if app.activeSQLTab().page != 1 {
		t.Errorf("resetPage should still return to page 1 when queuing, page = %d", app.activeSQLTab().page)
	}
}
