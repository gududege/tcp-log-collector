package storage

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Rotation-related warning kinds, shown in the UI warning area.
const (
	WarningRotateFailed = "rotate_failed"
)

// ManagerOptions configures the storage manager.
type ManagerOptions struct {
	Dir               string
	CronExpr          string
	MaxSizeMB         float64
	WALAutoCheckpoint int
	Logger            *slog.Logger
	// InitSchema is called when a new database file is created; registered protocols create their tables here.
	InitSchema func(ctx context.Context, db *sql.DB) error
	// OnWarning is called when rotation fails (used for the Dashboard warning).
	// key is the i18n message identifier (the corresponding key in the language pack); args are template arguments.
	OnWarning func(kind, key string, args ...any)
	// Now allows tests to inject a clock.
	Now func() time.Time
	// OpenWriterFunc allows tests to inject the open logic; when nil, OpenWriter is used.
	OpenWriterFunc func(ctx context.Context, path string, walPages int) (*sql.DB, error)
}

// Snapshot is a storage-layer state snapshot for the Dashboard.
type Snapshot struct {
	File         string
	FilePath     string
	SizeMB       float64
	CreatedAt    time.Time
	NextRotation time.Time
}

// Manager holds the database file currently being written and rotates it by cron / file size.
// All write-connection operations happen in the Writer goroutine; Manager locks internally to support snapshot reads.
type Manager struct {
	opts ManagerOptions

	mu        sync.Mutex
	sched     *CronSchedule
	db        *sql.DB
	path      string
	createdAt time.Time
	nextCron  time.Time
	closed    bool
}

// OpenManager opens the latest database file to continue writing; per spec 7.4, if the cron
// trigger time has passed or the size threshold is exceeded, it rotates first. It creates a new file when the directory is empty.
func OpenManager(ctx context.Context, opts ManagerOptions) (*Manager, error) {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.InitSchema == nil {
		opts.InitSchema = func(ctx context.Context, db *sql.DB) error { return EnsureSchemaMeta(ctx, db) }
	}
	sched, err := ParseCron(opts.CronExpr)
	if err != nil {
		return nil, fmt.Errorf("rotation cron: %w", err)
	}
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}

	m := &Manager{opts: opts, sched: sched}
	now := opts.Now()

	files, err := ListFiles(opts.Dir)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		if err := m.createNewLocked(ctx, now); err != nil {
			return nil, err
		}
		return m, nil
	}

	latest := files[len(files)-1]
	db, err := m.openWriter(ctx, latest.Path)
	if err != nil {
		return nil, err
	}
	if err := opts.InitSchema(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init schema on %s: %w", latest.Name, err)
	}
	m.db = db
	m.path = latest.Path
	m.createdAt = latest.CreatedAt
	m.nextCron = m.nextRotationLocked(m.createdAt)

	opts.Logger.Info("opened existing database file",
		"file", latest.Name, "created_at", m.createdAt.Format(time.RFC3339),
		"next_rotation", formatTime(m.nextCron))

	// At startup, rotate before writing if the cron trigger time has passed or the size threshold is exceeded.
	if m.shouldRotateLocked(now) {
		if err := m.rotateLocked(ctx, now); err != nil {
			opts.Logger.Error("rotation at startup failed, continuing to write to the old file", "error", err)
		}
	}
	return m, nil
}

// DB returns the current write connection.
func (m *Manager) DB() *sql.DB {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.db
}

// File returns the current database file name.
func (m *Manager) File() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return filepath.Base(m.path)
}

// FilePath returns the full path of the current database file.
func (m *Manager) FilePath() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.path
}

// MaybeRotate is called by Writer at batch boundaries and rotates when necessary.
// When the previous rotation failed completely (neither the new nor the old file is usable)
// and the write connection was lost, it no longer returns early; instead it tries to recover
// at every batch boundary (spec 7.4 "retry at the next batch boundary"):
// rotateLocked tries to create a new file and then to reopen the old one, resuming writes if either succeeds.
func (m *Manager) MaybeRotate(ctx context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false, nil
	}
	now := m.opts.Now()
	if m.db == nil {
		m.opts.Logger.Warn("write connection unavailable, attempting to recover the database at batch boundary", "file", filepath.Base(m.path))
		if err := m.rotateLocked(ctx, now); err != nil {
			return false, err
		}
		return true, nil
	}
	if !m.shouldRotateLocked(now) {
		return false, nil
	}
	if err := m.rotateLocked(ctx, now); err != nil {
		return false, err
	}
	return true, nil
}

// SetRotation hot-updates the rotation config and immediately recomputes the next cron rotation time.
func (m *Manager) SetRotation(cronExpr string, maxSizeMB float64) error {
	sched, err := ParseCron(cronExpr)
	if err != nil {
		return fmt.Errorf("rotation cron: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sched = sched
	m.opts.CronExpr = cronExpr
	m.opts.MaxSizeMB = maxSizeMB
	m.nextCron = m.nextRotationLocked(m.opts.Now())
	m.opts.Logger.Info("rotation config updated",
		"cron", cronExpr, "max_size_mb", maxSizeMB,
		"next_rotation", formatTime(m.nextCron))
	return nil
}

// Snapshot returns the current file, size and next rotation time.
func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Snapshot{
		FilePath:     m.path,
		File:         filepath.Base(m.path),
		CreatedAt:    m.createdAt,
		NextRotation: m.nextCron,
	}
	if m.path != "" {
		s.SizeMB = fileSizeMB(m.path)
	}
	return s
}

// Close performs a final checkpoint and closes the database.
func (m *Manager) Close(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true
	if m.db == nil {
		return nil
	}
	if err := checkpointRetry(ctx, m.db, m.opts.Logger, filepath.Base(m.path)); err != nil {
		m.opts.Logger.Warn("checkpoint before close failed", "error", err)
	}
	err := m.db.Close()
	m.db = nil
	return err
}

// openWriter opens the write connection (replaceable by test injection). The caller must hold the lock.
func (m *Manager) openWriter(ctx context.Context, path string) (*sql.DB, error) {
	if m.opts.OpenWriterFunc != nil {
		return m.opts.OpenWriterFunc(ctx, path, m.opts.WALAutoCheckpoint)
	}
	return OpenWriter(ctx, path, m.opts.WALAutoCheckpoint)
}

// shouldRotateLocked reports whether rotation is needed. The caller must hold the lock.
func (m *Manager) shouldRotateLocked(now time.Time) bool {
	if !m.nextCron.IsZero() && !now.Before(m.nextCron) {
		return true
	}
	if m.opts.MaxSizeMB > 0 && m.path != "" && fileSizeMB(m.path) >= m.opts.MaxSizeMB {
		return true
	}
	return false
}

// createNewLocked creates a new database file and initializes the schema. The caller must hold the lock.
func (m *Manager) createNewLocked(ctx context.Context, now time.Time) error {
	path := m.uniquePathLocked(now)
	db, err := m.openWriter(ctx, path)
	if err != nil {
		return err
	}
	if err := m.opts.InitSchema(ctx, db); err != nil {
		_ = db.Close()
		_ = os.Remove(path)
		return fmt.Errorf("init schema on new file: %w", err)
	}
	m.db = db
	m.path = path
	m.createdAt = now
	m.nextCron = m.nextRotationLocked(now)
	m.opts.Logger.Info("created database file",
		"file", filepath.Base(path), "next_rotation", formatTime(m.nextCron))
	return nil
}

// rotateLocked performs a full rotation: checkpoint the old file → close → create a new file → create tables.
// If creating the new file fails, it reopens the old file to continue writing and raises a warning. The caller must hold the lock.
func (m *Manager) rotateLocked(ctx context.Context, now time.Time) error {
	oldPath := m.path
	oldName := filepath.Base(oldPath)

	if m.db != nil {
		if err := checkpointRetry(ctx, m.db, m.opts.Logger, oldName); err != nil {
			m.opts.Logger.Warn("checkpoint before rotation failed", "file", oldName, "error", err)
		}
		if err := closeWithRetry(m.db); err != nil {
			m.opts.Logger.Warn("failed to close old database", "file", oldName, "error", err)
		}
		m.db = nil
	}

	newPath := m.uniquePathLocked(now)
	db, err := m.openWriter(ctx, newPath)
	if err == nil {
		if schemaErr := m.opts.InitSchema(ctx, db); schemaErr != nil {
			_ = db.Close()
			err = fmt.Errorf("init schema on %s: %w", filepath.Base(newPath), schemaErr)
			// Also remove the WAL sidecar files to avoid leaving orphaned -wal/-shm files.
			_ = os.Remove(newPath)
			_ = os.Remove(newPath + "-wal")
			_ = os.Remove(newPath + "-shm")
		}
	}
	if err != nil {
		// The new file is unusable: go back to the old file to keep writing and retry at the next batch boundary.
		if reopen, reopenErr := m.openWriter(ctx, oldPath); reopenErr == nil {
			m.db = reopen
		} else {
			m.opts.Logger.Error("failed to reopen old database", "file", oldName, "error", reopenErr)
		}
		// The warning carries only the i18n template and arguments; the UI renders the text in the current language.
		m.opts.Logger.Error("database rotation failed", "file", oldName, "error", err)
		if m.opts.OnWarning != nil {
			m.opts.OnWarning(WarningRotateFailed,
				"Msg_Alert_RotateFailed", err, oldName)
		}
		return err
	}

	m.db = db
	m.path = newPath
	m.createdAt = now
	m.nextCron = m.sched.Next(now)
	m.opts.Logger.Info("database file rotated",
		"file", filepath.Base(newPath), "previous", oldName,
		"next_rotation", formatTime(m.nextCron))
	return nil
}

// nextRotationLocked computes the next cron rotation time; if the expression is syntactically
// valid but never matches (e.g. "0 0 31 2 *", no trigger time within the next 5 years), it
// returns the zero value and logs a Warn so that rotation does not silently stop working.
// The caller must hold the lock.
func (m *Manager) nextRotationLocked(from time.Time) time.Time {
	next := m.sched.Next(from)
	if next.IsZero() {
		m.opts.Logger.Warn("rotation cron expression has no trigger time within the next 5 years; cron rotation will not happen",
			"cron", m.sched.String())
	}
	return next
}

// uniquePathLocked generates a new database file path that does not conflict with existing files. The caller must hold the lock.
func (m *Manager) uniquePathLocked(now time.Time) string {
	name := FileName(now)
	path := filepath.Join(m.opts.Dir, name)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return path
	}
	base := name[:len(name)-len(".db")]
	for i := 1; i < 1000; i++ {
		candidate := filepath.Join(m.opts.Dir, fmt.Sprintf("%s_%d.db", base, i))
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
	return filepath.Join(m.opts.Dir, fmt.Sprintf("%s_%d.db", base, time.Now().UnixNano()))
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Format(time.RFC3339)
}

// closeWithRetry closes *sql.DB: in rare cases the first Close returns an error because
// connections are still being finalized; after brief retries (up to 3 attempts, 50ms apart)
// it gives up -- a leaked handle may make the old file temporarily undeletable/unopenable on
// Windows. Close is safe to call repeatedly.
func closeWithRetry(db *sql.DB) error {
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		if err = db.Close(); err == nil {
			return nil
		}
		if attempt < 3 {
			time.Sleep(50 * time.Millisecond)
		}
	}
	return err
}

// checkpointRetry runs wal_checkpoint(TRUNCATE): when a UI read-only connection holds a read
// transaction it returns busy; it retries briefly (up to 3 attempts, 200ms apart) and returns
// the error if it still fails. If the caller then closes the old database, the old file may
// retain an untruncated -wal.
func checkpointRetry(ctx context.Context, db *sql.DB, logger *slog.Logger, name string) error {
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		if err = Checkpoint(ctx, db); err == nil {
			return nil
		}
		logger.Warn("checkpoint did not complete, retrying later",
			"file", name, "attempt", attempt, "error", err)
		if attempt == 3 {
			break
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(200 * time.Millisecond):
		}
	}
	return err
}
