package rawlog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestWriter(t *testing.T, dir string, maxSizeMB float64, now time.Time) *fileWriter {
	t.Helper()
	w, err := openFileWriter(fileWriterOptions{
		Dir:       dir,
		Cron:      "0 0 1 1 *",
		MaxSizeMB: maxSizeMB,
		Logger:    discardLogger(),
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("openFileWriter: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func logFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), logFileExt) {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestFileWriterWritesEntry(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 8, 15, 0, 0, 0, time.Local)
	w := newTestWriter(t, dir, 0, now)

	e := Entry{Time: now, Source: "c1@1.2.3.4:5", Data: []byte("hi")}
	w.Write([]Entry{e}, now)

	if got, want := filepath.Base(w.Path()), "logs_20261108_150000.log"; got != want {
		t.Fatalf("file name = %q, want %q", got, want)
	}
	data, err := os.ReadFile(w.Path())
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if got, want := string(data), e.Line(); got != want {
		t.Fatalf("file content = %q, want %q", got, want)
	}
}

func TestFileWriterWritesMessageAndData(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 8, 15, 0, 0, 5*int(time.Millisecond), time.Local)
	w := newTestWriter(t, dir, 0, now)

	source := "c1@1.2.3.4:5"
	msg := Entry{Time: now, Source: source, Kind: KindMessage, Text: ConnectionText(source, true)}
	dat := Entry{Time: now, Source: source, Data: []byte("hi")}
	w.Write([]Entry{msg, dat}, now)

	data, err := os.ReadFile(w.Path())
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if got, want := string(data), msg.Line()+dat.Line(); got != want {
		t.Fatalf("file content = %q, want %q", got, want)
	}
	// One MSG line + two DAT lines = 3 newlines in total.
	if got := strings.Count(string(data), "\n"); got != 3 {
		t.Fatalf("newline count = %d, want 3: %q", got, string(data))
	}
}

func TestFileWriterRotatesOnSize(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 8, 15, 0, 0, 0, time.Local)
	// The threshold is smaller than one record, so a write is over the limit immediately.
	w := newTestWriter(t, dir, 1e-6, now)

	e := Entry{Time: now, Source: "s", Data: []byte("abc")}
	w.Write([]Entry{e}, now)
	w.Write([]Entry{e}, now)

	files := logFiles(t, dir)
	if len(files) != 2 {
		t.Fatalf("size-based rotation should produce 2 files, got %v", files)
	}
	if files[1] != "logs_20261108_150000_1.log" {
		t.Fatalf("rotation within the same second should append _1, got %v", files)
	}
}

func TestFileWriterRotatesOnCron(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 11, 8, 15, 0, 30, 0, time.Local)
	w, err := openFileWriter(fileWriterOptions{
		Dir:    dir,
		Cron:   "* * * * *",
		Logger: discardLogger(),
		Now:    func() time.Time { return base },
	})
	if err != nil {
		t.Fatalf("openFileWriter: %v", err)
	}
	defer w.Close()

	e := Entry{Time: base, Source: "s", Data: []byte("a")}
	w.Write([]Entry{e}, base)

	next := base.Add(35 * time.Second) // 15:01:05, past 15:01:00
	e.Time = next
	w.Write([]Entry{e}, next)

	files := logFiles(t, dir)
	if len(files) != 2 {
		t.Fatalf("cron-based rotation should produce 2 files, got %v", files)
	}
	if files[1] != "logs_20261108_150105.log" {
		t.Fatalf("new file name = %q", files[1])
	}
}

func TestFileWriterUniqueName(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 8, 15, 0, 0, 0, time.Local)
	w1 := newTestWriter(t, dir, 0, now)
	if got := filepath.Base(w1.Path()); got != "logs_20261108_150000.log" {
		t.Fatalf("first file name = %q", got)
	}
	w2 := newTestWriter(t, dir, 0, now)
	if got := filepath.Base(w2.Path()); got != "logs_20261108_150000_1.log" {
		t.Fatalf("a duplicate file name should append _1, got %q", got)
	}
}

func TestHubWritesBatchToFile(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	h := New(Options{
		BatchSize:     10,
		BatchInterval: time.Hour,
		Logger:        discardLogger(),
		Now:           func() time.Time { return now },
	})
	defer h.Close()
	if err := h.EnableFile(dir, "0 0 1 1 *", 0); err != nil {
		t.Fatalf("EnableFile: %v", err)
	}

	for i := 0; i < 10; i++ {
		h.Publish("c1@127.0.0.1:1", now, []byte{byte('A' + i)})
	}
	waitUntil(t, "file write", func() bool {
		files := logFiles(t, dir)
		if len(files) != 1 {
			return false
		}
		data, err := os.ReadFile(filepath.Join(dir, files[0]))
		return err == nil && strings.Count(string(data), "\n") == 20
	})
}
