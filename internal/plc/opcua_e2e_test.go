package plc

import (
	"os"
	"testing"
	"time"

	"tcp-log-collector/internal/config"
)

// TestOPCUAE2E exercises the OPC UA connection against a live demo server.
// Start the gopcua node_server example first and set PLC_E2E=1, e.g.:
//
//	go run github.com/gopcua/opcua/examples/server/node_server -endpoint 127.0.0.1 -port 48440
//	PLC_E2E=1 go test ./internal/plc/ -run TestOPCUAE2E -v
//
// The demo server exposes (namespace 1): TestVar1 (float 123.45),
// TestVar2 (int32 read counter), ReadWriteVariable (12.34), ReadOnlyVariable.
func TestOPCUAE2E(t *testing.T) {
	if os.Getenv("PLC_E2E") == "" {
		t.Skip("set PLC_E2E=1 with the gopcua node_server demo running to enable")
	}
	params := Params{
		Protocol: config.VarProtocolOPCUA,
		OPCUA: config.VarOPCUAParams{
			Endpoint:       "opc.tcp://127.0.0.1:48440",
			SecurityPolicy: config.VarSecurityNone,
			SecurityMode:   config.VarSecurityNone,
			Auth:           config.VarAuthAnonymous,
		},
	}

	// 1. Temp session: browse Objects → NodeNamespace → variables.
	conn, err := dial(params)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	b, ok := conn.(browser)
	if !ok {
		t.Fatalf("OPC UA connection does not implement the browser interface")
	}

	root, err := b.Browse("")
	if err != nil {
		t.Fatalf("browse root: %v", err)
	}
	var nsObject *BrowseNode
	for i := range root {
		if root[i].DisplayName == "NodeNamespace" {
			nsObject = &root[i]
			break
		}
	}
	if nsObject == nil {
		names := make([]string, 0, len(root))
		for _, n := range root {
			names = append(names, n.DisplayName)
		}
		t.Fatalf("NodeNamespace not found under Objects; got %v", names)
	}
	if nsObject.NodeClass != NodeClassObject {
		t.Errorf("NodeNamespace class = %s, want object", nsObject.NodeClass)
	}

	vars, err := b.Browse(nsObject.NodeID)
	if err != nil {
		t.Fatalf("browse namespace: %v", err)
	}
	varByIDName := map[string]BrowseNode{}
	for _, n := range vars {
		if n.NodeClass == NodeClassVariable {
			varByIDName[n.DisplayName] = n
		}
	}
	testVar1, ok := varByIDName["TestVar1"]
	if !ok {
		t.Fatalf("TestVar1 not found; got %v", keys(varByIDName))
	}
	if !testVar1.Selectable {
		t.Errorf("TestVar1 should be selectable")
	}

	// 2. Node type resolution: TestVar1 is a float (S7-style name "real").
	typ, selectable, _, err := b.NodeType(testVar1.NodeID)
	if err != nil {
		t.Fatalf("node type of TestVar1: %v", err)
	}
	if typ != config.VarTypeReal || !selectable {
		t.Errorf("TestVar1 type = %q selectable=%v, want real/true", typ, selectable)
	}

	// 3. Read TestVar1 (a float; the demo server updates it in the
	// background, so only the shape is asserted, not the exact value).
	def := config.VarDef{ID: "v1", Name: "TestVar1", Address: testVar1.NodeID, Type: config.VarTypeReal}
	v, err := conn.Read(def)
	if err != nil {
		t.Fatalf("read TestVar1: %v", err)
	}
	got, ferr := FormatValue(config.VarTypeReal, v)
	if ferr != nil {
		t.Fatalf("read TestVar1: unexpected value %v (%T)", v, v)
	}
	if _, perr := ParseValue(config.VarTypeReal, got); perr != nil {
		t.Errorf("read TestVar1: %q does not parse as real: %v", got, perr)
	}

	// 4. Write ReadWriteVariable (double 12.34, not updated by the demo
	// server) and read the value back.
	rw, ok := varByIDName["ReadWriteVariable"]
	if !ok {
		t.Fatalf("ReadWriteVariable not found; got %v", keys(varByIDName))
	}
	rwType, rwSelectable, _, err := b.NodeType(rw.NodeID)
	if err != nil {
		t.Fatalf("node type of ReadWriteVariable: %v", err)
	}
	if rwType != config.VarTypeDouble || !rwSelectable {
		t.Errorf("ReadWriteVariable type = %q selectable=%v, want double/true", rwType, rwSelectable)
	}
	rwDef := config.VarDef{ID: "v2", Name: "ReadWriteVariable", Address: rw.NodeID, Type: rwType}
	if err := conn.Write(rwDef, "200.5"); err != nil {
		t.Fatalf("write ReadWriteVariable: %v", err)
	}
	v, err = conn.Read(rwDef)
	if err != nil {
		t.Fatalf("read back ReadWriteVariable: %v", err)
	}
	if got, _ := FormatValue(config.VarTypeDouble, v); got != "200.5" {
		t.Errorf("ReadWriteVariable after write = %s, want 200.5", got)
	}
	_ = conn.Close()

	// 5. Manager flow: dial in the background, auto-poll, write, stop.
	m := NewManager(nil)
	defer m.StopAll()
	m.Start("conn-e2e", params, []config.VarDef{{ID: "v2", Address: rw.NodeID, Type: config.VarTypeDouble, IntervalMS: 150}})

	waitFor(t, 5*time.Second, "connected", func() bool {
		st, _ := m.StatusOf("conn-e2e")
		return st.State == StateConnected
	})
	waitFor(t, 5*time.Second, "polled value", func() bool {
		st, _ := m.StatusOf("conn-e2e")
		val, ok := st.Vars["v2"]
		return ok && val.Err == "" && val.Value != nil
	})
	if err := m.WriteVar("conn-e2e", "v2", "300.25"); err != nil {
		t.Fatalf("manager write: %v", err)
	}
	waitFor(t, 5*time.Second, "read-back 300.25", func() bool {
		st, _ := m.StatusOf("conn-e2e")
		val, ok := st.Vars["v2"]
		if !ok || val.Err != "" || val.Value == nil {
			return false
		}
		got, _ := FormatValue(config.VarTypeDouble, val.Value)
		return got == "300.25"
	})
	m.Stop("conn-e2e")
	waitFor(t, 3*time.Second, "stopped", func() bool {
		_, ok := m.StatusOf("conn-e2e")
		return !ok
	})
}

func waitFor(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting: %s", desc)
}

func keys(m map[string]BrowseNode) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
