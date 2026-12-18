package ui

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"

	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/updatefeed"
)

// updateInfo is the UI-facing snapshot of the latest release and, when it is
// newer, the MyGo update that Install needs.
type updateInfo struct {
	Version string
	Newer   bool

	raw *mygo.Update
}

// Updater is the update surface the About page uses. It hides the MyGo
// updater singleton so windowless tests can drive every state.
type Updater interface {
	// Enabled reports whether this build can replace itself: a production
	// build with an update feed and public key, in a writable program folder.
	Enabled() bool
	// Check selects the newest release in channel, then asks MyGo to compare
	// its signed manifest with the running version. Newer is false when the
	// app is up to date; Version is still the selected release's version.
	Check(ctx context.Context, channel string) (*updateInfo, error)
	// Install downloads the update, verifies its signature, and replaces the
	// app's files. The running process keeps running until the app restarts.
	Install(ctx context.Context, info *updateInfo, progress func(downloaded, total int64)) error
}

// mygoUpdater is the production Updater: it chooses the release from the
// channel, then MyGo verifies and installs its signed manifest.
type mygoUpdater struct {
	feed updatefeed.Feed
}

func newMygoUpdater() mygoUpdater {
	client := updatefeed.NewClient()
	return mygoUpdater{feed: updatefeed.Feed{
		Client: client,
		Repo:   "gududege/tcp-log-collector",
	}}
}

func (u mygoUpdater) Enabled() bool { return mygo.Updater.Enabled() }

func (u mygoUpdater) Check(ctx context.Context, channel string) (*updateInfo, error) {
	release, err := u.feed.Latest(ctx, updatefeed.Channel(channel))
	if err != nil {
		return nil, err
	}
	// Point MyGo's updater at the selected release's signed manifest. The
	// source is remembered by the Update it returns, so Install downloads from
	// the same release even if another check runs later.
	mygo.Updater.SetSource(release.Source(u.feed.Client))
	up, err := mygo.Updater.Check(ctx)
	if err != nil {
		return nil, err
	}
	return &updateInfo{Version: release.Version, Newer: up != nil, raw: up}, nil
}

func (u mygoUpdater) Install(ctx context.Context, info *updateInfo, progress func(downloaded, total int64)) error {
	if info == nil || info.raw == nil {
		return errors.New("no update to install")
	}
	return info.raw.Install(ctx, progress)
}

// updateState is the About page's update state. Only the UI thread writes it,
// except for the progress counters, which the install goroutine updates.
type updateState struct {
	// enabled is probed once: Enabled writes a probe file next to the
	// executable, so it must not run on every frame.
	enabledChecked bool
	enabled        bool

	checking bool
	upToDate bool
	// latest is the newest version in the selected channel, shown even when
	// the app is up to date; empty before the first check.
	latest string
	// available is the newer version, or nil when up to date or not checked.
	available *updateInfo
	// autoChecked records the one startup check.
	autoChecked bool
	// promptOpen shows the startup check's question on any page.
	promptOpen bool

	// channelIdx is the segmented selection (stable or beta); channelLoaded
	// seeds it from the configuration on the first frame.
	channelIdx    int
	channelLoaded bool
	// notice reports a channel change until the next check.
	notice string

	installing bool
	installed  bool
	// installConfirm opens the confirmation dialog before Install.
	installConfirm bool

	// done and total are the install progress in bytes.
	done  atomic.Int64
	total atomic.Int64

	err string
}

// updateCheckTimeout bounds one manifest fetch; downloads are not bounded
// because a slow archive is still a valid one.
const updateCheckTimeout = 2 * time.Minute

// settingsUpdateView builds the Update section of Settings → About.
func (a *App) settingsUpdateView(c *myui.Context) {
	if a.updater == nil {
		a.updater = newMygoUpdater()
	}
	s := &a.upd
	t := c.Theme()
	if !s.enabledChecked {
		s.enabledChecked = true
		s.enabled = a.updater.Enabled()
	}
	if !s.channelLoaded {
		s.channelLoaded = true
		s.channelIdx = updateChannelIndex(a.ctrl.Settings().UpdateChannel)
	}

	card(c, func() {
		sectionHead(c, lucide.RefreshCw(), a.t(Label_Section_Update))
		optionForm(c, func() {
			optionField(c, a.t(Label_Field_UpdateChannel), func() myui.Element {
				return naturalRow(c, func() {
					seg := segmented(c, &s.channelIdx,
						a.t(Label_UpdateChannel_Stable),
						a.t(Label_UpdateChannel_Test),
					).Label(a.t(Label_Field_UpdateChannel))
					if seg.Changed() {
						a.changeUpdateChannel(s.channelIdx)
					}
				})
			})
			optionField(c, a.t(Label_About_LatestVersion), func() myui.Element {
				return naturalRow(c, func() {
					latest := "-"
					if s.latest != "" {
						latest = s.latest
					}
					myui.Text(c, latest)
				})
			})
			optionField(c, a.t(Label_About_UpdateStatus), func() myui.Element {
				return naturalRow(c, func() {
					status := myui.Text(c, a.updateStatusText()).Wrap()
					if s.err != "" {
						status.TextColor(t.Danger).Role(myui.RoleAlert)
					}
				})
			})
		})

		if s.notice != "" {
			noticeStrip(c, s.notice, false)
		}

		if !s.enabled {
			return
		}

		myui.Row(c).Gap(t.Space(1.5)).AlignItems(myui.Center).Children(func() {
			check := secondaryButton(c, a.t(Label_Button_CheckUpdate), lucide.RefreshCw())
			if s.checking || s.installing || s.installed {
				check.Disabled(true)
			}
			if check.Clicked() {
				a.checkUpdate()
			}

			if s.available != nil && !s.installed {
				install := accentButton(c, a.t(Label_Button_InstallUpdate), lucide.Download())
				if s.installing {
					install.Disabled(true)
				}
				if install.Clicked() {
					s.installConfirm = true
				}
				myui.Link(c, a.t(Label_Button_ReleaseNotes), updateReleaseURL(s.available.Version))
			}

			if s.installed {
				restart := accentButton(c, a.t(Label_Button_RestartNow), lucide.RotateCcw())
				if a.restart == nil {
					restart.Disabled(true)
				}
				if restart.Clicked() {
					a.restartApp()
				}
			}
		})

		if s.installing {
			done, total := s.done.Load(), s.total.Load()
			value := float64(-1)
			pct := float64(0)
			if total > 0 {
				value = float64(done) / float64(total)
				pct = float64(done) * 100 / float64(total)
			}
			myui.Progress(c, value).Label(a.t(Label_About_UpdateStatus))
			mutedText(c, fmt.Sprintf(a.t(Fmt_UpdateProgress),
				formatMB(float64(done)/(1024*1024)), formatMB(float64(total)/(1024*1024)), pct)).
				FontSize(t.FontSize - 2)
			// The progress counters change on the download goroutine; keep
			// building frames so the bar and the numbers follow them.
			c.After(100 * time.Millisecond)
		}

		mutedText(c, a.t(Hint_UpdateSigned)).FontSize(t.FontSize - 2).Wrap()
	})

	if s.installConfirm && s.available != nil {
		if myui.AlertDialog(c, &s.installConfirm,
			a.t(Label_Dialog_InstallUpdate),
			fmt.Sprintf(a.t(Msg_ConfirmInstallUpdate), s.available.Version),
			a.t(Label_Button_Cancel),
			a.t(Label_Button_InstallUpdate),
		) == 1 {
			a.installUpdate()
		}
	}
}

// updateStatusText returns the localized status line for the current state.
func (a *App) updateStatusText() string {
	s := &a.upd
	switch {
	case !s.enabled:
		return a.t(Msg_UpdateDisabled)
	case s.installing && s.available != nil:
		return fmt.Sprintf(a.t(Msg_UpdateInstalling), s.available.Version)
	case s.installed && s.available != nil:
		return fmt.Sprintf(a.t(Msg_UpdateInstalled), s.available.Version)
	case s.checking:
		return a.t(Msg_UpdateChecking)
	case s.err != "":
		return s.err
	case s.upToDate:
		return a.t(Msg_UpdateUpToDate)
	case s.available != nil:
		return fmt.Sprintf(a.t(Msg_UpdateAvailable), s.available.Version)
	default:
		return a.t(Msg_UpdateNotChecked)
	}
}

// updateChannels are the channel values in segmented order.
var updateChannels = []string{config.UpdateChannelStable, config.UpdateChannelTest}

// updateChannelIndex maps a config value to the segmented index.
func updateChannelIndex(value string) int {
	normalized := config.NormalizeUpdateChannel(value)
	for i, channel := range updateChannels {
		if channel == normalized {
			return i
		}
	}
	return 0
}

// updateChannelValue maps a segmented index to a config value.
func updateChannelValue(index int) string {
	if index < 0 || index >= len(updateChannels) {
		return config.DefaultUpdateChannel
	}
	return updateChannels[index]
}

// changeUpdateChannel persists the selected channel and drops the previous
// check result: the next check must use the new channel.
func (a *App) changeUpdateChannel(index int) {
	s := &a.upd
	if s.checking || s.installing || s.installed {
		// Roll the segmented control back; the channel cannot change mid-check.
		s.channelIdx = updateChannelIndex(a.ctrl.Settings().UpdateChannel)
		return
	}
	channel := updateChannelValue(index)
	if err := a.ctrl.SetUpdateChannel(channel); err != nil {
		s.err = fmt.Sprintf(a.t(Msg_UpdateChannelFailed), err)
		s.notice = ""
		s.channelIdx = updateChannelIndex(a.ctrl.Settings().UpdateChannel)
		return
	}
	s.channelIdx = updateChannelIndex(channel)
	s.latest = ""
	s.upToDate = false
	s.available = nil
	s.err = ""
	s.notice = a.t(Msg_UpdateChannelChanged)
}

// AutoCheckForUpdates runs the startup check once. A failure stays silent:
// the About page keeps its "not checked" state until the user checks
// manually. A newer version asks the user whether to install it.
func (a *App) AutoCheckForUpdates() {
	s := &a.upd
	if s.autoChecked {
		return
	}
	s.autoChecked = true
	if !s.enabledChecked {
		s.enabledChecked = true
		s.enabled = a.updater.Enabled()
	}
	if !s.enabled {
		return
	}
	if !s.channelLoaded {
		s.channelLoaded = true
		s.channelIdx = updateChannelIndex(a.ctrl.Settings().UpdateChannel)
	}
	a.startUpdateCheck(true)
}

// checkUpdate fetches the latest release and manifest off the UI thread.
func (a *App) checkUpdate() { a.startUpdateCheck(false) }

// startUpdateCheck runs one check; auto selects the silent startup behavior.
func (a *App) startUpdateCheck(auto bool) {
	s := &a.upd
	if !s.enabled || s.checking || s.installing || s.installed {
		return
	}
	channel := updateChannelValue(s.channelIdx)
	s.checking = true
	s.upToDate = false
	s.latest = ""
	s.available = nil
	s.notice = ""
	s.err = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), updateCheckTimeout)
		defer cancel()
		info, err := a.updater.Check(ctx, channel)
		a.runUI(func() {
			s := &a.upd
			s.checking = false
			if err != nil {
				if !auto {
					s.err = fmt.Sprintf(a.t(Msg_UpdateCheckFailed), err)
				}
				return
			}
			if info == nil {
				s.upToDate = true
				return
			}
			s.latest = info.Version
			if !info.Newer {
				s.upToDate = true
				return
			}
			s.available = info
			if auto {
				s.promptOpen = true
			}
		})
	}()
}

// updatePrompt asks whether to install the version the startup check found.
// It is rendered on every page, so the question is not tied to Settings.
func (a *App) updatePrompt(c *myui.Context) {
	s := &a.upd
	if !s.promptOpen || s.available == nil {
		return
	}
	if myui.AlertDialog(c, &s.promptOpen,
		a.t(Label_Dialog_UpdateAvailable),
		fmt.Sprintf(a.t(Msg_UpdatePrompt), s.available.Version),
		a.t(Label_Button_Later),
		a.t(Label_Button_InstallUpdate),
	) == 1 {
		a.acceptUpdatePrompt()
	}
}

// acceptUpdatePrompt opens Settings → About and starts the install.
func (a *App) acceptUpdatePrompt() {
	s := &a.upd
	s.promptOpen = false
	if s.available == nil {
		return
	}
	if a.page == PageSQLExplorer {
		a.flushSQLSessionSave()
	}
	a.page = PageSettings
	a.pageSel = pageIDs[PageSettings]
	a.set.tab = 4 // About is the last Settings tab.
	a.installUpdate()
}

// installUpdate downloads and installs the available version off the UI
// thread. The app keeps running; the restart button (or the next launch)
// switches to the new files.
func (a *App) installUpdate() {
	s := &a.upd
	info := s.available
	if info == nil || s.installing || s.installed {
		return
	}
	s.installConfirm = false
	s.installing = true
	s.notice = ""
	s.err = ""
	s.done.Store(0)
	s.total.Store(0)

	go func() {
		err := a.updater.Install(context.Background(), info, func(downloaded, total int64) {
			s.done.Store(downloaded)
			s.total.Store(total)
		})
		a.runUI(func() {
			s := &a.upd
			s.installing = false
			if err != nil {
				s.err = fmt.Sprintf(a.t(Msg_UpdateInstallFailed), err)
				return
			}
			s.installed = true
		})
	}()
}

// restartApp runs the restart hook main installs. It must not call
// mygo.App.Relaunch directly: the window close handler defers the quit until
// the collector has shut down, which would cancel Relaunch.
func (a *App) restartApp() {
	if a.restart != nil {
		a.restart()
	}
}

// updateReleaseURL returns the repository release page for a version.
func updateReleaseURL(version string) string {
	if version == "" {
		return RepositoryURL + "/releases"
	}
	return RepositoryURL + "/releases/tag/v" + version
}
