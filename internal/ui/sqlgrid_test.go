package ui

import (
	"testing"
	"time"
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

	file, ok := tt.Find("数据库文件")
	if !ok {
		t.Fatalf("database file label not found: %v", tt.Texts())
	}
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

	// The three labels in the second row should share a line (same Y) and go left to right: fields, WHERE, ORDER BY.
	if d := where.Y - fields.Y; d > 1 || d < -1 {
		t.Errorf("fields and WHERE should be on the same row: fields.Y=%.1f where.Y=%.1f", fields.Y, where.Y)
	}
	if d := order.Y - fields.Y; d > 1 || d < -1 {
		t.Errorf("fields and ORDER BY should be on the same row: fields.Y=%.1f order.Y=%.1f", fields.Y, order.Y)
	}
	if !(fields.X < where.X && where.X < order.X) {
		t.Errorf("second row order should be fields/WHERE/ORDER BY: %.1f %.1f %.1f",
			fields.X, where.X, order.X)
	}
	// The file/data-table labels in the first row should be above the second row.
	if fields.Y <= file.Y {
		t.Errorf("fields should be below the first row: file.Y=%.1f fields.Y=%.1f", file.Y, fields.Y)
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
	if limit.Y <= fields.Y {
		t.Errorf("LIMIT should be in the paging bar below the query bar: fields.Y=%.1f limit.Y=%.1f",
			fields.Y, limit.Y)
	}
	if app.sql.limit != "100" {
		t.Errorf("LIMIT input value = %q, want 100", app.sql.limit)
	}
	if app.sql.total != 42 || len(app.sql.result.Rows) != 1 {
		t.Errorf("unexpected result state: total=%d rows=%d", app.sql.total, len(app.sql.result.Rows))
	}
	if !app.sql.rows.VirtualColumns {
		t.Errorf("the SQL result table should build only the columns in view")
	}
}
