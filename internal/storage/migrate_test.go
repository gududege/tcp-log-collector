package storage

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// makeOldDB creates a database file with legacy-format receive_time.
func makeOldDB(t *testing.T, dir, name string) string {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(dir, name)
	db, err := OpenWriter(ctx, path, 1000)
	if err != nil {
		t.Fatalf("OpenWriter: %v", err)
	}
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS sample (id INTEGER PRIMARY KEY, receive_time TEXT NOT NULL)`,
		`INSERT INTO sample (receive_time) VALUES ('2026-11-05T20:00:00.000Z')`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			_ = db.Close()
			t.Fatalf("prepare %s: %v", name, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close %s: %v", name, err)
	}
	return path
}

func countOldFormat(t *testing.T, path string) int {
	t.Helper()
	db, err := OpenReadOnly(context.Background(), path)
	if err != nil {
		t.Fatalf("OpenReadOnly %s: %v", path, err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM sample WHERE receive_time LIKE '%Z'`).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", path, err)
	}
	return n
}

// TestMigrateDirConvertsAllFilesAndWritesMarker verifies that both history and current files are migrated,
// and that the marker file prevents reopening them on the next startup.
func TestMigrateDirConvertsAllFilesAndWritesMarker(t *testing.T) {
	dir := t.TempDir()
	current := makeOldDB(t, dir, "logs_20261105_100000.db")
	history := makeOldDB(t, dir, "logs_20261104_100000.db")

	ctx := context.Background()
	calls := 0
	init := func(ctx context.Context, db *sql.DB) error {
		calls++
		_, err := db.ExecContext(ctx,
			`UPDATE sample SET receive_time = substr(receive_time, 1, 19) || '.' || substr(receive_time, 21, 3)
			 WHERE length(receive_time) = 24 AND substr(receive_time, 20, 1) = '.' AND substr(receive_time, 24, 1) = 'Z'`)
		return err
	}

	// The marker is written to the data root, not to the directory containing the database files.
	markerDir := t.TempDir()
	migrated, err := MigrateDir(ctx, dir, markerDir, 1000, 7, init, nil)
	if err != nil {
		t.Fatalf("MigrateDir: %v", err)
	}
	if migrated != 2 || calls != 2 {
		t.Fatalf("migrated=%d calls=%d, want 2/2", migrated, calls)
	}
	for _, path := range []string{current, history} {
		if n := countOldFormat(t, path); n != 0 {
			t.Errorf("%s still has %d rows in the legacy format", filepath.Base(path), n)
		}
	}
	if _, err := os.Stat(dataFormatMarkerPath(markerDir, 7)); err != nil {
		t.Errorf("marker file was not written: %v", err)
	}
	if _, err := os.Stat(dataFormatMarkerPath(dir, 7)); !os.IsNotExist(err) {
		t.Errorf("marker file must not be written to the database file directory: %v", err)
	}

	// The second call should skip immediately and open no files.
	calls = 0
	if migrated, err := MigrateDir(ctx, dir, markerDir, 1000, 7, init, nil); err != nil || migrated != 0 || calls != 0 {
		t.Errorf("repeated migration should be skipped: migrated=%d calls=%d err=%v", migrated, calls, err)
	}
}

// TestMigrateDirKeepsGoingAndRetriesOnFailure verifies that a single file failure does not affect other files,
// and that no marker is written (the next startup retries).
func TestMigrateDirKeepsGoingAndRetriesOnFailure(t *testing.T) {
	dir := t.TempDir()
	good := makeOldDB(t, dir, "logs_20261105_100000.db")
	bad := filepath.Join(dir, "logs_20261104_100000.db")
	if err := os.WriteFile(bad, []byte("not a sqlite database"), 0o644); err != nil {
		t.Fatal(err)
	}

	init := func(ctx context.Context, db *sql.DB) error {
		_, err := db.ExecContext(ctx,
			`UPDATE sample SET receive_time = substr(receive_time, 1, 19) || '.' || substr(receive_time, 21, 3)
			 WHERE length(receive_time) = 24 AND substr(receive_time, 20, 1) = '.' AND substr(receive_time, 24, 1) = 'Z'`)
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	migrated, err := MigrateDir(ctx, dir, dir, 1000, 7, init, nil)
	if err == nil {
		t.Fatalf("a corrupt file should cause an aggregated error")
	}
	if migrated != 1 {
		t.Errorf("migrated = %d, want 1", migrated)
	}
	if n := countOldFormat(t, good); n != 0 {
		t.Errorf("valid file was not migrated")
	}
	if _, err := os.Stat(dataFormatMarkerPath(dir, 7)); !os.IsNotExist(err) {
		t.Errorf("marker file must not be written on failure: %v", err)
	}
}

// TestNormalizeReceiveTimeLayoutConvertsLegacyFormats covers the v1 (with Z) and
// v4 (colon milliseconds) legacy formats, both normalized to dot milliseconds.
func TestNormalizeReceiveTimeLayoutConvertsLegacyFormats(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "logs_time.db")
	db, err := OpenWriter(ctx, path, 1000)
	if err != nil {
		t.Fatalf("OpenWriter: %v", err)
	}
	defer db.Close()

	inputs := []string{
		"2026-11-05T20:00:00.123Z",
		"2026-11-05T20:00:00:456",
		"2026-11-05T20:00:00.789",
		"not-a-time",
	}
	if _, err := db.ExecContext(ctx,
		`CREATE TABLE sample (id INTEGER PRIMARY KEY, receive_time TEXT NOT NULL)`); err != nil {
		t.Fatalf("create sample: %v", err)
	}
	for _, v := range inputs {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO sample (receive_time) VALUES (?)`, v); err != nil {
			t.Fatalf("insert %q: %v", v, err)
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := NormalizeReceiveTimeLayout(ctx, tx, "sample"); err != nil {
		_ = tx.Rollback()
		t.Fatalf("NormalizeReceiveTimeLayout: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	rows, err := db.QueryContext(ctx, `SELECT receive_time FROM sample ORDER BY id`)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got = append(got, v)
	}
	want := []string{
		"2026-11-05T20:00:00.123",
		"2026-11-05T20:00:00.456",
		"2026-11-05T20:00:00.789",
		"not-a-time",
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %q, want %q", i, got[i], want[i])
		}
	}
}
