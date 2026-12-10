package ui

import (
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

// TestContentCapFollowsPage pins the width policy: data pages fill the window,
// while forms and prose keep contentMaxWidth so controls and lines stay readable.
func TestContentCapFollowsPage(t *testing.T) {
	for _, tc := range []struct {
		page Page
		cap  float32
	}{
		{PageDashboard, 0},
		{PageLogViewer, 0},
		{PageSQLExplorer, 0},
		{PageConnections, contentMaxWidth},
		{PageProtocols, contentMaxWidth},
		{PageVariables, contentMaxWidth},
		{PageSettings, contentMaxWidth},
	} {
		if got := contentCap(tc.page); got != tc.cap {
			t.Errorf("contentCap(%s) = %v, want %v", pageIDs[tc.page], got, tc.cap)
		}
	}
}

// wideSQLWindow renders SQL Explorer with one small result in a 2400 DIP window,
// so layout assertions see the geometry a wide screen gives the page.
func wideSQLWindow(t *testing.T) *myui.Tester {
	t.Helper()
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
		sqlRes: QueryResult{
			Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}, {Name: "descr", Type: "TEXT"}},
			Rows:    [][]string{{"7", "alpha"}},
			Total:   1,
			Elapsed: 3 * time.Millisecond,
		},
	}
	_, tt, sched := newUIForTest(t, f)
	tt.SetSize(2400, 900)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "SQL result display", func() bool { return tt.HasText("alpha") })
	tt.Frame()
	return tt
}

// TestRawLogTableRenders guards the Log Viewer table's combination of a fixed
// column set and the flexible Message column: MyGo 0.11.1 panics while laying
// out a Frozen column beside one sharing the room left, so this renders a frame
// and fails loudly if a Frozen column comes back.
func TestRawLogTableRenders(t *testing.T) {
	f := &fakeController{
		status:   Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		settings: Settings{Language: "en"},
	}
	app, _, _ := newUIForTest(t, f)

	var state myui.ListState
	tt := myui.NewTester(func(c *myui.Context) {
		myui.Table(c, &state, app.rawTableColumns(c), 1, func(row, col int) {
			myui.Text(c, "cell")
		}).Label("logs").Fill()
	}, 900, 600)
	tt.Frame()
	tt.Frame()
}

// TestSQLEditorFillsWideWindow verifies the content cap no longer applies to the
// data pages: the result table grows with the window instead of stopping at 1280 DIP.
func TestSQLEditorFillsWideWindow(t *testing.T) {
	tt := wideSQLWindow(t)

	table, ok := tt.Find("查询结果")
	if !ok {
		t.Fatalf("query results table not found: %v", tt.Texts())
	}
	// 2400 - 220 sidebar - 32 content padding - card padding leaves ~2100 DIP.
	if table.W <= 1800 {
		t.Errorf("result table is %.1f DIP wide in a 2400 DIP window; SQL Explorer should fill it", table.W)
	}
}

// TestSQLQueryGridStaysCapped verifies the query conditions stay a readable form
// on a wide screen: the grid stops at its own measure, so the third column does
// not run off to the far right, while the result table above fills the page.
func TestSQLQueryGridStaysCapped(t *testing.T) {
	tt := wideSQLWindow(t)

	fields, ok := tt.Find("字段")
	if !ok {
		t.Fatalf("fields label not found: %v", tt.Texts())
	}
	where, ok := tt.Find("WHERE")
	if !ok {
		t.Fatalf("WHERE label not found: %v", tt.Texts())
	}
	order, ok := tt.Find("ORDER BY")
	if !ok {
		t.Fatalf("ORDER BY label not found: %v", tt.Texts())
	}

	if !(fields.X < where.X && where.X < order.X) {
		t.Errorf("query fields should stay left to right: %.1f %.1f %.1f", fields.X, where.X, order.X)
	}
	// Uncapped, the third column would start around 1670 DIP; the Rem(72) grid
	// cap puts it near 1020.
	if order.X >= 1300 {
		t.Errorf("ORDER BY starts at %.1f DIP in a 2400 DIP window; the query grid should be capped", order.X)
	}
}
