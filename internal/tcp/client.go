package tcp

import (
	"context"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"tcp-log-collector/internal/pipeline"
	"tcp-log-collector/internal/plugin"
	"tcp-log-collector/internal/stats"
)

// ClientState is the Client connection state.
type ClientState string

const (
	StateConnecting ClientState = "connecting"
	StateConnected  ClientState = "connected"
	StateBackoff    ClientState = "backoff"
	StateStopped    ClientState = "stopped"
)

// Default reconnect parameters (spec 3.3).
const (
	DefaultReconnectInitial = 1 * time.Second
	DefaultReconnectMax     = 30 * time.Second
)

// ClientOptions configures a TCP Client instance.
type ClientOptions struct {
	// ConnID is the connection config ID (immutable), used for the conn_id log field and frame read configuration.
	ConnID string
	// ConnName is the connection config name, used to build the source
	// (connection_name@remote_ip:port, spec 6.2); falls back to ConnID when empty.
	ConnName   string
	RemoteAddr string
	Plugin     plugin.ProtocolPlugin

	Queue  *pipeline.Queue
	Stats  *stats.Counters
	Logger *slog.Logger

	FrameTimeout       time.Duration
	IdleTimeout        time.Duration
	RateLimitPerSecond int

	ReconnectInitial time.Duration
	ReconnectMax     time.Duration

	// OnFrame / OnConnError let Manager do per-connection accounting.
	OnFrame     func()
	OnConnError func()

	// OnRawData is called with the raw bytes after each socket Read
	// (source = connection_name@remote_ip:port), for side-band printing in Log Viewer;
	// it is unrelated to protocol parsing.
	OnRawData func(source string, at time.Time, data []byte)
	// OnConnEvent is called when a dial successfully establishes a connection and on the subsequent disconnect, for Log Viewer MSG output.
	OnConnEvent ConnEvent

	// DialFunc allows test injection; when nil, a net.Dialer with KeepAlive is used.
	DialFunc func(ctx context.Context, addr string) (net.Conn, error)
	// SleepFunc allows test injection; returning false means the wait was canceled.
	SleepFunc func(ctx context.Context, d time.Duration) bool
}

// Client actively connects to the remote end and reconnects automatically (exponential backoff, fixed multiplier of 2).
type Client struct {
	opts ClientOptions

	state     atomic.Value // ClientState
	lastErr   atomic.Value // string
	nextRetry atomic.Int64 // UnixNano, 0 means no retry planned

	// mu guards the connection and lifecycle fields: started means the run goroutine has been created;
	// stopped means Stop has been called (subsequent Start calls refuse to start, avoiding leaks).
	// It does not use a pair of sync.Once: if Stop runs before Start, the once would be exhausted and a
	// goroutine started later by Start could never be stopped.
	mu      sync.Mutex
	conn    net.Conn
	cancel  context.CancelFunc
	done    chan struct{}
	started bool
	stopped bool
}

// NewClient creates a Client.
func NewClient(opts ClientOptions) *Client {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Stats == nil {
		opts.Stats = stats.New()
	}
	if opts.Queue == nil {
		panic("tcp: ClientOptions.Queue must not be nil")
	}
	if opts.Plugin == nil {
		panic("tcp: ClientOptions.Plugin must not be nil")
	}
	// Defaults for FrameTimeout / rate limiting are applied centrally in plugin.NewFraming.
	if opts.ReconnectInitial <= 0 {
		opts.ReconnectInitial = DefaultReconnectInitial
	}
	if opts.ReconnectMax < opts.ReconnectInitial {
		opts.ReconnectMax = opts.ReconnectInitial
	}
	if opts.DialFunc == nil {
		dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		opts.DialFunc = func(ctx context.Context, addr string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", addr)
		}
	}
	if opts.SleepFunc == nil {
		opts.SleepFunc = sleepCtx
	}

	c := &Client{opts: opts}
	c.state.Store(StateStopped)
	c.lastErr.Store("")
	return c
}

// Start starts the connection loop (non-blocking). Repeated calls and calls after Stop have no effect.
func (c *Client) Start(ctx context.Context) {
	c.mu.Lock()
	if c.started || c.stopped {
		c.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.done = make(chan struct{})
	c.started = true
	c.mu.Unlock()

	c.setState(StateConnecting)
	go c.run(runCtx)
}

// Stop stops reconnecting and closes the current connection, waiting for the goroutine to exit (idempotent).
// When called before Start it records the stopped state, so a later Start refuses to start.
func (c *Client) Stop() {
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	c.stopped = true
	cancel, conn, done := c.cancel, c.conn, c.done
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
	if done != nil {
		<-done
	}
	c.setState(StateStopped)
}

// State returns the current state.
func (c *Client) State() ClientState {
	if v, ok := c.state.Load().(ClientState); ok {
		return v
	}
	return StateStopped
}

// LastError returns the most recent connection error (empty means none).
func (c *Client) LastError() string {
	if v, ok := c.lastErr.Load().(string); ok {
		return v
	}
	return ""
}

// NextRetryAt returns the planned reconnect time (zero means none).
func (c *Client) NextRetryAt() time.Time {
	ns := c.nextRetry.Load()
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

func (c *Client) run(ctx context.Context) {
	defer close(c.done)
	defer c.setState(StateStopped)

	backoff := c.opts.ReconnectInitial
	for {
		if ctx.Err() != nil {
			return
		}
		c.setState(StateConnecting)
		c.nextRetry.Store(0)

		conn, err := c.opts.DialFunc(ctx, c.opts.RemoteAddr)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			c.opts.Stats.ConnErrors.Add(1)
			if c.opts.OnConnError != nil {
				c.opts.OnConnError()
			}
			c.setLastErr(err)
			c.opts.Logger.Warn("TCP connection failed, preparing to reconnect",
				"conn_id", c.opts.ConnID, "remote", c.opts.RemoteAddr,
				"retry_in", backoff.String(), "error", err)
			c.setState(StateBackoff)
			c.nextRetry.Store(time.Now().Add(backoff).UnixNano())
			if !c.opts.SleepFunc(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff, c.opts.ReconnectMax)
			continue
		}

		// The dial succeeded but cancellation already happened (Stop racing with dial completion): discard the connection and exit.
		// Otherwise Stop would snapshot conn as nil after setConn, leaking the new connection and the
		// receive goroutine, and Stop would wait for a receiver that never exits.
		if ctx.Err() != nil {
			_ = conn.Close()
			return
		}

		// KeepAlive is enabled automatically by Dialer.KeepAlive (30s); no explicit setup is needed.
		c.setConn(conn)
		c.setLastErr(nil)
		c.setState(StateConnected)
		backoff = c.opts.ReconnectInitial
		connectedAt := time.Now()
		c.opts.Logger.Info("TCP client connected",
			"conn_id", c.opts.ConnID, "remote", c.opts.RemoteAddr,
			"protocol", c.opts.Plugin.Name())

		source := sourceName(c.opts.ConnName, c.opts.ConnID) + "@" + c.opts.RemoteAddr
		if c.opts.OnConnEvent != nil {
			c.opts.OnConnEvent(source, time.Now().UTC(), true)
		}
		runReceiver(ctx, receiverConfig{
			ConnID:             c.opts.ConnID,
			Source:             source,
			Plugin:             c.opts.Plugin,
			Conn:               conn,
			Queue:              c.opts.Queue,
			Stats:              c.opts.Stats,
			Logger:             c.opts.Logger,
			FrameTimeout:       c.opts.FrameTimeout,
			IdleTimeout:        c.opts.IdleTimeout,
			RateLimitPerSecond: c.opts.RateLimitPerSecond,
			OnFrame:            c.opts.OnFrame,
			OnConnError:        c.opts.OnConnError,
			OnRawData:          c.opts.OnRawData,
		})
		_ = conn.Close()
		c.setConn(nil)
		// Both the reconnect path and the Stop/ctx cancellation path reach here, ensuring exactly one event pair per successful connection.
		if c.opts.OnConnEvent != nil {
			c.opts.OnConnEvent(source, time.Now().UTC(), false)
		}

		if ctx.Err() != nil {
			return
		}
		// A normal disconnect (EOF/peer close) is not a connection error; real read errors have already been
		// counted in ConnErrors by runReceiver. Here we only handle reconnecting.
		c.opts.Logger.Warn("TCP client disconnected, preparing to reconnect",
			"conn_id", c.opts.ConnID, "remote", c.opts.RemoteAddr,
			"connected_for", time.Since(connectedAt).Truncate(time.Second).String(),
			"retry_in", backoff.String())
		c.setState(StateBackoff)
		c.nextRetry.Store(time.Now().Add(backoff).UnixNano())
		if !c.opts.SleepFunc(ctx, backoff) {
			return
		}
		backoff = nextBackoff(backoff, c.opts.ReconnectMax)
	}
}

func (c *Client) setState(s ClientState) { c.state.Store(s) }

func (c *Client) setLastErr(err error) {
	if err == nil {
		c.lastErr.Store("")
		return
	}
	c.lastErr.Store(err.Error())
}

func (c *Client) setConn(conn net.Conn) {
	c.mu.Lock()
	c.conn = conn
	c.mu.Unlock()
}

func nextBackoff(current, max time.Duration) time.Duration {
	if current >= max {
		return max
	}
	next := current * 2
	if next > max {
		return max
	}
	return next
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
