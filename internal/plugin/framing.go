// framing.go provides frame-reading infrastructure that is independent of the
// wire format: per-frame read deadline management, resync tracking, and
// aggregated Warn logs (spec 5.3). Protocol framers compose it so resync
// statistics and logging behave consistently across protocols.
package plugin

import (
	"bufio"
	"errors"
	"log/slog"
	"net"
	"time"

	"tcp-log-collector/internal/logging"
	"tcp-log-collector/internal/stats"
)

// Common defaults for frame reading (spec 5.3).
const (
	// DefaultFrameTimeout is the default read timeout for a candidate frame (5s).
	DefaultFrameTimeout = 5 * time.Second
	// DefaultRateLimitPerSecond is the default rate limit for error logs
	// (at most 10 per second).
	DefaultRateLimitPerSecond = 10
)

// NormalizeRateLimit normalizes the rate-limit setting: 0 uses the default,
// and a negative value means unlimited (0).
func NormalizeRateLimit(n int) int {
	if n == 0 {
		return DefaultRateLimitPerSecond
	}
	if n < 0 {
		return 0
	}
	return n
}

// IsTimeout reports whether err is a read timeout.
func IsTimeout(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return ne.Timeout()
	}
	return false
}

// Framing is shared frame-reading infrastructure, composed by each protocol
// Framer.
type Framing struct {
	connID          string
	frameTimeout    time.Duration
	setReadDeadline func(t time.Time) error
	logger          *slog.Logger
	stats           *stats.Counters
	limiter         *logging.RateLimiter
	timeoutFatal    func() bool

	tracker resyncTracker
}

// NewFraming builds a Framing from FramerConfig. Fallbacks for frameTimeout and
// the rate limit are applied here uniformly: when FrameTimeout <= 0 it uses
// defaultFrameTimeout (or DefaultFrameTimeout if that is also <= 0), and
// RateLimitPerSecond of 0 / negative falls back to the default of 10 / unlimited
// respectively.
func NewFraming(cfg FramerConfig, defaultFrameTimeout time.Duration) *Framing {
	if defaultFrameTimeout <= 0 {
		defaultFrameTimeout = DefaultFrameTimeout
	}
	frameTimeout := cfg.FrameTimeout
	if frameTimeout <= 0 {
		frameTimeout = defaultFrameTimeout
	}
	return &Framing{
		connID:          cfg.ConnID,
		frameTimeout:    frameTimeout,
		setReadDeadline: cfg.SetReadDeadline,
		logger:          cfg.Logger,
		stats:           cfg.Stats,
		limiter:         logging.NewRateLimiter(NormalizeRateLimit(cfg.RateLimitPerSecond)),
		timeoutFatal:    cfg.TimeoutFatal,
	}
}

// FatalTimeout reports whether the frame read timeout that just occurred should
// abort the receive loop (for example, the read-idle timeout has expired). It is
// injected by the Receiver through FramerConfig.TimeoutFatal.
func (f *Framing) FatalTimeout() bool {
	return f.timeoutFatal != nil && f.timeoutFatal()
}

// FrameTimeout returns the effective per-frame read timeout.
func (f *Framing) FrameTimeout() time.Duration { return f.frameTimeout }

// PeekTimed sets the timeout and peeks n bytes during the frame-read phase.
// It must be paired with ClearDeadline: blocked reads resume once the candidate
// frame is finished.
func (f *Framing) PeekTimed(r *bufio.Reader, n int) ([]byte, error) {
	if f.setReadDeadline != nil {
		_ = f.setReadDeadline(time.Now().Add(f.frameTimeout))
	}
	return r.Peek(n)
}

// ClearDeadline clears the per-frame read timeout and restores blocking reads.
func (f *Framing) ClearDeadline() {
	if f.setReadDeadline != nil {
		_ = f.setReadDeadline(time.Time{})
	}
}

// Fail records the reason a candidate frame failed; the first reason within a
// resync window is kept.
func (f *Framing) Fail(reason string) { f.tracker.fail(reason) }

// Drop discards n bytes and counts them in the resync statistics.
func (f *Framing) Drop(r *bufio.Reader, n int) error {
	b, err := r.Peek(n)
	if err != nil {
		return err
	}
	f.tracker.addBytes(b)
	_, err = r.Discard(n)
	return err
}

// FinishResync settles an alignment window after a valid frame has been read
// (spec 5.3). It counts a resync only when a candidate-frame failure (fail)
// occurred within the window: Resyncs is incremented and one aggregated Warn is
// emitted (connection ID, discarded bytes, first failure reason, 32-byte HEX
// preview). Garbage bytes before or between frames are part of the normal
// alignment process: they only accumulate DiscardedBytes, without counting a
// resync or emitting a Warn (otherwise devices that interleave newlines between
// frames would keep inflating the resync count and flooding the logs).
// extra appends protocol-specific attributes as key/value pairs. Nothing is
// logged byte by byte; entries beyond the rate limit are suppressed and merged
// into suppressed_logs on the next emission.
func (f *Framing) FinishResync(extra ...any) {
	f.settle("frame resync completed (discarded pseudo-frame bytes and realigned)", extra...)
}

// Flush settles the last unfinished alignment window when a connection ends.
// Those bytes really were discarded; there was just no next valid frame to
// settle them. Leaving them unsettled would undercount the Dashboard's
// discarded-bytes and resync counters (for example, when a connection sends
// only garbage and then disconnects). Called by the Receiver through
// plugin.FrameFlusher on exit.
func (f *Framing) Flush() {
	f.settle("connection closed with an unfinished frame resync; discarded bytes settled")
}

// settle settles and clears the current alignment window; msg is the title of
// the aggregated Warn log.
func (f *Framing) settle(msg string, extra ...any) {
	t := &f.tracker
	bytes := t.bytes
	failed := t.active
	reason := t.reason
	sample, sampleLen := t.sample, t.sampleLen
	f.tracker = resyncTracker{}

	if bytes == 0 && !failed {
		return
	}
	var totalDiscarded int64 = bytes
	if f.stats != nil {
		if bytes > 0 {
			f.stats.DiscardedBytes.Add(bytes)
		}
		if failed {
			f.stats.Resyncs.Add(1)
		}
		totalDiscarded = f.stats.DiscardedBytes.Load()
	}
	if !failed {
		return
	}
	if f.logger != nil && f.limiter.Allow() {
		attrs := []any{
			"conn_id", f.connID,
			"discarded_bytes", bytes,
			"discarded_bytes_total", totalDiscarded,
			"reason", reason,
			"preview_hex", HexUpper(sample[:sampleLen]),
		}
		attrs = append(attrs, extra...)
		if n := f.limiter.TakeSuppressed(); n > 0 {
			attrs = append(attrs, "suppressed_logs", n)
		}
		f.logger.Warn(msg, attrs...)
	}
}

// resyncTracker accumulates discarded bytes, the first failure reason, and a
// data preview within one resync window.
type resyncTracker struct {
	active    bool
	bytes     int64
	reason    string
	sample    [32]byte
	sampleLen int
}

func (t *resyncTracker) fail(reason string) {
	t.active = true
	if t.reason == "" {
		t.reason = reason
	}
}

func (t *resyncTracker) addBytes(b []byte) {
	// Note: active is deliberately not set here. Garbage bytes alone do not
	// indicate a candidate-frame failure; only fail() marks the window as a real
	// resync.
	t.bytes += int64(len(b))
	for _, c := range b {
		if t.sampleLen >= len(t.sample) {
			return
		}
		t.sample[t.sampleLen] = c
		t.sampleLen++
	}
}
