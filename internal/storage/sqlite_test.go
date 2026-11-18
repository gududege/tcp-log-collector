package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenWriterPragmas(t *testing.T) {
	ctx := context.Background()
	now, err := time.ParseInLocation("2006-01-02 15:04:05", "2026-11-05 12:00:00", time.Local)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), FileName(now))
	db, err := OpenWriter(ctx, path, 500)
	if err != nil {
		t.Fatalf("OpenWriter: %v", err)
	}
	defer db.Close()

	var journalMode string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Errorf("journal_mode = %q, want wal", journalMode)
	}

	var synchronous int
	if err := db.QueryRow("PRAGMA synchronous").Scan(&synchronous); err != nil {
		t.Fatalf("PRAGMA synchronous: %v", err)
	}
	if synchronous != 1 { // NORMAL = 1
		t.Errorf("synchronous = %d, want 1", synchronous)
	}

	var foreignKeys int
	if err := db.QueryRow("PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Errorf("foreign_keys = %d, want 1", foreignKeys)
	}

	var autocheckpoint int
	if err := db.QueryRow("PRAGMA wal_autocheckpoint").Scan(&autocheckpoint); err != nil {
		t.Fatalf("PRAGMA wal_autocheckpoint: %v", err)
	}
	if autocheckpoint != 500 {
		t.Errorf("wal_autocheckpoint = %d, want 500", autocheckpoint)
	}
}

func TestForeignKeyEnforced(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "logs_20260101_000000.db")
	db, err := OpenWriter(ctx, path, 0)
	if err != nil {
		t.Fatalf("OpenWriter: %v", err)
	}
	defer db.Close()

	if _, err := db.Exec(`CREATE TABLE parent (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatalf("create parent: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE child (
		id INTEGER PRIMARY KEY,
		pid INTEGER NOT NULL,
		FOREIGN KEY (pid) REFERENCES parent(id) ON DELETE CASCADE)`); err != nil {
		t.Fatalf("create child: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO child (pid) VALUES (1)`); err == nil {
		t.Fatalf("foreign key constraint not enforced: inserting an orphan child row should fail")
	}
}

func TestOpenReadOnlyRejectsWrites(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "logs_20260101_000000.db")

	w, err := OpenWriter(ctx, path, 0)
	if err != nil {
		t.Fatalf("OpenWriter: %v", err)
	}
	if _, err := w.Exec(`CREATE TABLE t (id INTEGER PRIMARY KEY, v TEXT)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := w.Exec(`INSERT INTO t (v) VALUES ('a')`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	ro, err := OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	defer ro.Close()

	var v string
	if err := ro.QueryRow(`SELECT v FROM t WHERE id = 1`).Scan(&v); err != nil {
		t.Fatalf("query: %v", err)
	}
	if v != "a" {
		t.Errorf("v = %q, want a", v)
	}
	if _, err := ro.Exec(`INSERT INTO t (v) VALUES ('b')`); err == nil {
		t.Errorf("read-only connection must not allow writes")
	}
	if _, err := ro.Exec(`DROP TABLE t`); err == nil {
		t.Errorf("read-only connection must not allow DDL")
	}
}

func TestListFilesAndLatest(t *testing.T) {
	dir := t.TempDir()
	names := []string{
		"logs_20260101_000000.db",
		"logs_20261101_000000.db",
		"logs_20261201_000000.db",
		"notes.txt",
		"logs_bad.db",
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := ListFiles(dir)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) != 3 {
		t.Fatalf("file count = %d, want 3: %+v", len(files), files)
	}
	if files[0].Name != "logs_20260101_000000.db" || files[2].Name != "logs_20261201_000000.db" {
		t.Errorf("incorrect ordering: %+v", files)
	}
	latest := files[len(files)-1]
	if latest.Name != "logs_20261201_000000.db" {
		t.Errorf("latest file = %s", latest.Name)
	}
	if _, ok := ParseFileName(latest.Name); !ok {
		t.Errorf("ParseFileName failed")
	}
}

func TestFileSizeIncludesWAL(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "logs_20260101_000000.db")
	db, err := OpenWriter(ctx, path, 0)
	if err != nil {
		t.Fatalf("OpenWriter: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE t (id INTEGER PRIMARY KEY, v BLOB)`); err != nil {
		t.Fatalf("create: %v", err)
	}
	payload := make([]byte, 64*1024)
	if _, err := db.Exec(`INSERT INTO t (v) VALUES (?)`, payload); err != nil {
		t.Fatalf("insert: %v", err)
	}
	// ListFiles' SizeMB covers the combined size of the main database and WAL (previously the semantics of FileSizeMB).
	found := false
	if list, err := ListFiles(filepath.Dir(path)); err != nil {
		t.Fatalf("ListFiles: %v", err)
	} else {
		for _, fi := range list {
			if fi.Path == path && fi.SizeMB > 0 {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("ListFiles did not report the file size")
	}
	if err := Checkpoint(ctx, db); err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() != 0 {
		t.Errorf("WAL was not truncated after checkpoint: %d bytes", fi.Size())
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}

func TestBuildDSNContainsPragmas(t *testing.T) {
	dsn := BuildDSN(`C:\temp dir\logs_20260101_000000.db`, 1000)
	for _, want := range []string{
		"journal_mode%28WAL%29", "synchronous%28NORMAL%29",
		"busy_timeout%285000%29", "foreign_keys%28ON%29",
		"wal_autocheckpoint%281000%29", "%20",
	} {
		if !strings.Contains(dsn, want) {
			t.Errorf("DSN %q is missing %q", dsn, want)
		}
	}
}

func TestEnsureSchemaMetaIdempotent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "logs_20260101_000000.db")
	db, err := OpenWriter(ctx, path, 0)
	if err != nil {
		t.Fatalf("OpenWriter: %v", err)
	}
	defer db.Close()
	for i := 0; i < 3; i++ {
		if err := EnsureSchemaMeta(ctx, db); err != nil {
			t.Fatalf("EnsureSchemaMeta #%d: %v", i, err)
		}
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='schema_meta'`).Scan(&n); err != nil {
		t.Fatalf("query: %v", err)
	}
	if n != 1 {
		t.Errorf("schema_meta table count = %d", n)
	}
}
