package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// DataFormatVersion is the data-directory format version: any new migration that
// rewrites existing database files must increment this version (the marker file
// name changes accordingly, so all historical files are rescanned).
// v6: the main table was renamed to protocol_csv_ascii and the millisecond separator in receive_time changed to a dot.
// v7: cleanup of the removed Protocol B (logs_b table and schema_meta records).
const DataFormatVersion = 7

// migrateFileTimeout is the migration limit for a single database file, preventing an oversized file from blocking startup.
const migrateFileTimeout = 5 * time.Minute

// dataFormatMarkerPath returns the one-time migration marker path for a data format version.
func dataFormatMarkerPath(dir string, version int) string {
	return filepath.Join(dir, fmt.Sprintf(".datafmt-%d", version))
}

// MigrateDir performs a one-time schema migration on all database files under filesDir
// (init is usually the plugin registry's InitSchemaAll). The marker file is written to
// markerDir (the data root), so no marker file is mixed into the logs directory that
// holds only database files and raw message logs.
// It skips immediately if the marker file already exists; a single file failure is
// logged and the remaining files are still processed, without writing the marker so
// that the next startup retries.
func MigrateDir(
	ctx context.Context,
	filesDir, markerDir string,
	walAutoCheckpoint, formatVersion int,
	init func(context.Context, *sql.DB) error,
	logger *slog.Logger,
) (int, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if init == nil {
		return 0, errors.New("migrate: init must not be nil")
	}
	marker := dataFormatMarkerPath(markerDir, formatVersion)
	if _, err := os.Stat(marker); err == nil {
		return 0, nil
	} else if !os.IsNotExist(err) {
		return 0, fmt.Errorf("stat migration marker: %w", err)
	}

	files, err := ListFiles(filesDir)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	migrated := 0
	var errs []error
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		if err := migrateFile(ctx, f.Path, walAutoCheckpoint, init); err != nil {
			logger.Error("history database file migration failed", "file", f.Name, "error", err)
			errs = append(errs, fmt.Errorf("%s: %w", f.Name, err))
			continue
		}
		migrated++
	}
	if len(errs) > 0 {
		return migrated, fmt.Errorf("migration failed for %d history database files: %w", len(errs), errors.Join(errs...))
	}
	if err := writeMigrationMarker(marker); err != nil {
		return migrated, err
	}
	logger.Info("history database file migration completed",
		"files", migrated, "format_version", formatVersion,
		"elapsed", time.Since(start).Round(time.Millisecond))
	return migrated, nil
}

// migrateFile opens a single database file (writable) and performs the schema migration.
func migrateFile(ctx context.Context, path string, walAutoCheckpoint int, init func(context.Context, *sql.DB) error) error {
	db, err := OpenWriter(ctx, path, walAutoCheckpoint)
	if err != nil {
		return err
	}
	fctx, cancel := context.WithTimeout(ctx, migrateFileTimeout)
	defer cancel()
	initErr := init(fctx, db)
	closeErr := db.Close()
	if initErr != nil {
		return initErr
	}
	if closeErr != nil {
		return fmt.Errorf("close migrated db: %w", closeErr)
	}
	return nil
}

// writeMigrationMarker atomically writes the marker file (temp file + rename).
func writeMigrationMarker(path string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte("ok\n"), 0o644); err != nil {
		return fmt.Errorf("write migration marker: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace migration marker: %w", err)
	}
	return nil
}
