package ui

import (
	"testing"
	"time"

	"tcp-log-collector/internal/plc"
)

// TestPageSwitchAnimatesAndSettles checks that a sidebar switch starts the
// page crossfade and that it ends: no page is left animating forever, which
// would keep the window repainting.
func TestPageSwitchAnimatesAndSettles(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
	}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "SQL page", func() bool { return tt.HasText("SQL 语句") })
	if !tt.FramePending() {
		t.Fatal("a page switch should animate")
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if tt.FramePending() {
		t.Fatal("the page transition should settle")
	}
}

// TestFieldsPickerTransitionSettles checks the pop-in on the fields picker:
// it starts when the panel opens and ends on its own.
func TestFieldsPickerTransitionSettles(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load log table columns", func() bool { return len(app.sql.columns) > 0 })
	// Let the page transition finish so the pending-frame check below is about
	// the panel alone.
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	if err := tt.Click("*"); err != nil {
		t.Fatalf("open fields picker: %v", err)
	}
	tt.Frame()
	if !app.sql.fieldsOpen {
		t.Fatal("the fields picker did not open")
	}
	if !tt.FramePending() {
		t.Fatal("the picker should pop in")
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if tt.FramePending() {
		t.Fatal("the picker transition should settle")
	}
}

// TestLogFollowAnimates checks the live tail: both log views glide with a
// native follow animation, and new rows stay visible at the end.
func TestLogFollowAnimates(t *testing.T) {
	at := time.Date(2026, 11, 8, 12, 0, 0, 0, time.Local)
	first := RawEntry{Seq: 1, Time: at, Source: "c1@127.0.0.1:5000", Data: []byte("hello")}
	second := RawEntry{Seq: 2, Time: at.Add(time.Millisecond), Source: "c2@127.0.0.1:5001", Data: []byte("world")}
	f := &fakeController{
		status:     Status{Running: true, DBFile: "logs.db", QueueCap: 10},
		rawEntries: []RawEntry{first, second},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("日志浏览"); err != nil {
		t.Fatalf("Click Log Viewer: %v", err)
	}
	pumpRaw(t, tt, sched, "raw rows", func() bool {
		return tt.HasText(rawHeader(first)) && tt.HasText(rawHeader(second))
	})
	if app.logs.list.FollowAnimation == nil || app.logs.table.FollowAnimation == nil {
		t.Fatal("both log views should follow with a glide")
	}

	third := RawEntry{Seq: 3, Time: at.Add(2 * time.Millisecond), Source: "c3@127.0.0.1:5002", Data: []byte("third")}
	f.mu.Lock()
	f.rawEntries = append(f.rawEntries, third)
	f.mu.Unlock()
	pumpRaw(t, tt, sched, "new row follows", func() bool { return tt.HasText(rawHeader(third)) })
	if !app.logs.list.FollowEnd {
		t.Error("a live log should keep following its end")
	}
}

// TestStatValueRollSettles checks a dashboard counter: a changed value rolls
// its digits and then rests.
func TestStatValueRollSettles(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, ReceivedTotal: 1000, QueueCap: 10000},
		files:  []DBFile{{Name: "logs.db"}},
	}
	_, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if !tt.HasText("1,000") {
		t.Fatalf("initial counter is not shown: %v", tt.Texts())
	}

	f.mu.Lock()
	f.status.ReceivedTotal = 2000
	f.mu.Unlock()
	// The dashboard reads the status every 500 ms.
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("2,000") {
		t.Fatalf("changed counter is not shown: %v", tt.Texts())
	}
	if !tt.FramePending() {
		t.Fatal("a changed counter should roll")
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if tt.FramePending() {
		t.Fatal("the counter roll should settle")
	}
}

// TestNoteVarValue pins the value-change rule behind the Variables highlight:
// the first value and a repeat do not flash, a changed one does.
func TestNoteVarValue(t *testing.T) {
	row := &varRowUI{}
	now := time.Date(2026, 11, 8, 12, 0, 0, 0, time.Local)

	if noteVarValue(row, "—", now) {
		t.Error("the first shown value should not flash")
	}
	if noteVarValue(row, "—", now.Add(time.Second)) {
		t.Error("an unchanged value should not flash")
	}
	if !noteVarValue(row, "12.5", now.Add(2*time.Second)) {
		t.Error("a changed value should flash")
	}
	if row.flashRun != 1 || !row.flashAt.Equal(now.Add(2*time.Second)) {
		t.Errorf("flash state = run %d at %v, want one run at the change time", row.flashRun, row.flashAt)
	}
	if row.lastValue != "12.5" {
		t.Errorf("last value = %q, want 12.5", row.lastValue)
	}
	// A second change replays the highlight from the new time.
	if !noteVarValue(row, "13", now.Add(3*time.Second)) {
		t.Error("a second changed value should flash again")
	}
	if row.flashRun != 2 {
		t.Errorf("flash runs = %d, want 2", row.flashRun)
	}
}

// TestVariablesValueChangeFlashes drives the Variables page through two polls:
// the first value is quiet, a changed value starts the highlight, and an
// identical poll does not restart it.
func TestVariablesValueChangeFlashes(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	f.savedVars = seedNameFixture()
	f.plcStatuses = []plc.Status{{
		ID: "vconn-1", State: plc.StateConnected,
		Vars: map[string]plc.VarValue{"var-1": {Value: true, At: time.Now()}},
	}}
	app, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("变量"); err != nil {
		t.Fatalf("Click Variables: %v", err)
	}
	tt.Frame()
	if !tt.HasText("TRUE") {
		t.Fatalf("the first value is not shown: %v", tt.Texts())
	}
	row := app.rowScratch("var-1")
	if row.flashRun != 0 {
		t.Errorf("the first value should not flash: run %d", row.flashRun)
	}

	f.mu.Lock()
	f.plcStatuses[0].Vars["var-1"] = plc.VarValue{Value: false, At: time.Now()}
	f.mu.Unlock()
	tt.Advance(variablesPollInterval)
	tt.Frame()
	if !tt.HasText("FALSE") {
		t.Fatalf("the changed value is not shown: %v", tt.Texts())
	}
	if row.flashRun != 1 {
		t.Errorf("a changed value should flash once: run %d", row.flashRun)
	}

	// The same value polled again is not a change.
	tt.Advance(variablesPollInterval)
	tt.Frame()
	if row.flashRun != 1 {
		t.Errorf("an unchanged poll restarted the flash: run %d", row.flashRun)
	}
}
