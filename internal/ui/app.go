package ui

import (
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"
	"github.com/oneo-me/onevra/source/shells/sidebar"

	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/i18n"
)

// Page is the main navigation page.
type Page int

const (
	PageDashboard Page = iota
	PageConnections
	PageLogViewer
	PageSQLExplorer
	PageProtocols
	PageVariables
	PageSettings
)

// pageIDs are stable IDs for pages and sidebar selections (ui.Sidebar records the selected item as a string).
var pageIDs = [...]string{"dashboard", "connections", "logs", "sql", "protocols", "variables", "settings"}

func pageFromID(id string) Page {
	for i, p := range pageIDs {
		if p == id {
			return Page(i)
		}
	}
	return PageDashboard
}

// RepositoryURL is the public repository shown on the settings About tab.
const RepositoryURL = "https://github.com/gududege/tcp-log-collector"

// Options configures the UI.
type Options struct {
	Logger  *slog.Logger
	Version string
	// Updater is the update backend; nil uses the MyGo updater.
	Updater Updater
	// Restart quits the app and starts the installed version. main wires it
	// to MyGo's Relaunch after arming the graceful shutdown; nil disables the
	// About page's restart button.
	Restart func()
}

// App is the state container and view builder for the native UI.
// All state is read and written only on the UI thread; background results return to the UI thread via updateFn.
type App struct {
	ctrl    Controller
	logger  *slog.Logger
	version string
	updater Updater
	restart func()

	win      *mygo.Window
	updateFn func(func())
	shell    *sidebar.Shell // injected by AttachShell in production, used to update window labels on language hot-swap

	page     Page
	pageSel  string // selected item ID of ui.Sidebar
	startErr string

	lang      lang
	langReady bool

	dash  dashboardState
	conn  connectionsState
	logs  logViewerState
	sql   sqlExplorerState
	proto protocolsState
	vars  variablesState
	set   settingsState
	upd   updateState

	appear  appearance
	iconSet bool // whether the window icon has been set (avoids repeated calls every frame)

	stopOnce sync.Once
	stopped  atomic.Bool

	// sqlSessionSave serializes SQL workspace writes through one FIFO worker.
	sqlSessionSave sqlSessionSaveQueue

	// pendingToasts buffers notifications for completed background operations
	// (save query/export/connection actions) and converts them one by one into
	// Toasts on the next view build, so they no longer overwrite each other.
	toastMu       sync.Mutex
	pendingToasts []toastMessage
}

// toastMessage is a pending piece of feedback; an empty Type means info, "error" means an error.
type toastMessage struct {
	Title       string
	Description string
	Type        string
}

// New creates the UI.
func New(ctrl Controller, opts ...Options) *App {
	var o Options
	if len(opts) > 0 {
		o = opts[0]
	}
	logger := o.Logger
	if logger == nil {
		logger = slog.Default()
	}
	version := o.Version
	if version == "" {
		version = "dev"
	}
	if errs := i18n.ValidationErrors(); len(errs) > 0 {
		logger.Warn("UI locale validation found issues", "issues", strings.Join(errs, "; "))
	}
	updater := o.Updater
	if updater == nil {
		updater = newMygoUpdater()
	}
	return &App{
		ctrl:    ctrl,
		logger:  logger,
		version: version,
		updater: updater,
		restart: o.Restart,
		// Window control labels and the closing title need the current
		// language before the first frame.
		lang: lang(i18n.Normalize(ctrl.Settings().Language)),
	}
}

// Attach binds the native window so background results can return to the UI thread to repaint.
func (a *App) Attach(w *mygo.Window) {
	a.win = w
	a.updateFn = w.Update
}

// AttachShell binds the Onevra sidebar window shell.
func (a *App) AttachShell(s *sidebar.Shell) {
	a.shell = s
	if s != nil {
		a.win = s.Window()
		a.updateFn = a.win.Update
	}
}

// SyncLocale applies the UI language to MyGo and the Onevra shell.
// Onevra's built-in controls (window buttons, sidebar toggle, resize handle)
// localize from Context.Locale, so the app language must reach MyGo as well.
// Call on the UI thread after MyGo is ready; the app's own i18n table stays the
// source of truth for page copy.
func (a *App) SyncLocale() {
	// MyGo resolves Locale among the languages the app declares; without this
	// it assumes English only and SetLocale("zh-Hans") falls back to English.
	langs := i18n.Languages()
	tags := make([]string, 0, len(langs))
	for _, l := range langs {
		tags = append(tags, mygoLocaleTag(l.Code))
	}
	mygo.App.SetLanguages(tags...)
	mygo.App.SetLocale(mygoLocaleTag(string(a.lang)))
}

// mygoLocaleTag maps the app's locale codes to the BCP 47 tags MyGo and
// Onevra name their catalogs with. The app ships "zh", while their Chinese
// catalog is "zh-Hans"; a bare "zh" resolves to English there.
func mygoLocaleTag(code string) string {
	switch code {
	case "zh":
		return "zh-Hans"
	default:
		return code
	}
}

// ClosingTitle returns the localized window title used during shutdown.
func (a *App) ClosingTitle() string {
	return a.t(Label_Window_ClosingTitle)
}

// SetUpdateFunc replaces the main-thread dispatcher (for windowless tests).
func (a *App) SetUpdateFunc(fn func(func())) { a.updateFn = fn }

// applyLanguage hot-swaps the UI language and keeps the "follow current file" selection valid.
func (a *App) applyLanguage(code string) {
	next := normalizeLang(code)
	if a.lang == next {
		return
	}
	a.lang = next
	// The SQL page file dropdown may hold the old language's "follow current file" display value;
	// normalize it to the new language's text so the dropdown does not show stale or blank text.
	if isFollowSelection(a.sql.fileSel) {
		a.sql.fileSel = a.t(followOption)
	}
	// The appearance dropdown's "system default" and "default" labels update with the language.
	if a.set.ui.Font == "" {
		a.set.fontSel = a.t(Label_Option_SystemDefault)
	}
	// The font dropdown's option list caches the localized first item ("system default"), so it must be rebuilt as well;
	// otherwise the current selection is not in the option list and the list retains old-language text.
	a.rebuildFontOptions()
	if _, err := strconv.Atoi(a.set.fontSizeSel); err != nil {
		a.set.fontSizeSel = a.t(Label_Option_Default)
	}
	if a.set.lineHeightSel == "" || matchesAnyTranslation(Label_Option_Default, a.set.lineHeightSel) {
		a.set.lineHeightSel = a.t(Label_Option_Default)
	}
	// If the SQL page auto-refresh dropdown is on "custom", its selection value must also switch to the new language's text.
	if a.sql.loaded && matchesAnyTranslation(Label_Option_Custom, a.sql.autoRefreshSel) {
		a.sql.autoRefreshSel = a.t(Label_Option_Custom)
	}
	// The weight dropdown text is looked up in the new language from the current font weight, so the dropdown value stays valid.
	a.set.fontWeightSel = a.fontWeightLabel(a.set.ui.FontWeight)
	// The log level dropdown on the collection and storage page shows localized text; refresh it after a language switch.
	if a.set.loaded {
		a.set.logLevelSel = a.logLevelLabel(a.set.logLevel)
	}
	// Sync the window shell's built-in control labels (minimize/close, etc.).
	// Onevra localizes them from MyGo's locale rather than per-label strings.
	if a.win != nil {
		a.SyncLocale()
	}
}

// SetStartError records the background startup failure reason (shown at the top of the Dashboard).
func (a *App) SetStartError(err error) {
	if err == nil {
		a.startErr = ""
		return
	}
	a.startErr = err.Error()
}

// Stop shuts down the background (idempotent); triggered by window close or app exit.
func (a *App) Stop() {
	a.stopOnce.Do(func() {
		// Flush pending Variables edits before shutdown: the debounced save
		// will never run again. Runs first, while the backend is still alive.
		a.flushVarsSave()
		a.flushSQLSessionSave()
		a.stopped.Store(true)
		a.ctrl.Stop()
	})
}

// runUI dispatches fn to the UI thread; without a window it runs directly.
// Background results arriving after shutdown are dropped to avoid touching a destroyed window:
// in addition to the check before dispatch, the callback checks again when it runs (Stop may occur in between).
func (a *App) runUI(fn func()) {
	if a.stopped.Load() {
		return
	}
	if a.updateFn != nil {
		a.updateFn(func() {
			if a.stopped.Load() {
				return
			}
			fn()
		})
		return
	}
	fn()
}

// View is the full-page entry point for windowless tests (production uses the three regions split by the Shell).
func (a *App) View(c *myui.Context) {
	// In production the Shell calls Theme to install the theme; the test path installs the same theme
	// so density, fonts, and palette match production in automated tests.
	c.SetTheme(a.Theme(c))
	a.refreshStatus(c)
	a.applyTextMetrics(myui.Row(c).Fill().Children(func() {
		myui.Column(c).Width(220).FillHeight().Shrink(0).Children(func() {
			a.sidebarBody(c)
			a.SidebarFooter(c)
		})
		myui.Column(c).Fill().Grow(1).MinWidth(0).Children(func() {
			a.HeaderRegion(c)
			a.contentBody(c)
			a.StatusBar(c)
		})
	}))
	a.flushToast(c)
	a.updatePrompt(c)
}

// SidebarRegion builds the sidebar navigation (the Left region of the Onevra Shell).
// The Shell's Left is a full-height region behind the floating title bar; its top must
// reserve HeaderHeight, otherwise the first nav item is hidden by the title bar.
// The background matches the main content/title row as Theme.Background (godwit layout:
// the sidebar and top tab row share a color); the app logo is drawn at the top, and the
// settings entry is pinned to the bottom-left corner.
// The settings entry does not use the Shell's LeftToolbar: it has no background on
// Windows (Mica), which would clash with the sidebar's Background color.
func (a *App) SidebarRegion(c *myui.Context) {
	t := c.Theme()
	a.applyTextMetrics(myui.Column(c).Fill().Background(t.Background).
		Children(func() {
			// The logo row occupies the floating title bar height (non-interactive, draw-only;
			// the collapse button at the left of the title bar is drawn by the Shell, avoided via left inset).
			a.sidebarLogo(c)
			a.sidebarBody(c)
			a.SidebarFooter(c)
		}))
}

// sidebarLogo draws the logo and app name at the top of the sidebar (HeaderRegion takes over when collapsed).
// The icon matches the app icon (no longer a lucide placeholder icon).
func (a *App) sidebarLogo(c *myui.Context) {
	t := c.Theme()
	inset := float32(44)
	if left := c.TitleBar().Left; left > 0 {
		inset = left + 36
	}
	myui.Row(c).FillWidth().Height(sidebar.HeaderHeight(c)).Shrink(0).
		AlignItems(myui.Center).Gap(8).Padding(0, 8, 0, inset).
		Children(func() {
			if src := AppIconSource(); src != nil {
				myui.Image(c, src).Size(18, 18).Fit(myui.Contain)
			} else {
				myui.Icon(c, lucide.ScrollText()).Size(18, 18).TextColor(t.Accent)
			}
			myui.Text(c, "TCP Log Collector").FontSize(14).Bold().SingleLine()
		})
}

// sidebarBody is the sidebar body (excluding the Shell title bar inset).
// Selection is managed by ui.Sidebar; each page has a Lucide icon; the Dashboard item shows an unacknowledged alert badge.
// The settings entry is pinned to the bottom-left of the sidebar per the godwit layout (see SidebarFooter).
func (a *App) sidebarBody(c *myui.Context) {
	// The selected ID survives a language hot-swap, so no sync is needed; programmatic page changes sync the selection back.
	if a.pageSel == "" {
		a.pageSel = pageIDs[a.page]
	}
	sb := myui.Sidebar(c, &a.pageSel, func() {
		myui.SidebarSection(c, a.t(Label_Section_Pages), nil, func() {
			items := []struct {
				id   string
				icon *myui.SVG
				page Page
			}{
				{pageIDs[PageDashboard], lucide.Gauge(), PageDashboard},
				{pageIDs[PageConnections], lucide.Network(), PageConnections},
				{pageIDs[PageLogViewer], lucide.ScrollText(), PageLogViewer},
				{pageIDs[PageSQLExplorer], lucide.Database(), PageSQLExplorer},
				{pageIDs[PageProtocols], lucide.BookOpenText(), PageProtocols},
				{pageIDs[PageVariables], lucide.Variable(), PageVariables},
			}
			for _, it := range items {
				item := myui.SidebarItem(c, it.id, it.icon, a.pageTitle(it.page))
				if it.page == PageDashboard {
					if n := a.activeAlertCount(); n > 0 {
						item.Children(func() {
							myui.Badge(c, fmt.Sprint(n))
						})
					}
				}
			}
		})
	}).Width(220).Grow(1).Background(c.Theme().Background)
	if sb.Changed() {
		// Leaving the Variables page: its debounced save only ticks while the
		// page builds frames, so pending edits are flushed now.
		if a.page == PageVariables {
			a.flushVarsSave()
		}
		if a.page == PageSQLExplorer {
			a.flushSQLSessionSave()
		}
		a.page = pageFromID(a.pageSel)
	}
}

// SidebarFooter builds the settings entry at the bottom (bottom-left) of the sidebar;
// collector and connection status have moved to the bottom status bar.
//
// The style matches the nav items inside ui.Sidebar: same outer margin, item padding,
// corner radius, icon size, and accent color, plus the same hover/selected background,
// so the bottom entry does not look like a different kind of control.
func (a *App) SidebarFooter(c *myui.Context) {
	t := c.Theme()
	if a.pageSel == "" {
		a.pageSel = pageIDs[a.page]
	}
	active := a.page == PageSettings

	// Aligns with the Sidebar's Space(2.5) padding so the entry's left edge matches the nav items above.
	myui.Column(c).FillWidth().Shrink(0).Padding(t.Space(2.5)).Children(func() {
		item := myui.ButtonBase(c).FillWidth().Gap(t.Space(2)).Padding(t.Space(1.5), t.Space(2)).Radius(t.Radius)
		switch {
		case active:
			// When selected but the sidebar has no focus, use a gray background like SidebarItem.
			item.Background(t.SurfacePressed)
		case item.Hovered():
			item.Background(t.SurfaceHover)
		}
		if item.Clicked() {
			// See sidebarBody: flush pending Variables/SQL edits before leaving.
			if a.page == PageVariables {
				a.flushVarsSave()
			}
			if a.page == PageSQLExplorer {
				a.flushSQLSessionSave()
			}
			a.pageSel = pageIDs[PageSettings]
			a.page = PageSettings
		}
		item.Children(func() {
			myui.Icon(c, lucide.Settings()).Size(16, 16).TextColor(t.Accent)
			myui.Text(c, a.t(Label_Page_Settings)).Grow(1).SingleLine()
		})
	})
}

// HeaderRegion builds the main content title area (the Shell's ContentTitle).
// Queue and current database file info have moved to the bottom status bar; the logo is shown before the title when the sidebar is collapsed.
func (a *App) HeaderRegion(c *myui.Context) {
	a.applyTextMetrics(myui.Row(c).Gap(12).AlignItems(myui.Center).Children(func() {
		if a.shell != nil && !a.shell.LeftExpanded() {
			if src := AppIconSource(); src != nil {
				myui.Image(c, src).Size(18, 18).Fit(myui.Contain)
			}
		}
		myui.Text(c, a.pageTitle(a.page)).FontSize(16).Bold().
			ContentTransition(motionText)
	}))
}

// ContentRegion builds the main content page (the Onevra Shell's Content).
// The Shell's Content is a full-height region behind the floating title bar; its top must
// reserve HeaderHeight plus spacing, otherwise the first row is hidden by the title bar; the bottom is the global status bar.
func (a *App) ContentRegion(c *myui.Context) {
	a.applyTextMetrics(myui.Column(c).Fill().Grow(1).MinWidth(0).Padding(sidebar.HeaderHeight(c), 0, 0, 0).
		Children(func() {
			myui.Column(c).Fill().Grow(1).MinWidth(0).Padding(16, 16, 8, 16).
				Children(func() { a.contentBody(c) })
			a.StatusBar(c)
		}))
	a.flushToast(c)
	a.updatePrompt(c)
}

// setToast buffers a notification that the next view build turns into a Toast (for operations completed in the background).
func (a *App) setToast(msg string) {
	a.setToastMessage(toastMessage{Title: msg})
}

// setToastMessage appends pending feedback; thread-safe, callable from background callbacks.
func (a *App) setToastMessage(m toastMessage) {
	if m.Title == "" && m.Description == "" {
		return
	}
	a.toastMu.Lock()
	a.pendingToasts = append(a.pendingToasts, m)
	a.toastMu.Unlock()
}

// flushToast displays all buffered notifications in order (UI thread only).
func (a *App) flushToast(c *myui.Context) {
	a.toastMu.Lock()
	pending := a.pendingToasts
	a.pendingToasts = nil
	a.toastMu.Unlock()
	for _, m := range pending {
		toast := myui.Toast{Title: m.Title, Description: m.Description, Type: m.Type}
		c.AddToast(toast)
	}
}

// StatusBar builds the bottom status bar: collector state, TCP connection info,
// queue backlog, and the current database file. The listen address is not shown here
// (it duplicates the Connections page info under the multi-connection architecture).
func (a *App) StatusBar(c *myui.Context) {
	t := c.Theme()
	st := a.dash.status
	p := a.currentUIPreferences()
	state := "stopped"
	if st.Running {
		state = "running"
	}
	// Height is computed from the theme font size, effective line height, and theme spacing, so a fixed height does not clip text at larger font sizes.
	fontSize := t.FontSize - 3
	if fontSize < 10 {
		fontSize = 10
	}
	lineHeight := p.LineHeight
	if lineHeight <= 0 {
		lineHeight = 1.2
	}
	barHeight := fontSize*lineHeight + t.Space(2)

	text := func(s string) myui.Element {
		return a.dataText(mutedText(c, s).FontSize(fontSize).SingleLine())
	}
	dbFile := st.DBFile
	if dbFile == "" {
		dbFile = "-"
	}
	dbText := fmt.Sprintf(a.t(Fmt_Status_DBFile), dbFile, formatMB(st.DBSizeMB))

	myui.Row(c).FillWidth().Shrink(0).Height(barHeight).
		AlignItems(myui.Center).Gap(t.Space(4)).Padding(0, t.Space(3)).
		BorderWidth(1, 0, 0, 0).BorderColor(t.Border).
		Children(func() {
			text(a.t(Label_Status_Collector) + a.stateLabel(state))
			if normalizeStatusBarMode(p.StatusBarMode) == config.UIStatusBarCompact {
				text(fmt.Sprintf(a.t(Fmt_Status_TCPActive), st.ActiveConns))
			} else {
				text(fmt.Sprintf(a.t(Fmt_Status_TCPConns), st.ActiveConns, st.ServerCount, st.ClientCount))
				text(fmt.Sprintf(a.t(Fmt_Status_Queue), st.QueueLen, st.QueueCap))
			}
			text(dbText).Grow(1).Shrink(1).TextAlign(myui.End).
				TruncateMiddle().Tooltip(dbText)
		})
}

// contentBody is the main content body (excluding the Shell title bar inset).
func (a *App) contentBody(c *myui.Context) {
	if !a.langReady {
		a.lang = normalizeLang(a.ctrl.Settings().Language)
		a.langReady = true
	}
	// Appearance state (accent/font/font size/appearance mode) is read from config on the first frame, then hot-updated by the settings page.
	// applyAppearance in App.Theme has the same initialization; each runs only once, on the first frame.
	a.initAppearance()
	a.syncWindowIcon()
	a.refreshStatus(c)
	t := c.Theme()
	// Clip so a leaving page's copy of a wider page cannot paint beside a page
	// that is narrower (the capped form pages on a wide window).
	body := myui.Column(c).Fill().Grow(1).MinWidth(0).Padding(0).Clip()
	// Data pages (tables, lists) fill the window; forms and prose stop at contentMaxWidth.
	// The cap keeps the body left-aligned with the page title rather than centering it.
	if cap := contentCap(a.page); cap > 0 {
		body.MaxWidth(cap)
	}
	body.Children(func() {
		if a.startErr != "" {
			myui.Text(c, fmt.Sprintf(a.t(Msg_BackendStartFailed), a.startErr)).
				TextColor(t.Danger).FontSize(13).Padding(8).
				Background(t.Surface).Radius(t.Radius)
		}
		// Keyed by page: a switch fades the new page in over the old one, which
		// fades out underneath it. The page's state is already the new page's, so
		// layout, clicks and the tests see the final frame at once.
		page := myui.Column(c).Key(a.page).Fill().Grow(1).MinWidth(0).Transition(motionPage)
		page.Children(func() {
			switch a.page {
			case PageDashboard:
				a.dashboardView(c)
			case PageConnections:
				a.connectionsView(c)
			case PageLogViewer:
				a.logViewerView(c)
			case PageSQLExplorer:
				a.sqlExplorerView(c)
			case PageProtocols:
				a.protocolsView(c)
			case PageVariables:
				a.variablesView(c)
			case PageSettings:
				a.settingsView(c)
			}
		})
	})
}

// syncWindowIcon sets the window title bar/taskbar icon from the same icon.png.
// SetIcon is called only once after the window is first bound (UI thread); it no longer switches with light/dark appearance.
func (a *App) syncWindowIcon() {
	if a.iconSet {
		return
	}
	if a.win == nil {
		return
	}
	a.iconSet = true
	if err := a.win.SetIcon(appIconPNG); err != nil {
		a.logger.Warn("failed to set window icon", "error", err)
	}
}

// activeAlertCount returns the number of unacknowledged alerts (for the sidebar badge).
func (a *App) activeAlertCount() int {
	n := 0
	for _, al := range a.dash.status.Alerts {
		if !al.Acknowledged {
			n++
		}
	}
	return n
}

// statusRefreshInterval is the refresh cadence for Dashboard data (counters and file list).
const statusRefreshInterval = 500 * time.Millisecond

// refreshStatus throttles refreshes of Dashboard data to statusRefreshInterval.
//
// Renewal semantics: frames within the throttle window do not refresh data, but must
// still call c.After to renew the timer — mygo stops an armed timer when "this frame
// makes no After call", and a window losing focus inevitably produces a repaint frame
// (the sidebar reads windowActive). If that frame does not renew, the refresh chain
// breaks (data freezes and only updates when the window is clicked).
// When the window is minimized, mygo (Occluded/holdFrame) holds frames automatically and
// the timer pauses with them; the first frame after restoring the window refreshes immediately.
func (a *App) refreshStatus(c *myui.Context) {
	now := c.Now()
	if !a.dash.lastRefresh.IsZero() {
		if d := statusRefreshInterval - now.Sub(a.dash.lastRefresh); d > 0 {
			c.After(d)
			return
		}
	}
	a.dash.lastRefresh = now
	a.dash.status = a.ctrl.Status()
	a.dash.files = a.ctrl.Files()
	// Keep the receive-rate history for the dashboard sparkline. The slice is
	// fixed-size once full, so a long-running window does not grow it.
	rate := a.dash.status.ReceivedRate
	if len(a.dash.rates) < dashRateSamples {
		a.dash.rates = append(a.dash.rates, rate)
	} else {
		copy(a.dash.rates, a.dash.rates[1:])
		a.dash.rates[len(a.dash.rates)-1] = rate
	}
	// Keep the page ticking so real-time rates and the rotation countdown stay updated.
	c.After(statusRefreshInterval)
}
