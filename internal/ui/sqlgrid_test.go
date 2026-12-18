package ui

import (
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

// TestSQLQueryGridLayout verifies the query bar grid: the first row holds the
// database file and data table, the second row goes left to right from fields to
// WHERE to ORDER BY (COUNT was removed), and the LIMIT input remains in the paging bar below.
func TestSQLQueryGridLayout(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
		sqlRes: QueryResult{
			Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}, {Name: "descr", Type: "TEXT"}},
			Rows:    [][]string{{"7", "alpha"}},
			Total:   42,
			Elapsed: 3 * time.Millisecond,
		},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "SQL result display", func() bool { return tt.HasText("alpha") })

	file, ok := tt.Find("DATABASE")
	if !ok {
		t.Fatalf("database file label not found: %v", tt.Texts())
	}
	folder, ok := tt.Find("FIELDS")
	if !ok {
		t.Fatalf("fields label not found: %v", tt.Texts())
	}
	fieldBox, ok := tt.Access("字段")
	if !ok {
		t.Fatalf("fields box not found: %v", tt.Texts())
	}
	where, ok := tt.AccessByRole(myui.RoleTextField, "WHERE")
	if !ok {
		t.Fatalf("WHERE input not found: %v", tt.Texts())
	}
	order, ok := tt.AccessByRole(myui.RoleTextField, "ORDER BY")
	if !ok {
		t.Fatalf("ORDER BY input not found: %v", tt.Texts())
	}
	whereLabel, ok := tt.Find("WHERE")
	if !ok {
		t.Fatalf("WHERE label not found: %v", tt.Texts())
	}
	orderLabel, ok := tt.Find("ORDER BY")
	if !ok {
		t.Fatalf("ORDER BY label not found: %v", tt.Texts())
	}

	// The three condition fields share one row and go left to right: fields, WHERE, ORDER BY.
	centerY := func(b myui.Rect) float32 { return b.Y + b.H/2 }
	for name, b := range map[string]myui.Rect{"WHERE": where.Bounds, "ORDER BY": order.Bounds} {
		if d := centerY(b) - centerY(fieldBox.Bounds); d > 2 || d < -2 {
			t.Errorf("fields and %s should be on the same row: offset %.1f", name, d)
		}
	}
	if !(fieldBox.Bounds.X < whereLabel.X && whereLabel.X < orderLabel.X) {
		t.Errorf("condition row order should be fields/WHERE/ORDER BY: %.1f %.1f %.1f",
			fieldBox.Bounds.X, whereLabel.X, orderLabel.X)
	}
	if !(fieldBox.Bounds.X < where.Bounds.X && where.Bounds.X < order.Bounds.X) {
		t.Errorf("condition inputs should go left to right: %.1f %.1f %.1f",
			fieldBox.Bounds.X, where.Bounds.X, order.Bounds.X)
	}
	// The file/data-table labels in the header should be above the condition row.
	if fieldBox.Bounds.Y <= file.Y {
		t.Errorf("fields should be below the header row: file.Y=%.1f fields.Y=%.1f", file.Y, fieldBox.Bounds.Y)
	}
	if folder.Y <= file.Y {
		t.Errorf("the Fields caption should be below the header row: file.Y=%.1f fields.Y=%.1f", file.Y, folder.Y)
	}
	// COUNT was removed.
	if _, ok := tt.Find("COUNT"); ok {
		t.Errorf("the query bar should no longer show COUNT")
	}
	// LIMIT is still in the paging bar (below the query bar).
	limit, ok := tt.Find("LIMIT")
	if !ok {
		t.Fatalf("paging bar does not show the LIMIT label: %v", tt.Texts())
	}
	if limit.Y <= fieldBox.Bounds.Y+fieldBox.Bounds.H {
		t.Errorf("LIMIT should be in the paging bar below the query bar: fields bottom=%.1f limit.Y=%.1f",
			fieldBox.Bounds.Y+fieldBox.Bounds.H, limit.Y)
	}
	if app.sql.limit != "100" {
		t.Errorf("LIMIT input value = %q, want 100", app.sql.limit)
	}
	if app.activeSQLTab().total != 42 || len(app.activeSQLTab().result.Rows) != 1 {
		t.Errorf("unexpected result state: total=%d rows=%d", app.activeSQLTab().total, len(app.activeSQLTab().result.Rows))
	}
	if !app.activeSQLTab().rows.VirtualColumns {
		t.Errorf("the SQL result table should build only the columns in view")
	}
}
