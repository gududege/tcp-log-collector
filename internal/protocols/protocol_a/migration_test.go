package protocol_a

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"tcp-log-collector/internal/storage"
)

// TestMigrateV1ToV5 verifies that an old database (source_id / received_at),
// after upgrading to the current version, has updated table/column names,
// a backfilled HEX value, and preserved data.
func TestMigrateV1ToV5(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "logs_v1.db")
	db, err := storage.OpenWriter(ctx, path, 1000)
	if err != nil {
		t.Fatalf("OpenWriter: %v", err)
	}
	defer db.Close()

	// Build the v1 schema and data.
	v1 := []string{
		`CREATE TABLE logs_a (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			received_at TEXT NOT NULL,
			source_id   TEXT NOT NULL,
			event_time  TEXT,
			event_level TEXT,
			object      TEXT,
			event       TEXT,
			description TEXT)`,
		`CREATE INDEX idx_logs_a_received_at ON logs_a(received_at)`,
		`CREATE INDEX idx_logs_a_source ON logs_a(source_id)`,
		`CREATE TABLE logs_a_hex (log_id INTEGER PRIMARY KEY, hex_string TEXT NOT NULL,
			FOREIGN KEY (log_id) REFERENCES logs_a(id) ON DELETE CASCADE)`,
		`CREATE TABLE logs_b (id INTEGER PRIMARY KEY, description TEXT)`,
		storage.SchemaMetaTable,
		`INSERT INTO schema_meta (plugin, version) VALUES ('protocol_a', 1)`,
		`INSERT INTO schema_meta (plugin, version) VALUES ('protocol_b', 3)`,
		`INSERT INTO logs_a (received_at, source_id, event_time, event_level, object, event, description)
			VALUES ('2026-11-05T20:00:00.000Z', 'old@1.2.3.4:5', '2026-11-05T20:00:00:123', 'Info', 'PLC1', 'E1', 'legacy')`,
		`INSERT INTO logs_a_hex (log_id, hex_string) VALUES (1, 'AABBCC')`,
		`INSERT INTO logs_b (id, description) VALUES (1, 'legacy-b')`,
	}
	for _, stmt := range v1 {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("prepare v1: %v\n%s", err, stmt)
		}
	}

	if err := InitSchema(ctx, db); err != nil {
		t.Fatalf("InitSchema: %v", err)
	}

	var version int
	if err := db.QueryRow(`SELECT version FROM schema_meta WHERE plugin = ?`, ProtocolName).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion {
		t.Errorf("version = %d, want %d", version, SchemaVersion)
	}

	// New columns exist; old columns are gone.
	for _, col := range []string{"source", "receive_time"} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('`+TableName+`') WHERE name = ?`, col).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("missing column %s", col)
		}
	}
	for _, col := range []string{"source_id", "received_at"} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('`+TableName+`') WHERE name = ?`, col).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("old column %s still exists", col)
		}
	}

	// Data is preserved and HEX is backfilled into the main table; receive_time /
	// event_time become dot-millisecond format without Z.
	var source, desc, receivedAt, eventTime string
	var hex sql.NullString
	if err := db.QueryRow(`SELECT source, description, hex_string, receive_time, event_time FROM `+TableName+` WHERE id = 1`).
		Scan(&source, &desc, &hex, &receivedAt, &eventTime); err != nil {
		t.Fatalf("query migrated row: %v", err)
	}
	if source != "old@1.2.3.4:5" || desc != "legacy" {
		t.Errorf("data mismatch after migration: %q %q", source, desc)
	}
	if hex.String != "AABBCC" {
		t.Errorf("hex_string backfill mismatch: %q", hex.String)
	}
	if receivedAt != "2026-11-05T20:00:00.000" {
		t.Errorf("receive_time = %q, want 2026-11-05T20:00:00.000", receivedAt)
	}
	if eventTime != "2026-11-05T20:00:00.123" {
		t.Errorf("event_time = %q, want 2026-11-05T20:00:00.123", eventTime)
	}

	// Since v3 there is no separate HEX table.
	var hexTable int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='logs_a_hex'`).Scan(&hexTable); err != nil {
		t.Fatal(err)
	}
	if hexTable != 0 {
		t.Errorf("logs_a_hex was not dropped")
	}

	// Removed Protocol B: neither its table nor its schema_meta record should remain.
	var bTable, bMeta int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='logs_b'`).Scan(&bTable); err != nil {
		t.Fatal(err)
	}
	if bTable != 0 {
		t.Errorf("logs_b was not dropped")
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_meta WHERE plugin='protocol_b'`).Scan(&bMeta); err != nil {
		t.Fatal(err)
	}
	if bMeta != 0 {
		t.Errorf("schema_meta still contains protocol_b")
	}

	// Indexes are renamed.
	var oldIdx int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_logs_a_received_at'`).Scan(&oldIdx); err != nil {
		t.Fatal(err)
	}
	if oldIdx != 0 {
		t.Errorf("old index was not dropped")
	}
	var newIdx int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_protocol_csv_ascii_receive_time'`).Scan(&newIdx); err != nil {
		t.Fatal(err)
	}
	if newIdx != 1 {
		t.Errorf("new index was not created")
	}

	// Writes still work after migration (the new columns are usable).
	if err := InitSchema(ctx, db); err != nil {
		t.Fatalf("InitSchema again: %v", err)
	}
}

// TestMigrateV2ToV5 verifies the v2 database upgrade: the main table is renamed
// and hex_string is added, historical HEX is backfilled, and the separate HEX
// table is dropped.
func TestMigrateV2ToV5(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "logs_v2.db")
	db, err := storage.OpenWriter(ctx, path, 1000)
	if err != nil {
		t.Fatalf("OpenWriter: %v", err)
	}
	defer db.Close()

	v2 := []string{
		`CREATE TABLE logs_a (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			receive_time TEXT NOT NULL,
			source       TEXT NOT NULL,
			event_time  TEXT,
			event_level TEXT,
			object      TEXT,
			event       TEXT,
			description TEXT)`,
		`CREATE INDEX idx_logs_a_receive_time ON logs_a(receive_time)`,
		`CREATE TABLE logs_a_hex (log_id INTEGER PRIMARY KEY, hex_string TEXT NOT NULL,
			FOREIGN KEY (log_id) REFERENCES logs_a(id) ON DELETE CASCADE)`,
		storage.SchemaMetaTable,
		`INSERT INTO schema_meta (plugin, version) VALUES ('protocol_a', 2)`,
		`INSERT INTO logs_a (receive_time, source, event_time, event_level, object, event, description)
			VALUES ('2026-11-05T20:00:00.000Z', 'v2@1.2.3.4:5', 't', 'Warn', 'PLC2', 'E2', 'v2 row')`,
		`INSERT INTO logs_a_hex (log_id, hex_string) VALUES (1, '01020304')`,
	}
	for _, stmt := range v2 {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("prepare v2: %v\n%s", err, stmt)
		}
	}

	if err := InitSchema(ctx, db); err != nil {
		t.Fatalf("InitSchema: %v", err)
	}

	var version int
	if err := db.QueryRow(`SELECT version FROM schema_meta WHERE plugin = ?`, ProtocolName).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion {
		t.Errorf("version = %d, want %d", version, SchemaVersion)
	}

	var hex sql.NullString
	var receivedAt string
	if err := db.QueryRow(`SELECT hex_string, receive_time FROM `+TableName+` WHERE id = 1`).
		Scan(&hex, &receivedAt); err != nil {
		t.Fatalf("query hex_string: %v", err)
	}
	if hex.String != "01020304" {
		t.Errorf("hex_string = %q, want 01020304", hex.String)
	}
	if receivedAt != "2026-11-05T20:00:00.000" {
		t.Errorf("receive_time = %q, want 2026-11-05T20:00:00.000", receivedAt)
	}

	var hexTable int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='logs_a_hex'`).Scan(&hexTable); err != nil {
		t.Fatal(err)
	}
	if hexTable != 0 {
		t.Errorf("logs_a_hex was not dropped")
	}
}
