package tcp

import (
	"errors"
	"net"
	"testing"
	"time"

	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/pipeline"
	"tcp-log-collector/internal/plugin"
	"tcp-log-collector/internal/protocols/protocol_a"
	"tcp-log-collector/internal/stats"
)

func newTestManager(t *testing.T, mutate ...func(*ManagerOptions)) (*Manager, *pipeline.Queue, *stats.Counters) {
	t.Helper()
	registry := plugin.NewRegistry()
	registry.MustRegister(protocol_a.New())
	q := pipeline.NewQueue(100)
	st := stats.New()
	opts := ManagerOptions{
		Queue:    q,
		Stats:    st,
		Logger:   testLogger(),
		Registry: registry,
	}
	for _, m := range mutate {
		m(&opts)
	}
	m := NewManager(opts)
	t.Cleanup(m.StopAll)
	return m, q, st
}

func serverConn(id, protocol string) config.Connection {
	return config.Connection{
		ID: id, Name: id, Type: config.ConnectionServer,
		LocalIP: "127.0.0.1", LocalPort: 0, Protocol: protocol, Enabled: true,
		ReconnectInitialMS: 10, ReconnectMaxMS: 20,
	}
}

func clientConn(id, protocol, addr string) config.Connection {
	host, portStr, _ := net.SplitHostPort(addr)
	port := 0
	for _, c := range portStr {
		port = port*10 + int(c-'0')
	}
	return config.Connection{
		ID: id, Name: id, Type: config.ConnectionClient,
		RemoteIP: host, RemotePort: port, Protocol: protocol, Enabled: true,
		ReconnectInitialMS: 10, ReconnectMaxMS: 20,
	}
}

func TestManagerTwoServers(t *testing.T) {
	m, _, _ := newTestManager(t)
	conns := []config.Connection{
		serverConn("s1", protocol_a.ProtocolName),
		serverConn("s2", protocol_a.ProtocolName),
	}
	if err := m.SetConnections(conns); err != nil {
		t.Fatalf("SetConnections: %v", err)
	}
	started, err := m.StartAllEnabled()
	if err != nil {
		t.Fatalf("StartAllEnabled: %v", err)
	}
	if started != 2 {
		t.Fatalf("started connection count = %d, want 2", started)
	}

	snap := m.Snapshot()
	if len(snap) != 2 {
		t.Fatalf("snapshot count = %d", len(snap))
	}
	for _, st := range snap {
		if st.State != "running" || st.LocalAddr == "" {
			t.Errorf("connection %s snapshot mismatch: %+v", st.Config.ID, st)
		}
	}
	// Runtime state is reflected by Snapshot (the snapshot above already asserts running).

	m.StopAll()
	for _, st := range m.Snapshot() {
		if st.State != "stopped" {
			t.Errorf("state of %s after StopAll = %q", st.Config.ID, st.State)
		}
	}
}

func TestManagerRejectsUpdateAndDeleteWhileRunning(t *testing.T) {
	m, _, _ := newTestManager(t)
	if err := m.SetConnections([]config.Connection{serverConn("s1", protocol_a.ProtocolName)}); err != nil {
		t.Fatal(err)
	}
	if err := m.Start("s1"); err != nil {
		t.Fatalf("Start: %v", err)
	}

	updated := serverConn("s1", protocol_a.ProtocolName)
	if err := m.Update(updated); !errors.Is(err, ErrConnectionRunning) {
		t.Errorf("Update err = %v, want ErrConnectionRunning", err)
	}
	if err := m.Delete("s1"); !errors.Is(err, ErrConnectionRunning) {
		t.Errorf("Delete err = %v, want ErrConnectionRunning", err)
	}

	if err := m.Stop("s1"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := m.Update(updated); err != nil {
		t.Errorf("Update after stop should succeed: %v", err)
	}
	if err := m.Delete("s1"); err != nil {
		t.Errorf("Delete after stop should succeed: %v", err)
	}
	if len(m.Snapshot()) != 0 {
		t.Errorf("connections remain after delete")
	}
}

func TestManagerClientStartAndSnapshot(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write(testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E1", "mgr"))
			// Keep the connection open so the client stays connected.
			go func() {
				time.Sleep(time.Second)
				_ = conn.Close()
			}()
		}
	}()

	opened := make(chan string, 4)
	m, q, st := newTestManager(t, func(o *ManagerOptions) {
		o.OnConnEvent = func(source string, at time.Time, isOpen bool) {
			if isOpen {
				select {
				case opened <- source:
				default:
				}
			}
		}
	})
	cfg := clientConn("c1", protocol_a.ProtocolName, ln.Addr().String())
	// Manager must pass connection.Name to Client for building the source.
	cfg.Name = "Client 名称"
	if err := m.SetConnections([]config.Connection{cfg}); err != nil {
		t.Fatal(err)
	}
	if err := m.Start("c1"); err != nil {
		t.Fatalf("Start: %v", err)
	}

	waitForCond(t, 3*time.Second, "client connected", func() bool {
		snap := m.Snapshot()
		return len(snap) == 1 && snap[0].State == "connected" && snap[0].ActiveConns == 1
	})

	// The OnConnEvent injected by Manager should receive the opened event, with source using the connection name.
	select {
	case source := <-opened:
		if want := "Client 名称@" + ln.Addr().String(); source != want {
			t.Errorf("connection event source = %q, want %q", source, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Manager did not inject the connection event callback into Client")
	}

	msgs := readMessages(t, q, 1, 3*time.Second)
	rec := recordOf(t, msgs[0])
	if want := "Client 名称@" + ln.Addr().String(); rec.Source != want {
		t.Errorf("Source = %q, want %q", rec.Source, want)
	}
	if st.ReceivedTotal.Load() != 1 {
		t.Errorf("ReceivedTotal = %d", st.ReceivedTotal.Load())
	}

	waitForCond(t, 3*time.Second, "snapshot records received count", func() bool {
		snap := m.Snapshot()
		return len(snap) == 1 && snap[0].ReceivedTotal == 1
	})

	if err := m.Stop("c1"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := m.Snapshot()[0].State; got != "stopped" {
		t.Errorf("state after stop = %q", got)
	}
}

func TestManagerServerPeersInSnapshot(t *testing.T) {
	m, q, _ := newTestManager(t)
	if err := m.SetConnections([]config.Connection{serverConn("s1", protocol_a.ProtocolName)}); err != nil {
		t.Fatal(err)
	}
	if err := m.Start("s1"); err != nil {
		t.Fatalf("Start: %v", err)
	}

	snap := m.Snapshot()
	if len(snap) != 1 || snap[0].LocalAddr == "" {
		t.Fatalf("snapshot mismatch: %+v", snap)
	}
	addr := snap[0].LocalAddr

	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	waitForCond(t, 2*time.Second, "client appears in snapshot", func() bool {
		s := m.Snapshot()
		return len(s) == 1 && len(s[0].Peers) == 1
	})

	if _, err := conn.Write(testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E1", "peer")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	readMessages(t, q, 1, 2*time.Second)
	waitForCond(t, 2*time.Second, "peer received count", func() bool {
		s := m.Snapshot()
		return len(s) == 1 && len(s[0].Peers) == 1 && s[0].Peers[0].Received == 1 && s[0].ReceivedTotal == 1
	})
}

func TestManagerStartFailureOnBusyPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port := 0
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}

	m, _, _ := newTestManager(t)
	conf := serverConn("s1", protocol_a.ProtocolName)
	conf.LocalPort = port
	if err := m.SetConnections([]config.Connection{conf}); err != nil {
		t.Fatal(err)
	}
	if err := m.Start("s1"); err == nil {
		t.Fatalf("Start should return an error when the port is in use")
	}
	if got := m.Snapshot()[0].State; got != "stopped" {
		t.Errorf("state after failed start = %q", got)
	}
}

func TestManagerAddAndConnectionsOrder(t *testing.T) {
	m, _, _ := newTestManager(t)
	if err := m.SetConnections([]config.Connection{serverConn("s1", protocol_a.ProtocolName)}); err != nil {
		t.Fatal(err)
	}
	if err := m.Add(serverConn("s2", protocol_a.ProtocolName)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := m.Add(serverConn("s2", protocol_a.ProtocolName)); !errors.Is(err, ErrDuplicateConnection) {
		t.Errorf("duplicate Add err = %v", err)
	}
	items := m.Connections()
	if len(items) != 2 || items[0].ID != "s1" || items[1].ID != "s2" {
		t.Errorf("connection order mismatch: %+v", items)
	}
	if _, ok := m.Config("s2"); !ok {
		t.Errorf("Config(s2) not found")
	}
	if err := m.Update(serverConn("missing", protocol_a.ProtocolName)); !errors.Is(err, ErrConnectionNotFound) {
		t.Errorf("Update(missing) err = %v", err)
	}
}
