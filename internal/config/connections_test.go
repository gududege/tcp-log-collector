package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validConnection(id string) Connection {
	return Connection{
		ID:                 id,
		Name:               id,
		Type:               ConnectionServer,
		LocalIP:            "127.0.0.1",
		LocalPort:          9000,
		Protocol:           DefaultProtocol,
		Enabled:            true,
		ReconnectInitialMS: DefaultReconnectInitialMS,
		ReconnectMaxMS:     DefaultReconnectMaxMS,
	}
}

func TestSeedConnections(t *testing.T) {
	c := SeedConnections("0.0.0.0:9100", "srv-1", "")
	if len(c.Items) != 1 {
		t.Fatalf("seeded connection count = %d", len(c.Items))
	}
	item := c.Items[0]
	if item.ID != "srv-1" || item.Type != ConnectionServer || !item.Enabled {
		t.Errorf("seeded connection mismatch: %+v", item)
	}
	if item.LocalIP != "0.0.0.0" || item.LocalPort != 9100 {
		t.Errorf("listen address mismatch: %+v", item)
	}
	if item.Protocol != DefaultProtocol {
		t.Errorf("default protocol = %q", item.Protocol)
	}
	if item.ReconnectInitialMS != DefaultReconnectInitialMS || item.ReconnectMaxMS != DefaultReconnectMaxMS {
		t.Errorf("reconnect defaults mismatch: %+v", item)
	}
	if err := c.Validate([]string{DefaultProtocol}); err != nil {
		t.Fatalf("the seeded config should be valid: %v", err)
	}

	bad := SeedConnections("not-an-addr", "", "")
	if bad.Items[0].LocalPort != 9000 || bad.Items[0].ID != "server-1" {
		t.Errorf("an invalid address should fall back: %+v", bad.Items[0])
	}

	// Non-IP values such as hostnames fall back to the loopback address (the seed
	// is persisted, so it must be valid first).
	hostname := SeedConnections("myhost:9100", "srv-h", "")
	if hostname.Items[0].LocalIP != "127.0.0.1" || hostname.Items[0].LocalPort != 9100 {
		t.Errorf("an invalid host should fall back to 127.0.0.1: %+v", hostname.Items[0])
	}
	if err := hostname.Validate([]string{DefaultProtocol}); err != nil {
		t.Errorf("the seeded config after the hostname fallback should be valid: %v", err)
	}

	// Port 0 (auto-assign) is valid, and a valid host is not discarded by the fallback.
	zero := SeedConnections("192.168.1.5:0", "srv-0", "")
	if zero.Items[0].LocalIP != "192.168.1.5" || zero.Items[0].LocalPort != 0 {
		t.Errorf("port 0 should be passed through and the host kept: %+v", zero.Items[0])
	}
	if err := zero.Validate([]string{DefaultProtocol}); err != nil {
		t.Errorf("a port 0 seed should be valid: %v", err)
	}

	// When only the port is invalid, keep the valid host and fall back the port to the default.
	badPort := SeedConnections("192.168.1.5:99999", "srv-2", "")
	if badPort.Items[0].LocalIP != "192.168.1.5" || badPort.Items[0].LocalPort != 9000 {
		t.Errorf("an invalid port should fall back to the default and keep the host: %+v", badPort.Items[0])
	}
	if err := badPort.Validate([]string{DefaultProtocol}); err != nil {
		t.Errorf("the seeded config after the port fallback should be valid: %v", err)
	}
}

func TestConnectionsRoundTrip(t *testing.T) {
	path := configPath(t)
	cfg := Default()
	cfg.Connections.Items = []Connection{validConnection("conn-1")}
	client := validConnection("conn-2")
	client.Type = ConnectionClient
	client.RemoteIP = "10.0.0.9"
	client.RemotePort = 5000
	cfg.Connections.Items = append(cfg.Connections.Items, client)

	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, _, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Connections.Version != ConnectionsVersion || len(got.Connections.Items) != 2 {
		t.Fatalf("read back content mismatch: %+v", got.Connections)
	}
	if got.Connections.Items[1].RemoteIP != "10.0.0.9" || got.Connections.Items[1].RemotePort != 5000 {
		t.Errorf("Client config mismatch: %+v", got.Connections.Items[1])
	}
}

func TestConnectionsNormalize(t *testing.T) {
	c := Connections{Items: []Connection{{
		ID:                 "c1",
		Type:               "",
		Protocol:           "",
		ReconnectInitialMS: 0,
		ReconnectMaxMS:     0,
		IdleTimeoutMS:      -5,
	}}}
	warnings := c.Normalize()
	if len(warnings) < 3 {
		t.Errorf("warning count = %d, want >= 3: %v", len(warnings), warnings)
	}
	item := c.Items[0]
	if item.Type != ConnectionServer || item.Name != "c1" || item.Protocol != DefaultProtocol {
		t.Errorf("defaults were not filled in: %+v", item)
	}
	if item.ReconnectInitialMS != DefaultReconnectInitialMS || item.ReconnectMaxMS != DefaultReconnectMaxMS {
		t.Errorf("reconnect defaults were not filled in: %+v", item)
	}
	if item.IdleTimeoutMS != 0 {
		t.Errorf("idle timeout should fall back to 0: %d", item.IdleTimeoutMS)
	}
}

func TestConnectionsValidate(t *testing.T) {
	protocols := []string{DefaultProtocol}

	ok := Connections{Items: []Connection{validConnection("c1")}}
	if err := ok.Validate(protocols); err != nil {
		t.Fatalf("a valid config was rejected: %v", err)
	}

	cases := []struct {
		name string
		mod  func(*Connection)
	}{
		{"empty ID", func(c *Connection) { c.ID = "" }},
		{"invalid type", func(c *Connection) { c.Type = "udp" }},
		{"unregistered protocol", func(c *Connection) { c.Protocol = "nope" }},
		{"invalid port", func(c *Connection) { c.LocalPort = 70000 }},
		{"invalid local IP", func(c *Connection) { c.LocalIP = "999.1.1.1" }},
		{"inverted reconnect parameters", func(c *Connection) { c.ReconnectMaxMS = 500 }},
		{"negative idle timeout", func(c *Connection) { c.IdleTimeoutMS = -1 }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			conn := validConnection("c1")
			c.mod(&conn)
			if err := (Connections{Items: []Connection{conn}}).Validate(protocols); err == nil {
				t.Fatalf("validation should fail")
			}
		})
	}

	dupID := Connections{Items: []Connection{validConnection("c1"), validConnection("c1")}}
	if err := dupID.Validate(protocols); err == nil || !strings.Contains(err.Error(), "duplicate connection ID") {
		t.Errorf("duplicate ID error = %v", err)
	}

	dupAddr := Connections{Items: []Connection{validConnection("c1"), validConnection("c2")}}
	if err := dupAddr.Validate(protocols); err == nil || !strings.Contains(err.Error(), "same address") {
		t.Errorf("duplicate listen address error = %v", err)
	}

	client := validConnection("c3")
	client.Type = ConnectionClient
	client.RemoteIP = ""
	client.RemotePort = 5000
	if err := (Connections{Items: []Connection{client}}).Validate(protocols); err == nil {
		t.Errorf("a Client without a Remote IP should fail")
	}
}

func TestConnectionsValidateUniqueName(t *testing.T) {
	a := validConnection("a")
	a.Name = "PLC A"
	b := validConnection("b")
	// Leading/trailing whitespace in names is fixed by Normalize/rejected by
	// Validate; here only case-insensitive uniqueness is verified.
	b.Name = "plc a"

	err := (Connections{Items: []Connection{a, b}}).Validate([]string{DefaultProtocol})
	if err == nil || !strings.Contains(err.Error(), "duplicate connection name") {
		t.Fatalf("a duplicate name should fail validation: %v", err)
	}

	b.Name = "PLC B"
	b.LocalPort = 9001
	if err := (Connections{Items: []Connection{a, b}}).Validate([]string{DefaultProtocol}); err != nil {
		t.Fatalf("different names should pass: %v", err)
	}
}

// TestConnectionsValidateSourceName ensures names cannot break the
// connection_name@remote_ip:remote_port decomposition.
func TestConnectionsValidateSourceName(t *testing.T) {
	for _, name := range []string{"a@b", "a:b", " name", "name ", "\tname\n"} {
		conn := validConnection("c1")
		conn.Name = name
		if err := (Connections{Items: []Connection{conn}}).Validate([]string{DefaultProtocol}); err == nil {
			t.Errorf("name %q should be rejected", name)
		}
	}

	// Spaces and Chinese characters inside the name are allowed: source is only
	// used for display and filtering, never parsed.
	conn := validConnection("c1")
	conn.Name = "PLC 主站 A"
	if err := (Connections{Items: []Connection{conn}}).Validate([]string{DefaultProtocol}); err != nil {
		t.Errorf("a valid name should pass: %v", err)
	}
}

// TestConnectionNormalizeTrimsName fixes leading/trailing whitespace in
// historical configs and emits a warning.
func TestConnectionNormalizeTrimsName(t *testing.T) {
	c := validConnection("c1")
	c.Name = "  PLC A  "
	warnings := c.Normalize()
	if c.Name != "PLC A" {
		t.Fatalf("name = %q, want %q", c.Name, "PLC A")
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "whitespace") {
		t.Errorf("a fix-up warning should be produced: %v", warnings)
	}
	if err := (Connections{Items: []Connection{c}}).Validate([]string{DefaultProtocol}); err != nil {
		t.Errorf("the corrected name should pass validation: %v", err)
	}

	// A whitespace-only name falls back to the connection ID.
	c.Name = "   "
	_ = c.Normalize()
	if c.Name != "c1" {
		t.Errorf("blank name = %q, want c1", c.Name)
	}
}

// TestConnectionNormalizeMigratesLegacyProtocol migrates the legacy protocol_a
// name to the new name automatically.
func TestConnectionNormalizeMigratesLegacyProtocol(t *testing.T) {
	c := validConnection("c1")
	c.Protocol = LegacyProtocolA
	warnings := c.Normalize()
	if c.Protocol != DefaultProtocol {
		t.Fatalf("protocol = %q, want %q", c.Protocol, DefaultProtocol)
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], DefaultProtocol) {
		t.Errorf("a migration warning should be produced: %v", warnings)
	}
	if err := (Connections{Items: []Connection{c}}).Validate([]string{DefaultProtocol}); err != nil {
		t.Errorf("the migrated protocol should pass validation: %v", err)
	}
}

func TestEnsureUniqueNames(t *testing.T) {
	items := []Connection{
		{ID: "a", Name: "test"},
		{ID: "b", Name: "test"},
		{ID: "c", Name: "TEST"},
		{ID: "d", Name: ""},
	}
	warnings := EnsureUniqueNames(items)
	if len(warnings) != 3 {
		t.Errorf("rename count = %d, want 3: %v", len(warnings), warnings)
	}
	want := []string{"test", "test (2)", "TEST (3)", "d"}
	for i, name := range want {
		if items[i].Name != name {
			t.Errorf("name %d = %q, want %q", i+1, items[i].Name, name)
		}
	}
	normalized := Connections{Items: items}
	normalized.Normalize()
	if err := normalized.Validate([]string{DefaultProtocol}); err != nil {
		t.Errorf("renamed connections should pass validation: %v", err)
	}
}

func TestConnectionAddressHelpers(t *testing.T) {
	c := validConnection("c1")
	if got := c.ListenAddr(); got != "127.0.0.1:9000" {
		t.Errorf("ListenAddr = %q", got)
	}
	client := validConnection("c2")
	client.Type = ConnectionClient
	client.RemoteIP = "10.0.0.1"
	client.RemotePort = 5001
	if got := client.RemoteAddr(); got != "10.0.0.1:5001" {
		t.Errorf("RemoteAddr = %q", got)
	}
	if client.ReconnectInitial().Milliseconds() != DefaultReconnectInitialMS {
		t.Errorf("ReconnectInitial = %v", client.ReconnectInitial())
	}
	if c.IdleTimeout() != 0 {
		t.Errorf("IdleTimeout = %v", c.IdleTimeout())
	}
}

func TestNextConnectionID(t *testing.T) {
	if got := NextConnectionID(nil); got != "conn-1" {
		t.Errorf("empty list = %q", got)
	}
	items := []Connection{{ID: "conn-1"}, {ID: "conn-3"}, {ID: "server-1"}}
	if got := NextConnectionID(items); got != "conn-4" {
		t.Errorf("NextConnectionID = %q, want conn-4", got)
	}
}

func TestConnectionsStoredInConfigFile(t *testing.T) {
	path := configPath(t)
	cfg := Default()
	cfg.Connections.Items = []Connection{validConnection("c1")}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"connections"`) {
		t.Errorf("config.json should contain a connections section: %s", data)
	}
	dir := filepath.Dir(path)
	if _, err := os.Stat(filepath.Join(dir, "connections.json")); !os.IsNotExist(err) {
		t.Errorf("connections.json should no longer be created: %v", err)
	}
}
