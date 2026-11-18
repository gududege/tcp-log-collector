package protocol_a

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"tcp-log-collector/internal/plugin"
)

// Plugin is the Protocol A plugin adapter; it implements plugin.ProtocolPlugin.
type Plugin struct{}

// New creates the Protocol A plugin.
func New() *Plugin { return &Plugin{} }

func init() {
	plugin.Default.MustRegister(New())
}

// Name returns the protocol name.
func (p *Plugin) Name() string { return ProtocolName }

// Table returns the main table name used for read-only browsing.
func (p *Plugin) Table() string { return TableName }

// NewFramer creates a frame reader for each connection.
func (p *Plugin) NewFramer(cfg plugin.FramerConfig) plugin.Framer {
	return NewFramer(cfg)
}

// Parse parses one frame and fills in the metadata provided by the Receiver.
func (p *Plugin) Parse(frame []byte, meta plugin.RecordMeta) (plugin.LogRecord, error) {
	rec, err := Parse(frame)
	if err != nil {
		return nil, err
	}
	rec.ConnID = meta.ConnID
	rec.Source = meta.Source
	rec.ReceiveTime = meta.ReceiveTime
	return rec, nil
}

// InitSchema creates or upgrades protocol_csv_ascii (including hex_string) / schema_meta.
func (p *Plugin) InitSchema(ctx context.Context, db *sql.DB) error {
	return InitSchema(ctx, db)
}

// WriteBatch writes the main log table (including HEX) within a single transaction.
func (p *Plugin) WriteBatch(ctx context.Context, tx *sql.Tx, records []plugin.LogRecord) (int64, error) {
	typed := make([]Record, 0, len(records))
	for i, rec := range records {
		r, ok := rec.(Record)
		if !ok {
			return 0, fmt.Errorf("protocol_a: record %d has type %T, want protocol_a.Record", i, rec)
		}
		typed = append(typed, r)
	}
	return WriteBatch(ctx, tx, typed)
}

// Hex queries the HEX of a single log entry on demand (implements plugin.Hexer).
// New databases read from protocol_csv_ascii.hex_string; unmigrated old
// databases fall back in order to logs_a.hex_string and then v2's logs_a_hex.
func (p *Plugin) Hex(ctx context.Context, db *sql.DB, id int64) (string, error) {
	queries := []string{
		`SELECT hex_string FROM ` + TableName + ` WHERE id = ?`,
		`SELECT hex_string FROM ` + legacyTableName + ` WHERE id = ?`,
		`SELECT hex_string FROM ` + legacyHexTable + ` WHERE log_id = ?`,
	}
	var lastErr error
	for _, q := range queries {
		var hex sql.NullString
		err := db.QueryRowContext(ctx, q, id).Scan(&hex)
		switch {
		case err == nil:
			return hex.String, nil
		case err == sql.ErrNoRows:
			return "", nil
		case isMissingTable(err) || isMissingColumn(err):
			lastErr = err
			continue
		default:
			return "", err
		}
	}
	if lastErr == nil {
		return "", nil
	}
	return "", lastErr
}

// isMissingColumn reports whether the error is a "table is missing a column" error (old schema).
func isMissingColumn(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such column")
}

// isMissingTable reports whether the error is a "no such table" error (unmigrated old database).
func isMissingTable(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table")
}
