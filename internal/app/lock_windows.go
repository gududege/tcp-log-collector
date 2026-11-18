package app

import (
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// processAlive reports whether the process for pid is still running (Windows
// implementation). os.FindProcess succeeds for any PID on Windows and Signal(0)
// is unsupported, so OpenProcess is used instead; the process creation time is
// then compared with the time the lock was written to rule out a false positive
// when the PID has been reused by a process started later.
func processAlive(pid int, lockedAt time.Time) bool {
	if pid == os.Getpid() {
		return true
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		// Returns ERROR_INVALID_PARAMETER when the process does not exist.
		// ERROR_ACCESS_DENIED means the process exists; conservatively treat it
		// as alive.
		return err == windows.ERROR_ACCESS_DENIED
	}
	defer windows.CloseHandle(h)

	var creation, exitTime, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exitTime, &kernel, &user); err != nil {
		// The process exists but its creation time is unavailable; conservatively
		// treat it as alive.
		return true
	}
	if !lockedAt.IsZero() {
		// The lock owner must have started before writing the lock: if this
		// process was created after the lock was written, the PID has been reused
		// and the original owner has exited.
		if time.Unix(0, creation.Nanoseconds()).After(lockedAt) {
			return false
		}
	}
	return true
}
