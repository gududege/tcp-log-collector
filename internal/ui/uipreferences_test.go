package ui

import (
	"errors"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"tcp-log-collector/internal/rawlog"
)

func TestUIPreferencesHotApplyAndFailureRollback(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	app, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("Click Settings: %v", err)
	}
	if err := tt.Click("外观"); err != nil {
		t.Fatalf("Click Appearance: %v", err)
	}

	app.changeDensity(0)
	app.changeStatusBarMode(1)
	next := app.currentUIPreferences()
	next.ZebraRows = false
	next.TableView = true
	next.TabularNumbers = false
	app.applyUIPreferences(next)
	tt.Frame()
	if got := app.currentUIPreferences(); got != next {
		t.Fatalf("UI preferences were not applied live: got=%+v want=%+v", got, next)
	}
	f.mu.Lock()
	saved := f.settings.UI
	f.mu.Unlock()
	if saved != next {
		t.Fatalf("UI preferences were not fully persisted: got=%+v want=%+v", saved, next)
	}

	before := app.currentUIPreferences()
	f.mu.Lock()
	f.prefsErr = errors.New("disk full")
	f.mu.Unlock()
	app.changeDensity(2)
	tt.Frame()
	if got := app.currentUIPreferences(); got != before {
		t.Fatalf("a failed disk write changed the current appearance: got=%+v want=%+v", got, before)
	}
	if app.set.ui != before || app.set.err == "" {
		t.Fatalf("failed disk write did not roll back the edit state or is missing the error: ui=%+v err=%q", app.set.ui, app.set.err)
	}
}

func TestRawLogWidthRecomputedAfterFontSizeChange(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		rawEntries: []RawEntry{{
			Seq: 1, Time: time.Now(), Source: "server-1@127.0.0.1:5000",
			Kind: rawlog.KindData, Data: []byte("0123456789"),
		}},
	}
	app, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("日志浏览"); err != nil {
		t.Fatalf("Click Log Viewer: %v", err)
	}
	tt.Frame()
	oldKey := app.logs.widthKey
	oldWidth := app.logs.visibleMaxWidth
	if oldWidth <= 0 {
		t.Fatal("initial log row width was not computed")
	}

	next := app.currentUIPreferences()
	next.FontSize = oldKey.FontSize + 6
	app.changeUIPreferences(next)
	tt.Frame()
	newKey := app.logs.widthKey
	if newKey.FontSize != next.FontSize || newKey == oldKey {
		t.Fatalf("font size is not part of the row width key: old=%+v new=%+v", oldKey, newKey)
	}
	if app.logs.visibleMaxWidth <= oldWidth {
		t.Fatalf("row width was not recomputed after increasing the font size: old=%v new=%v", oldWidth, app.logs.visibleMaxWidth)
	}
}

func TestConnectionDeleteRequiresConfirmation(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		conns: []Connection{{
			ID: "server-1", Name: "server-1", Type: "server", Protocol: "Protocol_CSV_ASCII",
			Status: "stopped", LocalIP: "127.0.0.1", LocalPort: 19000,
			ReconnectInitialMS: 1000, ReconnectMaxMS: 30000,
		}},
	}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatalf("Click Connections: %v", err)
	}
	if err := tt.Click("server-1"); err != nil {
		t.Fatalf("Select connection: %v", err)
	}
	if err := tt.Click("删除连接"); err != nil {
		t.Fatalf("Open delete confirmation: %v", err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(myui.RoleAlertDialog, "删除连接"); !ok {
		t.Fatal("no confirmation dialog was shown before deleting")
	}
	tt.Key(0, myui.KeyEscape)
	tt.Frame()
	f.mu.Lock()
	deleted := f.deletedID
	f.mu.Unlock()
	if deleted != "" {
		t.Fatalf("Escape should not delete the connection, but it deleted %q", deleted)
	}

	if err := tt.Click("删除连接"); err != nil {
		t.Fatalf("Reopen delete confirmation: %v", err)
	}
	tt.Frame()
	tt.Key(0, myui.KeyEnter) // The confirm button has focus by default.
	pump(t, tt, sched, "confirm connection deletion", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.deletedID == "server-1"
	})
	tt.Frame()
	if !tt.HasText("连接已删除") {
		t.Fatalf("delete success toast was not shown in the empty edit state: %v", tt.Texts())
	}
}

func TestStatusBarDatabaseTextKeepsVisibleWidth(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", DBSizeMB: 1, QueueCap: 1}}
	app, tt, _ := newUIForTest(t, f)
	tt.Frame()
	for _, mode := range []string{"standard", "compact"} {
		next := app.currentUIPreferences()
		next.StatusBarMode = mode
		if err := app.changeUIPreferences(next); err != nil {
			t.Fatalf("change status bar mode: %v", err)
		}
		tt.Frame()
		info, ok := tt.AccessByRole(myui.RoleText, "当前库 logs.db（1.0 MB）")
		if !ok || info.Bounds.W <= 0 {
			t.Fatalf("%s status bar database text was compressed out of view: %+v ok=%v", mode, info, ok)
		}
	}
}

func TestDashboardSectionHeadingAccessibility(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, _ := newUIForTest(t, f)
	tt.Frame()
	heading, ok := tt.AccessByRole(myui.RoleHeading, "数据库")
	if !ok || heading.Level != 2 {
		t.Fatalf("section heading accessibility is wrong: %+v ok=%v", heading, ok)
	}
}
