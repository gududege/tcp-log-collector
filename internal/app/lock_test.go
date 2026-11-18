package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeLockFile writes a lock file in the same format as AcquireLock.
func writeLockFile(t *testing.T, dir string, pid int, lockedAt time.Time) string {
	t.Helper()
	path := filepath.Join(dir, ".lock")
	body := fmt.Sprintf("%d\n%s\n", pid, lockedAt.Format(time.RFC3339))
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write lock: %v", err)
	}
	return path
}

// deadProcessPID starts a child process that exits immediately and returns its PID.
func deadProcessPID(t *testing.T) int {
	t.Helper()
	// Run the test binary without matching any test: the process exits immediately.
	cmd := exec.Command(os.Args[0], "-test.run", "^TestNothingMatchesThis$")
	if err := cmd.Run(); err != nil {
		// A non-zero exit from the child (no tests to run) is expected.
		if _, ok := err.(*exec.ExitError); !ok {
			t.Fatalf("spawn child: %v", err)
		}
	}
	return cmd.Process.Pid
}

// TestAcquireLockSelfHealsStaleLock verifies that a lock left behind by a
// crashed process is detected as stale and cleaned up: this is a regression
// test for the Windows liveness probe (OpenProcess + process creation time).
func TestAcquireLockSelfHealsStaleLock(t *testing.T) {
	dir := t.TempDir()
	pid := deadProcessPID(t)
	writeLockFile(t, dir, pid, time.Now())

	lock, err := AcquireLock(dir)
	if err != nil {
		t.Fatalf("stale lock should be cleaned up automatically and acquiring should succeed: %v", err)
	}
	lock.Release()
	if _, err := os.Stat(filepath.Join(dir, ".lock")); !os.IsNotExist(err) {
		t.Errorf("lock file should be removed after Release")
	}
}

// TestAcquireLockRejectedWhileOwnerAlive verifies that acquiring is rejected
// while the owner is still running.
func TestAcquireLockRejectedWhileOwnerAlive(t *testing.T) {
	dir := t.TempDir()
	// Use the current test process itself as the "live process", with the lock
	// time later than the process creation time.
	writeLockFile(t, dir, os.Getpid(), time.Now())

	_, err := AcquireLock(dir)
	if err == nil {
		t.Fatalf("acquiring should be rejected while the owner is alive")
	}
	if !strings.Contains(err.Error(), "single-instance") {
		t.Errorf("error message should mention single-instance protection: %v", err)
	}
}

// TestAcquireLockTreatsReusedPIDAsStale verifies PID reuse detection: a PID
// whose process was created after the lock was written is no longer considered
// the lock owner.
func TestAcquireLockTreatsReusedPIDAsStale(t *testing.T) {
	dir := t.TempDir()
	// Start the child process first, then write a lock from "an hour ago": the
	// child was created after the lock time, so the PID belongs to a new process
	// that reused the number and the original owner has exited.
	pid := deadProcessPID(t)
	writeLockFile(t, dir, pid, time.Now().Add(-time.Hour))

	lock, err := AcquireLock(dir)
	if err != nil {
		t.Fatalf("lock should be treated as stale when the PID has been reused: %v", err)
	}
	lock.Release()
}
