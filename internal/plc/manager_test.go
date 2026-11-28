package plc

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"tcp-log-collector/internal/config"
)

// stubConn is a Connection whose reads/writes succeed until tripped, then
// fail with a connection-level error.
type stubConn struct {
	mu   sync.Mutex
	fail bool
}

func (c *stubConn) Read(def config.VarDef) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail {
		return nil, errors.New("read tcp 192.168.0.1:102: connection reset by peer")
	}
	return int16(1), nil
}

func (c *stubConn) Write(def config.VarDef, raw string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail {
		return errors.New("write tcp 192.168.0.1:102: broken pipe")
	}
	return nil
}

func (c *stubConn) Close() error { return nil }

func TestIsConnErr(t *testing.T) {
	for _, msg := range []string{
		"EOF", "read tcp: connection reset by peer", "dial: connection refused",
		"i/o timeout", "BadConnectionClosed", "BadNotConnected", "no route to host",
	} {
		if !isConnErr(errors.New(msg)) {
			t.Errorf("isConnErr(%q) = false, want true", msg)
		}
	}
	for _, msg := range []string{
		"BadNodeIdUnknown", "invalid address MW999999", "type mismatch",
	} {
		if isConnErr(errors.New(msg)) {
			t.Errorf("isConnErr(%q) = true, want false", msg)
		}
	}
}

// TestManagerConnErrorFlipsState verifies that a connection-level failure
// during polling moves the connection to the error state (the card shows the
// error, the button flips back to connect), recovers when the PLC returns,
// and that Start re-dials a connection that is not healthy.
func TestManagerConnErrorFlipsState(t *testing.T) {
	old := dialFunc
	defer func() { dialFunc = old }()

	var mu sync.Mutex
	var cur *stubConn
	dials := 0
	dialFunc = func(p Params) (Connection, error) {
		mu.Lock()
		defer mu.Unlock()
		dials++
		cur = &stubConn{}
		return cur, nil
	}
	setFail := func(fail bool) {
		mu.Lock()
		defer mu.Unlock()
		cur.mu.Lock()
		cur.fail = fail
		cur.mu.Unlock()
	}

	m := NewManager(nil)
	defer m.StopAll()
	p := Params{Protocol: config.VarProtocolS7, S7: config.VarS7Params{IP: "192.168.0.1"}}
	vars := []config.VarDef{{ID: "v1", Name: "var-1", Address: "MW0", Type: config.VarTypeInt, IntervalMS: 20}}
	m.Start("c1", p, vars)

	waitFor(t, 5*time.Second, "connected", func() bool {
		st, _ := m.StatusOf("c1")
		return st.State == StateConnected
	})

	// Connection-level failure during the poll: the connection goes to the
	// error state with the message; the variable reports the failure.
	setFail(true)
	waitFor(t, 5*time.Second, "error after connection failure", func() bool {
		st, _ := m.StatusOf("c1")
		return st.State == StateError && st.Err != ""
	})
	st, _ := m.StatusOf("c1")
	if v := st.Vars["v1"]; v.Err == "" {
		t.Errorf("variable should report the read failure: %+v", v)
	}

	// With the pollers stopped after the connection failure, only an explicit
	// reconnect recovers: Start replaces the unhealthy connection and polling
	// restarts with the fresh dial.
	setFail(false)
	m.Start("c1", p, vars)
	waitFor(t, 5*time.Second, "recovered after reconnect", func() bool {
		st, _ := m.StatusOf("c1")
		return st.State == StateConnected && st.Err == ""
	})

	// A failure again, then Start with the same params: not connected, so it
	// re-dials a fresh connection.
	setFail(true)
	waitFor(t, 5*time.Second, "error again", func() bool {
		st, _ := m.StatusOf("c1")
		return st.State == StateError
	})
	mu.Lock()
	before := dials
	mu.Unlock()
	m.Start("c1", p, vars)
	waitFor(t, 5*time.Second, "re-dialed to connected", func() bool {
		st, _ := m.StatusOf("c1")
		return st.State == StateConnected
	})
	mu.Lock()
	after := dials
	mu.Unlock()
	if after <= before {
		t.Errorf("Start on an unhealthy connection should re-dial: %d -> %d", before, after)
	}
}

// syncBuffer is a bytes.Buffer safe for concurrent Write and String, so the
// test can read the log while background pollers may still write.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestManagerLogsLifecycle verifies the connect, variable write (with the
// written value) and disconnect events are written to the application log.
func TestManagerLogsLifecycle(t *testing.T) {
	old := dialFunc
	defer func() { dialFunc = old }()
	dialFunc = func(p Params) (Connection, error) { return &stubConn{}, nil }

	var buf syncBuffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	m := NewManager(logger)
	defer m.StopAll()
	p := Params{
		Protocol: config.VarProtocolS7,
		Name:     "plc-1",
		S7:       config.VarS7Params{IP: "192.168.0.1"},
	}
	vars := []config.VarDef{{ID: "v1", Name: "var-1", Address: "MW0", Type: config.VarTypeInt}}
	m.Start("c1", p, vars)
	waitFor(t, 5*time.Second, "connected", func() bool {
		st, _ := m.StatusOf("c1")
		return st.State == StateConnected
	})
	if err := m.WriteVar("c1", "v1", "42"); err != nil {
		t.Fatalf("write: %v", err)
	}
	waitFor(t, 5*time.Second, "write logged", func() bool {
		return strings.Contains(buf.String(), "PLC variable written")
	})
	m.Stop("c1")

	logs := buf.String()
	for _, want := range []string{
		"PLC connected", "name=plc-1",
		"PLC variable written", "variable=var-1", "address=MW0", "value=42",
		"PLC disconnected",
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("log is missing %q:\n%s", want, logs)
		}
	}
}
