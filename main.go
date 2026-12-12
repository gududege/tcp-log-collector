// Command tcp-log-collector is the TCP log collector entry point.
// It starts the native mygo desktop UI by default (no WebView); -headless runs
// the collector without a UI for servers and debugging.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	"github.com/egoist/mygo"
	"github.com/oneo-me/onevra/source/shells/sidebar"

	"tcp-log-collector/internal/app"
	"tcp-log-collector/internal/protocols/protocol_a"
	"tcp-log-collector/internal/ui"
)

// version is the application version and the single source of truth.
// Change it here only; local builds and GoReleaser builds must both use this
// value. Build configuration must not override it via linker -X flags.
var version = "0.0.5"

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to start: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		listenAddr = flag.String("listen", app.DefaultListenAddr, "TCP listen address used when creating the default server connection")
		connID     = flag.String("conn-id", app.DefaultConnID, "connection ID; source falls back to it when the connection name is empty")
		noLock     = flag.Bool("no-lock", false, "skip the single-instance lock (debugging only)")
		console    = flag.Bool("console", true, "also write logs to the console")
		headless   = flag.Bool("headless", false, "run the collector without the UI")
	)
	flag.Parse()

	// MyGo's updater compares the published manifest with App.Version(), so
	// keep it on the same single source of truth as the UI and release tag.
	mygo.App.SetVersion(version)

	a, err := app.New(app.Options{
		ListenAddr: *listenAddr,
		ConnID:     *connID,
		NoLock:     *noLock,
		Console:    *console,
	})
	if err != nil {
		return err
	}

	a.Logger().Info("protocol loaded",
		"protocol", protocol_a.ProtocolName,
		"schema_version", protocol_a.SchemaVersion,
		"frame_timeout", protocol_a.DefaultFrameTimeout.String(),
		"max_frame_length", protocol_a.MaxFrameLength)

	if *headless {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return a.Run(ctx)
	}

	return runUI(a)
}

// runUI starts the native UI (Onevra sidebar shell and theme) and binds the
// background lifecycle to the window.
func runUI(a *app.App) error {
	// shuttingDown is set before the window may close: by the close handler
	// during a normal close, and by Restart before MyGo's Relaunch. Either
	// way the first close is allowed to destroy the window, and OnQuit runs
	// the graceful collector shutdown before the process (or the relaunch)
	// continues.
	var shuttingDown atomic.Bool
	uiApp := ui.New(ui.NewController(a), ui.Options{
		Logger:  a.Logger(),
		Version: version,
		Restart: func() {
			shuttingDown.Store(true)
			mygo.App.Relaunch()
		},
	})

	// Apply the startup appearance (including native chrome) before the window
	// exists; the Settings page can switch it again at runtime.
	ui.ApplyThemeSource(a.Config().UIAppearance)

	mygo.App.OnQuit(func() { uiApp.Stop() })

	mygo.App.WhenReady(func() {
		// Onevra shell: native window with a sidebar layout, themed on creation.
		// The theme callback layers appearance settings (built-in theme color,
		// font, size) over the Onevra palette and takes effect on the next frame
		// after a Settings change.
		// Create the window hidden and bind the update channel first, so
		// background results cannot mutate UI state before the first frame.
		// Localized built-in shell controls: Onevra localizes them from MyGo's
		// locale, so apply the app language before the window is created.
		uiApp.SyncLocale()
		shell := sidebar.NewShell(sidebar.ShellOptions{
			Title:        "TCP Log Collector",
			Width:        1280,
			Height:       800,
			MinWidth:     ui.MinWindowWidth,
			MinHeight:    640,
			StateKey:     "main",
			Hidden:       true,
			Theme:        uiApp.Theme,
			Left:         uiApp.SidebarRegion,
			Content:      uiApp.ContentRegion,
			ContentTitle: uiApp.HeaderRegion,
			LeftWidth:    220,
		})
		uiApp.AttachShell(shell)
		win := shell.Window()

		// Start networking and the writer; a startup failure does not exit the
		// UI but is shown at the top of the Dashboard instead.
		if err := a.Start(); err != nil {
			a.Logger().Error("collector failed to start", "error", err)
			uiApp.SetStartError(err)
		}

		win.OnClose(func(e *mygo.CloseEvent) {
			if shuttingDown.Load() {
				// A normal close started the shutdown already, or Restart
				// armed Relaunch: let the window close so the quit can finish.
				return
			}
			// Graceful shutdown drains the queue, commits the last batches, and
			// checkpoints (up to about 90s when writes fail). Running it on the
			// UI thread would freeze the window, so keep the window visible and
			// close it only after the background work finishes.
			shuttingDown.Store(true)
			e.PreventDefault()
			win.SetTitle(uiApp.ClosingTitle())
			go func() {
				uiApp.Stop()
				win.Close()
			}()
		})
		win.Show()
		// One silent startup check; a newer version in the configured channel
		// asks the user whether to install it.
		uiApp.AutoCheckForUpdates()
	})

	return mygo.App.Run()
}
