package tcp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"time"

	"tcp-log-collector/internal/logging"
	"tcp-log-collector/internal/pipeline"
	"tcp-log-collector/internal/plugin"
	"tcp-log-collector/internal/stats"
)

// readerBufferSize is the read buffer size shared by all connections (larger than the single-frame maximum:
// STX + 3-digit Length + max 996-byte Payload + ETX ≈ 1001 bytes).
const readerBufferSize = 4096

// ConnEvent is called when each TCP connection is established (opened=true) or closed (opened=false).
// at is when the event occurred; source uses the same source identifier as data entries.
type ConnEvent func(source string, at time.Time, opened bool)

// sourceName returns the prefix of source: the connection config name takes priority, falling back to the connection ID.
// The full source format is connection_name@remote_ip:remote_port (spec 6.2).
func sourceName(name, connID string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return connID
	}
	return name
}

// receiverConfig is the input to the shared receive loop (reused by each Server client connection and each Client connection).
type receiverConfig struct {
	ConnID string
	// Source is connection_name@remote_ip:remote_port; it is written into stored records
	// and also passed to OnRawData for side-band printing in Log Viewer.
	Source string
	Plugin plugin.ProtocolPlugin
	Conn   net.Conn

	Queue              *pipeline.Queue
	Stats              *stats.Counters
	Logger             *slog.Logger
	FrameTimeout       time.Duration
	IdleTimeout        time.Duration
	RateLimitPerSecond int
	// OnFrame is called after each frame is successfully enqueued (for per-connection accounting).
	OnFrame func()
	// OnConnError is called on connection errors/idle timeouts (for per-connection accounting).
	OnConnError func()
	// OnRawData is called after each successful socket Read, with
	// connection_name@remote_ip:remote_port, the read time and the raw bytes read
	// at that time (which may contain partial packets, coalesced packets or garbage). The callback must return promptly and must not do I/O or parsing.
	OnRawData func(source string, at time.Time, data []byte)
}

// rawConn calls back the raw bytes after each successful socket Read, for side-band printing in Log Viewer.
// All other net.Conn semantics are passed through unchanged, so frame reading, intra-frame timeouts and read-idle timeouts are unaffected.
type rawConn struct {
	net.Conn
	onRead func(at time.Time, p []byte)
}

func (c *rawConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.onRead != nil {
		c.onRead(time.Now().UTC(), p[:n])
	}
	return n, err
}

// idleDeadline combines the "intra-frame read timeout" with the "read idle timeout":
//   - Framer sets/clears the intra-frame timeout (0 means clear);
//   - the deadline is never later than lastFrame + idle, so idle close can also trigger while waiting for STX/prefix or frame data.
type idleDeadline struct {
	conn net.Conn
	idle time.Duration
	last time.Time
}

func newIdleDeadline(conn net.Conn, idle time.Duration) *idleDeadline {
	return &idleDeadline{conn: conn, idle: idle, last: time.Now()}
}

// touch records the time a complete frame was received.
func (d *idleDeadline) touch() { d.last = time.Now() }

// idleAt returns the idle deadline of the current frame window.
func (d *idleDeadline) idleAt() time.Time { return d.last.Add(d.idle) }

// expired reports whether the read idle timeout has been reached. It uses the same source as the value
// passed to SetReadDeadline, avoiding misclassifying an idle close as a read error due to clock
// granularity jitter when comparing with time.Since(last).
func (d *idleDeadline) expired() bool {
	return d.idle > 0 && !time.Now().Before(d.idleAt())
}

func (d *idleDeadline) set(t time.Time) error {
	if d.idle <= 0 {
		return d.conn.SetReadDeadline(t)
	}
	idleAt := d.last.Add(d.idle)
	if t.IsZero() || t.After(idleAt) {
		return d.conn.SetReadDeadline(idleAt)
	}
	return d.conn.SetReadDeadline(t)
}

// runReceiver runs the "byte stream → Framer → Parser → central queue" loop until the connection closes.
func runReceiver(ctx context.Context, cfg receiverConfig) {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	parseLimiter := logging.NewRateLimiter(plugin.NormalizeRateLimit(cfg.RateLimitPerSecond))

	// Raw message side channel: wrap the connection to intercept each socket Read; completely unrelated to protocol parsing.
	// Partial packets, coalesced packets and garbage bytes are all passed to OnRawData as-is.
	conn := cfg.Conn
	if cfg.OnRawData != nil {
		conn = &rawConn{
			Conn: cfg.Conn,
			onRead: func(at time.Time, p []byte) {
				cfg.OnRawData(cfg.Source, at, p)
			},
		}
	}

	deadline := newIdleDeadline(conn, cfg.IdleTimeout)
	reader := bufio.NewReaderSize(conn, readerBufferSize)
	framer := cfg.Plugin.NewFramer(plugin.FramerConfig{
		ConnID:             cfg.ConnID,
		FrameTimeout:       cfg.FrameTimeout,
		SetReadDeadline:    deadline.set,
		Logger:             logger,
		Stats:              cfg.Stats,
		RateLimitPerSecond: cfg.RateLimitPerSecond,
		TimeoutFatal:       deadline.expired,
	})
	// When the connection ends (EOF/read error/idle close), settle the last unfinished resync window:
	// otherwise, for a connection that disconnects after receiving only garbage, its discarded bytes and resync count would not be counted.
	if flusher, ok := framer.(plugin.FrameFlusher); ok {
		defer flusher.Flush()
	}

	remote := cfg.Conn.RemoteAddr().String()
	for {
		payload, err := framer.ReadFrame(reader)
		if err != nil {
			if cfg.IdleTimeout > 0 && plugin.IsTimeout(err) && deadline.expired() {
				// An idle timeout is a policy-driven close, counted separately in IdleTimeouts;
				// it is not merged into ConnErrors and does not trigger the per-connection error
				// callback, keeping the Dashboard and Connections page consistent.
				cfg.Stats.IdleTimeouts.Add(1)
				logger.Info("TCP connection read idle timeout, closed",
					"conn_id", cfg.ConnID, "remote", remote, "idle_timeout", cfg.IdleTimeout.String())
				return
			}
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				cfg.Stats.ConnErrors.Add(1)
				if cfg.OnConnError != nil {
					cfg.OnConnError()
				}
				logger.Warn("TCP read error",
					"conn_id", cfg.ConnID, "remote", remote, "error", err)
			}
			return
		}
		deadline.touch()

		meta := plugin.RecordMeta{
			ConnID:      cfg.ConnID,
			Source:      cfg.Source,
			ReceiveTime: time.Now().UTC(),
		}
		record, perr := cfg.Plugin.Parse(payload, meta)
		if perr != nil {
			cfg.Stats.ParseFailures.Add(1)
			logParseFailure(logger, parseLimiter, cfg.ConnID, remote, cfg.Plugin.Name(), perr, payload)
			continue
		}

		msg := pipeline.Message{Protocol: cfg.Plugin.Name(), Record: record}
		if err := cfg.Queue.Push(ctx, msg); err != nil {
			if errors.Is(err, pipeline.ErrQueueClosed) {
				return
			}
			// Frames already read during shutdown still need to be enqueued (spec chapter 8).
			if err := cfg.Queue.PushBlocking(msg); err != nil {
				return
			}
		}
		cfg.Stats.ReceivedTotal.Add(1)
		if cfg.OnFrame != nil {
			cfg.OnFrame()
		}
	}
}

// logParseFailure logs parse-failure frames: they are not stored, only logged (including the full Payload HEX).
func logParseFailure(logger *slog.Logger, limiter *logging.RateLimiter, connID, remote, protocol string, perr error, payload []byte) {
	if !limiter.Allow() {
		return
	}
	attrs := []any{
		"conn_id", connID,
		"remote", remote,
		"protocol", protocol,
		"reason", perr.Error(),
		"payload_len", len(payload),
		"payload_hex", plugin.HexUpper(payload),
	}
	if n := limiter.TakeSuppressed(); n > 0 {
		attrs = append(attrs, "suppressed_logs", n)
	}
	logger.Warn("frame parsing failed, discarded (not written to database)", attrs...)
}
