package protocol_a

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"tcp-log-collector/internal/storage"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "logs_20260101_000000.db")
	db, err := storage.OpenWriter(ctx, path, 1000)
	if err != nil {
		t.Fatalf("OpenWriter: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := InitSchema(ctx, db); err != nil {
		t.Fatalf("InitSchema: %v", err)
	}
	return db
}

func TestInitSchemaCreatesTablesAndVersion(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	wantTables := []string{TableName, "schema_meta"}
	for _, name := range wantTables {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n); err != nil {
			t.Fatalf("query %s: %v", name, err)
		}
		if n != 1 {
			t.Errorf("table %s does not exist", name)
		}
	}

	wantIndexes := []string{
		"idx_protocol_csv_ascii_receive_time", "idx_protocol_csv_ascii_event_time",
		"idx_protocol_csv_ascii_level", "idx_protocol_csv_ascii_object",
		"idx_protocol_csv_ascii_event", "idx_protocol_csv_ascii_source",
	}
	for _, name := range wantIndexes {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?`, name).Scan(&n); err != nil {
			t.Fatalf("query index %s: %v", name, err)
		}
		if n != 1 {
			t.Errorf("index %s does not exist", name)
		}
	}

	var version int
	if err := db.QueryRow(`SELECT version FROM schema_meta WHERE plugin=?`, ProtocolName).Scan(&version); err != nil {
		t.Fatalf("schema_meta: %v", err)
	}
	if version != SchemaVersion {
		t.Errorf("version = %d, want %d", version, SchemaVersion)
	}

	// Idempotent
	if err := InitSchema(ctx, db); err != nil {
		t.Fatalf("second InitSchema: %v", err)
	}
}

func TestInitSchemaRejectsNewerVersion(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := db.Exec(`UPDATE schema_meta SET version = ? WHERE plugin = ?`, SchemaVersion+1, ProtocolName); err != nil {
		t.Fatal(err)
	}
	if err := InitSchema(ctx, db); err == nil {
		t.Fatalf("should return an error when the database version is newer than the program's")
	}
}

func TestWriteBatchInsertsHexColumn(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	now := time.Date(2026, 11, 5, 20, 49, 0, 123_000_000, time.UTC)
	records := []Record{
		{
			ReceiveTime: now,
			Source:      "server-1@10.0.0.1:5000",
			EventTime:   "2026-11-05T21:49:00.123", EventLevel: "Info",
			Object: "PLC1", Event: "E100", Description: "a,b",
			HexPayload: "2C41",
		},
		{
			ReceiveTime: now.Add(time.Second),
			Source:      "server-1@10.0.0.1:5000",
			EventTime:   "2026-11-05T21:49:01.000", EventLevel: "Warn",
			Object: "PLC2", Event: "E101", Description: "",
			HexPayload: "2C42",
		},
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	lastID, err := WriteBatch(ctx, tx, records)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("WriteBatch: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if lastID != 2 {
		t.Errorf("lastID = %d, want 2", lastID)
	}

	var (
		receivedAt, sourceID, eventTime, level, object, event, desc string
	)
	if err := db.QueryRow(`SELECT receive_time, source, event_time, event_level, object, event, description
		FROM `+TableName+` WHERE id = 1`).Scan(&receivedAt, &sourceID, &eventTime, &level, &object, &event, &desc); err != nil {
		t.Fatalf("query %s: %v", TableName, err)
	}
	if receivedAt != "2026-11-05T20:49:00.123" {
		t.Errorf("receive_time = %q", receivedAt)
	}
	if sourceID != "server-1@10.0.0.1:5000" {
		t.Errorf("source = %q", sourceID)
	}
	if level != "Info" || object != "PLC1" || event != "E100" || desc != "a,b" {
		t.Errorf("field mismatch: %q %q %q %q", level, object, event, desc)
	}

	var hexString string
	if err := db.QueryRow(`SELECT hex_string FROM ` + TableName + ` WHERE id = 1`).Scan(&hexString); err != nil {
		t.Fatalf("query hex: %v", err)
	}
	if hexString != "2C41" {
		t.Errorf("hex = %q", hexString)
	}

	var withHex int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + TableName + ` WHERE hex_string IS NOT NULL AND hex_string <> ''`).Scan(&withHex); err != nil {
		t.Fatalf("count hex: %v", err)
	}
	if withHex != 2 {
		t.Errorf("records with HEX = %d, want 2", withHex)
	}
}

func TestWriteBatchEmpty(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	id, err := WriteBatch(ctx, tx, nil)
	if err != nil || id != 0 {
		t.Fatalf("WriteBatch(nil) = %d, %v", id, err)
	}
}

func TestWriteBatchRollbackIsAtomic(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	records := []Record{{
		ReceiveTime: time.Now(),
		Source:      "c@1.2.3.4:5",
		EventTime:   "t", EventLevel: "Info", Object: "o", Event: "e", Description: "d", HexPayload: "AA",
	}}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := WriteBatch(ctx, tx, records); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}

	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + TableName).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", TableName, err)
	}
	if n != 0 {
		t.Errorf("after rollback %s still has %d rows", TableName, n)
	}
}

func TestFormatReceiveTime(t *testing.T) {
	ts := time.Date(2026, 11, 5, 20, 49, 0, 123_456_789, time.UTC)
	if got, want := FormatReceiveTime(ts), "2026-11-05T20:49:00.123"; got != want {
		t.Errorf("FormatReceiveTime = %q, want %q", got, want)
	}
}
