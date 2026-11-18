// Package tcp implements TCP Server / Client connection management:
// one Receiver goroutine per connection parses data with the protocol plugin configured for the connection and writes it to the central queue.
package tcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"tcp-log-collector/internal/pipeline"
	"tcp-log-collector/internal/plugin"
	"tcp-log-collector/internal/stats"
)

// ServerOptions configures a TCP Server instance.
type ServerOptions struct {
	// ConnID is the connection config ID (immutable), used for the conn_id log field and frame read configuration.
	ConnID string
	// ConnName is the connection config name, used to build the source
	// (connection_name@remote_ip:port, spec 6.2); falls back to ConnID when empty.
	ConnName string
	// ListenAddr looks like 127.0.0.1:9000.
	ListenAddr string
	// Plugin is the protocol plugin used by all clients of this instance.
	Plugin plugin.ProtocolPlugin

	Queue  *pipeline.Queue
	Stats  *stats.Counters
	Logger *slog.Logger

	FrameTimeout       time.Duration
	IdleTimeout        time.Duration
	RateLimitPerSecond int

	// OnFrame / OnConnError let Manager do per-connection accounting.
	OnFrame     func()
	OnConnError func()

	// OnRawData is called with the raw bytes after each socket Read
	// (source = connection_name@remote_ip:port), for side-band printing in Log Viewer;
	// it is unrelated to protocol parsing.
	OnRawData func(source string, at time.Time, data []byte)
	// OnConnEvent is called when each accepted TCP connection is established/closed, for Log Viewer MSG output.
	OnConnEvent ConnEvent
}

// Peer is a snapshot of one of the Server's remote clients.
type Peer struct {
	RemoteAddr  string
	ConnectedAt time.Time
	Received    int64
}

type peerEntry struct {
	remote      string
	connectedAt time.Time
	received    atomic.Int64
}

// Server listens on a TCP port, with one Receiver goroutine per client connection.
type Server struct {
	opts ServerOptions

	mu      sync.Mutex
	ln      net.Listener
	conns   map[net.Conn]struct{}
	peers   map[net.Conn]*peerEntry
	stopped bool

	wg sync.WaitGroup
}

// NewServer creates a Server.
func NewServer(opts ServerOptions) *Server {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Stats == nil {
		opts.Stats = stats.New()
	}
	if opts.Queue == nil {
		panic("tcp: ServerOptions.Queue must not be nil")
	}
	if opts.Plugin == nil {
		panic("tcp: ServerOptions.Plugin must not be nil")
	}
	// Defaults for FrameTimeout / rate limiting are applied centrally in plugin.NewFraming.
	return &Server{
		opts:  opts,
		conns: make(map[net.Conn]struct{}),
		peers: make(map[net.Conn]*peerEntry),
	}
}

// Start begins listening and runs the accept loop in the background.
func (s *Server) Start(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.opts.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.opts.ListenAddr, err)
	}
	s.mu.Lock()
	s.ln = ln
	s.mu.Unlock()

	s.opts.Logger.Info("TCP server started",
		"conn_id", s.opts.ConnID, "protocol", s.opts.Plugin.Name(),
		"addr", ln.Addr().String(),
		"idle_timeout", s.opts.IdleTimeout.String())

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.acceptLoop(ctx)
	}()
	return nil
}

// Addr returns the actual listen address (valid after Start).
func (s *Server) Addr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln == nil {
		return nil
	}
	return s.ln.Addr()
}

// Stop stops accepting new connections, closes existing ones and waits for all Receivers to exit.
func (s *Server) Stop() {
	s.mu.Lock()
	if !s.stopped {
		s.stopped = true
		if s.ln != nil {
			_ = s.ln.Close()
		}
		for c := range s.conns {
			_ = c.Close()
		}
	}
	s.mu.Unlock()
	s.wg.Wait()
	s.opts.Logger.Info("TCP server stopped", "conn_id", s.opts.ConnID)
}

// Peers returns snapshots of remote clients (sorted by address).
func (s *Server) Peers() []Peer {
	s.mu.Lock()
	out := make([]Peer, 0, len(s.peers))
	for _, p := range s.peers {
		out = append(out, Peer{
			RemoteAddr:  p.remote,
			ConnectedAt: p.connectedAt,
			Received:    p.received.Load(),
		})
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].RemoteAddr < out[j].RemoteAddr })
	return out
}

// ActiveConns returns the number of currently active clients.
func (s *Server) ActiveConns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

func (s *Server) stopping() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopped
}

func (s *Server) acceptLoop(ctx context.Context) {
	var backoff time.Duration
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			if s.stopping() || errors.Is(err, net.ErrClosed) {
				return
			}
			s.opts.Stats.ConnErrors.Add(1)
			s.opts.Logger.Warn("accept failed", "conn_id", s.opts.ConnID, "error", err)
			// Exponential backoff for persistent errors (e.g. fd exhaustion) to avoid a busy loop saturating CPU and logs.
			// Use NewTimer+Stop rather than time.After: during a storm, time.After would keep one timer
			// per backoff interval, and each would persist until it fires (up to 5s).
			if backoff < 100*time.Millisecond {
				backoff = 100 * time.Millisecond
			} else if backoff < 5*time.Second {
				backoff *= 2
			}
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		backoff = 0
		if ctx.Err() != nil || s.stopping() {
			_ = conn.Close()
			return
		}

		peer := &peerEntry{remote: conn.RemoteAddr().String(), connectedAt: time.Now()}
		s.mu.Lock()
		if s.stopped {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.peers[conn] = peer
		s.mu.Unlock()

		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(ctx, conn, peer)
		}()
	}
}

// handle is the Receiver loop for a single client connection.
func (s *Server) handle(ctx context.Context, conn net.Conn, peer *peerEntry) {
	source := sourceName(s.opts.ConnName, s.opts.ConnID) + "@" + peer.remote
	if s.opts.OnConnEvent != nil {
		s.opts.OnConnEvent(source, time.Now().UTC(), true)
		// Runs after the existing defers (close conn, clean up peers), ensuring the connection is actually closed.
		defer func() {
			s.opts.OnConnEvent(source, time.Now().UTC(), false)
		}()
	}

	s.opts.Stats.ActiveConns.Add(1)
	s.opts.Stats.OpenedConns.Add(1)
	defer func() {
		s.opts.Stats.ActiveConns.Add(-1)
		_ = conn.Close()
		s.mu.Lock()
		delete(s.conns, conn)
		delete(s.peers, conn)
		s.mu.Unlock()
		s.opts.Logger.Info("TCP connection closed",
			"conn_id", s.opts.ConnID, "remote", peer.remote)
	}()

	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetKeepAlive(true)
		_ = tc.SetKeepAlivePeriod(30 * time.Second)
	}

	runReceiver(ctx, receiverConfig{
		ConnID:             s.opts.ConnID,
		Source:             source,
		Plugin:             s.opts.Plugin,
		Conn:               conn,
		Queue:              s.opts.Queue,
		Stats:              s.opts.Stats,
		Logger:             s.opts.Logger,
		FrameTimeout:       s.opts.FrameTimeout,
		IdleTimeout:        s.opts.IdleTimeout,
		RateLimitPerSecond: s.opts.RateLimitPerSecond,
		OnFrame: func() {
			peer.received.Add(1)
			if s.opts.OnFrame != nil {
				s.opts.OnFrame()
			}
		},
		OnConnError: s.opts.OnConnError,
		OnRawData:   s.opts.OnRawData,
	})
}
