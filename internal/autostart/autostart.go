// Package autostart manages the current user's start-at-login entry.
// Windows uses HKCU\Software\Microsoft\Windows\CurrentVersion\Run;
// other platforms do not provide this capability (Supported returns false).
package autostart

import "errors"

// ErrUnsupported indicates that the current platform does not support start at login.
var ErrUnsupported = errors.New("start at login is not supported on this platform")

// Supported reports whether the current platform supports start at login.
func Supported() bool { return supported() }

// Enabled reports whether start at login is configured.
func Enabled() (bool, error) { return enabled() }

// Set enables or disables start at login.
func Set(on bool) error { return set(on) }
