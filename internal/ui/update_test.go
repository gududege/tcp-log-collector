package ui

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

// fakeUpdater drives the About update flow without the MyGo updater.
type fakeUpdater struct {
	mu sync.Mutex

	enabled      bool
	info         *updateInfo
	checkErr     error
	checkChannel string

	installErr    error
	progressDone  int64
	progressTotal int64
	// blockInstall makes Install wait for release after reporting progress.
	blockInstall bool
	started      chan struct{}
	release      chan struct{}

	installed bool
}

func (f *fakeUpdater) Enabled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enabled
}

func (f *fakeUpdater) Check(ctx context.Context, channel string) (*updateInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checkChannel = channel
	return f.info, f.checkErr
}

func (f *fakeUpdater) Install(ctx context.Context, info *updateInfo, progress func(downloaded, total int64)) error {
	f.mu.Lock()
	err := f.installErr
	done, total := f.progressDone, f.progressTotal
	block, started, release := f.blockInstall, f.started, f.release
	f.mu.Unlock()

	if progress != nil {
		progress(done, total)
	}
	if block {
		close(started)
		<-release
	}
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.installed = true
	f.mu.Unlock()
	return nil
}

// openAbout navigates from the dashboard to Settings → About.
func openAbout(t *testing.T, app *App, tt *myui.Tester) {
	t.Helper()
	if err := tt.Click(app.t(Label_Page_Settings)); err != nil {
		t.Fatalf("click Settings: %v", err)
	}
	if err := tt.Click(app.t(Label_SettingsTab_About)); err != nil {
		t.Fatalf("click About tab: %v", err)
	}
	tt.Frame()
}

func TestSettingsAboutUpdateDisabled(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	upd := &fakeUpdater{enabled: false}
	app, tt, _ := newUIForTest(t, f, Options{Version: "1.0.0", Updater: upd})
	tt.Frame()
	openAbout(t, app, tt)

	if !tt.HasText(app.t(Msg_UpdateDisabled)) {
		t.Errorf("disabled update hint missing: %v", tt.Texts())
	}
	if _, ok := tt.Find(app.t(Label_Button_CheckUpdate)); ok {
		t.Error("Check for updates is shown when updates are disabled")
	}
}

func TestSettingsAboutUpdateUpToDate(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	upd := &fakeUpdater{enabled: true, info: &updateInfo{Version: "1.0.0"}}
	app, tt, sched := newUIForTest(t, f, Options{Version: "1.0.0", Updater: upd})
	tt.Frame()
	openAbout(t, app, tt)

	if err := tt.Click(app.t(Label_Button_CheckUpdate)); err != nil {
		t.Fatalf("click Check for updates: %v", err)
	}
	pump(t, tt, sched, "up to date", func() bool {
		return tt.HasText(app.t(Msg_UpdateUpToDate))
	})
	// The row shows the selected release's version even when it is not newer.
	if !tt.HasText("1.0.0") {
		t.Errorf("latest version missing: %v", tt.Texts())
	}
	if _, ok := tt.Find(app.t(Label_Button_InstallUpdate)); ok {
		t.Error("Download and install is shown when up to date")
	}

	upd.mu.Lock()
	channel := upd.checkChannel
	upd.mu.Unlock()
	if channel != "stable" {
		t.Errorf("check channel = %q, want stable", channel)
	}
}

func TestSettingsAboutUpdateChannel(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	upd := &fakeUpdater{enabled: true, info: &updateInfo{Version: "1.0.0"}}
	app, tt, sched := newUIForTest(t, f, Options{Version: "1.0.0", Updater: upd})
	tt.Frame()
	openAbout(t, app, tt)

	// Stable is the default.
	if err := tt.Click(app.t(Label_Button_CheckUpdate)); err != nil {
		t.Fatalf("click Check for updates: %v", err)
	}
	pump(t, tt, sched, "up to date", func() bool {
		return tt.HasText(app.t(Msg_UpdateUpToDate))
	})
	upd.mu.Lock()
	channel := upd.checkChannel
	upd.mu.Unlock()
	if channel != "stable" {
		t.Errorf("default check channel = %q, want stable", channel)
	}

	// Switching to beta persists and asks for a new check.
	if err := tt.Click(app.t(Label_UpdateChannel_Test)); err != nil {
		t.Fatalf("click Test: %v", err)
	}
	tt.Frame()
	f.mu.Lock()
	saved := f.savedUpdateChannel
	f.mu.Unlock()
	if saved != "test" {
		t.Errorf("saved channel = %q, want test", saved)
	}
	if !tt.HasText(app.t(Msg_UpdateChannelChanged)) {
		t.Errorf("channel change notice missing: %v", tt.Texts())
	}

	if err := tt.Click(app.t(Label_Button_CheckUpdate)); err != nil {
		t.Fatalf("click Check for updates: %v", err)
	}
	pump(t, tt, sched, "beta check", func() bool {
		upd.mu.Lock()
		defer upd.mu.Unlock()
		return upd.checkChannel == "test"
	})
}

func TestSettingsAboutUpdateChannelSaveFailure(t *testing.T) {
	f := &fakeController{
		status:           Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		updateChannelErr: errors.New("disk full"),
	}
	upd := &fakeUpdater{enabled: true}
	app, tt, _ := newUIForTest(t, f, Options{Version: "1.0.0", Updater: upd})
	tt.Frame()
	openAbout(t, app, tt)

	if err := tt.Click(app.t(Label_UpdateChannel_Test)); err != nil {
		t.Fatalf("click Test: %v", err)
	}
	tt.Frame()
	want := fmt.Sprintf(app.t(Msg_UpdateChannelFailed), "disk full")
	if !tt.HasText(want) {
		t.Errorf("channel error missing: %v", tt.Texts())
	}
	f.mu.Lock()
	saved := f.savedUpdateChannel
	f.mu.Unlock()
	if saved != "" {
		t.Errorf("saved channel = %q, want unchanged", saved)
	}
}

func TestAutoCheckPromptsForUpdate(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	upd := &fakeUpdater{enabled: true, info: &updateInfo{Version: "9.9.9", Newer: true}}
	app, tt, sched := newUIForTest(t, f, Options{Version: "1.0.0", Updater: upd})
	tt.Frame()

	app.AutoCheckForUpdates()
	prompt := fmt.Sprintf(app.t(Msg_UpdatePrompt), "9.9.9")
	pump(t, tt, sched, "update prompt", func() bool { return tt.HasText(prompt) })

	// The prompt's last button is the default: Enter installs.
	tt.Key(0, myui.KeyEnter)
	installed := fmt.Sprintf(app.t(Msg_UpdateInstalled), "9.9.9")
	pump(t, tt, sched, "installed from prompt", func() bool { return tt.HasText(installed) })

	if app.page != PageSettings {
		t.Errorf("page = %v, want Settings", app.page)
	}
	upd.mu.Lock()
	got := upd.installed
	upd.mu.Unlock()
	if !got {
		t.Error("prompt did not start the install")
	}
}

func TestAutoCheckSilentOnFailure(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	upd := &fakeUpdater{enabled: true, checkErr: errors.New("offline")}
	app, tt, sched := newUIForTest(t, f, Options{Version: "1.0.0", Updater: upd})
	tt.Frame()

	app.AutoCheckForUpdates()
	pump(t, tt, sched, "auto check finished", func() bool { return !app.upd.checking })

	if app.upd.err != "" {
		t.Errorf("startup failure left an error visible: %q", app.upd.err)
	}
	if _, ok := tt.Find(app.t(Label_Button_Later)); ok {
		t.Error("startup failure showed the update prompt")
	}
}

func TestAutoCheckUpToDateShowsNoPrompt(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	upd := &fakeUpdater{enabled: true, info: &updateInfo{Version: "1.0.0"}}
	app, tt, sched := newUIForTest(t, f, Options{Version: "1.0.0", Updater: upd})
	tt.Frame()

	app.AutoCheckForUpdates()
	pump(t, tt, sched, "auto check finished", func() bool { return !app.upd.checking })

	if app.upd.latest != "1.0.0" || !app.upd.upToDate {
		t.Errorf("auto check state = latest %q, upToDate %v", app.upd.latest, app.upd.upToDate)
	}
	if app.upd.promptOpen {
		t.Error("up-to-date startup check opened the prompt")
	}
}

func TestSettingsAboutUpdateCheckFailure(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	upd := &fakeUpdater{enabled: true, checkErr: errors.New("network down")}
	app, tt, sched := newUIForTest(t, f, Options{Version: "1.0.0", Updater: upd})
	tt.Frame()
	openAbout(t, app, tt)

	if err := tt.Click(app.t(Label_Button_CheckUpdate)); err != nil {
		t.Fatalf("click Check for updates: %v", err)
	}
	want := fmt.Sprintf(app.t(Msg_UpdateCheckFailed), "network down")
	pump(t, tt, sched, "check failure", func() bool { return tt.HasText(want) })
}

func TestSettingsAboutUpdateInstallAndRestart(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	upd := &fakeUpdater{
		enabled:       true,
		info:          &updateInfo{Version: "9.9.9", Newer: true},
		progressDone:  1 << 20,
		progressTotal: 2 << 20,
		blockInstall:  true,
		started:       make(chan struct{}),
		release:       make(chan struct{}),
	}
	restarted := false
	app, tt, sched := newUIForTest(t, f, Options{
		Version: "1.0.0", Updater: upd,
		Restart: func() { restarted = true },
	})
	tt.Frame()
	openAbout(t, app, tt)

	if err := tt.Click(app.t(Label_Button_CheckUpdate)); err != nil {
		t.Fatalf("click Check for updates: %v", err)
	}
	available := fmt.Sprintf(app.t(Msg_UpdateAvailable), "9.9.9")
	pump(t, tt, sched, "update available", func() bool { return tt.HasText(available) })

	if err := tt.Click(app.t(Label_Button_InstallUpdate)); err != nil {
		t.Fatalf("click Download and install: %v", err)
	}
	tt.Frame()
	// The confirmation dialog's last button is the default: Enter confirms it.
	tt.Key(0, myui.KeyEnter)

	select {
	case <-upd.started:
	case <-time.After(5 * time.Second):
		t.Fatal("install did not start")
	}
	progress := fmt.Sprintf(app.t(Fmt_UpdateProgress), "1.0 MB", "2.0 MB", 50.0)
	pump(t, tt, sched, "install progress", func() bool {
		return tt.HasText(progress)
	})

	close(upd.release)
	installed := fmt.Sprintf(app.t(Msg_UpdateInstalled), "9.9.9")
	pump(t, tt, sched, "installed", func() bool { return tt.HasText(installed) })

	upd.mu.Lock()
	if !upd.installed {
		t.Error("fake updater did not install")
	}
	upd.mu.Unlock()

	if err := tt.Click(app.t(Label_Button_RestartNow)); err != nil {
		t.Fatalf("click Restart now: %v", err)
	}
	tt.Frame()
	if !restarted {
		t.Error("Restart now did not call the restart hook")
	}
}

func TestSettingsAboutUpdateInstallFailure(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	upd := &fakeUpdater{
		enabled:    true,
		info:       &updateInfo{Version: "9.9.9", Newer: true},
		installErr: errors.New("disk full"),
	}
	app, tt, sched := newUIForTest(t, f, Options{Version: "1.0.0", Updater: upd})
	tt.Frame()
	openAbout(t, app, tt)

	if err := tt.Click(app.t(Label_Button_CheckUpdate)); err != nil {
		t.Fatalf("click Check for updates: %v", err)
	}
	available := fmt.Sprintf(app.t(Msg_UpdateAvailable), "9.9.9")
	pump(t, tt, sched, "update available", func() bool { return tt.HasText(available) })

	if err := tt.Click(app.t(Label_Button_InstallUpdate)); err != nil {
		t.Fatalf("click Download and install: %v", err)
	}
	tt.Frame()
	tt.Key(0, myui.KeyEnter)

	want := fmt.Sprintf(app.t(Msg_UpdateInstallFailed), "disk full")
	pump(t, tt, sched, "install failure", func() bool { return tt.HasText(want) })

	upd.mu.Lock()
	defer upd.mu.Unlock()
	if upd.installed {
		t.Error("fake updater installed after an error")
	}
}
