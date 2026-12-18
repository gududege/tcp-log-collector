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

	table, ok := tt.AccessByRole(myui.RoleTable, "查询结果")
	if !ok {
		t.Fatalf("query results table not found: %v", tt.Texts())
	}
	// 2400 - 220 sidebar - 32 content padding - card padding leaves ~2100 DIP.
	if table.Bounds.W <= 1800 {
		t.Errorf("result table is %.1f DIP wide in a 2400 DIP window; SQL Explorer should fill it", table.Bounds.W)
	}
}

// TestSQLQueryConditionsAndButtonsShareRow verifies the Basic condition fields and the
// Query action share one row and fill the wide page.
func TestSQLQueryConditionsAndButtonsShareRow(t *testing.T) {
	tt := wideSQLWindow(t)

	fields, ok := tt.Access("字段")
	if !ok {
		t.Fatalf("fields field not found: %v", tt.Texts())
	}
	where, ok := tt.AccessByRole(myui.RoleTextField, "WHERE")
	if !ok {
		t.Fatalf("WHERE input not found: %v", tt.Texts())
	}
	order, ok := tt.AccessByRole(myui.RoleTextField, "ORDER BY")
	if !ok {
		t.Fatalf("ORDER BY input not found: %v", tt.Texts())
	}
	query, ok := tt.AccessByRole(myui.RoleButton, "查询")
	if !ok {
		t.Fatalf("query button not found: %v", tt.Texts())
	}

	if !(fields.Bounds.X < where.Bounds.X && where.Bounds.X < order.Bounds.X &&
		order.Bounds.X < query.Bounds.X) {
		t.Errorf("query row should go fields/WHERE/ORDER BY then query: %.1f %.1f %.1f %.1f",
			fields.Bounds.X, where.Bounds.X, order.Bounds.X, query.Bounds.X)
	}
	rowCenter := func(b myui.Rect) float32 { return b.Y + b.H/2 }
	baseY := rowCenter(fields.Bounds)
	for name, b := range map[string]myui.Rect{
		"WHERE": where.Bounds, "ORDER BY": order.Bounds, "查询": query.Bounds,
	} {
		if d := rowCenter(b) - baseY; d > 4 || d < -4 {
			t.Errorf("%s should share the conditions row: center offset %.1f", name, d)
		}
	}
	// On a wide window the condition fields expand instead of stopping at a cap.
	if order.Bounds.X < 1300 {
		t.Errorf("ORDER BY starts at %.1f DIP in a 2400 DIP window; the row should fill the width", order.Bounds.X)
	}
}
