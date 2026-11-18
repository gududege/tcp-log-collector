package config

import (
	"fmt"
	"os"
	"path/filepath"
)

// Fixed directory names: all runtime files live under <program dir>/data; no
// configuration entry point is provided for them.
const (
	RootDirName    = "data"
	AppLogDirName  = "app-logs"
	DataLogDirName = "logs"
)

// Paths is the fixed directory layout used by the program.
type Paths struct {
	// Root is the data root directory: <executable dir>/data.
	Root string
	// ConfigFile is the single config file: <Root>/config.json.
	ConfigFile string
	// AppLogDir holds application logs (rotated daily): <Root>/app-logs.
	AppLogDir string
	// DataLogDir holds the SQLite database file and raw packet ASCII logs: <Root>/logs.
	DataLogDir string
}

// DefaultRoot returns the data directory next to the executable.
// Using the executable location (rather than the working directory) ensures the
// same location is used when started from a shortcut, a scheduled task or an
// arbitrary directory.
func DefaultRoot() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("resolve executable path: %w", err)
	}
	dir, err := filepath.Abs(filepath.Dir(exe))
	if err != nil {
		return "", fmt.Errorf("resolve executable dir: %w", err)
	}
	return filepath.Join(dir, RootDirName), nil
}

// ResolvePaths computes the directory layout; an empty root uses DefaultRoot.
// root is only injected by tests and is not exposed by the CLI or UI.
func ResolvePaths(root string) (Paths, error) {
	if root == "" {
		var err error
		root, err = DefaultRoot()
		if err != nil {
			return Paths{}, err
		}
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return Paths{}, fmt.Errorf("resolve data root: %w", err)
	}
	return Paths{
		Root:       abs,
		ConfigFile: filepath.Join(abs, ConfigFileName),
		AppLogDir:  filepath.Join(abs, AppLogDirName),
		DataLogDir: filepath.Join(abs, DataLogDirName),
	}, nil
}

// Ensure creates the data root directory, the application log directory and the
// data log directory.
func (p Paths) Ensure() error {
	for _, dir := range []string{p.Root, p.AppLogDir, p.DataLogDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create dir %s: %w", dir, err)
		}
	}
	return nil
}
