package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRateLimiterLimitsPerSecond(t *testing.T) {
	l := NewRateLimiter(3)
	for i := 0; i < 3; i++ {
		if !l.Allow() {
			t.Fatalf("entry %d should not be rate limited", i)
		}
	}
	for i := 0; i < 5; i++ {
		if l.Allow() {
			t.Fatalf("entries beyond the per-second limit should be rate limited")
		}
	}
	if n := l.TakeSuppressed(); n != 5 {
		t.Errorf("suppressed count = %d, want 5", n)
	}
	if n := l.TakeSuppressed(); n != 0 {
		t.Errorf("should reset to zero after taking, got %d", n)
	}
}

func TestRateLimiterWindowReset(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.Local)
	l := NewRateLimiter(1)
	l.now = func() time.Time { return now }

	if !l.Allow() {
		t.Fatal("the first entry should be allowed")
	}
	if l.Allow() {
		t.Fatal("the second entry should be rate limited")
	}
	now = now.Add(1100 * time.Millisecond)
	if !l.Allow() {
		t.Fatal("a new second should allow output")
	}
}

func TestRateLimiterSlidingWindowBoundary(t *testing.T) {
	// Sliding window semantics: no more than max entries in any 1-second window
	// across integer second boundaries. A fixed window implementation would let
	// 2x max through at the boundary; this test prevents a regression.
	now := time.Date(2026, 11, 5, 12, 0, 0, 500000000, time.Local) // 12:00:00.5
	l := NewRateLimiter(2)
	l.now = func() time.Time { return now }

	if !l.Allow() { // T0
		t.Fatal("entry 1 should be allowed")
	}
	now = now.Add(600 * time.Millisecond) // T0+0.6s
	if !l.Allow() {                       // entry 2: 2 within the window
		t.Fatal("entry 2 should be allowed")
	}
	now = now.Add(300 * time.Millisecond) // T0+0.9s
	if l.Allow() {                        // still 2 within the window: a fixed window would wrongly allow it
		t.Fatal("entry 3 should be rate limited under a sliding window (entry 1 has not left the 1-second window yet)")
	}
	now = now.Add(200 * time.Millisecond) // T0+1.1s: entry 1 has left the window
	if !l.Allow() {
		t.Fatal("should be allowed once entry 1 leaves the window")
	}
}

func TestNilRateLimiterAllowsAll(t *testing.T) {
	var l *RateLimiter
	if !l.Allow() {
		t.Error("a nil rate limiter should always allow")
	}
	if n := l.TakeSuppressed(); n != 0 {
		t.Errorf("nil rate limiter suppressed count = %d", n)
	}
}

func TestNewWritesDailyLogFile(t *testing.T) {
	dir := t.TempDir()
	logger, closer, err := New(Options{Dir: dir, Level: "debug", KeepDays: 14})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	logger.Debug("hello", "k", "v")
	if err := closer.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	name := "app_" + time.Now().Format("20060102") + ".log"
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	if !strings.Contains(string(data), "hello") {
		t.Errorf("log content is missing: %s", data)
	}
}

func TestNewRejectsUnknownLevel(t *testing.T) {
	if _, _, err := New(Options{Dir: t.TempDir(), Level: "verbose"}); err == nil {
		t.Errorf("an unknown level should return an error")
	}
}

func TestCleanupRemovesExpiredLogs(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.Local)
	files := map[string]bool{
		"app_20261001.log": true,  // 35 days old, should be deleted
		"app_20261104.log": false, // 1 day old, kept
		"app_20261105.log": false, // today, kept
		"other.txt":        false, // not a log file, kept
	}
	for name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	Cleanup(dir, 14, now)

	for name, shouldDelete := range files {
		_, err := os.Stat(filepath.Join(dir, name))
		if shouldDelete && err == nil {
			t.Errorf("%s should have been deleted", name)
		}
		if !shouldDelete && err != nil {
			t.Errorf("%s should not have been deleted: %v", name, err)
		}
	}
}
