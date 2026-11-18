package ui

import (
	"fmt"
	"testing"
	"time"

	"tcp-log-collector/internal/rawlog"
)

// makeRawEntries builds count numbered DAT test entries.
func makeRawEntries(count int) []RawEntry {
	entries := make([]RawEntry, count)
	for i := range entries {
		entries[i] = RawEntry{
			Seq: uint64(i + 1), Time: time.Now(), Source: "server@127.0.0.1:9000",
			Kind: rawlog.KindData, Data: []byte(fmt.Sprintf("line-%d", i)),
		}
	}
	return entries
}

// TestLogViewerDefaultRowLimit verifies that only 500 rows are kept by default:
// the oldest rows are evicted from the list and memory, while cumulative counters keep growing.
func TestLogViewerDefaultRowLimit(t *testing.T) {
	entries := makeRawEntries(600)
	var wantBytes uint64
	for _, e := range entries {
		wantBytes += uint64(len(e.Data))
	}
	f := &fakeController{
		status:     Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		rawEntries: entries,
	}
	app, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("日志浏览"); err != nil {
		t.Fatalf("Click Log Viewer: %v", err)
	}
	tt.Frame()

	if got := len(app.logs.rows); got != 500 {
		t.Fatalf("expected 500 rows by default, got %d", got)
	}
	if got := app.logs.rows[0].seq; got != 101 {
		t.Errorf("the oldest 100 rows should be evicted, first row seq = %d, want 101", got)
	}
	if got := app.logs.rows[len(app.logs.rows)-1].seq; got != 600 {
		t.Errorf("last row seq = %d, want 600", got)
	}
	if got := app.logs.totalEntries; got != 600 {
		t.Errorf("cumulative entry count = %d, want 600 (unaffected by the row limit)", got)
	}
	if got := app.logs.totalBytes; got != wantBytes {
		t.Errorf("cumulative bytes = %d, want %d", got, wantBytes)
	}
}

// TestLogViewerRowLimitChangeTrimsImmediately verifies that lowering the row limit
// on the settings page and saving trims the list immediately and persists the value to config.
func TestLogViewerRowLimitChangeTrimsImmediately(t *testing.T) {
	f := &fakeController{
		status:     Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		rawEntries: makeRawEntries(300),
	}
	app, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("日志浏览"); err != nil {
		t.Fatalf("Click Log Viewer: %v", err)
	}
	tt.Frame()
	if got := len(app.logs.rows); got != 300 {
		t.Fatalf("row count = %d, want 300", got)
	}

	// Use the settings page save path: load the form, change the field, save settings.
	app.loadSettings()
	app.set.logViewerRows = "100"
	app.saveSettings()
	tt.Frame()
	if got := len(app.logs.rows); got != 100 {
		t.Fatalf("row count after lowering the limit = %d, want 100", got)
	}
	if got := app.logs.rows[0].seq; got != 201 {
		t.Errorf("first row seq = %d, want 201", got)
	}
	f.mu.Lock()
	saved := f.settings.LogViewerRows
	f.mu.Unlock()
	if saved != 100 {
		t.Errorf("row limit setting was not persisted: %d", saved)
	}
}

// TestLogViewerClearReleasesBuffer verifies that Clear resets the list and the
// cumulative counters together with the background in-memory buffer.
func TestLogViewerClearReleasesBuffer(t *testing.T) {
	f := &fakeController{
		status:     Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		rawEntries: makeRawEntries(1),
	}
	app, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("日志浏览"); err != nil {
		t.Fatalf("Click Log Viewer: %v", err)
	}
	tt.Frame()
	if got := len(app.logs.rows); got != 1 {
		t.Fatalf("row count = %d, want 1", got)
	}
	if got := app.logs.totalEntries; got != 1 {
		t.Fatalf("cumulative entry count = %d, want 1", got)
	}

	if err := tt.Click("清空"); err != nil {
		t.Fatalf("Click Clear: %v", err)
	}
	tt.Frame()
	if got := len(app.logs.rows); got != 0 {
		t.Errorf("list row count after Clear = %d, want 0", got)
	}
	if got := app.logs.totalEntries; got != 0 {
		t.Errorf("cumulative entry count after Clear = %d, want 0", got)
	}
	if got := app.logs.totalBytes; got != 0 {
		t.Errorf("cumulative bytes after Clear = %d, want 0", got)
	}
	if got := app.logs.lastSeq; got != 1 {
		t.Errorf("lastSeq after Clear = %d, want 1", got)
	}
	f.mu.Lock()
	left := len(f.rawEntries)
	f.mu.Unlock()
	if left != 0 {
		t.Errorf("background buffer still has %d entries after Clear", left)
	}
}
