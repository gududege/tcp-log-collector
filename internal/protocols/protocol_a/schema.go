package protocol_a

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"tcp-log-collector/internal/storage"
)

// SchemaVersion is the current schema version of this plugin.
// v2: source_id -> source, received_at -> receive_time.
// v3: hex_string merged into the main table; logs_a_hex removed.
// v4: receive_time drops the Z and the millisecond separator changes from a dot to a colon.
// v5: the main table is renamed to protocol_csv_ascii; the receive_time millisecond separator becomes a dot.
const SchemaVersion = 5

// Legacy names found in historical databases; used only for migration and read-only fallbacks.
const (
	legacyTableName = "logs_a"
	legacyHexTable  = "logs_a_hex"
	// Protocol B, built into older versions, has been removed; its table and
	// schema_meta record are cleaned up when an old database is opened.
	removedProtocolName  = "protocol_b"
	removedProtocolTable = "logs_b"
)

var legacyIndexes = []string{
	"idx_logs_a_received_at",
	"idx_logs_a_receive_time",
	"idx_logs_a_event_time",
	"idx_logs_a_level",
	"idx_logs_a_object",
	"idx_logs_a_event",
	"idx_logs_a_source",
}

const createLogsTemplate = `CREATE TABLE IF NOT EXISTS %s (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    receive_time TEXT NOT NULL,
    source   TEXT NOT NULL,
    event_time  TEXT,
    event_level TEXT,
    object      TEXT,
    event       TEXT,
    description TEXT,
    hex_string  TEXT
);`

const createLogsIndexesTemplate = `
CREATE INDEX IF NOT EXISTS idx_protocol_csv_ascii_receive_time ON %[1]s(receive_time);
CREATE INDEX IF NOT EXISTS idx_protocol_csv_ascii_event_time  ON %[1]s(event_time);
CREATE INDEX IF NOT EXISTS idx_protocol_csv_ascii_level       ON %[1]s(event_level);
CREATE INDEX IF NOT EXISTS idx_protocol_csv_ascii_object      ON %[1]s(object);
CREATE INDEX IF NOT EXISTS idx_protocol_csv_ascii_event       ON %[1]s(event);
CREATE INDEX IF NOT EXISTS idx_protocol_csv_ascii_source      ON %[1]s(source);
`

// InitSchema creates or upgrades this plugin's tables and writes the version
// number into schema_meta. The function is idempotent and may be called repeatedly.
func InitSchema(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schema tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, storage.SchemaMetaTable); err != nil {
		return fmt.Errorf("create schema_meta: %w", err)
	}

	// The protocol was renamed from protocol_a to Protocol_CSV_ASCII: old
	// databases still have the version record under the old name, so migrate it
	// first (or clean up duplicates) to avoid skipping the version upgrade
	// because no record is found under the new name.
	if _, err := tx.ExecContext(ctx,
		`UPDATE OR IGNORE schema_meta SET plugin = ? WHERE plugin = ?`, ProtocolName, legacyProtocolName); err != nil {
		return fmt.Errorf("rename legacy schema_meta: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM schema_meta WHERE plugin = ?`, legacyProtocolName); err != nil {
		return fmt.Errorf("delete legacy schema_meta: %w", err)
	}

	// Protocol B has been removed from the program: logs_b and its schema_meta
	// record in historical databases are cleaned up as well.
	if err := cleanupRemovedProtocolB(ctx, tx); err != nil {
		return err
	}

	// The main table in old databases is named logs_a; the table name must match
	// the protocol name, so rename it in place before migrating by version.
	if err := migrateLegacyTable(ctx, tx); err != nil {
		return err
	}

	var version int
	err = tx.QueryRowContext(ctx, `SELECT version FROM schema_meta WHERE plugin = ?`, ProtocolName).Scan(&version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if err := createTables(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_meta (plugin, version) VALUES (?, ?)`, ProtocolName, SchemaVersion); err != nil {
			return fmt.Errorf("insert schema_meta: %w", err)
		}
	case err != nil:
		return fmt.Errorf("read schema_meta: %w", err)
	case version > SchemaVersion:
		return fmt.Errorf("plugin %s database version %d is newer than the supported %d", ProtocolName, version, SchemaVersion)
	case version < SchemaVersion:
		if err := migrate(ctx, tx, version); err != nil {
			return err
		}
		if err := createTables(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE schema_meta SET version = ? WHERE plugin = ?`, SchemaVersion, ProtocolName); err != nil {
			return fmt.Errorf("update schema_meta: %w", err)
		}
	default:
		// Even when the version is already current, run the IF NOT EXISTS
		// statements once to create any missing tables/indexes.
		if err := createTables(ctx, tx); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema tx: %w", err)
	}
	return nil
}

// cleanupRemovedProtocolB deletes the historical table and version record of
// the removed protocol (idempotent).
func cleanupRemovedProtocolB(ctx context.Context, tx *sql.Tx) error {
	if err := storage.DropTableIfExists(ctx, tx, removedProtocolTable); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM schema_meta WHERE plugin = ?`, removedProtocolName); err != nil {
		return fmt.Errorf("delete removed protocol schema_meta: %w", err)
	}
	return nil
}

// migrateLegacyTable renames the old logs_a table in place to
// protocol_csv_ascii and drops the old index names (createTables then rebuilds
// them under the new names).
func migrateLegacyTable(ctx context.Context, tx *sql.Tx) error {
	newExists, err := storage.TableExists(ctx, tx, TableName)
	if err != nil {
		return err
	}
	if !newExists {
		oldExists, err := storage.TableExists(ctx, tx, legacyTableName)
		if err != nil {
			return err
		}
		if oldExists {
			if _, err := tx.ExecContext(ctx,
				`ALTER TABLE `+legacyTableName+` RENAME TO `+TableName); err != nil {
				return fmt.Errorf("rename legacy table: %w", err)
			}
		}
	}
	// Old index names may have survived the table rename or been left over from
	// earlier versions; clean them all up.
	for _, name := range legacyIndexes {
		if _, err := tx.ExecContext(ctx, `DROP INDEX IF EXISTS `+name); err != nil {
			return fmt.Errorf("drop legacy index %s: %w", name, err)
		}
	}
	return nil
}

// migrate upgrades an old-version database to the current version.
func migrate(ctx context.Context, tx *sql.Tx, from int) error {
	if from < 2 {
		// v1: source_id / received_at -> source / receive_time, and rebuild indexes.
		if err := storage.RenameColumnIfExists(ctx, tx, TableName, "source_id", "source"); err != nil {
			return err
		}
		if err := storage.RenameColumnIfExists(ctx, tx, TableName, "received_at", "receive_time"); err != nil {
			return err
		}
	}
	if from < 3 {
		// v3: drop the separate HEX table, backfill historical HEX into the main
		// table, then delete the old table.
		if err := storage.AddColumnIfExists(ctx, tx, TableName, "hex_string", "TEXT"); err != nil {
			return err
		}
		ok, err := storage.TableExists(ctx, tx, legacyHexTable)
		if err != nil {
			return err
		}
		if ok {
			if _, err := tx.ExecContext(ctx, `UPDATE `+TableName+`
				SET hex_string = (SELECT h.hex_string FROM `+legacyHexTable+` h WHERE h.log_id = `+TableName+`.id)
				WHERE EXISTS (SELECT 1 FROM `+legacyHexTable+` h WHERE h.log_id = `+TableName+`.id)`); err != nil {
				return fmt.Errorf("migrate hex_string: %w", err)
			}
			if err := storage.DropTableIfExists(ctx, tx, legacyHexTable); err != nil {
				return err
			}
		}
	}
	if from < 5 {
		// v5: normalize the millisecond separator of receive_time / event_time to a decimal point.
		if err := storage.NormalizeReceiveTimeLayout(ctx, tx, TableName); err != nil {
			return err
		}
		if err := storage.NormalizeEventTimeLayout(ctx, tx, TableName); err != nil {
			return err
		}
	}
	return nil
}

func createTables(ctx context.Context, tx *sql.Tx) error {
	stmts := []string{
		fmt.Sprintf(createLogsTemplate, TableName),
		fmt.Sprintf(createLogsIndexesTemplate, TableName),
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("create table: %w", err)
		}
	}
	return nil
}
