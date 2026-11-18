// Package stats holds runtime counters shared across components, read by the
// Dashboard and logs. All counters use atomic operations and can be updated
// concurrently by multiple goroutines.
package stats

import (
	"math"
	"sync"
	"sync/atomic"
	"time"
)

// rateTau is the exponential smoothing time constant for the receive rate.
// Using a time constant instead of a fixed sample count means the meaning of
// the smoothing stays the same even when the UI refresh interval changes or a
// long gap occurs.
const rateTau = 2 * time.Second

// Counters is the global set of counters.
type Counters struct {
	ReceivedTotal  atomic.Int64 // successfully parsed and enqueued log records
	Resyncs        atomic.Int64 // frame resync count
	DiscardedBytes atomic.Int64 // total bytes discarded during resync
	ParseFailures  atomic.Int64 // number of frames that failed to parse
	// ConnErrors counts genuine connection-layer errors: accept failures, dial
	// failures, and non-EOF read errors. Normal disconnects (EOF) and idle
	// timeouts are not counted here; idle timeouts are accumulated separately in
	// IdleTimeouts.
	ConnErrors     atomic.Int64
	IdleTimeouts   atomic.Int64 // connections closed by read idle timeout (not double-counted in ConnErrors)
	ActiveConns    atomic.Int64 // currently active TCP connections
	OpenedConns    atomic.Int64 // total connections established
	WrittenRecords atomic.Int64 // records written to the database
	WriteFailures  atomic.Int64 // failed database write transactions (including retries)
	DroppedRecords atomic.Int64 // records dropped after repeated failures

	rateMu   sync.Mutex
	lastAt   time.Time
	lastSeen int64
	smoothed float64
}

// New creates an empty set of counters.
func New() *Counters { return &Counters{} }

// Snapshot is a point-in-time snapshot of the counters.
type Snapshot struct {
	ReceivedTotal  int64
	Resyncs        int64
	DiscardedBytes int64
	ParseFailures  int64
	ConnErrors     int64
	IdleTimeouts   int64
	ActiveConns    int64
	OpenedConns    int64
	WrittenRecords int64
	WriteFailures  int64
	DroppedRecords int64
	ReceivedRate   float64 // records/second
}

// Snapshot captures the current counters; ReceivedRate is the receive rate after
// rateTau exponential smoothing, avoiding the jumping between 0 and 2x that
// single-interval 500ms sampling shows at low rates.
func (c *Counters) Snapshot() Snapshot {
	received := c.ReceivedTotal.Load()
	now := time.Now()

	c.rateMu.Lock()
	if c.lastAt.IsZero() {
		// The first sample only establishes a baseline, so pre-start accumulated
		// values are not taken as an instantaneous rate.
		c.lastAt = now
		c.lastSeen = received
	} else if elapsed := now.Sub(c.lastAt); elapsed > 0 {
		instant := float64(received-c.lastSeen) / elapsed.Seconds()
		if instant < 0 {
			instant = 0
		}
		// alpha = 1 - exp(-dt/tau): the shorter the sampling interval, the smaller
		// the weight of the new sample; when the interval is much larger than tau
		// (UI not refreshed for a long time), it approaches averaging over the
		// actual interval.
		alpha := 1 - math.Exp(-elapsed.Seconds()/rateTau.Seconds())
		c.smoothed += (instant - c.smoothed) * alpha
		c.lastAt = now
		c.lastSeen = received
	}
	rate := c.smoothed
	c.rateMu.Unlock()

	return Snapshot{
		ReceivedTotal:  received,
		Resyncs:        c.Resyncs.Load(),
		DiscardedBytes: c.DiscardedBytes.Load(),
		ParseFailures:  c.ParseFailures.Load(),
		ConnErrors:     c.ConnErrors.Load(),
		IdleTimeouts:   c.IdleTimeouts.Load(),
		ActiveConns:    c.ActiveConns.Load(),
		OpenedConns:    c.OpenedConns.Load(),
		WrittenRecords: c.WrittenRecords.Load(),
		WriteFailures:  c.WriteFailures.Load(),
		DroppedRecords: c.DroppedRecords.Load(),
		ReceivedRate:   rate,
	}
}
