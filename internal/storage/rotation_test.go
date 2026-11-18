package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(t *testing.T, s string) *fakeClock {
	t.Helper()
	ts, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return &fakeClock{now: ts}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Set(ts time.Time) {
	c.mu.Lock()
	c.now = ts
	c.mu.Unlock()
}

// testInitSchema uses a simplified table schema to test rotation logic (the full schema is covered by integration tests).
func testInitSchema(ctx context.Context, db *sql.DB) error {
	if err := EnsureSchemaMeta(ctx, db); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS test_rows (
		id INTEGER PRIMARY KEY AUTOINCREMENT, v TEXT)`); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO schema_meta (plugin, version) VALUES ('test', 1)
		ON CONFLICT(plugin) DO UPDATE SET version = 1`)
	return err
}

type testManagerOpts struct {
	clock     *fakeClock
	cron      string
	maxSizeMB float64
	logger    *slog.Logger
	onWarning func(kind, key string, args ...any)
	open      func(ctx context.Context, path string, pages int) (*sql.DB, error)
}

func newTestManager(t *testing.T, dir string, o testManagerOpts) *Manager {
	t.Helper()
	if o.clock == nil {
		o.clock = newFakeClock(t, "2026-11-05 10:00:00")
	}
	if o.cron == "" {
		o.cron = "0 0 1 * *"
	}
	mgr, err := OpenManager(context.Background(), ManagerOptions{
		Dir:               dir,
		CronExpr:          o.cron,
		MaxSizeMB:         o.maxSizeMB,
		WALAutoCheckpoint: 1000,
		Logger:            o.logger,
		InitSchema:        testInitSchema,
		OnWarning:         o.onWarning,
		Now:               o.clock.Now,
		OpenWriterFunc:    o.open,
	})
	if err != nil {
		t.Fatalf("OpenManager: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close(context.Background()) })
	return mgr
}

func insertTestRow(t *testing.T, db *sql.DB, v string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO test_rows (v) VALUES (?)`, v); err != nil {
		t.Fatalf("insert: %v", err)
	}
}

func countTestRows(t *testing.T, path string) int {
	t.Helper()
	db, err := OpenReadOnly(context.Background(), path)
	if err != nil {
		t.Fatalf("OpenReadOnly %s: %v", path, err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM test_rows`).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// TestMaybeRotateRecoversAfterTotalFailure is a regression test: after the new file fails
// to be created and reopening the old file also fails (the write connection is lost),
// MaybeRotate must not short-circuit at db==nil -- it must retry and resume writing at
// the next batch boundary (spec 7.4).
func TestMaybeRotateRecoversAfterTotalFailure(t *testing.T) {
	clock := newFakeClock(t, "2026-11-05 10:00:00")
	dir := t.TempDir()
	var failOpen atomic.Bool
	var warns atomic.Int32
	mgr := newTestManager(t, dir, testManagerOpts{
		clock: clock,
		onWarning: func(kind, key string, args ...any) {
			if kind != WarningRotateFailed {
				t.Errorf("warning kind = %q", kind)
			}
			warns.Add(1)
		},
		open: func(ctx context.Context, path string, pages int) (*sql.DB, error) {
			if failOpen.Load() {
				return nil, errors.New("disk full")
			}
			return OpenWriter(ctx, path, pages)
		},
	})

	// Trigger rotation: neither the new nor the old file can be opened → the write connection is lost.
	failOpen.Store(true)
	clock.Set(clock.Now().AddDate(0, 1, 0)) // past the cron trigger time
	if _, err := mgr.MaybeRotate(context.Background()); err == nil {
		t.Fatalf("rotation should fail on disk failure")
	}
	if mgr.DB() != nil {
		t.Fatalf("write connection should have been lost")
	}
	if warns.Load() == 0 {
		t.Errorf("rotation failure should raise a warning")
	}

	// After recovery: MaybeRotate must retry and recover (the old implementation short-circuited here forever, only losing data).
	failOpen.Store(false)
	rotated, err := mgr.MaybeRotate(context.Background())
	if err != nil {
		t.Fatalf("recovery retry failed: %v", err)
	}
	if !rotated || mgr.DB() == nil {
		t.Fatalf("rotation did not recover: rotated=%v db=%v", rotated, mgr.DB() != nil)
	}
	insertTestRow(t, mgr.DB(), "after-recovery")
}

func TestOpenManagerCreatesNewFile(t *testing.T) {
	clock := newFakeClock(t, "2026-11-05 10:00:00")
	dir := t.TempDir()
	mgr := newTestManager(t, dir, testManagerOpts{clock: clock})

	snap := mgr.Snapshot()
	if want := FileName(clock.Now()); snap.File != want {
		t.Errorf("File = %q, want %q", snap.File, want)
	}
	wantNext := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	if !snap.NextRotation.Equal(wantNext) {
		t.Errorf("NextRotation = %v, want %v", snap.NextRotation, wantNext)
	}
	insertTestRow(t, mgr.DB(), "a")

	files, err := ListFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("file count = %d, want 1", len(files))
	}
	if countTestRows(t, files[0].Path) != 1 {
		t.Errorf("unexpected row count in new file")
	}
}

func TestMaybeRotateByCron(t *testing.T) {
	clock := newFakeClock(t, "2026-11-05 10:00:00")
	dir := t.TempDir()
	mgr := newTestManager(t, dir, testManagerOpts{clock: clock})
	oldPath := mgr.FilePath()
	insertTestRow(t, mgr.DB(), "old")

	if rotated, err := mgr.MaybeRotate(context.Background()); err != nil || rotated {
		t.Fatalf("should not rotate before the cron time: rotated=%v err=%v", rotated, err)
	}

	clock.Set(time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local))
	rotated, err := mgr.MaybeRotate(context.Background())
	if err != nil {
		t.Fatalf("MaybeRotate: %v", err)
	}
	if !rotated {
		t.Fatalf("should rotate once the cron time is reached")
	}
	newPath := mgr.FilePath()
	if newPath == oldPath {
		t.Fatalf("file path did not change after rotation")
	}
	if want := filepath.Join(dir, FileName(clock.Now())); newPath != want {
		t.Errorf("new file = %q, want %q", newPath, want)
	}
	insertTestRow(t, mgr.DB(), "new")

	if n := countTestRows(t, oldPath); n != 1 {
		t.Errorf("old file row count = %d, want 1", n)
	}
	if n := countTestRows(t, newPath); n != 1 {
		t.Errorf("new file row count = %d, want 1", n)
	}
	if snap := mgr.Snapshot(); !snap.NextRotation.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.Local)) {
		t.Errorf("NextRotation = %v, want 2027-01-01", snap.NextRotation)
	}
}

func TestMaybeRotateBySize(t *testing.T) {
	dir := t.TempDir()
	// The threshold is tiny, so even a newly created file (including schema pages) exceeds it.
	mgr := newTestManager(t, dir, testManagerOpts{maxSizeMB: 0.001})
	rotated, err := mgr.MaybeRotate(context.Background())
	if err != nil {
		t.Fatalf("MaybeRotate: %v", err)
	}
	if !rotated {
		t.Fatalf("should rotate when the size threshold is exceeded")
	}
	files, err := ListFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("file count = %d, want 2", len(files))
	}
}

func TestMaybeRotateBySizeDisabled(t *testing.T) {
	dir := t.TempDir()
	mgr := newTestManager(t, dir, testManagerOpts{maxSizeMB: 0})
	if rotated, err := mgr.MaybeRotate(context.Background()); err != nil || rotated {
		t.Fatalf("should not rotate by size when the size threshold is disabled: rotated=%v err=%v", rotated, err)
	}
}

func TestRotationFailureKeepsWritingOldFile(t *testing.T) {
	clock := newFakeClock(t, "2026-11-05 10:00:00")
	dir := t.TempDir()
	var fail atomic.Bool
	var oldPathMu sync.Mutex
	oldPath := ""

	open := func(ctx context.Context, path string, pages int) (*sql.DB, error) {
		oldPathMu.Lock()
		op := oldPath
		oldPathMu.Unlock()
		if fail.Load() && path != op {
			return nil, errors.New("injected create failure")
		}
		return OpenWriter(ctx, path, pages)
	}

	var warnings []string
	var warnMu sync.Mutex
	mgr := newTestManager(t, dir, testManagerOpts{
		clock: clock,
		open:  open,
		onWarning: func(kind, key string, args ...any) {
			warnMu.Lock()
			warnings = append(warnings, kind+": "+fmt.Sprintf(key, args...))
			warnMu.Unlock()
		},
	})

	oldPathMu.Lock()
	oldPath = mgr.FilePath()
	oldPathMu.Unlock()
	insertTestRow(t, mgr.DB(), "before")

	fail.Store(true)
	defer fail.Store(false)
	clock.Set(time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local))

	if _, err := mgr.MaybeRotate(context.Background()); err == nil {
		t.Fatalf("injected create failure should return an error")
	}
	if mgr.DB() == nil {
		t.Fatalf("should still hold the old file connection after a rotation failure")
	}
	insertTestRow(t, mgr.DB(), "after")

	if n := countTestRows(t, oldPath); n != 2 {
		t.Errorf("old file row count = %d, want 2 (keeps writing to the old file after rotation failure)", n)
	}
	warnMu.Lock()
	gotWarnings := len(warnings)
	warnMu.Unlock()
	if gotWarnings == 0 {
		t.Errorf("rotation failure should raise a warning")
	}
	files, err := ListFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Errorf("file count = %d, want 1", len(files))
	}
}

func TestStartupRotatesWhenCronPassed(t *testing.T) {
	clock := newFakeClock(t, "2026-11-05 10:00:00")
	dir := t.TempDir()

	mgr := newTestManager(t, dir, testManagerOpts{clock: clock})
	insertTestRow(t, mgr.DB(), "row")
	oldPath := mgr.FilePath()
	if err := mgr.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Restart after 12-01 has passed: it should rotate before writing.
	clock.Set(time.Date(2026, 12, 5, 8, 0, 0, 0, time.Local))
	mgr2 := newTestManager(t, dir, testManagerOpts{clock: clock})

	files, err := ListFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("file count after startup = %d, want 2", len(files))
	}
	if mgr2.FilePath() == oldPath {
		t.Errorf("should write to a new file after restart")
	}
	if n := countTestRows(t, oldPath); n != 1 {
		t.Errorf("old file row count = %d, want 1", n)
	}
	if want := filepath.Join(dir, FileName(clock.Now())); mgr2.FilePath() != want {
		t.Errorf("new file = %q, want %q", mgr2.FilePath(), want)
	}
}

func TestStartupNoRotationWhenNotNeeded(t *testing.T) {
	clock := newFakeClock(t, "2026-11-05 10:00:00")
	dir := t.TempDir()

	mgr := newTestManager(t, dir, testManagerOpts{clock: clock})
	insertTestRow(t, mgr.DB(), "row")
	oldPath := mgr.FilePath()
	if err := mgr.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}

	clock.Set(time.Date(2026, 11, 20, 8, 0, 0, 0, time.Local))
	mgr2 := newTestManager(t, dir, testManagerOpts{clock: clock})
	if mgr2.FilePath() != oldPath {
		t.Errorf("should not rotate when the cron time has not passed and the threshold is not exceeded: %q vs %q", mgr2.FilePath(), oldPath)
	}
	files, _ := ListFiles(dir)
	if len(files) != 1 {
		t.Errorf("file count = %d, want 1", len(files))
	}
	if n := countTestRows(t, oldPath); n != 1 {
		t.Errorf("old file row count = %d, want 1", n)
	}
}
