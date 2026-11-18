package rawlog

import (
	"bufio"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"tcp-log-collector/internal/logging"
	"tcp-log-collector/internal/storage"
)

// Log file naming and buffering parameters: same directory and timestamp format
// as the database files, with a .log extension, so they are not treated as
// database files by storage.ListFiles (which matches only logs_*.db).
const (
	logFilePrefix   = "logs_"
	logFileExt      = ".log"
	fileBufferSize  = 64 * 1024
	fileWriteRate   = 5
	maxFileAttempts = 1000
)

type fileWriterOptions struct {
	Dir       string
	Cron      string
	MaxSizeMB float64
	Logger    *slog.Logger
	Now       func() time.Time
}

// fileWriter writes whole batches of entries into a single text file and
// rotates by cron / size threshold. All methods are safe for concurrent use.
type fileWriter struct {
	mu        sync.Mutex
	dir       string
	sched     *storage.CronSchedule
	maxSizeMB float64
	logger    *slog.Logger
	now       func() time.Time
	limiter   *logging.RateLimiter

	file         *os.File
	buf          *bufio.Writer
	path         string
	size         int64
	nextRotation time.Time
	closed       bool
}

func parseSchedule(cronExpr string) (*storage.CronSchedule, error) {
	sched, err := storage.ParseCron(cronExpr)
	if err != nil {
		return nil, fmt.Errorf("rawlog: rotation cron: %w", err)
	}
	return sched, nil
}

func openFileWriter(opts fileWriterOptions) (*fileWriter, error) {
	if opts.Dir == "" {
		return nil, fmt.Errorf("rawlog: data directory is empty")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	sched, err := parseSchedule(opts.Cron)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("rawlog: create data directory: %w", err)
	}
	w := &fileWriter{
		dir:       opts.Dir,
		sched:     sched,
		maxSizeMB: opts.MaxSizeMB,
		logger:    opts.Logger,
		now:       opts.Now,
		limiter:   logging.NewRateLimiter(fileWriteRate),
	}
	if err := w.openLocked(w.now()); err != nil {
		return nil, err
	}
	return w, nil
}

// Write appends a batch of entries to the current file and flushes; it rotates first if needed.
func (w *fileWriter) Write(entries []Entry, now time.Time) {
	if len(entries) == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	if w.file == nil || w.shouldRotateLocked(now) {
		if err := w.openLocked(now); err != nil {
			if w.file == nil {
				w.warn("failed to open raw log file; batch dropped", "error", err)
				return
			}
			// Creating a new file during rotation failed: the old file is still
			// usable, so this batch continues writing to the current file (it may
			// exceed the size threshold; rotation is retried at the next batch boundary).
			w.warn("raw log rotation failed; writing this batch to the current file", "error", err)
		}
	}
	for _, e := range entries {
		n, err := w.buf.WriteString(e.Line())
		if err != nil {
			w.warn("failed to write raw log; batch dropped", "file", filepath.Base(w.path), "error", err)
			w.closeLocked()
			return
		}
		w.size += int64(n)
	}
	if err := w.buf.Flush(); err != nil {
		w.warn("failed to flush raw log", "file", filepath.Base(w.path), "error", err)
		w.closeLocked()
	}
}

// SetSchedule hot-updates the rotation schedule and size threshold.
func (w *fileWriter) SetSchedule(sched *storage.CronSchedule, maxSizeMB float64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sched = sched
	w.maxSizeMB = maxSizeMB
	w.nextRotation = sched.Next(w.now())
	w.logger.Info("raw log rotation configuration updated",
		"cron", sched.String(), "max_size_mb", maxSizeMB,
		"next_rotation", w.nextRotation.Format(time.RFC3339))
}

// Close flushes and closes the current file; it may be called repeatedly.
func (w *fileWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	return w.closeLocked()
}

// Path returns the current file name (for tests and diagnostics).
func (w *fileWriter) Path() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.path
}

func (w *fileWriter) shouldRotateLocked(now time.Time) bool {
	if w.file == nil {
		return true
	}
	if !w.nextRotation.IsZero() && !now.Before(w.nextRotation) {
		return true
	}
	if w.maxSizeMB > 0 && float64(w.size)/(1024*1024) >= w.maxSizeMB {
		return true
	}
	return false
}

// openLocked rotates to a new timestamped file. The new file is created first
// and the old file is closed only after success: if creation fails, the old
// handle is kept and the caller can fall back to writing the current file.
// The caller must hold the lock.
func (w *fileWriter) openLocked(now time.Time) error {
	path := w.uniquePathLocked(now)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("rawlog: create log file: %w", err)
	}
	prev := w.path
	w.closeLocked()
	w.file = f
	w.buf = bufio.NewWriterSize(f, fileBufferSize)
	w.path = path
	w.size = 0
	w.nextRotation = w.sched.Next(now)
	w.logger.Info("raw log file created",
		"file", filepath.Base(path), "previous", baseOrDash(prev),
		"next_rotation", w.nextRotation.Format(time.RFC3339))
	return nil
}

// closeLocked flushes and closes the current file (without changing the closed
// flag). The caller must hold the lock.
func (w *fileWriter) closeLocked() error {
	if w.buf != nil {
		if err := w.buf.Flush(); err != nil {
			w.warn("failed to flush raw log before closing", "file", filepath.Base(w.path), "error", err)
		}
		w.buf = nil
	}
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	if err != nil {
		w.warn("failed to close raw log", "file", filepath.Base(w.path), "error", err)
	}
	return err
}

// uniquePathLocked generates a log file path that does not conflict with
// existing files. The caller must hold the lock.
func (w *fileWriter) uniquePathLocked(now time.Time) string {
	base := logFilePrefix + now.In(time.Local).Format("20060102_150405")
	path := filepath.Join(w.dir, base+logFileExt)
	if !pathExists(path) {
		return path
	}
	for i := 1; i < maxFileAttempts; i++ {
		candidate := filepath.Join(w.dir, fmt.Sprintf("%s_%d%s", base, i, logFileExt))
		if !pathExists(candidate) {
			return candidate
		}
	}
	return filepath.Join(w.dir, fmt.Sprintf("%s_%d%s", base, time.Now().UnixNano(), logFileExt))
}

func (w *fileWriter) warn(msg string, args ...any) {
	if !w.limiter.Allow() {
		return
	}
	if n := w.limiter.TakeSuppressed(); n > 0 {
		args = append(args, "suppressed_logs", n)
	}
	w.logger.Warn(msg, args...)
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func baseOrDash(path string) string {
	if path == "" {
		return "-"
	}
	return filepath.Base(path)
}
