// Package storage handles opening SQLite files, PRAGMA configuration, file scanning and rotation.
// All write connections are used only by the Writer goroutine.
package storage

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// File naming scheme: logs_YYYYMMDD_HHMMSS.db, with _N appended on conflict.
var dbFilePattern = regexp.MustCompile(`^logs_(\d{8}_\d{6})(?:_\d+)?\.db$`)

// FileInfo describes a database file in the data directory.
type FileInfo struct {
	Name      string
	Path      string
	CreatedAt time.Time // parsed from the file name, local timezone
	SizeMB    float64
}

// FileName generates the database file name for the given time (local time).
func FileName(t time.Time) string {
	return "logs_" + t.In(time.Local).Format("20060102_150405") + ".db"
}

// ParseFileName parses the creation time from a file name.
func ParseFileName(name string) (time.Time, bool) {
	m := dbFilePattern.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("20060102_150405", m[1], time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// escapePath makes a local path safe to embed in a SQLite URI.
func escapePath(path string) string {
	p := filepath.ToSlash(path)
	replacer := strings.NewReplacer(
		"%", "%25",
		" ", "%20",
		"?", "%3F",
		"#", "%23",
	)
	return replacer.Replace(p)
}

// BuildDSN builds the write connection string; PRAGMAs must be passed via the DSN to apply to every physical connection.
func BuildDSN(path string, walAutoCheckpoint int) string {
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(ON)")
	if walAutoCheckpoint > 0 {
		q.Add("_pragma", fmt.Sprintf("wal_autocheckpoint(%d)", walAutoCheckpoint))
	}
	return "file:" + escapePath(path) + "?" + q.Encode()
}

// ReadOnlyDSN builds the read-only connection string (mode=ro + query_only=ON).
// The read pool is also tuned for large log files: the default 2 MiB page cache makes repeated
// scans of a 100+ MB file go back to the OS every time, and the default temp store writes sorts
// to disk. cache_size is a per-connection ceiling and SQLite grows it on demand.
func ReadOnlyDSN(path string) string {
	q := url.Values{}
	q.Add("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "query_only(ON)")
	q.Add("_pragma", "cache_size(-16384)")
	q.Add("_pragma", "temp_store(memory)")
	return "file:" + escapePath(path) + "?" + q.Encode()
}

// OpenWriter opens a database connection for writing (single physical connection).
func OpenWriter(ctx context.Context, path string, walAutoCheckpoint int) (*sql.DB, error) {
	db, err := sql.Open("sqlite", BuildDSN(path, walAutoCheckpoint))
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite %s: %w", path, err)
	}
	return db, nil
}

// OpenReadOnly opens a read-only database connection for UI queries. The pool holds three
// connections: the SQL Explorer pins one for counting (data_version is per connection) while a
// paged query uses another and keeps a third free for the listed pages.
func OpenReadOnly(ctx context.Context, path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("open read-only %s: %w", path, err)
	}
	db, err := sql.Open("sqlite", ReadOnlyDSN(path))
	if err != nil {
		return nil, fmt.Errorf("open read-only %s: %w", path, err)
	}
	db.SetMaxOpenConns(3)
	db.SetMaxIdleConns(3)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping read-only %s: %w", path, err)
	}
	return db, nil
}

// ListFiles returns all database files in the data directory, sorted by creation time ascending (newest last).
func ListFiles(dir string) ([]FileInfo, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan data dir %s: %w", dir, err)
	}
	var files []FileInfo
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		created, ok := ParseFileName(name)
		if !ok {
			continue
		}
		path := filepath.Join(dir, name)
		files = append(files, FileInfo{
			Name:      name,
			Path:      path,
			CreatedAt: created,
			SizeMB:    fileSizeMB(path),
		})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].Name == files[j].Name {
			return false
		}
		return files[i].Name < files[j].Name
	})
	return files, nil
}

// fileSizeMB returns the total size of the main database and -wal file in MB.
func fileSizeMB(path string) float64 {
	var total int64
	for _, p := range []string{path, path + "-wal"} {
		if fi, err := os.Stat(p); err == nil {
			total += fi.Size()
		}
	}
	return float64(total) / (1024 * 1024)
}

// Checkpoint runs wal_checkpoint(TRUNCATE), merging WAL contents back into the main database and truncating the WAL.
func Checkpoint(ctx context.Context, db *sql.DB) error {
	var busy, logFrames, checkpointed int
	row := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	if err := row.Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("wal_checkpoint: %w", err)
	}
	if busy != 0 {
		return fmt.Errorf("wal_checkpoint: database is busy (busy=1)")
	}
	return nil
}

// SchemaMetaTable is the metadata table definition shared by all database files.
const SchemaMetaTable = `CREATE TABLE IF NOT EXISTS schema_meta (
    plugin  TEXT PRIMARY KEY,
    version INTEGER NOT NULL
);`

// EnsureSchemaMeta creates the schema_meta table if it does not exist.
func EnsureSchemaMeta(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, SchemaMetaTable); err != nil {
		return fmt.Errorf("create schema_meta: %w", err)
	}
	return nil
}

// TableExists reports whether the table exists.
func TableExists(ctx context.Context, tx *sql.Tx, table string) (bool, error) {
	var n int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// ColumnExists reports whether the table column exists.
func ColumnExists(ctx context.Context, tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			cid       int
			name      string
			ctype     string
			notNull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dfltValue, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// AddColumnIfExists adds a column when it does not exist (used for schema migration).
// decl is the column definition, e.g. "TEXT"; callers must ensure table and column names are internal constants.
func AddColumnIfExists(ctx context.Context, tx *sql.Tx, table, column, decl string) error {
	ok, err := TableExists(ctx, tx, table)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	exists, err := ColumnExists(ctx, tx, table, column)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, decl)); err != nil {
		return fmt.Errorf("add column %s.%s: %w", table, column, err)
	}
	return nil
}

// DropTableIfExists drops the table if it exists (used for schema migration).
func DropTableIfExists(ctx context.Context, tx *sql.Tx, table string) error {
	ok, err := TableExists(ctx, tx, table)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE `+table); err != nil {
		return fmt.Errorf("drop table %s: %w", table, err)
	}
	return nil
}

// NormalizeTimeColumnLayout normalizes legacy time columns to
// `2006-01-02T15:04:05.000` (no Z, dot before milliseconds):
//   - v1's `2006-01-02T15:04:05.000Z` (trailing Z);
//   - v4's `2006-01-02T15:04:05:000` (colon before milliseconds).
//
// Only legacy formats are matched; safe to run repeatedly (used for schema migration).
func NormalizeTimeColumnLayout(ctx context.Context, tx *sql.Tx, table, column string) error {
	col := `"` + strings.ReplaceAll(column, `"`, `""`) + `"`
	stmt := fmt.Sprintf(`UPDATE %s
		SET %[2]s = substr(%[2]s, 1, 19) || '.' || substr(%[2]s, 21, 3)
		WHERE (length(%[2]s) = 24
		       AND substr(%[2]s, 20, 1) = '.'
		       AND substr(%[2]s, 24, 1) = 'Z')
		   OR (length(%[2]s) = 23
		       AND substr(%[2]s, 20, 1) = ':')`, table, col)
	if _, err := tx.ExecContext(ctx, stmt); err != nil {
		return fmt.Errorf("normalize %s.%s: %w", table, column, err)
	}
	return nil
}

// NormalizeReceiveTimeLayout normalizes the legacy millisecond separator in receive_time.
func NormalizeReceiveTimeLayout(ctx context.Context, tx *sql.Tx, table string) error {
	return NormalizeTimeColumnLayout(ctx, tx, table, "receive_time")
}

// NormalizeEventTimeLayout normalizes the legacy millisecond separator in event_time.
func NormalizeEventTimeLayout(ctx context.Context, tx *sql.Tx, table string) error {
	return NormalizeTimeColumnLayout(ctx, tx, table, "event_time")
}

// RenameColumnIfExists renames the old column if it exists (used for schema migration).
func RenameColumnIfExists(ctx context.Context, tx *sql.Tx, table, oldName, newName string) error {
	ok, err := TableExists(ctx, tx, table)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	exists, err := ColumnExists(ctx, tx, table, oldName)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf(`ALTER TABLE %s RENAME COLUMN %s TO %s`, table, oldName, newName)); err != nil {
		return fmt.Errorf("rename %s.%s: %w", table, oldName, err)
	}
	return nil
}
