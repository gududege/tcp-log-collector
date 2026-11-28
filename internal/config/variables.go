package config

import (
	"fmt"
	"net/url"
	"strings"
)

// The Variables page (PLC S7 / OPC UA variable read/write) config section.

// Fixed parameters for the variables config.
const (
	// VariablesVersion is the structure version of the variables section in config.json.
	VariablesVersion = 1

	// Connection protocols of the Variables page.
	VarProtocolS7    = "s7"
	VarProtocolOPCUA = "opcua"

	// Data types shared by both protocols. Bool renders as TRUE/FALSE in the UI
	// and accepts TRUE/FALSE/1/0 on write.
	VarTypeBool  = "bool"
	VarTypeByte  = "byte"
	VarTypeUSInt = "usint"
	VarTypeWord  = "word"
	VarTypeUInt  = "uint"
	VarTypeInt   = "int"
	VarTypeDWord = "dword"
	VarTypeUDInt = "udint"
	VarTypeDInt  = "dint"
	VarTypeReal  = "real"

	// Data types only OPC UA supports (S7 has no String/64-bit analogues here).
	VarTypeSByte  = "sbyte"
	VarTypeInt16  = "int16"
	VarTypeUInt16 = "uint16"
	VarTypeInt32  = "int32"
	VarTypeUInt32 = "uint32"
	VarTypeInt64  = "int64"
	VarTypeUInt64 = "uint64"
	VarTypeDouble = "double"
	VarTypeString = "string"

	// OPC UA authentication modes.
	VarAuthAnonymous = "anonymous"
	VarAuthUsername  = "username"

	// OPC UA security policy/mode; only None is wired through for now, the
	// fields are kept so signed modes can be added without a config migration.
	VarSecurityNone = "None"

	// S7 PLC type presets: rack/slot come from the type unless it is custom
	// (manual input). Presets follow the common TSAP conventions: the S7-200
	// family here means S7-200 Smart (the classic S7-200 does not speak S7).
	VarPLC200    = "200"
	VarPLC300    = "300"
	VarPLC1200   = "1200"
	VarPLC1500   = "1500"
	VarPLCCustom = "custom"
)

// VarS7Types lists the PLC type choices of the UI in display order.
func VarS7Types() []string {
	return []string{VarPLC200, VarPLC300, VarPLC1200, VarPLC1500, VarPLCCustom}
}

// ValidPLCType reports whether t is one of the PLC type presets.
func ValidPLCType(t string) bool {
	for _, p := range VarS7Types() {
		if p == t {
			return true
		}
	}
	return false
}

// PLCTypeRackSlot returns the rack/slot preset of a PLC type; ok is false for
// custom (manual input).
func PLCTypeRackSlot(t string) (rack, slot int, ok bool) {
	switch t {
	case VarPLC200:
		return 0, 1, true
	case VarPLC300:
		return 0, 2, true
	case VarPLC1200:
		return 0, 0, true
	case VarPLC1500:
		return 0, 0, true
	}
	return 0, 0, false
}

// S7Types returns the data types supported by S7 connections.
func S7Types() []string {
	return []string{
		VarTypeBool, VarTypeByte, VarTypeUSInt,
		VarTypeWord, VarTypeUInt, VarTypeInt,
		VarTypeDWord, VarTypeUDInt, VarTypeDInt,
		VarTypeReal,
	}
}

// OPCUATypes returns the data types supported by OPC UA connections.
func OPCUATypes() []string {
	return []string{
		VarTypeBool, VarTypeSByte, VarTypeByte, VarTypeInt16, VarTypeUInt16,
		VarTypeInt32, VarTypeUInt32, VarTypeInt64, VarTypeUInt64,
		VarTypeReal, VarTypeDouble, VarTypeString,
	}
}

// VarTypes returns the data types supported by the given protocol.
func VarTypes(protocol string) []string {
	if protocol == VarProtocolOPCUA {
		return OPCUATypes()
	}
	return S7Types()
}

// ValidVarType reports whether the type is supported by the protocol.
func ValidVarType(protocol, typ string) bool {
	for _, t := range VarTypes(protocol) {
		if t == typ {
			return true
		}
	}
	return false
}

// Variables is the structure of the variables section in config.json:
// browser-like tabs, each holding PLC connections with their variable lists.
type Variables struct {
	Version int      `json:"version"`
	Tabs    []VarTab `json:"tabs"`
}

// VarTab is one browser-style tab of the Variables page.
type VarTab struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Connections []VarConnection `json:"connections"`
}

// VarConnection is one PLC connection: a protocol plus its parameters and the
// variable list. One target (PLC + protocol) may exist only once across all
// tabs (see Target). The parameter structs are always serialized (omitempty
// has no effect on struct values, so the tag is not used).
type VarConnection struct {
	ID        string         `json:"id"`
	Name      string         `json:"name,omitempty"`
	Protocol  string         `json:"protocol"`
	S7        VarS7Params    `json:"s7"`
	OPCUA     VarOPCUAParams `json:"opcua"`
	Variables []VarDef       `json:"variables"`
}

// VarS7Params holds the S7 (ISO-on-TCP) connection parameters.
type VarS7Params struct {
	IP      string `json:"ip"`
	PLCType string `json:"plc_type,omitempty"`
	Rack    int    `json:"rack"`
	Slot    int    `json:"slot"`
}

// VarOPCUAParams holds the OPC UA connection parameters.
type VarOPCUAParams struct {
	Endpoint       string `json:"endpoint"`
	SecurityPolicy string `json:"security_policy"`
	SecurityMode   string `json:"security_mode"`
	Auth           string `json:"auth"`
	Username       string `json:"username,omitempty"`
	Password       string `json:"password,omitempty"`
}

// VarDef is one variable of a connection. IntervalMS 0 means manual read only.
type VarDef struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Address    string `json:"address"`
	Type       string `json:"type"`
	IntervalMS int    `json:"interval_ms"`
}

// Target returns the uniqueness key of a connection ("each object only in one
// connection"): protocol + S7 IP/rack/slot or protocol + endpoint URL. Hosts
// are case-folded like normalizeEndpoint does for OPC UA ("PLC1" = "plc1").
func (c VarConnection) Target() string {
	switch c.Protocol {
	case VarProtocolS7:
		return fmt.Sprintf("s7|%s|%d|%d", strings.ToLower(strings.TrimSpace(c.S7.IP)), c.S7.Rack, c.S7.Slot)
	case VarProtocolOPCUA:
		return "opcua|" + normalizeEndpoint(c.OPCUA.Endpoint)
	}
	return ""
}

// TargetLabel returns a human-readable target description (used in messages).
func (c VarConnection) TargetLabel() string {
	switch c.Protocol {
	case VarProtocolS7:
		return fmt.Sprintf("S7 %s (rack %d, slot %d)", strings.TrimSpace(c.S7.IP), c.S7.Rack, c.S7.Slot)
	case VarProtocolOPCUA:
		return "OPC UA " + strings.TrimSpace(c.OPCUA.Endpoint)
	}
	return c.Protocol
}

// normalizeEndpoint lower-cases host/scheme of an endpoint URL so comparison is
// case-insensitive where OPC UA is too ("opc.tcp://HOST:4840").
func normalizeEndpoint(s string) string {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" {
		return strings.ToLower(s)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Host != "" {
		u.Host = strings.ToLower(u.Host)
	}
	return u.String()
}

// FindDuplicateTarget returns the ID of another connection (across all tabs,
// optionally excluding one connection ID) with the same protocol + target.
func (v Variables) FindDuplicateTarget(protocol, target, excludeConnID string) (tabName, connID string, found bool) {
	if target == "" {
		return "", "", false
	}
	for _, tab := range v.Tabs {
		for _, conn := range tab.Connections {
			if conn.ID == excludeConnID || conn.Protocol != protocol {
				continue
			}
			if conn.Target() == target {
				return tab.Name, conn.ID, true
			}
		}
	}
	return "", "", false
}

// FindDuplicateConnName returns the tab holding another connection (across
// all tabs, optionally excluding one connection ID) with the same name.
func (v Variables) FindDuplicateConnName(name, excludeConnID string) (tabName string, found bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return "", false
	}
	for _, tab := range v.Tabs {
		for _, conn := range tab.Connections {
			if conn.ID == excludeConnID {
				continue
			}
			if strings.ToLower(strings.TrimSpace(conn.Name)) == name {
				return tab.Name, true
			}
		}
	}
	return "", false
}

// NextVarTabName returns the first unused "tab_N" name.
func NextVarTabName(tabs []VarTab) string {
	used := make(map[string]bool, len(tabs))
	for _, tab := range tabs {
		used[strings.ToLower(strings.TrimSpace(tab.Name))] = true
	}
	return nextDefaultName("tab_", used)
}

// NextVarConnName returns the first unused "conn-N" connection name across
// all tabs.
func NextVarConnName(v Variables) string {
	used := make(map[string]bool)
	for _, tab := range v.Tabs {
		for _, conn := range tab.Connections {
			used[strings.ToLower(strings.TrimSpace(conn.Name))] = true
		}
	}
	return nextDefaultName("conn-", used)
}

// NextVarDefName returns the first unused "var-N" variable name within one
// connection.
func NextVarDefName(conn *VarConnection) string {
	used := make(map[string]bool, len(conn.Variables))
	for _, def := range conn.Variables {
		used[strings.ToLower(strings.TrimSpace(def.Name))] = true
	}
	return nextDefaultName("var-", used)
}

// nextDefaultName returns the first unused default name "prefix<N>" (smallest
// N); the prefix carries its own separator ("tab_", "conn-").
func nextDefaultName(prefix string, used map[string]bool) string {
	for i := 1; ; i++ {
		name := fmt.Sprintf("%s%d", prefix, i)
		if !used[strings.ToLower(name)] {
			return name
		}
	}
}

// NextVarID generates a unique ID within the whole variables section:
// "vtab-N" for tabs, "vconn-N" for connections, "var-N" for variables.
func NextVarID(prefix string, existing func(visit func(id string))) string {
	used := make(map[string]bool)
	maxN := 0
	existing(func(id string) {
		used[id] = true
		var n int
		if _, err := fmt.Sscanf(id, prefix+"-%d", &n); err == nil && n > maxN {
			maxN = n
		}
	})
	for i := maxN + 1; ; i++ {
		id := fmt.Sprintf("%s-%d", prefix, i)
		if !used[id] {
			return id
		}
	}
}

// EachVarID visits every ID used in the variables section.
func (v Variables) EachVarID(visit func(id string)) {
	for _, tab := range v.Tabs {
		visit(tab.ID)
		for _, conn := range tab.Connections {
			visit(conn.ID)
			for _, def := range conn.Variables {
				visit(def.ID)
			}
		}
	}
}

// Normalize fills in defaults and repairs historical values; it returns the
// corrections (startup only — the UI validates strictly before saving).
func (v *Variables) Normalize() []string {
	var warnings []string
	if v.Version == 0 {
		v.Version = VariablesVersion
	}
	// Unique tab names: empty/duplicate names fall back to tab_N.
	seen := make(map[string]bool, len(v.Tabs))
	for i := range v.Tabs {
		tab := &v.Tabs[i]
		tab.Name = strings.TrimSpace(tab.Name)
		if tab.Name == "" || seen[strings.ToLower(tab.Name)] {
			name := NextVarTabName(v.Tabs)
			if tab.Name != "" {
				warnings = append(warnings, fmt.Sprintf("tab %s: name %q renamed to %q", tab.ID, tab.Name, name))
			}
			tab.Name = name
		}
		seen[strings.ToLower(tab.Name)] = true
	}
	for i := range v.Tabs {
		tab := &v.Tabs[i]
		for j := range tab.Connections {
			warnings = append(warnings, tab.Connections[j].normalize()...)
		}
		if tab.Connections == nil {
			tab.Connections = []VarConnection{}
		}
	}
	// Connection names: empty or duplicate names fall back to conn_N (unique
	// across all tabs) — a hand-edited config must not carry duplicates that
	// only the strict save-time validation would catch.
	seenConn := make(map[string]bool)
	for i := range v.Tabs {
		for j := range v.Tabs[i].Connections {
			conn := &v.Tabs[i].Connections[j]
			name := strings.ToLower(strings.TrimSpace(conn.Name))
			if name == "" || seenConn[name] {
				next := NextVarConnName(*v)
				if conn.Name != "" {
					warnings = append(warnings, fmt.Sprintf("connection %s: name %q renamed to %q", conn.ID, conn.Name, next))
				}
				conn.Name = next
			}
			seenConn[strings.ToLower(strings.TrimSpace(conn.Name))] = true
		}
	}
	if v.Tabs == nil {
		v.Tabs = []VarTab{}
	}
	return warnings
}

func (c *VarConnection) normalize() []string {
	var warnings []string
	switch c.Protocol {
	case VarProtocolS7:
		c.S7.IP = strings.TrimSpace(c.S7.IP)
		if !ValidPLCType(c.S7.PLCType) {
			// Unknown preset: keep the stored rack/slot as a custom type.
			c.S7.PLCType = VarPLCCustom
		}
		if c.S7.Rack < 0 {
			c.S7.Rack = 0
		}
		if c.S7.Slot < 0 {
			c.S7.Slot = 0
		}
	case VarProtocolOPCUA:
		c.OPCUA.Endpoint = strings.TrimSpace(c.OPCUA.Endpoint)
		if c.OPCUA.SecurityPolicy == "" {
			c.OPCUA.SecurityPolicy = VarSecurityNone
		}
		if c.OPCUA.SecurityMode == "" {
			c.OPCUA.SecurityMode = VarSecurityNone
		}
		if c.OPCUA.Auth == "" {
			c.OPCUA.Auth = VarAuthAnonymous
		}
	default:
		warnings = append(warnings, fmt.Sprintf("connection %s: protocol %q is invalid, fell back to s7", c.ID, c.Protocol))
		c.Protocol = VarProtocolS7
	}
	// The connection name is repaired at the Variables level (conn_N is
	// unique across all tabs).
	c.Name = strings.TrimSpace(c.Name)
	if c.Variables == nil {
		c.Variables = []VarDef{}
	}
	for k := range c.Variables {
		def := &c.Variables[k]
		def.Name = strings.TrimSpace(def.Name)
		if def.Name == "" {
			def.Name = nextDefaultName("var-", varNamesUsed(c.Variables, k))
		}
		def.Address = strings.TrimSpace(def.Address)
		if !ValidVarType(c.Protocol, def.Type) {
			fallback := VarTypes(c.Protocol)[0]
			warnings = append(warnings, fmt.Sprintf("variable %s: type %q is invalid for %s, fell back to %s",
				def.ID, def.Type, c.Protocol, fallback))
			def.Type = fallback
		}
		if def.IntervalMS < 0 {
			def.IntervalMS = 0
		}
	}
	return warnings
}

// varNamesUsed collects the variable names already set in the slice,
// excluding the entry at skip.
func varNamesUsed(defs []VarDef, skip int) map[string]bool {
	used := make(map[string]bool, len(defs))
	for i := range defs {
		if i == skip {
			continue
		}
		used[strings.ToLower(defs[i].Name)] = true
	}
	return used
}

// Validate validates the whole variables section strictly (UI save path):
// names/IDs unique, protocol targets valid and unique, variable types valid.
func (v Variables) Validate() error {
	seenTabID := make(map[string]bool)
	seenTabName := make(map[string]bool)
	seenConnID := make(map[string]bool)
	seenConnName := make(map[string]bool)
	seenTarget := make(map[string]string)
	for _, tab := range v.Tabs {
		if strings.TrimSpace(tab.ID) == "" {
			return fmt.Errorf("tab ID must not be empty")
		}
		if seenTabID[tab.ID] {
			return fmt.Errorf("duplicate tab ID: %s", tab.ID)
		}
		seenTabID[tab.ID] = true
		name := strings.ToLower(strings.TrimSpace(tab.Name))
		if name == "" {
			return fmt.Errorf("tab %s: name must not be empty", tab.ID)
		}
		if seenTabName[name] {
			return fmt.Errorf("duplicate tab name: %q", tab.Name)
		}
		seenTabName[name] = true

		for _, conn := range tab.Connections {
			if strings.TrimSpace(conn.ID) == "" {
				return fmt.Errorf("connection ID must not be empty (tab %s)", tab.Name)
			}
			if seenConnID[conn.ID] {
				return fmt.Errorf("duplicate connection ID: %s", conn.ID)
			}
			seenConnID[conn.ID] = true
			connName := strings.ToLower(strings.TrimSpace(conn.Name))
			if connName == "" {
				return fmt.Errorf("connection %s: name must not be empty", conn.ID)
			}
			if seenConnName[connName] {
				return fmt.Errorf("duplicate connection name: %q", conn.Name)
			}
			seenConnName[connName] = true
			if conn.Protocol != VarProtocolS7 && conn.Protocol != VarProtocolOPCUA {
				return fmt.Errorf("connection %s: protocol must be %q or %q", conn.ID, VarProtocolS7, VarProtocolOPCUA)
			}
			switch conn.Protocol {
			case VarProtocolS7:
				ip := strings.TrimSpace(conn.S7.IP)
				if ip == "" {
					return fmt.Errorf("connection %s: S7 IP must not be empty", conn.ID)
				}
				if !ValidPLCType(conn.S7.PLCType) {
					return fmt.Errorf("connection %s: PLC type %q is invalid", conn.ID, conn.S7.PLCType)
				}
			case VarProtocolOPCUA:
				if strings.TrimSpace(conn.OPCUA.Endpoint) == "" {
					return fmt.Errorf("connection %s: OPC UA endpoint must not be empty", conn.ID)
				}
				auth := conn.OPCUA.Auth
				if auth == "" {
					auth = VarAuthAnonymous
				}
				if auth != VarAuthAnonymous && auth != VarAuthUsername {
					return fmt.Errorf("connection %s: OPC UA auth must be %q or %q", conn.ID, VarAuthAnonymous, VarAuthUsername)
				}
			}
			target := conn.Target()
			if prev, ok := seenTarget[target]; ok {
				return fmt.Errorf("connection %s: target %s already exists in connection %s (one target may exist only once)",
					conn.ID, conn.TargetLabel(), prev)
			}
			seenTarget[target] = conn.ID

			seenVarID := make(map[string]bool)
			seenVarName := make(map[string]bool)
			for _, def := range conn.Variables {
				if strings.TrimSpace(def.ID) == "" {
					return fmt.Errorf("variable ID must not be empty (connection %s)", conn.ID)
				}
				if seenVarID[def.ID] {
					return fmt.Errorf("duplicate variable ID: %s", def.ID)
				}
				seenVarID[def.ID] = true
				varName := strings.ToLower(strings.TrimSpace(def.Name))
				if varName == "" {
					return fmt.Errorf("variable %s: name must not be empty (connection %s)", def.ID, conn.ID)
				}
				if seenVarName[varName] {
					return fmt.Errorf("duplicate variable name %q (connection %s)", def.Name, conn.ID)
				}
				seenVarName[varName] = true
				if !ValidVarType(conn.Protocol, def.Type) {
					return fmt.Errorf("variable %s: type %q is not supported by %s", def.ID, def.Type, conn.Protocol)
				}
				if def.IntervalMS < 0 {
					return fmt.Errorf("variable %s: interval must not be negative", def.ID)
				}
			}
		}
	}
	return nil
}

// Clone returns a deep copy of the variables section.
func (v Variables) Clone() Variables {
	out := Variables{Version: v.Version, Tabs: make([]VarTab, len(v.Tabs))}
	for i, tab := range v.Tabs {
		out.Tabs[i] = tab
		out.Tabs[i].Connections = make([]VarConnection, len(tab.Connections))
		for j, conn := range tab.Connections {
			out.Tabs[i].Connections[j] = conn
			out.Tabs[i].Connections[j].Variables = append([]VarDef(nil), conn.Variables...)
		}
	}
	return out
}
