// Package logging provides application logging built on log/slog: logs are
// written to app_YYYYMMDD.log per day and the most recent N days are kept. No
// third-party rolling log library is used.
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Options describes the logging initialization parameters.
type Options struct {
	Dir      string
	Level    string
	KeepDays int
	Console  bool // whether to also write to stdout
}

// New initializes logging. The returned Closer closes the file on exit.
func New(opts Options) (*slog.Logger, io.Closer, error) {
	level, err := ParseLevel(opts.Level)
	if err != nil {
		return nil, nil, err
	}
	if opts.Dir == "" {
		return nil, nil, fmt.Errorf("logging: empty dir")
	}
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("logging: create dir: %w", err)
	}
	if opts.KeepDays > 0 {
		Cleanup(opts.Dir, opts.KeepDays, time.Now())
	}

	w := &dailyWriter{dir: opts.Dir, keepDays: opts.KeepDays}
	var out io.Writer = w
	if opts.Console {
		out = io.MultiWriter(os.Stdout, w)
	}
	handler := slog.NewTextHandler(out, &slog.HandlerOptions{Level: level})
	return slog.New(handler), w, nil
}

// ParseLevel parses a log level string.
func ParseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("logging: unknown level %q", s)
	}
}

// dailyWriter splits log files by local date.
type dailyWriter struct {
	mu       sync.Mutex
	dir      string
	keepDays int
	day      string
	file     *os.File
	closed   bool
}

func (w *dailyWriter) Write(p []byte) (int, error) {
	day := time.Now().Format("20060102")

	w.mu.Lock()
	defer w.mu.Unlock()

	// Late logs after Close (asynchronous callbacks during shutdown) are dropped
	// outright: otherwise Write would recreate the log file and nobody would
	// release the handle after the app closes.
	if w.closed {
		return len(p), nil
	}

	if w.file == nil || day != w.day {
		// New only prunes once at startup; a long-running instance would keep
		// every daily file forever, so each day rollover prunes again (a
		// first open has w.day == "" and New already covered it).
		if w.day != "" && w.keepDays > 0 {
			Cleanup(w.dir, w.keepDays, time.Now())
		}
		if w.file != nil {
			_ = w.file.Close()
			w.file = nil
		}
		path := filepath.Join(w.dir, "app_"+day+".log")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return 0, err
		}
		w.file = f
		w.day = day
	}
	return w.file.Write(p)
}

// Close closes the current file; subsequent writes are dropped. It is safe to
// call repeatedly.
func (w *dailyWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

// Cleanup deletes app_YYYYMMDD.log files in dir that are older than keepDays.
func Cleanup(dir string, keepDays int, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := now.AddDate(0, 0, -keepDays)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "app_") || !strings.HasSuffix(name, ".log") {
			continue
		}
		dayStr := strings.TrimSuffix(strings.TrimPrefix(name, "app_"), ".log")
		day, err := time.ParseInLocation("20060102", dayStr, time.Local)
		if err != nil {
			continue
		}
		// Only delete files strictly older than midnight at the start of the
		// cutoff day.
		if day.Before(time.Date(cutoff.Year(), cutoff.Month(), cutoff.Day(), 0, 0, 0, 0, time.Local)) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}
