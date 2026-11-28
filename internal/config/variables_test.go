package config

import (
	"strings"
	"testing"
)

func TestNextVarTabName(t *testing.T) {
	if got := NextVarTabName(nil); got != "tab_1" {
		t.Errorf("empty tabs: NextVarTabName = %q, want tab_1", got)
	}
	tabs := []VarTab{{Name: "tab_1"}, {Name: "tab_2"}}
	if got := NextVarTabName(tabs); got != "tab_3" {
		t.Errorf("sequential tabs: NextVarTabName = %q, want tab_3", got)
	}
	// A hole (tab_1 removed) is reused; a custom name does not block tab_2.
	tabs = []VarTab{{Name: "My PLC"}, {Name: "tab_3"}}
	if got := NextVarTabName(tabs); got != "tab_1" {
		t.Errorf("custom names: NextVarTabName = %q, want tab_1", got)
	}
	if got := NextVarTabName([]VarTab{{Name: "TAB_2"}}); got != "tab_1" {
		t.Errorf("case-insensitive check: NextVarTabName = %q, want tab_1", got)
	}
}

func TestVariablesNormalize(t *testing.T) {
	v := Variables{Tabs: []VarTab{
		{ID: "vtab-1", Name: "", Connections: []VarConnection{
			{ID: "vconn-1", Name: "conn-2", Protocol: VarProtocolS7, S7: VarS7Params{IP: " 192.168.0.1 ", Rack: -1, PLCType: "nonsense"},
				Variables: []VarDef{
					{ID: "var-1", Name: "b1", Address: "DB1.DBX0.0", Type: "bool"},
					{ID: "var-2", Name: "b2", Address: "DB1.DBX0.1", Type: "nonsense", IntervalMS: -5},
					{ID: "var-3", Address: "DB1.DBX0.2", Type: "bool"},
				}},
			{ID: "vconn-2", Protocol: "modbus", Variables: nil},
		}},
		{ID: "vtab-2", Name: "tab_1", Connections: nil},
	}}
	warnings := v.Normalize()

	// The empty name is renamed to the smallest unused number; the explicit
	// "tab_1" of the second tab keeps its name.
	if v.Tabs[0].Name != "tab_2" {
		t.Errorf("first tab name = %q, want tab_2", v.Tabs[0].Name)
	}
	if v.Tabs[1].Name != "tab_1" {
		t.Errorf("unique tab name should be kept: %q", v.Tabs[1].Name)
	}
	conn := v.Tabs[0].Connections[0]
	if conn.S7.IP != "192.168.0.1" || conn.S7.Rack != 0 || conn.S7.Slot != 0 {
		t.Errorf("S7 params not normalized: %+v", conn.S7)
	}
	if conn.S7.PLCType != VarPLCCustom {
		t.Errorf("unknown PLC type not fallen back to custom: %q", conn.S7.PLCType)
	}
	if conn.Variables[1].Type != VarTypeBool || conn.Variables[1].IntervalMS != 0 {
		t.Errorf("variable not normalized: %+v", conn.Variables[1])
	}
	// Empty variable names default to the next var-N within the connection.
	if conn.Variables[2].Name != "var-1" {
		t.Errorf("empty variable name = %q, want var-1", conn.Variables[2].Name)
	}
	// Empty connection names default to the next conn-N across all tabs.
	if v.Tabs[0].Connections[1].Name != "conn-1" {
		t.Errorf("empty connection name = %q, want conn-1", v.Tabs[0].Connections[1].Name)
	}
	if v.Tabs[0].Connections[0].Name != "conn-2" {
		t.Errorf("explicit connection name should be kept: %q", v.Tabs[0].Connections[0].Name)
	}
	if v.Tabs[0].Connections[1].Protocol != VarProtocolS7 {
		t.Errorf("unknown protocol not fallen back: %q", v.Tabs[0].Connections[1].Protocol)
	}
	if v.Tabs[1].Connections == nil {
		t.Errorf("nil connections should become an empty slice")
	}
	if v.Version != VariablesVersion {
		t.Errorf("version = %d, want %d", v.Version, VariablesVersion)
	}
	if len(warnings) == 0 {
		t.Errorf("normalize should report corrections")
	}
}

func TestNextVarConnAndDefName(t *testing.T) {
	v := Variables{Tabs: []VarTab{{
		Connections: []VarConnection{
			{Name: "conn-1"},
			{Name: "conn-3"},
		},
	}}}
	if got := NextVarConnName(v); got != "conn-2" {
		t.Errorf("NextVarConnName = %q, want conn-2 (smallest unused)", got)
	}
	conn := &v.Tabs[0].Connections[0]
	conn.Variables = []VarDef{{Name: "var-1"}, {Name: "var-2"}}
	if got := NextVarDefName(conn); got != "var-3" {
		t.Errorf("NextVarDefName = %q, want var-3", got)
	}
	conn.Variables = append(conn.Variables[:0], conn.Variables[1:]...) // drop var-1
	if got := NextVarDefName(conn); got != "var-1" {
		t.Errorf("NextVarDefName = %q, want var-1 (hole reused)", got)
	}
}

func TestVariablesValidate(t *testing.T) {
	valid := Variables{
		Version: VariablesVersion,
		Tabs: []VarTab{
			{ID: "vtab-1", Name: "tab_1", Connections: []VarConnection{
				{ID: "vconn-1", Name: "conn-1", Protocol: VarProtocolS7, S7: VarS7Params{IP: "192.168.0.1", PLCType: VarPLC1200, Rack: 0, Slot: 1},
					Variables: []VarDef{{ID: "var-1", Name: "m", Address: "MW0", Type: VarTypeInt}}},
				{ID: "vconn-2", Name: "conn-2", Protocol: VarProtocolOPCUA,
					OPCUA:     VarOPCUAParams{Endpoint: "opc.tcp://192.168.0.1:4840", Auth: VarAuthAnonymous},
					Variables: []VarDef{{ID: "var-2", Name: "s", Address: `ns=3;s="x"`, Type: VarTypeString}}},
			}},
			{ID: "vtab-2", Name: "tab_2", Connections: []VarConnection{
				{ID: "vconn-3", Name: "conn-3", Protocol: VarProtocolS7, S7: VarS7Params{IP: "192.168.0.2", PLCType: VarPLCCustom}},
			}},
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("a valid config should pass: %v", err)
	}

	// Same target (S7 IP + rack + slot) in another tab: rejected.
	dup := valid
	dup.Tabs[1].Connections[0].S7 = VarS7Params{IP: "192.168.0.1", PLCType: VarPLC1200, Rack: 0, Slot: 1}
	err := dup.Validate()
	if err == nil || !strings.Contains(err.Error(), "192.168.0.1") && !strings.Contains(err.Error(), "already exists") {
		t.Errorf("duplicate S7 target should be rejected, got %v", err)
	}

	// Duplicate endpoint (case-insensitive host): rejected.
	dupEndpoint := valid
	dupEndpoint.Tabs[1].Connections[0].Protocol = VarProtocolOPCUA
	dupEndpoint.Tabs[1].Connections[0].S7 = VarS7Params{}
	dupEndpoint.Tabs[1].Connections[0].OPCUA.Endpoint = "opc.TCP://192.168.0.1:4840"
	if err := dupEndpoint.Validate(); err == nil {
		t.Errorf("case-different duplicate endpoint should be rejected")
	}

	dupName := valid
	dupName.Tabs[1].Name = "TAB_1"
	if err := dupName.Validate(); err == nil {
		t.Errorf("case-insensitive duplicate tab name should be rejected")
	}

	dupConnName := valid
	dupConnName.Tabs[1].Connections[0].Name = "CONN-1"
	if err := dupConnName.Validate(); err == nil {
		t.Errorf("case-insensitive duplicate connection name should be rejected")
	}

	dupVarName := valid
	dupVarName.Tabs[0].Connections[0].Variables = append(dupVarName.Tabs[0].Connections[0].Variables,
		VarDef{ID: "var-9", Name: "M", Address: "MW2", Type: VarTypeInt})
	if err := dupVarName.Validate(); err == nil {
		t.Errorf("case-insensitive duplicate variable name should be rejected")
	}

	badPLCType := valid
	badPLCType.Tabs[0].Connections[0].S7.PLCType = "400"
	if err := badPLCType.Validate(); err == nil {
		t.Errorf("unknown PLC type should be rejected")
	}

	badType := valid
	badType.Tabs[0].Connections[0].Variables[0].Type = VarTypeString
	if err := badType.Validate(); err == nil {
		t.Errorf("String on S7 should be rejected")
	}

	emptyIP := valid
	emptyIP.Tabs[0].Connections[0].S7.IP = ""
	if err := emptyIP.Validate(); err == nil {
		t.Errorf("empty S7 IP should be rejected")
	}

	badAuth := valid
	badAuth.Tabs[0].Connections[1].OPCUA.Auth = "certificate"
	if err := badAuth.Validate(); err == nil {
		t.Errorf("unsupported auth should be rejected")
	}
}

func TestVarDefClone(t *testing.T) {
	v := Variables{Version: 1, Tabs: []VarTab{{ID: "t1", Name: "tab_1", Connections: []VarConnection{
		{ID: "c1", Protocol: VarProtocolS7, Variables: []VarDef{{ID: "v1", Name: "a"}}},
	}}}}
	clone := v.Clone()
	clone.Tabs[0].Connections[0].Variables[0].Name = "changed"
	if v.Tabs[0].Connections[0].Variables[0].Name != "a" {
		t.Errorf("Clone should deep-copy variables")
	}
}

func TestVariablesRoundTripJSON(t *testing.T) {
	path := configPath(t)
	app := Default()
	app.Variables = Variables{Version: VariablesVersion, Tabs: []VarTab{{
		ID:   "vtab-1",
		Name: "tab_1",
		Connections: []VarConnection{{
			ID:       "vconn-1",
			Protocol: VarProtocolOPCUA,
			OPCUA: VarOPCUAParams{
				Endpoint: "opc.tcp://127.0.0.1:4840", SecurityPolicy: VarSecurityNone,
				SecurityMode: VarSecurityNone, Auth: VarAuthUsername,
				Username: "user", Password: "pass",
			},
			Variables: []VarDef{{ID: "var-1", Name: "n", Address: "ns=0;i=2258", Type: VarTypeDouble, IntervalMS: 500}},
		}},
	}}}
	if err := Save(path, app); err != nil {
		t.Fatalf("Save: %v", err)
	}
	restored, warnings, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings: %v", warnings)
	}
	if len(restored.Variables.Tabs) != 1 || restored.Variables.Tabs[0].Name != "tab_1" {
		t.Fatalf("variables section lost: %+v", restored.Variables)
	}
	conn := restored.Variables.Tabs[0].Connections[0]
	if conn.OPCUA.Password != "pass" || conn.OPCUA.Auth != VarAuthUsername {
		t.Errorf("OPC UA params lost: %+v", conn.OPCUA)
	}
	if len(conn.Variables) != 1 || conn.Variables[0].IntervalMS != 500 {
		t.Errorf("variables lost: %+v", conn.Variables)
	}
}
