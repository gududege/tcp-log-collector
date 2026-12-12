package ui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"tcp-log-collector/internal/storage"
)

func TestCountStatementDropsTopLevelOrderBy(t *testing.T) {
	cases := []struct{ name, stmt, wantKey string }{
		{
			name:    "canonical statement",
			stmt:    `SELECT * FROM "protocol_csv_ascii" ORDER BY id DESC`,
			wantKey: `SELECT * FROM "protocol_csv_ascii"`,
		},
		{
			name:    "lowercase keywords",
			stmt:    `select id from t order by id desc`,
			wantKey: `select id from t`,
		},
		{
			name:    "order by keeps the trailing limit",
			stmt:    `SELECT * FROM t ORDER BY id DESC LIMIT 3`,
			wantKey: `SELECT * FROM t LIMIT 3`,
		},
		{
			name:    "limit and offset are kept",
			stmt:    `SELECT * FROM t ORDER BY id LIMIT 100 OFFSET 200`,
			wantKey: `SELECT * FROM t LIMIT 100 OFFSET 200`,
		},
		{
			name:    "nested order by is untouched",
			stmt:    `SELECT * FROM (SELECT * FROM t ORDER BY id) ORDER BY id DESC`,
			wantKey: `SELECT * FROM (SELECT * FROM t ORDER BY id)`,
		},
		{
			name:    "order by inside a literal is untouched",
			stmt:    `SELECT * FROM t WHERE event LIKE '%ORDER BY%' ORDER BY id DESC`,
			wantKey: `SELECT * FROM t WHERE event LIKE '%ORDER BY%'`,
		},
		{
			name:    "no order by",
			stmt:    `SELECT * FROM t WHERE id > 10`,
			wantKey: `SELECT * FROM t WHERE id > 10`,
		},
		{
			name:    "order by inside a block comment is not a clause",
			stmt:    `SELECT * FROM t /* ORDER BY x */`,
			wantKey: `SELECT * FROM t /* ORDER BY x */`,
		},
		{
			name:    "clauses written in a line comment are ignored",
			stmt:    "SELECT * FROM t -- LIMIT 10\nORDER BY id",
			wantKey: "SELECT * FROM t -- LIMIT 10",
		},
		{
			name:    "trailing line comment goes with the order by",
			stmt:    "SELECT * FROM t ORDER BY id -- LIMIT 10",
			wantKey: "SELECT * FROM t",
		},
		{
			name:    "block comment between order by and limit goes with the order by",
			stmt:    `SELECT * FROM t ORDER BY id /* note */ LIMIT 5`,
			wantKey: `SELECT * FROM t LIMIT 5`,
		},
		{
			name:    "block comment before order by stays",
			stmt:    `SELECT * FROM t /* WHERE x */ ORDER BY id`,
			wantKey: `SELECT * FROM t /* WHERE x */`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			count, key := countStatement(tc.stmt)
			if key != tc.wantKey {
				t.Errorf("cache key = %q, want %q", key, tc.wantKey)
			}
			if want := "SELECT COUNT(*) FROM (\n" + tc.wantKey + "\n)"; count != want {
				t.Errorf("count statement = %q, want %q", count, want)
			}
		})
	}
}

// TestCountStatementKeepsHandWrittenLimit guards the row-count semantics of handwritten SQL:
// stripping ORDER BY must not strip the LIMIT either.
func TestCountStatementKeepsHandWrittenLimit(t *testing.T) {
	_, key := countStatement("SELECT id FROM protocol_csv_ascii ORDER BY id LIMIT 3")
	if !strings.Contains(strings.ToUpper(key), "LIMIT 3") {
		t.Fatalf("count cache key dropped the LIMIT: %q", key)
	}
	if strings.Contains(strings.ToUpper(key), "ORDER BY") {
		t.Fatalf("count cache key kept the ORDER BY: %q", key)
	}
}

// TestBackendRunSQLPageTotalCache verifies that the total is reused between identical queries and
// invalidated as soon as the writer commits a new row.
func TestBackendRunSQLPageTotalCache(t *testing.T) {
	b, a, _ := newTestBackend(t)
	for i := 1; i <= 3; i++ {
		insertLog(t, a, i, "Info", "PLC1", "E1", "row")
	}
	ctx := context.Background()
	stmt := "SELECT * FROM protocol_csv_ascii ORDER BY id DESC"

	first, err := b.RunSQLPage(ctx, "", stmt, 1, 2, 5*time.Second)
	if err != nil {
		t.Fatalf("RunSQLPage: %v", err)
	}
	if first.Total != 3 {
		t.Fatalf("total = %d, want 3", first.Total)
	}

	// Page 2 with the same statement must reuse the cached total.
	second, err := b.RunSQLPage(ctx, "", stmt, 2, 2, 5*time.Second)
	if err != nil {
		t.Fatalf("RunSQLPage page 2: %v", err)
	}
	if second.Total != 3 {
		t.Fatalf("cached total = %d, want 3", second.Total)
	}
	b.countMu.Lock()
	entries := len(b.counts)
	b.countMu.Unlock()
	if entries != 1 {
		t.Fatalf("count cache size = %d, want 1", entries)
	}

	// A commit from the writer changes data_version, so the next query must count again.
	insertLog(t, a, 4, "Info", "PLC1", "E1", "row")
	third, err := b.RunSQLPage(ctx, "", stmt, 1, 2, 5*time.Second)
	if err != nil {
		t.Fatalf("RunSQLPage after insert: %v", err)
	}
	if third.Total != 4 {
		t.Fatalf("total after insert = %d, want 4 (stale cache entry?)", third.Total)
	}
}

// BenchmarkLargeDBCount compares the old counting wrapper with the optimized one on a real
// database file. Point TCP_LOG_BENCH_DB at a logs_*.db file and run:
//
//	TCP_LOG_BENCH_DB=W:\Temp\logs_20261207_082700.db go test ./internal/ui -run XXX -bench LargeDBCount -benchtime 3x
func BenchmarkLargeDBCount(b *testing.B) {
	path := os.Getenv("TCP_LOG_BENCH_DB")
	if path == "" {
		b.Skip("set TCP_LOG_BENCH_DB to a logs_*.db file to benchmark a real database")
	}
	db, err := storage.OpenReadOnly(context.Background(), path)
	if err != nil {
		b.Fatalf("OpenReadOnly: %v", err)
	}
	defer db.Close()

	stmt := `SELECT * FROM "protocol_csv_ascii" ORDER BY id DESC`
	countStmt, _ := countStatement(stmt)
	oldStmt := "SELECT COUNT(*) FROM (\n" + stmt + "\n)"

	run := func(name, sql string) {
		b.Run(name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				var n int64
				if err := db.QueryRow(sql).Scan(&n); err != nil {
					b.Fatalf("count: %v", err)
				}
				if n == 0 {
					b.Fatalf("count returned 0 rows")
				}
			}
		})
	}
	run("old-wrapper-with-order-by", oldStmt)
	run("new-wrapper-no-order-by", countStmt)
	run("plain-count", `SELECT COUNT(*) FROM "protocol_csv_ascii"`)

	b.Run("page-query", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			rows, err := db.Query(stmt + " LIMIT 100 OFFSET 0")
			if err != nil {
				b.Fatalf("page query: %v", err)
			}
			for rows.Next() {
			}
			if err := rows.Err(); err != nil {
				b.Fatalf("page query rows: %v", err)
			}
			_ = rows.Close()
		}
	})
}
