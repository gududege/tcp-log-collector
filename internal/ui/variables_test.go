package ui

import (
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/plc"
)

// seedVarTabs builds a two-tab fixture: an S7 connection with two variables
// and an OPC UA connection with one variable (the row with the browse button).
func seedVarTabs() *config.Variables {
	return &config.Variables{
		Version: config.VariablesVersion,
		Tabs: []config.VarTab{
			{ID: "vtab-1", Name: "tab_1", Connections: []config.VarConnection{{
				ID: "vconn-1", Name: "plc1", Protocol: config.VarProtocolS7,
				S7: config.VarS7Params{IP: "192.168.0.55", Rack: 0, Slot: 1},
				Variables: []config.VarDef{
					{ID: "var-1", Name: "Motor1", Address: "DB1.DBX0.0", Type: config.VarTypeBool, IntervalMS: 500},
					{ID: "var-2", Name: "Speed", Address: "DB1.DBW2", Type: config.VarTypeUInt64, IntervalMS: 0},
				},
			}}},
			{ID: "vtab-2", Name: "tab_2", Connections: []config.VarConnection{{
				ID: "vconn-2", Protocol: config.VarProtocolOPCUA,
				OPCUA: config.VarOPCUAParams{Endpoint: "opc.tcp://127.0.0.1:48440", Auth: config.VarAuthAnonymous},
				Variables: []config.VarDef{
					{ID: "var-3", Name: "TestVar1", Address: "ns=1;i=101", Type: config.VarTypeReal, IntervalMS: 0},
				},
			}}},
		},
	}
}

// newVarTab creates the first tab for tests that start from an empty config:
// the page itself no longer auto-creates a default tab.
func newVarTab(t *testing.T, tt *myui.Tester) {
	t.Helper()
	if err := tt.Click("新建 Tab"); err != nil {
		t.Fatalf("click new tab: %v", err)
	}
	tt.Frame()
}

// The Variables page tests drive the sidebar entry "变量" (the fixture language
// is zh) and assert tab/connection/variable flows against the fake controller.

// TestVariablesNoTabUntilCreated verifies a fresh config starts empty (and
// stays unwritten): the first tab appears only after "+ New tab", and the
// created tab is persisted.
func TestVariablesNoTabUntilCreated(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("变量"); err != nil {
		t.Fatalf("click variables page: %v", err)
	}
	tt.Frame()

	if tt.HasText("tab_1") {
		t.Errorf("a default tab was created without user action: %v", tt.Texts())
	}
	if !tt.HasText("新建 Tab") {
		t.Errorf("new-tab button is missing: %v", tt.Texts())
	}
	if err := tt.Click("新建 Tab"); err != nil {
		t.Fatalf("click new tab: %v", err)
	}
	tt.Frame()

	if !tt.HasText("tab_1") {
		t.Errorf("created tab is missing: %v", tt.Texts())
	}
	pump(t, tt, sched, "created tab save", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil && len(f.savedVars.Tabs) == 1 && f.savedVars.Tabs[0].Name == "tab_1"
	})
}

// TestVariablesRendersLoadedConfig verifies the restart path: definitions from
// config.json (tabs, connections and variables) render on the page.
func TestVariablesRendersLoadedConfig(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	seeded := config.Variables{
		Version: config.VariablesVersion,
		Tabs: []config.VarTab{
			{ID: "vtab-1", Name: "plc1-s7", Connections: []config.VarConnection{{
				ID: "vconn-1", Protocol: config.VarProtocolS7,
				S7: config.VarS7Params{IP: "192.168.0.55", Rack: 0, Slot: 1},
				Variables: []config.VarDef{
					{ID: "var-1", Name: "Motor1", Address: "DB1.DBX0.0", Type: config.VarTypeBool, IntervalMS: 500},
				},
			}}},
			{ID: "vtab-2", Name: "plc1-opcua", Connections: []config.VarConnection{{
				ID: "vconn-2", Protocol: config.VarProtocolOPCUA,
				OPCUA: config.VarOPCUAParams{Endpoint: "opc.tcp://127.0.0.1:48440", Auth: config.VarAuthAnonymous},
				Variables: []config.VarDef{
					{ID: "var-2", Name: "TestVar1", Address: "ns=1;i=101", Type: config.VarTypeReal, IntervalMS: 0},
				},
			}}},
		},
	}
	f.savedVars = &seeded
	_, tt, _ := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("变量"); err != nil {
		t.Fatalf("click variables page: %v", err)
	}
	tt.Frame()

	// Tab bar shows both tabs; the active first tab renders its connection.
	if !tt.HasText("plc1-s7") || !tt.HasText("plc1-opcua") {
		t.Errorf("loaded tabs are missing: %v", tt.Texts())
	}
	if !tt.HasText("S7 192.168.0.55 (rack 0, slot 1)") {
		t.Errorf("loaded connection is missing: %v", tt.Texts())
	}
	// The variable row renders its type and the read/write actions (input
	// contents are not exposed as text elements).
	if !tt.HasText("bool") || !tt.HasText("读取") || !tt.HasText("写入") {
		t.Errorf("loaded variable row is missing: %v", tt.Texts())
	}
	if !tt.HasText("已停止") {
		t.Errorf("loaded connections must not auto-connect: %v", tt.Texts())
	}

	// Switching to the second tab shows the OPC UA connection with its
	// browse entry point instead of an address input.
	if err := tt.Click("plc1-opcua"); err != nil {
		t.Fatalf("click second tab: %v", err)
	}
	tt.Frame()
	if !tt.HasText("OPC UA opc.tcp://127.0.0.1:48440") {
		t.Errorf("opcua connection is missing: %v", tt.Texts())
	}
	if !tt.HasText("浏览…") {
		t.Errorf("browse button is missing: %v", tt.Texts())
	}
}

func TestVariablesCreateS7Connection(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	newVarTab(t, tt)
	if err := tt.Click("添加连接"); err != nil {
		t.Fatalf("click add connection: %v", err)
	}
	tt.Frame()
	// S7 is the default protocol of the segmented selector; fill PLC IP.
	if err := tt.Click("PLC IP"); err != nil {
		t.Fatalf("focus PLC IP input: %v", err)
	}
	tt.Type("192.168.0.10")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click save: %v", err)
	}
	pump(t, tt, sched, "connection saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil && len(f.savedVars.Tabs[0].Connections) == 1
	})

	if !tt.HasText("S7 192.168.0.10 (rack 0, slot 0)") {
		t.Errorf("connection card target is missing: %v", tt.Texts())
	}
	if !tt.HasText("连接 PLC") {
		t.Errorf("connect button is missing: %v", tt.Texts())
	}
}

func TestVariablesDuplicateTargetRejected(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	newVarTab(t, tt)
	// First connection on tab_1.
	if err := tt.Click("添加连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("PLC IP"); err != nil {
		t.Fatal(err)
	}
	tt.Type("192.168.0.10")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	pump(t, tt, sched, "first connection saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil && len(f.savedVars.Tabs[0].Connections) == 1
	})

	// Second tab, same S7 target: blocked with an error.
	if err := tt.Click("新建 Tab"); err != nil {
		t.Fatalf("click new tab: %v", err)
	}
	tt.Frame()
	if !tt.HasText("tab_2") {
		t.Errorf("tab_2 is missing: %v", tt.Texts())
	}
	if err := tt.Click("添加连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("PLC IP"); err != nil {
		t.Fatal(err)
	}
	tt.Type("192.168.0.10")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	pump(t, tt, sched, "duplicate error shown", func() bool {
		return tt.HasText("已存在于 Tab")
	})
	// The duplicate connection must not have been appended.
	time.Sleep(50 * time.Millisecond)
	sched.Drain()
	tt.Frame()
	f.mu.Lock()
	count := 0
	if f.savedVars != nil {
		for _, tab := range f.savedVars.Tabs {
			count += len(tab.Connections)
		}
	}
	f.mu.Unlock()
	if count != 1 {
		t.Errorf("duplicate target was saved: %d connections", count)
	}
}

func TestVariablesAddVariableRow(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	newVarTab(t, tt)
	if err := tt.Click("添加连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("PLC IP"); err != nil {
		t.Fatal(err)
	}
	tt.Type("192.168.0.10")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	pump(t, tt, sched, "connection saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil && len(f.savedVars.Tabs[0].Connections) == 1
	})

	if err := tt.Click("添加变量"); err != nil {
		t.Fatalf("click add variable: %v", err)
	}
	tt.Frame()
	// The new row shows the type dropdown default and the empty value cell.
	if !tt.HasText("bool") {
		t.Errorf("variable type option is missing: %v", tt.Texts())
	}
	if !tt.HasText("当前值") {
		t.Errorf("value column header is missing: %v", tt.Texts())
	}
	pump(t, tt, sched, "variable saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil && len(f.savedVars.Tabs[0].Connections[0].Variables) == 1
	})
}

func TestVariablesConnectButtonCallsController(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	newVarTab(t, tt)
	if err := tt.Click("添加连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("PLC IP"); err != nil {
		t.Fatal(err)
	}
	tt.Type("192.168.0.10")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	pump(t, tt, sched, "connection saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil && len(f.savedVars.Tabs[0].Connections) == 1
	})

	if err := tt.Click("连接 PLC"); err != nil {
		t.Fatalf("click connect: %v", err)
	}
	pump(t, tt, sched, "connect dispatched", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.connectedPLC != ""
	})
}

// TestVariablesRenameTab double-clicks the first tab, replaces the name and
// commits with Enter.
func TestVariablesRenameTab(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	newVarTab(t, tt)
	if err := tt.Click("tab_1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("tab_1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("✓") {
		t.Fatalf("rename editor did not open: %v", tt.Texts())
	}
	for range len("tab_1") {
		tt.Key(0, myui.KeyBackspace)
	}
	tt.Type("plc1")
	tt.Key(0, myui.KeyEnter)
	tt.Frame()
	if !tt.HasText("plc1") || tt.HasText("tab_1") {
		t.Errorf("tab was not renamed: %v", tt.Texts())
	}
	pump(t, tt, sched, "renamed tab saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil && f.savedVars.Tabs[0].Name == "plc1"
	})
}

// TestVariablesConnectionName shows and edits the connection name.
func TestVariablesConnectionName(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	f.savedVars = seedVarTabs()
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// The card header shows the name next to the target.
	if !tt.HasText("plc1") {
		t.Errorf("connection name is missing: %v", tt.Texts())
	}
	// Edit the name through the 名称 field of the parameter form.
	if err := tt.Click("名称"); err != nil {
		t.Fatal(err)
	}
	for range len("plc1") {
		tt.Key(0, myui.KeyBackspace)
	}
	tt.Type("西门子 PLC")
	tt.Frame()
	pump(t, tt, sched, "connection name saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil && f.savedVars.Tabs[0].Connections[0].Name == "西门子 PLC"
	})
	if !tt.HasText("西门子 PLC") {
		t.Errorf("renamed connection is not shown: %v", tt.Texts())
	}
}

// TestVariablesGridColumnsAlign verifies the grid header columns and the row
// cells line up (the type column must match the Select's rendered width, and
// the OPC UA browse button must live inside the address column).
func TestVariablesGridColumnsAlign(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	f.savedVars = seedVarTabs()
	_, tt, _ := newUIForTest(t, f)
	tt.SetSize(1400, 900)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	checkGridColumnsAlign(t, tt)
	if err := tt.Click("tab_2"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	checkGridColumnsAlign(t, tt)
}

// checkGridColumnsAlign compares the x of each grid cell against the x of its
// header column, for every row below the 变量列表 section title.
func checkGridColumnsAlign(t *testing.T, tt *myui.Tester) {
	t.Helper()
	columns := map[string]bool{
		"名称": true, "地址": true, "类型": true, "周期(秒)": true, "写入值": true,
	}
	items := tt.AccessAll()
	sectionY := float32(-1)
	for _, a := range items {
		if a.Name == "变量列表" && a.Bounds.Y > sectionY {
			sectionY = a.Bounds.Y
		}
	}
	if sectionY < 0 {
		t.Fatalf("variables section title not found")
	}
	header := map[string]float32{}
	for _, a := range items {
		if a.Bounds.Y <= sectionY || a.Role != myui.RoleText || !columns[a.Name] {
			continue
		}
		header[a.Name] = a.Bounds.X
	}
	for name := range columns {
		if _, ok := header[name]; !ok {
			t.Fatalf("header column %s not found", name)
		}
	}
	for _, a := range items {
		if a.Bounds.Y <= sectionY || a.Role == myui.RoleText || !columns[a.Name] {
			continue
		}
		if d := a.Bounds.X - header[a.Name]; d < -0.5 || d > 0.5 {
			t.Errorf("column %s: cell x=%.1f off header x=%.1f (role %v)", a.Name, a.Bounds.X, header[a.Name], a.Role)
		}
	}
}

// clickField focuses the idx-th (default first) text field labeled name:
// clicking by label alone would hit the grid header text of the same name
// first.
func clickField(t *testing.T, tt *myui.Tester, name string, idx ...int) {
	t.Helper()
	want := 0
	if len(idx) > 0 {
		want = idx[0]
	}
	n := 0
	for _, a := range tt.AccessAll() {
		if a.Role == myui.RoleTextField && a.Name == name {
			if n == want {
				tt.ClickAt(a.Bounds.X+a.Bounds.W/2, a.Bounds.Y+a.Bounds.H/2)
				return
			}
			n++
		}
	}
	t.Fatalf("text field %s #%d not found", name, want)
}

// TestVariablesIntervalTyped types the read interval by hand and expects the
// configured milliseconds to follow.
func TestVariablesIntervalTyped(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	newVarTab(t, tt)
	if err := tt.Click("添加连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("PLC IP"); err != nil {
		t.Fatal(err)
	}
	tt.Type("192.168.0.10")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	pump(t, tt, sched, "connection saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil && len(f.savedVars.Tabs[0].Connections) == 1
	})
	if err := tt.Click("添加变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	clickField(t, tt, "周期(秒)")
	tt.Type("2.5")
	tt.Frame()
	pump(t, tt, sched, "interval saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil &&
			len(f.savedVars.Tabs[0].Connections) == 1 &&
			len(f.savedVars.Tabs[0].Connections[0].Variables) == 1 &&
			f.savedVars.Tabs[0].Connections[0].Variables[0].IntervalMS == 2500
	})
}

// seedNameFixture builds two tabs with named connections (conn-1 S7 with one
// bool variable, conn-2 OPC UA) for the name/uniqueness and toggle tests.
func seedNameFixture() *config.Variables {
	return &config.Variables{
		Version: config.VariablesVersion,
		Tabs: []config.VarTab{
			{ID: "vtab-1", Name: "tab_1", Connections: []config.VarConnection{{
				ID: "vconn-1", Name: "conn-1", Protocol: config.VarProtocolS7,
				S7: config.VarS7Params{IP: "192.168.0.55", PLCType: config.VarPLC1200, Rack: 0, Slot: 0},
				Variables: []config.VarDef{
					{ID: "var-1", Name: "var-1", Address: "DB1.DBX0.0", Type: config.VarTypeBool, IntervalMS: 500},
				},
			}}},
			{ID: "vtab-2", Name: "tab_2", Connections: []config.VarConnection{{
				ID: "vconn-2", Name: "conn-2", Protocol: config.VarProtocolOPCUA,
				OPCUA: config.VarOPCUAParams{Endpoint: "opc.tcp://127.0.0.1:48440", Auth: config.VarAuthAnonymous},
			}}},
		},
	}
}

func connectedStatus(connID string) []plc.Status {
	return []plc.Status{{ID: connID, State: plc.StateConnected}}
}

// TestVariablesPLCTypePresets drives the PLC type selector: presets fill
// rack/slot, custom reveals the manual inputs.
func TestVariablesPLCTypePresets(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	newVarTab(t, tt)
	if err := tt.Click("添加连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("PLC IP"); err != nil {
		t.Fatal(err)
	}
	tt.Type("192.168.0.10")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	pump(t, tt, sched, "connection saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil && len(f.savedVars.Tabs[0].Connections) == 1
	})

	// The default preset is S7-1200 (rack 0, slot 0) without manual inputs.
	if tt.HasText("机架号") {
		t.Errorf("rack input should be hidden for a preset type: %v", tt.Texts())
	}
	// Switching to S7-300 fills rack 0, slot 2.
	if err := tt.Click("S7-300"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	pump(t, tt, sched, "preset saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil &&
			f.savedVars.Tabs[0].Connections[0].S7.Rack == 0 &&
			f.savedVars.Tabs[0].Connections[0].S7.Slot == 2 &&
			f.savedVars.Tabs[0].Connections[0].S7.PLCType == config.VarPLC300
	})
	// Custom reveals the manual rack/slot inputs.
	if err := tt.Click("自定义"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("机架号") || !tt.HasText("槽位号") {
		t.Errorf("rack/slot inputs are missing for custom: %v", tt.Texts())
	}
}

// TestVariablesConnNameDefaultAndDuplicate checks the conn-N default names and
// the inline duplicate rejection.
func TestVariablesConnNameDefaultAndDuplicate(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	newVarTab(t, tt)
	// Two connections on one tab: names default to conn-1 and conn-2.
	for i := 0; i < 2; i++ {
		if err := tt.Click("添加连接"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click("PLC IP"); err != nil {
			t.Fatal(err)
		}
		tt.Type("192.168.0.1" + string(rune('0'+i)))
		tt.Frame()
		if err := tt.Click("保存"); err != nil {
			t.Fatal(err)
		}
		pump(t, tt, sched, "connection saved", func() bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.savedVars != nil && len(f.savedVars.Tabs[0].Connections) == i+1
		})
	}
	if !tt.HasText("conn-1") || !tt.HasText("conn-2") {
		t.Errorf("default connection names are missing: %v", tt.Texts())
	}

	// Renaming conn-1 to a case-different copy of conn-2 is rejected inline
	// and never saved.
	clickField(t, tt, "名称", 0)
	for range len("conn-1") {
		tt.Key(0, myui.KeyBackspace)
	}
	tt.Type("CONN-2")
	tt.Frame()
	if !tt.HasText("已存在") {
		t.Errorf("duplicate name error is missing: %v", tt.Texts())
	}
	f.mu.Lock()
	name := f.savedVars.Tabs[0].Connections[0].Name
	f.mu.Unlock()
	if name != "conn-1" {
		t.Errorf("duplicate name was saved: %q", name)
	}
}

// TestVariablesVarNameDefault checks that new variables default to var-N.
func TestVariablesVarNameDefault(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	newVarTab(t, tt)
	if err := tt.Click("添加连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("PLC IP"); err != nil {
		t.Fatal(err)
	}
	tt.Type("192.168.0.10")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	pump(t, tt, sched, "connection saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil && len(f.savedVars.Tabs[0].Connections) == 1
	})
	for i := 0; i < 2; i++ {
		if err := tt.Click("添加变量"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	pump(t, tt, sched, "variables saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil &&
			len(f.savedVars.Tabs[0].Connections[0].Variables) == 2 &&
			f.savedVars.Tabs[0].Connections[0].Variables[0].Name == "var-1" &&
			f.savedVars.Tabs[0].Connections[0].Variables[1].Name == "var-2"
	})
}

// TestVariablesTabRenameEmpty keeps the editor open with an error when the
// name is cleared.
func TestVariablesTabRenameEmpty(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	newVarTab(t, tt)
	if err := tt.Click("tab_1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("tab_1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for range len("tab_1") {
		tt.Key(0, myui.KeyBackspace)
	}
	tt.Key(0, myui.KeyEnter)
	tt.Frame()
	if !tt.HasText("不能为空") {
		t.Errorf("empty-name error is missing: %v", tt.Texts())
	}
	if !tt.HasText("✓") {
		t.Errorf("rename editor should stay open: %v", tt.Texts())
	}
}

// TestVariablesAutoReadToggle drives the read button as the auto-poll toggle
// for variables with an interval.
func TestVariablesAutoReadToggle(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	f.savedVars = seedNameFixture()
	f.plcStatuses = connectedStatus("vconn-1")
	_, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("启用中") {
		t.Fatalf("auto-read toggle is missing: %v", tt.Texts())
	}
	if err := tt.Click("启用中"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	pump(t, tt, nil, "paused", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.pausedPLC["var-1"] == true
	})
	// The manager reports the paused state; the button flips and resumes.
	// Advance the clock so the 500 ms status poll fires (the tester's clock
	// is frozen between frames).
	f.mu.Lock()
	f.plcStatuses[0].Paused = map[string]bool{"var-1": true}
	f.mu.Unlock()
	tt.Advance(variablesPollInterval)
	tt.Frame()
	if !tt.HasText("已暂停") {
		t.Errorf("paused state is not shown: %v", tt.Texts())
	}
	if err := tt.Click("已暂停"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	pump(t, tt, nil, "resumed", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.pausedPLC["var-1"] == false
	})
}

// TestVariablesWriteValidation checks the live write-format validation and
// that only valid values reach the write call.
func TestVariablesWriteValidation(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	f.savedVars = seedNameFixture()
	f.plcStatuses = connectedStatus("vconn-1")
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// "abc" is not a bool: the field marks invalid and 写入 stays disabled.
	clickField(t, tt, "写入值", 0)
	tt.Type("abc")
	tt.Frame()
	if err := tt.Click("写入"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	f.mu.Lock()
	writes := len(f.writtenPLC)
	f.mu.Unlock()
	if writes != 0 {
		t.Errorf("invalid value was written: %v", f.writtenPLC)
	}

	// A valid bool reaches the write call.
	clickField(t, tt, "写入值", 0)
	for range len("abc") {
		tt.Key(0, myui.KeyBackspace)
	}
	tt.Type("TRUE")
	tt.Frame()
	if err := tt.Click("写入"); err != nil {
		t.Fatal(err)
	}
	pump(t, tt, sched, "value written", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.writtenPLC["var-1"] == "TRUE"
	})
}

// TestVariablesLockOnlyWhenConnected verifies the lock/hint and the
// connect/disconnect button follow the actual connection state: connecting
// and error keep the parameters editable (and the connect button visible
// with the error), only connected locks and shows 断开 PLC.
func TestVariablesLockOnlyWhenConnected(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	f.savedVars = seedNameFixture()
	f.plcStatuses = []plc.Status{{ID: "vconn-1", State: plc.StateConnecting}}
	_, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// Connecting: no lock hint, connect button offered.
	checkLockStates(t, tt, false, false)

	// Error: still editable, the error shows on the card, button = connect.
	f.mu.Lock()
	f.plcStatuses[0].State = plc.StateError
	f.plcStatuses[0].Err = "read tcp: connection reset by peer"
	f.mu.Unlock()
	tt.Advance(variablesPollInterval)
	tt.Frame()
	checkLockStates(t, tt, false, false)
	if !tt.HasText("connection reset by peer") {
		t.Errorf("connection error is missing: %v", tt.Texts())
	}

	// Connected: parameters locked and the button flips to disconnect.
	f.mu.Lock()
	f.plcStatuses[0].State = plc.StateConnected
	f.plcStatuses[0].Err = ""
	f.mu.Unlock()
	tt.Advance(variablesPollInterval)
	tt.Frame()
	checkLockStates(t, tt, true, true)
}

// checkLockStates asserts the lock hint and the connect/disconnect button.
func checkLockStates(t *testing.T, tt *myui.Tester, wantHint, wantDisconnect bool) {
	t.Helper()
	if got := tt.HasText("已连接时参数不可修改"); got != wantHint {
		t.Errorf("lock hint = %v, want %v: %v", got, wantHint, tt.Texts())
	}
	if got := tt.HasText("断开 PLC"); got != wantDisconnect {
		t.Errorf("disconnect button = %v, want %v", got, wantDisconnect)
	}
	if wantDisconnect {
		if tt.HasText("连接 PLC") {
			t.Errorf("connect button still shown while connected: %v", tt.Texts())
		}
	} else if !tt.HasText("连接 PLC") {
		t.Errorf("connect button is missing: %v", tt.Texts())
	}
}

// TestVariablesRowStatus checks the row-end status of the last read/write:
// error then success, nothing before the first operation.
func TestVariablesRowStatus(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	f.savedVars = seedNameFixture()
	f.plcStatuses = []plc.Status{{
		ID: "vconn-1", State: plc.StateConnected,
		Vars: map[string]plc.VarValue{"var-1": {Err: "connection lost", At: time.Now()}},
	}}
	_, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("失败") {
		t.Errorf("error status is missing: %v", tt.Texts())
	}

	// A successful read flips the status to 成功 and shows the value.
	f.mu.Lock()
	f.plcStatuses[0].Vars["var-1"] = plc.VarValue{Value: true, At: time.Now()}
	f.mu.Unlock()
	tt.Advance(variablesPollInterval)
	tt.Frame()
	if !tt.HasText("成功") || !tt.HasText("TRUE") {
		t.Errorf("success status is missing: %v", tt.Texts())
	}
	if tt.HasText("失败") {
		t.Errorf("stale error status is still shown: %v", tt.Texts())
	}

	// Before any operation no status text is shown.
	f.mu.Lock()
	f.plcStatuses[0].Vars = nil
	f.mu.Unlock()
	tt.Advance(variablesPollInterval)
	tt.Frame()
	if tt.HasText("失败") || tt.HasText("成功") {
		t.Errorf("status text shown before any operation: %v", tt.Texts())
	}
}

// clickPopUp clicks the dropdown (Select) whose shown value is value.
func clickPopUp(t *testing.T, tt *myui.Tester, value string) {
	t.Helper()
	for _, a := range tt.AccessAll() {
		if a.Role == myui.RolePopUpButton && a.Value == value {
			tt.ClickAt(a.Bounds.X+a.Bounds.W/2, a.Bounds.Y+a.Bounds.H/2)
			return
		}
	}
	t.Fatalf("dropdown showing %q not found", value)
}

// TestVariablesOPCUAEndpointScheme checks the OPC UA endpoint is edited as a
// scheme dropdown plus a host input and stored as one endpoint URL.
func TestVariablesOPCUAEndpointScheme(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	newVarTab(t, tt)
	if err := tt.Click("添加连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("OPC UA"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// The scheme defaults to opc.tcp://; choose http:// from the dropdown.
	clickPopUp(t, tt, "opc.tcp://")
	tt.Frame()
	if err := tt.Click("http://"); err != nil {
		t.Fatalf("choose http scheme: %v", err)
	}
	tt.Frame()
	clickField(t, tt, "地址")
	tt.Type("192.168.0.20:4840")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	pump(t, tt, sched, "opcua connection saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil && len(f.savedVars.Tabs[0].Connections) == 1
	})
	f.mu.Lock()
	conn := f.savedVars.Tabs[0].Connections[0]
	endpoint := conn.OPCUA.Endpoint
	f.mu.Unlock()
	if endpoint != "http://192.168.0.20:4840" {
		t.Errorf("saved endpoint = %q, want %q", endpoint, "http://192.168.0.20:4840")
	}

	// The card shows the stored endpoint split again: scheme + host.
	found := false
	for _, a := range tt.AccessAll() {
		if a.Role == myui.RoleTextField && a.Name == "地址" && a.Value == "192.168.0.20:4840" {
			found = true
		}
	}
	if !found {
		t.Errorf("endpoint host field is missing after save: %v", tt.Texts())
	}
	if !tt.HasText("http://") {
		t.Errorf("endpoint scheme is missing after save: %v", tt.Texts())
	}
}

// textBounds returns the bounds of the first text with exactly this content.
func textBounds(tt *myui.Tester, text string) (myui.Rect, bool) {
	for _, a := range tt.AccessAll() {
		if a.Role == myui.RoleText && a.Name == text {
			return a.Bounds, true
		}
	}
	return myui.Rect{}, false
}

// TestVariablesConnErrorLine verifies a connection error shows on its own line
// below the header (with the 错误 label) instead of before the connection name.
func TestVariablesConnErrorLine(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	f.savedVars = seedNameFixture()
	f.plcStatuses = []plc.Status{{
		ID: "vconn-1", State: plc.StateError, Err: "read tcp: connection reset by peer",
	}}
	_, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if !tt.HasText("connection reset by peer") {
		t.Fatalf("connection error is missing: %v", tt.Texts())
	}
	nameBox, ok := textBounds(tt, "conn-1")
	if !ok {
		t.Fatalf("connection name is missing: %v", tt.Texts())
	}
	errBox, ok := textBounds(tt, "错误:")
	if !ok {
		t.Fatalf("error label is missing: %v", tt.Texts())
	}
	if errBox.Y <= nameBox.Y {
		t.Errorf("error label y=%.1f is not below the connection name y=%.1f", errBox.Y, nameBox.Y)
	}
}

// clickTreeItem clicks the tree item whose accessible name contains name.
func clickTreeItem(t *testing.T, tt *myui.Tester, name string) {
	t.Helper()
	for _, a := range tt.AccessAll() {
		if a.Role == myui.RoleTreeItem && strings.Contains(a.Name, name) {
			tt.ClickAt(a.Bounds.X+a.Bounds.W/2, a.Bounds.Y+a.Bounds.H/2)
			return
		}
	}
	t.Fatalf("tree item %q not found: %v", name, tt.Texts())
}

// TestVariablesBrowseTree drives the OPC UA node browser end to end: the root
// level loads, a container expands on click (loading its children), a variable
// resolves its data type, and Select fills the variable's address and type.
func TestVariablesBrowseTree(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	f.savedVars = seedNameFixture()
	f.browseNodes = map[string][]plc.BrowseNode{
		"": {{NodeID: "ns=3;s=PLC", DisplayName: "PLC", NodeClass: plc.NodeClassObject}},
		"ns=3;s=PLC": {
			{NodeID: "ns=3;s=PLC.Motor1", DisplayName: "Motor1", NodeClass: plc.NodeClassVariable, Selectable: true},
		},
	}
	f.nodeTypes = map[string]string{"ns=3;s=PLC.Motor1": config.VarTypeReal}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("tab_2"); err != nil { // the OPC UA tab
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("添加变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("浏览…"); err != nil {
		t.Fatal(err)
	}

	// The root level (the Objects folder) loads asynchronously.
	pump(t, tt, sched, "browse root loaded", func() bool { return tt.HasText("PLC") })
	// Clicking the container expands and loads its children.
	clickTreeItem(t, tt, "PLC")
	pump(t, tt, sched, "children loaded", func() bool { return tt.HasText("Motor1") })
	// Selecting the variable resolves its type.
	clickTreeItem(t, tt, "Motor1")
	pump(t, tt, sched, "node type resolved", func() bool { return tt.HasText("real") })
	if err := tt.Click("选择"); err != nil {
		t.Fatal(err)
	}
	pump(t, tt, sched, "browse selection saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.savedVars == nil {
			return false
		}
		for _, tab := range f.savedVars.Tabs {
			for _, conn := range tab.Connections {
				for _, def := range conn.Variables {
					if def.Address == "ns=3;s=PLC.Motor1" && def.Type == config.VarTypeReal {
						return true
					}
				}
			}
		}
		return false
	})
}

// TestVariablesBrowseUDT verifies struct/UDT handling in the node browser:
// a UDT instance variable cannot be bound (clear struct hint) but expands to
// its member variables, whose scalars resolve and can be selected.
func TestVariablesBrowseUDT(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	f.savedVars = seedNameFixture()
	f.browseNodes = map[string][]plc.BrowseNode{
		"": {{NodeID: "ns=3;s=PLC", DisplayName: "PLC", NodeClass: plc.NodeClassObject}},
		"ns=3;s=PLC": {
			// A UDT instance: NodeClassVariable, as Siemens servers expose it.
			{NodeID: `ns=3;s="PLC"."Header"`, DisplayName: "Header", NodeClass: plc.NodeClassVariable, Selectable: true},
		},
		`ns=3;s="PLC"."Header"`: {
			{NodeID: `ns=3;s="PLC"."Header"."Count"`, DisplayName: "Count", NodeClass: plc.NodeClassVariable, Selectable: true},
		},
	}
	f.nodeTypes = map[string]string{`ns=3;s="PLC"."Header"."Count"`: config.VarTypeInt16}
	f.nodeRejects = map[string]string{`ns=3;s="PLC"."Header"`: plc.BrowseRejectStruct}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("tab_2"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("添加变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("浏览…"); err != nil {
		t.Fatal(err)
	}
	pump(t, tt, sched, "browse root loaded", func() bool { return tt.HasText("PLC") })

	// Clicking the UDT instance selects it (struct hint) and expands it.
	clickTreeItem(t, tt, "PLC")
	pump(t, tt, sched, "udt visible", func() bool { return tt.HasText("Header") })
	clickTreeItem(t, tt, "Header")
	pump(t, tt, sched, "struct hint shown", func() bool { return tt.HasText("结构体（UDT）") })
	pump(t, tt, sched, "members loaded", func() bool { return tt.HasText("Count") })

	// A member scalar resolves and can be selected into the variable.
	clickTreeItem(t, tt, "Count")
	pump(t, tt, sched, "member type resolved", func() bool { return tt.HasText("int16") })
	if err := tt.Click("选择"); err != nil {
		t.Fatal(err)
	}
	pump(t, tt, sched, "member selection saved", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.savedVars == nil {
			return false
		}
		for _, tab := range f.savedVars.Tabs {
			for _, conn := range tab.Connections {
				for _, def := range conn.Variables {
					if def.Address == `ns=3;s="PLC"."Header"."Count"` && def.Type == config.VarTypeInt16 {
						return true
					}
				}
			}
		}
		return false
	})
}

// TestVariablesDeleteVariableRow deletes a variable via its row X button.
// The deletion used to mutate conn.Variables while the row loop still walked
// the slice and crashed; now it applies after the frame finished building.
// Two variables are required: deleting the only one cannot trigger the crash.
func TestVariablesDeleteVariableRow(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	f.savedVars = seedVarTabs() // tab_1 / conn-1: Motor1 + Speed
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	fieldValues := func() []string {
		var out []string
		for _, a := range tt.AccessAll() {
			if a.Role == myui.RoleTextField {
				out = append(out, a.Value)
			}
		}
		return out
	}
	hasValue := func(vals []string, want string) bool {
		for _, v := range vals {
			if v == want {
				return true
			}
		}
		return false
	}
	vals := fieldValues()
	if !hasValue(vals, "Motor1") || !hasValue(vals, "Speed") {
		t.Fatalf("variable rows are missing: %v", vals)
	}

	// Delete the first variable (Motor1) via its X button.
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("row delete button: %v", err)
	}
	pump(t, tt, sched, "variable deleted", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedVars != nil &&
			len(f.savedVars.Tabs[0].Connections[0].Variables) == 1 &&
			f.savedVars.Tabs[0].Connections[0].Variables[0].Name == "Speed"
	})

	// The row is gone; the remaining variable stays.
	vals = fieldValues()
	if hasValue(vals, "Motor1") {
		t.Errorf("deleted variable row still shown: %v", vals)
	}
	if !hasValue(vals, "Speed") {
		t.Errorf("remaining variable row is missing: %v", vals)
	}
}
