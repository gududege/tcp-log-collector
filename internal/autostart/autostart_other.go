//go:build !windows

package autostart

func supported() bool { return false }

func enabled() (bool, error) { return false, nil }

func set(on bool) error { return ErrUnsupported }
