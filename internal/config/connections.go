package config

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// Connection types.
type ConnectionType string

const (
	ConnectionServer ConnectionType = "server"
	ConnectionClient ConnectionType = "client"
)

// Fixed parameters for connection configs.
const (
	// ConnectionsVersion is the structure version of the connections section in config.json.
	ConnectionsVersion = 1

	// DefaultProtocol is the protocol name used by new connections and default
	// configs; it matches protocol_a.ProtocolName.
	DefaultProtocol = "Protocol_CSV_ASCII"
	// LegacyProtocolA is the protocol name used by older configs; it is migrated
	// to DefaultProtocol on load.
	LegacyProtocolA = "protocol_a"

	// DefaultReconnectInitialMS / DefaultReconnectMaxMS are the default Client
	// mode reconnect backoff values.
	DefaultReconnectInitialMS = 1000
	DefaultReconnectMaxMS     = 30000
)

// Connection is a single TCP connection config. ID is immutable after creation
// and is used for config identity and log correlation; Name is used as the
// prefix when building source (connection_name@remote_ip:remote_port).
type Connection struct {
	ID                 string         `json:"id"`
	Name               string         `json:"name"`
	Type               ConnectionType `json:"type"`
	LocalIP            string         `json:"local_ip,omitempty"`
	LocalPort          int            `json:"local_port,omitempty"`
	RemoteIP           string         `json:"remote_ip,omitempty"`
	RemotePort         int            `json:"remote_port,omitempty"`
	Protocol           string         `json:"protocol"`
	Enabled            bool           `json:"enabled"`
	ReconnectInitialMS int            `json:"reconnect_initial_ms"`
	ReconnectMaxMS     int            `json:"reconnect_max_ms"`
	IdleTimeoutMS      int            `json:"idle_timeout_ms"`
}

// Connections is the structure of the connections section in config.json.
type Connections struct {
	Version int          `json:"version"`
	Items   []Connection `json:"items"`
}

// Normalize fills in defaults and returns a description of the corrected items.
func (c *Connections) Normalize() []string {
	var warnings []string
	for i := range c.Items {
		warnings = append(warnings, c.Items[i].normalize()...)
	}
	return warnings
}

// Normalize fills in defaults for a single connection and returns the corrections.
func (c *Connection) Normalize() []string { return c.normalize() }

// EnsureUniqueNames appends sequence numbers ("name (2)"...) to connections
// with duplicate names in historical configs and returns the rename
// descriptions. Duplicate names on new connections are rejected by
// Validate/SaveConnection.
func EnsureUniqueNames(items []Connection) []string {
	var warnings []string
	seen := make(map[string]bool, len(items))
	for i := range items {
		base := strings.TrimSpace(items[i].Name)
		if base == "" {
			base = items[i].ID
		}
		name := base
		for n := 2; seen[strings.ToLower(name)]; n++ {
			name = fmt.Sprintf("%s (%d)", base, n)
		}
		seen[strings.ToLower(name)] = true
		if name != items[i].Name {
			warnings = append(warnings, fmt.Sprintf("%s: name %q renamed to %q", items[i].ID, items[i].Name, name))
			items[i].Name = name
		}
	}
	return warnings
}

func (c *Connection) normalize() []string {
	var warnings []string
	if c.Type == "" {
		c.Type = ConnectionServer
		warnings = append(warnings, fmt.Sprintf("%s: type is empty, fell back to server", c.ID))
	}
	// Fix leading/trailing whitespace in historical configs so old files do not
	// make startup fail outright.
	if trimmed := strings.TrimSpace(c.Name); trimmed != c.Name {
		warnings = append(warnings, fmt.Sprintf("%s: trimmed surrounding whitespace from name %q", c.ID, c.Name))
		c.Name = trimmed
	}
	if c.Name == "" {
		c.Name = c.ID
	}
	if c.ReconnectInitialMS <= 0 {
		c.ReconnectInitialMS = DefaultReconnectInitialMS
	}
	if c.ReconnectMaxMS <= 0 {
		c.ReconnectMaxMS = DefaultReconnectMaxMS
	}
	if c.ReconnectMaxMS < c.ReconnectInitialMS {
		warnings = append(warnings, fmt.Sprintf("%s: reconnect_max_ms < reconnect_initial_ms, raised to the same value", c.ID))
		c.ReconnectMaxMS = c.ReconnectInitialMS
	}
	if c.IdleTimeoutMS < 0 {
		warnings = append(warnings, fmt.Sprintf("%s: idle_timeout_ms is negative, fell back to 0 (disabled)", c.ID))
		c.IdleTimeoutMS = 0
	}
	if c.Protocol == LegacyProtocolA {
		warnings = append(warnings, fmt.Sprintf("%s: protocol name %q migrated to %q", c.ID, LegacyProtocolA, DefaultProtocol))
		c.Protocol = DefaultProtocol
	}
	if c.Protocol == "" {
		warnings = append(warnings, fmt.Sprintf("%s: protocol is empty, fell back to %s", c.ID, DefaultProtocol))
		c.Protocol = DefaultProtocol
	}
	return warnings
}

// Validate validates all connection configs. An empty protocols means protocol
// registration is not checked.
func (c Connections) Validate(protocols []string) error {
	known := make(map[string]bool, len(protocols))
	for _, p := range protocols {
		known[p] = true
	}
	seenID := make(map[string]bool, len(c.Items))
	seenName := make(map[string]string, len(c.Items))
	seenListen := make(map[string]string, len(c.Items))

	for i := range c.Items {
		item := c.Items[i]
		id := strings.TrimSpace(item.ID)
		if id == "" {
			return fmt.Errorf("connection %d: ID must not be empty", i+1)
		}
		if seenID[id] {
			return fmt.Errorf("duplicate connection ID: %s", id)
		}
		seenID[id] = true

		// source looks like connection_name@remote_ip:remote_port: @/: in the name
		// breaks the format, and surrounding whitespace makes the name diverge
		// from source (Normalize already fixes historical configs).
		if strings.ContainsAny(item.Name, "@:") {
			return fmt.Errorf("connection %s: name %q must not contain @ or : (source format is connection_name@remote_ip:remote_port)", id, item.Name)
		}
		if item.Name != strings.TrimSpace(item.Name) {
			return fmt.Errorf("connection %s: name %q must not have surrounding whitespace", id, item.Name)
		}

		// Connection names must be unique (ignoring case and surrounding
		// whitespace); an empty name falls back to the ID.
		name := strings.ToLower(strings.TrimSpace(item.Name))
		if name == "" {
			name = strings.ToLower(id)
		}
		if prev, ok := seenName[name]; ok {
			return fmt.Errorf("duplicate connection name: %q (%s and %s)", item.Name, prev, id)
		}
		seenName[name] = id

		if item.Type != ConnectionServer && item.Type != ConnectionClient {
			return fmt.Errorf("connection %s: type must be %q or %q", id, ConnectionServer, ConnectionClient)
		}
		if item.Protocol == "" {
			return fmt.Errorf("connection %s: protocol must be selected", id)
		}
		if len(known) > 0 && !known[item.Protocol] {
			return fmt.Errorf("connection %s: protocol %q is not registered", id, item.Protocol)
		}
		if item.ReconnectInitialMS <= 0 || item.ReconnectMaxMS < item.ReconnectInitialMS {
			return fmt.Errorf("connection %s: invalid reconnect parameters (initial %d ms, max %d ms)",
				id, item.ReconnectInitialMS, item.ReconnectMaxMS)
		}
		if item.IdleTimeoutMS < 0 {
			return fmt.Errorf("connection %s: idle timeout must not be negative", id)
		}

		switch item.Type {
		case ConnectionServer:
			// Port 0 means assigned by the system (tests/temporary listeners).
			if item.LocalPort < 0 || item.LocalPort > 65535 {
				return fmt.Errorf("connection %s: local port must be between 0 and 65535 (0 means auto-assign)", id)
			}
			if item.LocalIP != "" && net.ParseIP(item.LocalIP) == nil {
				return fmt.Errorf("connection %s: invalid local IP %q", id, item.LocalIP)
			}
			// Port 0 is excluded from the duplicate address check.
			if item.LocalPort != 0 {
				addr := item.ListenAddr()
				if prev, ok := seenListen[addr]; ok {
					return fmt.Errorf("connections %s and %s listen on the same address %s", id, prev, addr)
				}
				seenListen[addr] = id
			}
		case ConnectionClient:
			if strings.TrimSpace(item.RemoteIP) == "" {
				return fmt.Errorf("connection %s: remote IP must not be empty", id)
			}
			if item.RemotePort < 1 || item.RemotePort > 65535 {
				return fmt.Errorf("connection %s: remote port must be between 1 and 65535", id)
			}
		}
	}
	return nil
}

// ListenAddr returns the Server listen address.
func (c Connection) ListenAddr() string {
	return net.JoinHostPort(c.LocalIP, strconv.Itoa(c.LocalPort))
}

// RemoteAddr returns the Client remote address.
func (c Connection) RemoteAddr() string {
	return net.JoinHostPort(c.RemoteIP, strconv.Itoa(c.RemotePort))
}

// ReconnectInitial returns the initial reconnect interval.
func (c Connection) ReconnectInitial() time.Duration {
	return time.Duration(c.ReconnectInitialMS) * time.Millisecond
}

// ReconnectMax returns the maximum reconnect interval.
func (c Connection) ReconnectMax() time.Duration {
	return time.Duration(c.ReconnectMaxMS) * time.Millisecond
}

// IdleTimeout returns the read idle timeout (0 means disabled).
func (c Connection) IdleTimeout() time.Duration {
	return time.Duration(c.IdleTimeoutMS) * time.Millisecond
}

// SeedConnections builds the default Server connection for the first start from
// the CLI flags.
func SeedConnections(listenAddr, connID, protocol string) Connections {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	port, perr := strconv.Atoi(portStr)
	switch {
	case err != nil:
		// Not in host:port form at all: fall back to defaults for both host and port.
		host, port = "127.0.0.1", 9000
	case perr != nil || port < 0 || port > 65535:
		// Only the port is invalid: keep the valid host and fall back to the
		// default port. Port 0 (auto-assign) is valid.
		port = 9000
	}
	// LocalIP must be a valid IP (checked by Validate, and the seed is
	// persisted): non-IP values such as hostnames fall back to the loopback
	// address so an invalid seed written to config.json does not fail validation
	// on every start.
	if host != "" && net.ParseIP(host) == nil {
		host = "127.0.0.1"
	}
	if strings.TrimSpace(connID) == "" {
		connID = "server-1"
	}
	if protocol == "" {
		protocol = DefaultProtocol
	}
	return Connections{
		Version: ConnectionsVersion,
		Items: []Connection{{
			ID:                 connID,
			Name:               connID,
			Type:               ConnectionServer,
			LocalIP:            host,
			LocalPort:          port,
			Protocol:           protocol,
			Enabled:            true,
			ReconnectInitialMS: DefaultReconnectInitialMS,
			ReconnectMaxMS:     DefaultReconnectMaxMS,
			IdleTimeoutMS:      0,
		}},
	}
}

// NextConnectionID generates a unique connection ID: conn-1, conn-2, ...
func NextConnectionID(items []Connection) string {
	used := make(map[string]bool, len(items))
	maxN := 0
	for _, item := range items {
		used[item.ID] = true
		var n int
		if _, err := fmt.Sscanf(item.ID, "conn-%d", &n); err == nil && n > maxN {
			maxN = n
		}
	}
	for i := maxN + 1; ; i++ {
		id := fmt.Sprintf("conn-%d", i)
		if !used[id] {
			return id
		}
	}
}
