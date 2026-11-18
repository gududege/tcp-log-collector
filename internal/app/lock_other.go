//go:build !windows

package app

import (
	"os"
	"syscall"
	"time"
)

// processAlive reports whether the process for pid is still running (non-Windows
// implementation). On Unix, Signal(0) is the standard liveness probe; lockedAt
// is kept to match the shared signature.
func processAlive(pid int, _ time.Time) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}
