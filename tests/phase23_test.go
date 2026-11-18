package integration

import (
	"context"
	"net"
	"sort"
	"strings"
	"testing"
	"time"

	"tcp-log-collector/internal/app"
	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/protocols/protocol_a"
	"tcp-log-collector/internal/storage"
)

// TestPhase23MultiServerAndClient covers Phase 2/3:
// two Server instances + one Client connection, validating per-table writes, source format and connection config persistence.
func TestPhase23MultiServerAndClient(t *testing.T) {
	ta := startApp(t, nil)
	addrA := waitAddr(t, ta)

	// 1) Connect directly to the default Server
	sendAFrame(t, addrA, "direct-a")

	// 2) Add and start a second Server (same protocol, different listen port and connection name)
	connB := config.Connection{
		ID: "srv-b", Name: "PLC B 主站", Type: config.ConnectionServer,
		LocalIP: "127.0.0.1", LocalPort: 0, Protocol: config.DefaultProtocol, Enabled: true,
		ReconnectInitialMS: 1000, ReconnectMaxMS: 30000,
	}
	if err := ta.app.SaveConnection(connB); err != nil {
		t.Fatalf("SaveConnection(srv-b): %v", err)
	}
	if err := ta.app.StartConnection("srv-b"); err != nil {
		t.Fatalf("StartConnection(srv-b): %v", err)
	}
	addrB := waitConnectionAddr(t, ta.app, "srv-b")
	sendAFrame(t, addrB, "from-b")

	// 3) Client mode: listen externally and send one frame
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_, frame := buildFrame("2026-11-05T23:00:00.000", "Info", "PLC1", "E7", "client-a")
		_, _ = conn.Write(frame)
		time.Sleep(3 * time.Second)
		_ = conn.Close()
	}()

	host, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port := 0
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}
	connC := config.Connection{
		ID: "cli-1", Name: "Client A", Type: config.ConnectionClient,
		RemoteIP: host, RemotePort: port, Protocol: config.DefaultProtocol, Enabled: true,
		ReconnectInitialMS: 100, ReconnectMaxMS: 500,
	}
	if err := ta.app.SaveConnection(connC); err != nil {
		t.Fatalf("SaveConnection(cli-1): %v", err)
	}
	if err := ta.app.StartConnection("cli-1"); err != nil {
		t.Fatalf("StartConnection(cli-1): %v", err)
	}
	waitFor(t, 5*time.Second, "client connected", func() bool {
		for _, c := range ta.app.Connections() {
			if c.Config.ID == "cli-1" && c.State == "connected" {
				return true
			}
		}
		return false
	})

	// 4) Wait for three records to be written
	waitFor(t, 25*time.Second, "data written", func() bool {
		files, err := storage.ListFiles(ta.dataDir)
		if err != nil || len(files) == 0 {
			return false
		}
		return countRows(t, files[len(files)-1].Path, protocol_a.TableName) >= 3
	})

	if err := ta.stop(); err != nil {
		t.Fatalf("graceful shutdown failed: %v", err)
	}

	// 5) Verify data and schema after shutdown
	file := latestFile(t, ta.dataDir)
	db, err := storage.OpenReadOnly(context.Background(), file.Path)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	defer db.Close()

	var schemaPlugins []string
	rows, err := db.Query(`SELECT plugin FROM schema_meta ORDER BY plugin`)
	if err != nil {
		t.Fatalf("schema_meta: %v", err)
	}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatalf("scan schema_meta: %v", err)
		}
		schemaPlugins = append(schemaPlugins, p)
	}
	rows.Close()
	if strings.Join(schemaPlugins, ",") != protocol_a.ProtocolName {
		t.Errorf("schema_meta = %v, want [%s]", schemaPlugins, protocol_a.ProtocolName)
	}

	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + protocol_a.TableName).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count < 3 {
		t.Errorf("%s row count = %d, want >= 3", protocol_a.TableName, count)
	}

	// Three sources: direct Server connection, the second Server, and Client mode.
	var sources []string
	rowsA, err := db.Query(`SELECT source FROM ` + protocol_a.TableName + ` ORDER BY source`)
	if err != nil {
		t.Fatal(err)
	}
	for rowsA.Next() {
		var s string
		if err := rowsA.Scan(&s); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, s)
	}
	rowsA.Close()
	sort.Strings(sources)
	joined := strings.Join(sources, " ")
	if !strings.Contains(joined, "e2e@127.0.0.1:") {
		t.Errorf("missing the direct Server source: %v", sources)
	}
	if !strings.Contains(joined, "PLC B 主站@127.0.0.1:") {
		t.Errorf("missing the second Server source (should use the connection name): %v", sources)
	}
	if !strings.Contains(joined, "Client A@"+ln.Addr().String()) {
		t.Errorf("missing the Client mode source (should use the connection name): %v", sources)
	}

	// The second Server's written content is correct.
	var bSource, bDesc string
	if err := db.QueryRow(`SELECT source, description FROM `+protocol_a.TableName+` WHERE description = 'from-b'`).
		Scan(&bSource, &bDesc); err != nil {
		t.Fatalf("query from-b: %v", err)
	}
	if !strings.HasPrefix(bSource, "PLC B 主站@127.0.0.1:") {
		t.Errorf("from-b source = %q, should use the connection name", bSource)
	}

	// Connection configs are persisted to config.json (restorable after restart)
	cfg, _, err := config.Load(ta.app.Paths().ConfigFile)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if len(cfg.Connections.Items) != 3 {
		t.Errorf("config.json connection entry count = %d, want 3: %+v", len(cfg.Connections.Items), cfg.Connections.Items)
	}
}

func sendAFrame(t *testing.T, addr, desc string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatalf("Dial %s: %v", addr, err)
	}
	defer conn.Close()
	_, frame := buildFrame("2026-11-05T22:00:00.000", "Info", "PLC1", "E1", desc)
	if _, err := conn.Write(frame); err != nil {
		t.Fatalf("Write: %v", err)
	}
}

func waitConnectionAddr(t *testing.T, a *app.App, id string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, c := range a.Connections() {
			if c.Config.ID == id && c.State == "running" && c.LocalAddr != "" {
				return c.LocalAddr
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("connection %s did not start", id)
	return ""
}

func countRows(t *testing.T, path, table string) int {
	t.Helper()
	db, err := storage.OpenReadOnly(context.Background(), path)
	if err != nil {
		return 0
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		return 0
	}
	return n
}
