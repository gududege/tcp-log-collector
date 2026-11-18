// Package plugin defines the compile-time contract for protocol plugins and
// their registry. A plugin is only responsible for frame reading, parsing,
// schema creation, and batch writes; it does not manage TCP connections or
// create a Writer.
package plugin

import (
	"bufio"
	"context"
	"database/sql"
	"log/slog"
	"time"

	"tcp-log-collector/internal/stats"
)

// LogRecord is one structured log entry. Each protocol package provides the
// concrete type.
type LogRecord interface {
	// Protocol returns the owning protocol name (matching ProtocolPlugin.Name).
	Protocol() string
	// Meta returns the source information filled in by the Receiver during
	// parsing.
	Meta() RecordMeta
}

// RecordMeta is filled in by the Receiver once a frame has been read.
type RecordMeta struct {
	ConnID      string
	Source      string
	ReceiveTime time.Time
}

// Framer reads complete frames from a byte stream. Implementations must handle
// fragmentation and concatenation themselves and must not close the connection
// because of protocol errors (return an error only for I/O errors).
type Framer interface {
	ReadFrame(r *bufio.Reader) ([]byte, error)
}

// FrameFlusher is an optional Framer capability: the Receiver calls Flush when
// the connection ends to settle the last unfinished resync window. If bytes
// already discarded are not settled on connection close, the Dashboard's
// discarded-bytes and resync statistics would be too low.
type FrameFlusher interface {
	Flush()
}

// FramerConfig holds the parameters used to create a Framer for each connection.
type FramerConfig struct {
	ConnID             string
	FrameTimeout       time.Duration
	SetReadDeadline    func(t time.Time) error
	Logger             *slog.Logger
	Stats              *stats.Counters
	RateLimitPerSecond int
	// TimeoutFatal is consulted after a per-frame read timeout: returning true
	// means the timeout should abort the receive loop (for example, the
	// read-idle timeout has expired) and the Framer surfaces it as an I/O error
	// without counting a resync; returning false or nil treats it as a
	// candidate-frame failure and resyncs.
	TimeoutFatal func() bool
}

// ProtocolPlugin is the full contract for a protocol plugin.
type ProtocolPlugin interface {
	// Name returns the protocol name (used both in connection configuration and
	// for queue grouping).
	Name() string
	// NewFramer creates an independent frame reader for each TCP connection.
	NewFramer(cfg FramerConfig) Framer
	// Parse turns the payload returned by the framing layer into one record;
	// meta is filled in by the Receiver.
	Parse(frame []byte, meta RecordMeta) (LogRecord, error)
	// InitSchema creates or upgrades this plugin's tables and writes schema_meta.
	InitSchema(ctx context.Context, db *sql.DB) error
	// WriteBatch writes a batch of records in one transaction and returns the
	// auto-increment id of the last record.
	WriteBatch(ctx context.Context, tx *sql.Tx, records []LogRecord) (lastID int64, err error)
	// Table returns the primary table name used for read-only browsing (fixed
	// columns: receive_time/source/event_time/event_level/object/event/
	// description).
	Table() string
}

// Hexer is an optional capability: the UI queries the raw HEX on demand when
// viewing details. Protocols that do not implement it show no HEX in details.
type Hexer interface {
	Hex(ctx context.Context, db *sql.DB, id int64) (string, error)
}
