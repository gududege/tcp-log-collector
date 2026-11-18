package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Lock is the single-instance lock in the data directory (spec chapter 11).
// It is implemented by creating a .lock file with O_CREATE|O_EXCL and writing
// the PID and lock time into it; a lock left behind by a crashed process is
// detected as stale on the next start and cleaned up automatically (on Windows
// via OpenProcess plus process creation time probing, see lock_windows.go).
type Lock struct {
	path string
}

// AcquireLock acquires the exclusive lock on the data directory.
func AcquireLock(dir string) (*Lock, error) {
	path := filepath.Join(dir, ".lock")
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_, werr := fmt.Fprintf(f, "%d\n%s\n", os.Getpid(), time.Now().Format(time.RFC3339))
			cerr := f.Close()
			if werr != nil || cerr != nil {
				_ = os.Remove(path)
				return nil, fmt.Errorf("write lock file: %v %v", werr, cerr)
			}
			return &Lock{path: path}, nil
		}
		if !os.IsExist(err) {
			return nil, fmt.Errorf("create lock file %s: %w", path, err)
		}
		alive, pid := lockOwnerAlive(path)
		if alive {
			return nil, fmt.Errorf("data directory %s is in use by process %d (single-instance protection); after confirming no process is running, delete %s",
				dir, pid, path)
		}
		// Stale lock: remove it and retry once.
		_ = os.Remove(path)
	}
	return nil, fmt.Errorf("cannot acquire single-instance lock %s", path)
}

// Release releases the lock.
func (l *Lock) Release() {
	if l == nil {
		return
	}
	_ = os.Remove(l.path)
}

// lockOwnerAlive reports whether the process recorded in the lock file is still
// running. The lock file holds two lines, "PID" and "lock time (RFC3339)"; the
// timestamp is used to rule out PID reuse (a process created after the lock
// time means the original owner has exited).
func lockOwnerAlive(path string) (bool, int) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, 0
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return false, 0
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || pid <= 0 {
		return false, 0
	}
	var lockedAt time.Time
	if len(fields) > 1 {
		if t, perr := time.Parse(time.RFC3339, fields[1]); perr == nil {
			lockedAt = t
		}
	}
	return processAlive(pid, lockedAt), pid
}
