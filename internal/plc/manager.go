package plc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"tcp-log-collector/internal/config"
)

// Params is the connection parameter snapshot the manager dials with. The UI
// keeps parameters read-only while connected, so a live connection never
// drifts from the config it was started with.
type Params struct {
	Protocol string
	S7       config.VarS7Params
	OPCUA    config.VarOPCUAParams
	// Name is the user-facing connection name; it is not a dial parameter and
	// only appears in log lines (sameParams ignores it).
	Name string
}

// Manager tracks the live PLC connections of the Variables page, keyed by
// connection ID. It is independent from the TCP log collector's connection
// manager: PLC connections are started explicitly from the Variables page and
// never auto-connect at application start.
type Manager struct {
	logger *slog.Logger

	mu     sync.Mutex
	live   map[string]*liveConn
	closed bool
	wg     sync.WaitGroup
}

// liveConn is one started connection: the dialed client, its parameter
// snapshot, the variable definitions and their latest values.
type liveConn struct {
	id      string
	params  Params
	vars    map[string]config.VarDef
	conn    Connection
	state   string
	lastErr string
	values  map[string]VarValue
	polls   map[string]context.CancelFunc
	paused  map[string]bool // variables whose auto poll is paused (button toggle)
}

// NewManager creates the manager.
func NewManager(logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{logger: logger, live: make(map[string]*liveConn)}
}

// Start connects the connection ID with the given parameters and variables.
// Dialing happens in the background (StateConnecting → connected/error). An
// already-running connection with different parameters is replaced; with the
// same parameters only the variables are refreshed.
func (m *Manager) Start(id string, p Params, vars []config.VarDef) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	if lv, ok := m.live[id]; ok {
		if sameParams(lv.params, p) && lv.state == StateConnected {
			m.setVarsLocked(lv, vars)
			m.mu.Unlock()
			return
		}
		// Parameters changed, or the connection is no longer healthy
		// (connecting/error): replace it with a fresh dial.
		m.stopLocked(id)
	}
	lv := &liveConn{
		id:     id,
		params: p,
		vars:   make(map[string]config.VarDef, len(vars)),
		state:  StateConnecting,
		values: make(map[string]VarValue),
		polls:  make(map[string]context.CancelFunc),
		paused: make(map[string]bool),
	}
	m.setVarsLocked(lv, vars)
	m.live[id] = lv
	m.wg.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.wg.Done()
		conn, err := dialFunc(p)
		m.mu.Lock()
		// The connection may have been stopped (or the manager closed) while dialing.
		if m.closed || m.live[id] != lv {
			m.mu.Unlock()
			if conn != nil {
				_ = conn.Close()
			}
			return
		}
		if err != nil {
			lv.state = StateError
			lv.lastErr = err.Error()
			m.mu.Unlock()
			m.logger.Warn("PLC connection failed", "connection", id, "name", p.Name, "target", targetLabel(p), "error", err)
			return
		}
		lv.conn = conn
		lv.state = StateConnected
		lv.lastErr = ""
		for _, def := range lv.vars {
			if def.IntervalMS > 0 {
				m.startPollLocked(lv, def)
			}
		}
		m.mu.Unlock()
		m.logger.Info("PLC connected", "connection", id, "name", p.Name, "target", targetLabel(p))
	}()
}

// Stop disconnects the connection ID (no-op when not running).
func (m *Manager) Stop(id string) {
	m.mu.Lock()
	m.stopLocked(id)
	m.mu.Unlock()
}

// StopAll stops every live connection (application shutdown).
func (m *Manager) StopAll() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	for id := range m.live {
		m.stopLocked(id)
	}
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *Manager) stopLocked(id string) {
	lv, ok := m.live[id]
	if !ok {
		return
	}
	if lv.state == StateConnecting {
		m.logger.Info("PLC connect aborted", "connection", id, "name", lv.params.Name,
			"target", targetLabel(lv.params), "state", lv.state)
	} else {
		m.logger.Info("PLC disconnected", "connection", id, "name", lv.params.Name,
			"target", targetLabel(lv.params), "state", lv.state)
	}
	for _, cancel := range lv.polls {
		cancel()
	}
	lv.polls = make(map[string]context.CancelFunc)
	delete(m.live, id)
	if lv.conn != nil {
		conn := lv.conn
		lv.conn = nil
		go func() { _ = conn.Close() }()
	}
}

// SetVars refreshes the variable definitions of a (possibly running)
// connection: added/changed pollers restart, removed pollers and values drop.
func (m *Manager) SetVars(id string, vars []config.VarDef) {
	m.mu.Lock()
	if lv, ok := m.live[id]; ok {
		m.setVarsLocked(lv, vars)
		if lv.state == StateConnected {
			for _, def := range lv.vars {
				if def.IntervalMS > 0 {
					if _, polled := lv.polls[def.ID]; !polled && !lv.paused[def.ID] {
						m.startPollLocked(lv, def)
					}
				}
			}
		}
	}
	m.mu.Unlock()
}

// setVarsLocked replaces the variable definitions and their pollers/values.
func (m *Manager) setVarsLocked(lv *liveConn, vars []config.VarDef) {
	next := make(map[string]config.VarDef, len(vars))
	for _, def := range vars {
		next[def.ID] = def
	}
	for varID, cancel := range lv.polls {
		old, had := lv.vars[varID]
		_, kept := next[varID]
		if !kept || !had || old.IntervalMS != next[varID].IntervalMS || old.IntervalMS <= 0 {
			cancel()
			delete(lv.polls, varID)
		}
	}
	lv.vars = next
	for varID := range lv.values {
		if _, kept := next[varID]; !kept {
			delete(lv.values, varID)
		}
	}
	for varID := range lv.paused {
		if _, kept := next[varID]; !kept {
			delete(lv.paused, varID)
		}
	}
}

// SetPause pauses or resumes the auto poller of one variable (the read
// button toggle when the variable has an interval). The last value stays
// visible while paused.
func (m *Manager) SetPause(id, varID string, paused bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lv, ok := m.live[id]
	if !ok {
		return
	}
	if paused {
		if cancel, ok := lv.polls[varID]; ok {
			cancel()
			delete(lv.polls, varID)
		}
		lv.paused[varID] = true
		return
	}
	delete(lv.paused, varID)
	if lv.state == StateConnected {
		if def, ok := lv.vars[varID]; ok && def.IntervalMS > 0 {
			m.startPollLocked(lv, def)
		}
	}
}

// startPollLocked starts the poller goroutine of one variable (connected only).
func (m *Manager) startPollLocked(lv *liveConn, def config.VarDef) {
	if _, exists := lv.polls[def.ID]; exists {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	lv.polls[def.ID] = cancel
	m.wg.Add(1)
	interval := time.Duration(def.IntervalMS) * time.Millisecond
	go func() {
		defer m.wg.Done()
		m.readVar(lv, def)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.readVar(lv, def)
			}
		}
	}()
}

// ReadVar performs one manual read in the background; the result (value or
// error) lands in the values the UI polls via Statuses. An error is returned
// synchronously only for the quick checks (not connected / unknown variable).
func (m *Manager) ReadVar(id, varID string) error {
	m.mu.Lock()
	lv, ok := m.live[id]
	if !ok {
		m.mu.Unlock()
		return errors.New("not connected")
	}
	if lv.state != StateConnected {
		err := fmt.Errorf("connection is %s", lv.state)
		m.mu.Unlock()
		return err
	}
	def, ok := lv.vars[varID]
	if !ok {
		m.mu.Unlock()
		return errors.New("variable not found")
	}
	m.mu.Unlock()

	go m.readVar(lv, def)
	return nil
}

// readVar reads one variable and records the result (thread-safe on values).
// A connection-level failure (PLC gone, session closed) also moves the
// connection to the error state — the card then shows the error and the
// button flips back to connect; data errors (bad address, type mismatch)
// keep the connection connected. A later successful read recovers.
func (m *Manager) readVar(lv *liveConn, def config.VarDef) {
	m.mu.Lock()
	conn := lv.conn
	id := lv.id
	m.mu.Unlock()
	if conn == nil {
		return
	}
	v, err := conn.Read(def)
	m.mu.Lock()
	defer m.mu.Unlock()
	val := VarValue{At: time.Now()}
	if err != nil {
		val.Err = err.Error()
	} else {
		val.Value = v
	}
	lv.values[def.ID] = val
	if m.live[id] != lv {
		return // the connection was replaced while the read ran
	}
	if err != nil && lv.lastErr != err.Error() {
		// One log entry per distinct failure message (pollers repeat the same
		// error every tick; the repetition is not worth log lines).
		m.logger.Warn("PLC read failed", "connection", id, "name", lv.params.Name,
			"variable", def.Name, "address", def.Address, "error", err)
	}
	if err != nil && isConnErr(err) {
		lv.state = StateError
		lv.lastErr = err.Error()
		// A dead connection must not be hammered at every poll interval: stop
		// the auto pollers. Recovery is an explicit reconnect (Start), or an
		// in-flight read completing successfully below.
		for _, cancel := range lv.polls {
			cancel()
		}
		lv.polls = make(map[string]context.CancelFunc)
	} else if err == nil && lv.state == StateError {
		lv.state = StateConnected
		lv.lastErr = ""
		// Recovered (an in-flight read succeeded after a sibling read had
		// failed): restart the auto pollers.
		for _, def := range lv.vars {
			if def.IntervalMS > 0 {
				if _, polled := lv.polls[def.ID]; !polled && !lv.paused[def.ID] {
					m.startPollLocked(lv, def)
				}
			}
		}
	}
}

// WriteVar parses raw (synchronously, so the UI gets immediate feedback),
// writes it in the background and reads the variable back.
func (m *Manager) WriteVar(id, varID, raw string) error {
	m.mu.Lock()
	lv, ok := m.live[id]
	if !ok {
		m.mu.Unlock()
		return errors.New("not connected")
	}
	if lv.state != StateConnected {
		err := fmt.Errorf("connection is %s", lv.state)
		m.mu.Unlock()
		return err
	}
	def, ok := lv.vars[varID]
	if !ok {
		m.mu.Unlock()
		return errors.New("variable not found")
	}
	m.mu.Unlock()

	if _, err := ParseValue(def.Type, raw); err != nil {
		return err
	}

	go func() {
		m.mu.Lock()
		conn := lv.conn
		m.mu.Unlock()
		if conn == nil {
			return
		}
		err := conn.Write(def, raw)
		m.mu.Lock()
		if err != nil {
			lv.values[def.ID] = VarValue{Err: err.Error(), At: time.Now()}
			if lv.lastErr != err.Error() {
				m.logger.Warn("PLC write failed", "connection", id, "name", lv.params.Name,
					"variable", def.Name, "address", def.Address, "error", err)
			}
			if isConnErr(err) && m.live[id] == lv {
				lv.state = StateError
				lv.lastErr = err.Error()
				// Same policy as reads: stop hammering the dead connection.
				for _, cancel := range lv.polls {
					cancel()
				}
				lv.polls = make(map[string]context.CancelFunc)
			}
			m.mu.Unlock()
			return
		}
		if m.live[id] != lv {
			// The connection was replaced while the write ran: the result of
			// the stale connection is not logged as this connection's write.
			m.mu.Unlock()
			return
		}
		name, target := lv.params.Name, targetLabel(lv.params)
		m.mu.Unlock()
		m.logger.Info("PLC variable written", "connection", id, "name", name, "target", target,
			"variable", def.Name, "address", def.Address, "type", def.Type, "value", raw)
		// Read back so the UI shows the value the PLC actually holds.
		m.readVar(lv, def)
	}()
	return nil
}

// Statuses returns a snapshot of all live connections (their state and the
// latest variable values); stopped connections are not included.
func (m *Manager) Statuses() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.live))
	for id, lv := range m.live {
		st := Status{
			ID:     id,
			State:  lv.state,
			Err:    lv.lastErr,
			Vars:   make(map[string]VarValue, len(lv.values)),
			Paused: make(map[string]bool, len(lv.paused)),
		}
		for varID := range lv.paused {
			st.Paused[varID] = true
		}
		for varID, v := range lv.values {
			st.Vars[varID] = v
		}
		out = append(out, st)
	}
	return out
}

// StatusOf returns the snapshot of one connection.
func (m *Manager) StatusOf(id string) (Status, bool) {
	for _, st := range m.Statuses() {
		if st.ID == id {
			return st, true
		}
	}
	return Status{}, false
}

// Browse lists one level of the OPC UA address space below parent (empty
// parent = Objects folder). When a live connection with the same parameters is
// connected it is reused; otherwise a temporary session is dialed and closed.
func (m *Manager) Browse(id string, p Params, parent string) ([]BrowseNode, error) {
	conn, closeTmp, err := m.browseConn(id, p)
	if err != nil {
		return nil, err
	}
	if closeTmp != nil {
		defer closeTmp()
	}
	return conn.(browser).Browse(parent)
}

// NodeType resolves the UI data type of one OPC UA node (see OPCUA.NodeType).
func (m *Manager) NodeType(id string, p Params, nodeID string) (string, bool, string, error) {
	conn, closeTmp, err := m.browseConn(id, p)
	if err != nil {
		return "", false, "", err
	}
	if closeTmp != nil {
		defer closeTmp()
	}
	return conn.(browser).NodeType(nodeID)
}

// browseConn returns the OPC UA connection to browse with: the live one when
// matching and connected, otherwise a temporary dialed session whose Close is
// returned for the caller to defer.
func (m *Manager) browseConn(id string, p Params) (Connection, func(), error) {
	if p.Protocol != config.VarProtocolOPCUA {
		return nil, nil, errors.New("node browsing is only available for OPC UA connections")
	}
	m.mu.Lock()
	lv, ok := m.live[id]
	reuse := ok && lv != nil && lv.conn != nil && lv.state == StateConnected && sameParams(lv.params, p)
	var conn Connection
	if reuse {
		conn = lv.conn
	}
	m.mu.Unlock()

	if reuse {
		return conn, nil, nil
	}
	tmp, err := dialFunc(p)
	if err != nil {
		return nil, nil, err
	}
	return tmp, func() { _ = tmp.Close() }, nil
}

// browser is the browse capability only the OPC UA connection implements.
type browser interface {
	Browse(parent string) ([]BrowseNode, error)
	NodeType(nodeID string) (typ string, selectable bool, reason string, err error)
}

func targetLabel(p Params) string {
	switch p.Protocol {
	case config.VarProtocolS7:
		return fmt.Sprintf("S7 %s (rack %d, slot %d)", p.S7.IP, p.S7.Rack, p.S7.Slot)
	case config.VarProtocolOPCUA:
		return "OPC UA " + p.OPCUA.Endpoint
	}
	return p.Protocol
}

// isConnErr reports whether a read/write error indicates the connection
// itself failed (PLC unplugged, session closed, network down) as opposed to
// a rejected address or value. The keyword match covers TCP errors and the
// OPC UA Bad* status names (BadConnectionClosed, BadTimeout, ...), including
// a lost session/secure channel — the connection then looks "connected" but
// every further call fails until it is re-dialed.
func isConnErr(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, kw := range []string{
		"eof", "closed", "reset", "refused", "timeout", "timed out",
		"unreachable", "broken pipe", "no connection", "not connected",
		"notconnected", "shutdown", "aborted", "route to host",
		"session", "securechannel",
	} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

// dialFunc is the dialer the manager uses; indirect for tests.
var dialFunc = dial

// dialTimeout bounds both the dial and the browse operations.
const dialTimeout = 15 * time.Second

// dial creates and connects the protocol client for the parameters.
func dial(p Params) (Connection, error) {
	switch p.Protocol {
	case config.VarProtocolS7:
		c := NewS7(p.S7.IP, p.S7.Rack, p.S7.Slot)
		if err := c.Connect(); err != nil {
			return nil, err
		}
		return c, nil
	case config.VarProtocolOPCUA:
		c := NewOPCUA(p.OPCUA)
		ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
		defer cancel()
		if err := c.Connect(ctx); err != nil {
			return nil, err
		}
		return c, nil
	}
	return nil, fmt.Errorf("unknown protocol %q", p.Protocol)
}

func sameParams(a, b Params) bool {
	return a.Protocol == b.Protocol && a.S7 == b.S7 && a.OPCUA == b.OPCUA
}
