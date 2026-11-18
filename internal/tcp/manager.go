package tcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/pipeline"
	"tcp-log-collector/internal/plugin"
	"tcp-log-collector/internal/stats"
)

// Manager-related errors.
var (
	ErrConnectionRunning   = errors.New("connection is running; stop it before modifying")
	ErrConnectionNotFound  = errors.New("connection not found")
	ErrDuplicateConnection = errors.New("connection ID already exists")
	ErrManagerClosed       = errors.New("connection manager is closed")
)

// ManagerOptions configures the Connection Manager.
type ManagerOptions struct {
	Queue    *pipeline.Queue
	Stats    *stats.Counters
	Logger   *slog.Logger
	Registry *plugin.Registry

	FrameTimeout       time.Duration
	RateLimitPerSecond int

	// OnRawData is called with the raw bytes after each socket Read
	// (source = connection_name@remote_ip:port), for side-band printing in Log Viewer;
	// it is unrelated to protocol parsing.
	OnRawData func(source string, at time.Time, data []byte)
	// OnConnEvent is called when each TCP connection is established/closed, for Log Viewer MSG output.
	OnConnEvent ConnEvent
}

// ConnectionStatus is a runtime snapshot of a connection (including its config).
type ConnectionStatus struct {
	Config config.Connection

	State       string
	LocalAddr   string
	RemoteAddr  string
	ActiveConns int
	Peers       []Peer

	ReceivedTotal int64
	ConnErrors    int64
	LastError     string
	NextRetryAt   time.Time
	StartedAt     time.Time
}

type entry struct {
	conn config.Connection

	server *Server
	client *Client

	received   atomic.Int64
	connErrors atomic.Int64
	startedAt  time.Time
}

// Manager manages multiple Server/Client instances based on the connection list in config.json.
type Manager struct {
	opts   ManagerOptions
	ctx    context.Context
	cancel context.CancelFunc

	// opMu serializes start/stop/add/update/delete so the same connection is not operated on concurrently.
	opMu sync.Mutex
	// mu guards entries and order for Snapshot reads.
	mu      sync.Mutex
	entries map[string]*entry
	order   []string
	closed  bool
}

// NewManager creates a Manager.
func NewManager(opts ManagerOptions) *Manager {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Stats == nil {
		opts.Stats = stats.New()
	}
	if opts.Registry == nil {
		opts.Registry = plugin.Default
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		opts:    opts,
		ctx:     ctx,
		cancel:  cancel,
		entries: make(map[string]*entry),
	}
}

// SetConnections initializes the connection list (only allowed when no connection is running).
func (m *Manager) SetConnections(items []config.Connection) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.anyRunningLocked() {
		return ErrConnectionRunning
	}
	m.entries = make(map[string]*entry, len(items))
	m.order = make([]string, 0, len(items))
	for _, c := range items {
		if _, exists := m.entries[c.ID]; exists {
			return fmt.Errorf("%w: %s", ErrDuplicateConnection, c.ID)
		}
		m.entries[c.ID] = &entry{conn: c}
		m.order = append(m.order, c.ID)
	}
	return nil
}

// Add adds a connection config (not running).
func (m *Manager) Add(c config.Connection) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.entries[c.ID]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateConnection, c.ID)
	}
	m.entries[c.ID] = &entry{conn: c}
	m.order = append(m.order, c.ID)
	return nil
}

// Update modifies a connection config; returns ErrConnectionRunning for a running connection.
func (m *Manager) Update(c config.Connection) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[c.ID]
	if !ok {
		return fmt.Errorf("%w: %s", ErrConnectionNotFound, c.ID)
	}
	if e.runningLocked() {
		return fmt.Errorf("%w: %s", ErrConnectionRunning, c.ID)
	}
	e.conn = c
	return nil
}

// Delete removes a connection; returns ErrConnectionRunning for a running connection.
func (m *Manager) Delete(id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrConnectionNotFound, id)
	}
	if e.runningLocked() {
		return fmt.Errorf("%w: %s", ErrConnectionRunning, id)
	}
	delete(m.entries, id)
	for i, item := range m.order {
		if item == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	return nil
}

// Start starts the specified connection. Returns nil immediately if it is already running.
func (m *Manager) Start(id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrManagerClosed
	}
	e, ok := m.entries[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrConnectionNotFound, id)
	}
	if e.runningLocked() {
		m.mu.Unlock()
		return nil
	}
	conn := e.conn
	m.mu.Unlock()

	p, err := m.opts.Registry.Lookup(conn.Protocol)
	if err != nil {
		return fmt.Errorf("connection %s: %w", id, err)
	}

	e.received.Store(0)
	e.connErrors.Store(0)

	switch conn.Type {
	case config.ConnectionServer:
		srv := NewServer(ServerOptions{
			ConnID:             conn.ID,
			ConnName:           conn.Name,
			ListenAddr:         conn.ListenAddr(),
			Plugin:             p,
			Queue:              m.opts.Queue,
			Stats:              m.opts.Stats,
			Logger:             m.opts.Logger,
			FrameTimeout:       m.opts.FrameTimeout,
			IdleTimeout:        conn.IdleTimeout(),
			RateLimitPerSecond: m.opts.RateLimitPerSecond,
			OnFrame:            func() { e.received.Add(1) },
			OnConnError:        func() { e.connErrors.Add(1) },
			OnRawData:          m.opts.OnRawData,
			OnConnEvent:        m.opts.OnConnEvent,
		})
		if err := srv.Start(m.ctx); err != nil {
			return fmt.Errorf("connection %s: %w", id, err)
		}
		m.mu.Lock()
		e.server = srv
		e.startedAt = time.Now()
		m.mu.Unlock()
	case config.ConnectionClient:
		cli := NewClient(ClientOptions{
			ConnID:             conn.ID,
			ConnName:           conn.Name,
			RemoteAddr:         conn.RemoteAddr(),
			Plugin:             p,
			Queue:              m.opts.Queue,
			Stats:              m.opts.Stats,
			Logger:             m.opts.Logger,
			FrameTimeout:       m.opts.FrameTimeout,
			IdleTimeout:        conn.IdleTimeout(),
			RateLimitPerSecond: m.opts.RateLimitPerSecond,
			ReconnectInitial:   conn.ReconnectInitial(),
			ReconnectMax:       conn.ReconnectMax(),
			OnFrame:            func() { e.received.Add(1) },
			OnConnError:        func() { e.connErrors.Add(1) },
			OnRawData:          m.opts.OnRawData,
			OnConnEvent:        m.opts.OnConnEvent,
		})
		m.mu.Lock()
		e.client = cli
		e.startedAt = time.Now()
		m.mu.Unlock()
		cli.Start(m.ctx)
	default:
		return fmt.Errorf("connection %s: unknown type %q", id, conn.Type)
	}

	m.opts.Logger.Info("connection started",
		"conn_id", id, "type", conn.Type, "protocol", conn.Protocol)
	return nil
}

// StartAllEnabled starts all enabled connections, returning the success count and the first error.
func (m *Manager) StartAllEnabled() (int, error) {
	m.mu.Lock()
	ids := make([]string, 0, len(m.order))
	for _, id := range m.order {
		if e := m.entries[id]; e != nil && e.conn.Enabled {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()

	started := 0
	var firstErr error
	for _, id := range ids {
		if err := m.Start(id); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			m.opts.Logger.Error("connection failed to start", "conn_id", id, "error", err)
			continue
		}
		started++
	}
	return started, firstErr
}

// Stop stops the specified connection and waits for it to exit.
func (m *Manager) Stop(id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.Lock()
	e, ok := m.entries[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrConnectionNotFound, id)
	}
	srv, cli := e.server, e.client
	e.server, e.client = nil, nil
	m.mu.Unlock()

	if srv != nil {
		srv.Stop()
	}
	if cli != nil {
		cli.Stop()
	}
	m.opts.Logger.Info("connection stopped", "conn_id", id)
	return nil
}

// StopAll stops all connections (cancel reconnects and listeners first, then close connections).
func (m *Manager) StopAll() {
	m.opMu.Lock()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		m.opMu.Unlock()
		return
	}
	m.closed = true
	type pair struct {
		id  string
		srv *Server
		cli *Client
	}
	pairs := make([]pair, 0, len(m.order))
	for _, id := range m.order {
		e := m.entries[id]
		if e == nil {
			continue
		}
		pairs = append(pairs, pair{id: id, srv: e.server, cli: e.client})
		e.server, e.client = nil, nil
	}
	m.mu.Unlock()
	m.opMu.Unlock()

	// Stop reconnects and listeners.
	m.cancel()
	for _, p := range pairs {
		if p.srv != nil {
			p.srv.Stop()
		}
		if p.cli != nil {
			p.cli.Stop()
		}
	}
	m.opts.Logger.Info("all connections stopped", "count", len(pairs))
}

// Snapshot returns runtime snapshots of all connections (in config order).
func (m *Manager) Snapshot() []ConnectionStatus {
	m.mu.Lock()
	type item struct {
		conn  config.Connection
		srv   *Server
		cli   *Client
		recv  int64
		errs  int64
		start time.Time
	}
	items := make([]item, 0, len(m.order))
	for _, id := range m.order {
		e := m.entries[id]
		if e == nil {
			continue
		}
		items = append(items, item{
			conn: e.conn, srv: e.server, cli: e.client,
			recv: e.received.Load(), errs: e.connErrors.Load(), start: e.startedAt,
		})
	}
	m.mu.Unlock()

	out := make([]ConnectionStatus, 0, len(items))
	for _, it := range items {
		st := ConnectionStatus{
			Config:        it.conn,
			State:         "stopped",
			ReceivedTotal: it.recv,
			ConnErrors:    it.errs,
			StartedAt:     it.start,
			LocalAddr:     it.conn.ListenAddr(),
			RemoteAddr:    it.conn.RemoteAddr(),
		}
		switch {
		case it.srv != nil:
			st.State = "running"
			if addr := it.srv.Addr(); addr != nil {
				st.LocalAddr = addr.String()
			}
			st.ActiveConns = it.srv.ActiveConns()
			st.Peers = it.srv.Peers()
		case it.cli != nil:
			state := it.cli.State()
			st.State = string(state)
			st.LastError = it.cli.LastError()
			st.NextRetryAt = it.cli.NextRetryAt()
			if state == StateConnected {
				st.ActiveConns = 1
			}
		}
		out = append(out, st)
	}
	return out
}

// Connections returns a copy of the current configs (in config order).
func (m *Manager) Connections() []config.Connection {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]config.Connection, 0, len(m.order))
	for _, id := range m.order {
		if e := m.entries[id]; e != nil {
			out = append(out, e.conn)
		}
	}
	return out
}

// Config returns a single connection config.
func (m *Manager) Config(id string) (config.Connection, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return config.Connection{}, false
	}
	return e.conn, true
}

func (m *Manager) anyRunningLocked() bool {
	for _, e := range m.entries {
		if e.runningLocked() {
			return true
		}
	}
	return false
}

func (e *entry) runningLocked() bool { return e.server != nil || e.client != nil }
