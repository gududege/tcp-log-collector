package protocol_a

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"tcp-log-collector/internal/plugin"
	"tcp-log-collector/internal/storage"
)

func openPluginDB(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "logs_plugin.db")
	db, err := storage.OpenWriter(context.Background(), path, 1000)
	if err != nil {
		t.Fatalf("OpenWriter: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestPluginContract(t *testing.T) {
	p := New()
	if p.Name() != ProtocolName || p.Table() != TableName {
		t.Errorf("Name/Table = %q/%q", p.Name(), p.Table())
	}
	if _, err := plugin.Default.Lookup(ProtocolName); err != nil {
		t.Errorf("Default registry is missing %s: %v", ProtocolName, err)
	}

	ctx := context.Background()
	db := openPluginDB(t)
	if err := p.InitSchema(ctx, db); err != nil {
		t.Fatalf("InitSchema: %v", err)
	}

	payload := testPayload("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "via plugin")
	meta := plugin.RecordMeta{
		ConnID:      "conn-1",
		Source:      "conn-1@10.0.0.1:5000",
		ReceiveTime: time.Date(2026, 11, 5, 20, 0, 0, 0, time.UTC),
	}
	rec, err := p.Parse(payload, meta)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if rec.Protocol() != ProtocolName {
		t.Errorf("Protocol = %q", rec.Protocol())
	}
	if got := rec.Meta(); got.ConnID != "conn-1" || got.Source != meta.Source || !got.ReceiveTime.Equal(meta.ReceiveTime) {
		t.Errorf("Meta = %+v", got)
	}

	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	lastID, err := p.WriteBatch(ctx, tx, []plugin.LogRecord{rec})
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("WriteBatch: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if lastID != 1 {
		t.Errorf("lastID = %d, want 1", lastID)
	}

	var sourceID, desc string
	if err := db.QueryRow(`SELECT source, description FROM `+TableName+` WHERE id = 1`).Scan(&sourceID, &desc); err != nil {
		t.Fatalf("query: %v", err)
	}
	if sourceID != meta.Source || desc != "via plugin" {
		t.Errorf("written content mismatch: %q %q", sourceID, desc)
	}

	hex, err := p.Hex(ctx, db, 1)
	if err != nil {
		t.Fatalf("Hex: %v", err)
	}
	if hex != HexUpper(payload) {
		t.Errorf("Hex mismatch")
	}
	if hex2, err := p.Hex(ctx, db, 999); err != nil || hex2 != "" {
		t.Errorf("Hex for nonexistent id = %q, %v", hex2, err)
	}
}

// TestPluginHexFallsBackToLegacyTable verifies that historical database files
// (old logs_a table without a hex_string column) can still read HEX through
// v2's logs_a_hex.
func TestPluginHexFallsBackToLegacyTable(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "logs_v2.db")
	db, err := storage.OpenWriter(ctx, path, 1000)
	if err != nil {
		t.Fatalf("OpenWriter: %v", err)
	}
	defer db.Close()
	for _, stmt := range []string{
		`CREATE TABLE logs_a (id INTEGER PRIMARY KEY AUTOINCREMENT, receive_time TEXT NOT NULL,
			source TEXT NOT NULL, event_time TEXT, event_level TEXT, object TEXT, event TEXT, description TEXT)`,
		`CREATE TABLE logs_a_hex (log_id INTEGER PRIMARY KEY, hex_string TEXT NOT NULL)`,
		`INSERT INTO logs_a (receive_time, source) VALUES ('2026-11-05T20:00:00.000Z', 'old@1.2.3.4:5')`,
		`INSERT INTO logs_a_hex (log_id, hex_string) VALUES (1, 'DEADBEEF')`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("prepare legacy db: %v\n%s", err, stmt)
		}
	}

	hex, err := New().Hex(ctx, db, 1)
	if err != nil {
		t.Fatalf("Hex: %v", err)
	}
	if hex != "DEADBEEF" {
		t.Errorf("Hex = %q, want DEADBEEF", hex)
	}
	if hex, err := New().Hex(ctx, db, 999); err != nil || hex != "" {
		t.Errorf("Hex for nonexistent id = %q, %v", hex, err)
	}
}

func TestPluginWriteBatchRejectsForeignRecord(t *testing.T) {
	p := New()
	db := openPluginDB(t)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := p.WriteBatch(context.Background(), tx, []plugin.LogRecord{foreignRecord{}}); err == nil {
		t.Fatalf("a record from another protocol should return an error")
	}
}

type foreignRecord struct{}

func (foreignRecord) Protocol() string        { return "other" }
func (foreignRecord) Meta() plugin.RecordMeta { return plugin.RecordMeta{} }

func TestPluginFramerReadsFrame(t *testing.T) {
	p := New()
	f := p.NewFramer(plugin.FramerConfig{ConnID: "c1", FrameTimeout: time.Second})
	if f == nil {
		t.Fatal("NewFramer returned nil")
	}
	frame := testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "framer")
	payload, err := f.ReadFrame(bufio.NewReaderSize(bytes.NewReader(frame), testBufferSize))
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if string(payload) != string(testPayload("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "framer")) {
		t.Errorf("payload mismatch")
	}
}
