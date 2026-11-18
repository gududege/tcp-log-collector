package protocol_a

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// ReceiveTimeLayout is the format of receive_time (UTC, no Z).
// A decimal point precedes the milliseconds: yyyy-MM-ddThh:mm:ss.fff.
const ReceiveTimeLayout = "2006-01-02T15:04:05.000"

const insertLogs = `INSERT INTO ` + TableName + `
    (receive_time, source, event_time, event_level, object, event, description, hex_string)
    VALUES (?, ?, ?, ?, ?, ?, ?, ?)`

// FormatReceiveTime formats a time as UTC `yyyy-MM-ddThh:mm:ss.fff` (no Z).
func FormatReceiveTime(t time.Time) string {
	return t.UTC().Format(ReceiveTimeLayout)
}

// WriteBatch writes the main log table (including HEX) in a single transaction
// and returns the auto-increment id of the last record.
// The caller is responsible for committing/rolling back the transaction.
func WriteBatch(ctx context.Context, tx *sql.Tx, records []Record) (int64, error) {
	if len(records) == 0 {
		return 0, nil
	}
	logStmt, err := tx.PrepareContext(ctx, insertLogs)
	if err != nil {
		return 0, fmt.Errorf("prepare insert %s: %w", TableName, err)
	}
	defer func() { _ = logStmt.Close() }()

	var lastID int64
	for _, r := range records {
		res, err := logStmt.ExecContext(ctx,
			FormatReceiveTime(r.ReceiveTime),
			r.Source,
			r.EventTime,
			r.EventLevel,
			r.Object,
			r.Event,
			r.Description,
			r.HexPayload,
		)
		if err != nil {
			return lastID, fmt.Errorf("insert %s: %w", TableName, err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			return lastID, fmt.Errorf("last insert id: %w", err)
		}
		lastID = id
	}
	return lastID, nil
}
