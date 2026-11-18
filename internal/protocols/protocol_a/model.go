// Package protocol_a implements frame reading, field parsing, SQLite schema
// management, and batch writing for Protocol_CSV_ASCII.
//
// Frame format:
//
//	+------+--------+---+------------+-------------+--------+-------+-------------------+------+
//	| STX  | Length | , | Event Time | Event Level | Object | Event | Event Description | ETX  |
//	+------+--------+---+------------+-------------+--------+-------+-------------------+------+
//	| 0x02 | 3 byte | 1 | 23 bytes   | variable    | var.   | var.  | variable          | 0x03 |
//	+------+--------+---+------------+-------------+--------+-------+-------------------+------+
//
// Length = the 3 Length characters plus the number of Payload bytes that follow;
// the Payload starts with the ',' separator (between Length and Event Time) and
// does not itself include Length.
package protocol_a

import (
	"time"

	"tcp-log-collector/internal/plugin"
)

// Protocol identity and frame constants.
const (
	// ProtocolName is the protocol name used in display and configuration
	// (the legacy name protocol_a is migrated automatically).
	ProtocolName = "Protocol_CSV_ASCII"
	// legacyProtocolName is the protocol name before the rename; it is only
	// used to migrate schema_meta records in old databases.
	legacyProtocolName = "protocol_a"
	// TableName is the main log table name, kept consistent with the protocol
	// name (lowercase); since v3 the HEX payload is stored in the hex_string column.
	TableName = "protocol_csv_ascii"

	STX = 0x02
	ETX = 0x03

	MinFrameLength = 3
	MaxFrameLength = 999

	// DefaultFrameTimeout is the read timeout for a candidate frame (after STX);
	// a timeout is handled as a resynchronization.
	DefaultFrameTimeout = 5 * time.Second
)

// Record is one fully parsed Protocol A log entry.
type Record struct {
	// Meta fields are filled in by the Receiver during parsing
	// (conn_id/source/receive_time).
	ConnID      string
	Source      string
	ReceiveTime time.Time

	EventTime   string
	EventLevel  string
	Object      string
	Event       string
	Description string
	// HexPayload is the uppercase hexadecimal of the Payload (without Length,
	// without STX/ETX, starting with the ',' separator).
	HexPayload string
}

// Protocol implements plugin.LogRecord.
func (r Record) Protocol() string { return ProtocolName }

// Meta implements plugin.LogRecord.
func (r Record) Meta() plugin.RecordMeta {
	return plugin.RecordMeta{ConnID: r.ConnID, Source: r.Source, ReceiveTime: r.ReceiveTime}
}
