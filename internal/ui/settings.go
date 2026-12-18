package ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"

	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/i18n"
)

// settingsState is the edit state of the Settings page: non-live fields keep string drafts,
// while display-only preferences use UIPreferences as the single source of truth (control selections are derived from it).
type settingsState struct {
	loaded bool
	tab    int

	queueSize     string
	batchSize     string
	batchInterval string
	walPages      string

	cron      string
	maxSizeMB string

	// logLevel stores the stable value from config (debug/info/warn/error);
	// logLevelSel is the localized display text in the dropdown, mapped back to logLevel when saving.
	logLevel    string
	logLevelSel string
	logKeepDays string

	sqlTimeout    string
	sqlMaxRows    string
	logViewerRows string

	languageIdx int

	// ui is the most recently persisted display preferences; appearance controls apply immediately.
	ui            UIPreferences
	themeColorIdx int
	fontSel       string
	fontOptions   []string
	fontSizeSel   string
	fontWeightSel string
	lineHeightSel string
	// fieldErr associates local validation errors with the corresponding field.
	fieldErr map[string]string

	autostartSupported bool
	autostart          bool

	msg string
	err string
}

// fontSizeChoices are the concrete candidates for the font size dropdown (a dynamically translated "Default" item is prepended).
var fontSizeChoices = []string{"12", "13", "14", "15", "16", "18", "20"}

// lineHeightChoices are the preset candidates for the line height multiplier (a dynamically translated "Default" item is prepended).
var lineHeightChoices = []string{"1.0", "1.2", "1.4", "1.6", "1.8", "2.0"}

// densityValues are the stable enums for UI density, in the same order as the options.
var densityValues = []string{
	config.UIDensityCompact,
	config.UIDensityStandard,
	config.UIDensityComfortable,
}

// statusBarValues are the stable enums for status bar mode, in the same order as the options.
var statusBarValues = []string{config.UIStatusBarStandard, config.UIStatusBarCompact}

// logLevelValues are the stable enums for log level (the values written to config), in the same order as the dropdown options.
var logLevelValues = []string{"debug", "info", "warn", "error"}

// logLevelLabelKeys correspond one-to-one with logLevelValues and are the i18n text keys for each level.
var logLevelLabelKeys = []string{
	Label_LogLevel_Debug,
	Label_LogLevel_Info,
	Label_LogLevel_Warn,
	Label_LogLevel_Error,
}

// logLevelLabels returns the log level dropdown labels in the current language.
func (a *App) logLevelLabels() []string {
	labels := make([]string, len(logLevelLabelKeys))
	for i, key := range logLevelLabelKeys {
		labels[i] = a.t(key)
	}
	return labels
}

// logLevelLabel maps a stable value from config back to the dropdown label in the current language.
func (a *App) logLevelLabel(value string) string {
	for i, v := range logLevelValues {
		if v == value {
			return a.t(logLevelLabelKeys[i])
		}
	}
	return value
}

// logLevelValue maps a dropdown label back to the config value; unknown labels fall back to info.
func (a *App) logLevelValue(label string) string {
	for i, key := range logLevelLabelKeys {
		if a.t(key) == label {
			return logLevelValues[i]
		}
	}
	for _, v := range logLevelValues {
		if v == label {
			return v
		}
	}
	return "info"
}

// fontWeightOption is one item in the font weight dropdown: the label key and the corresponding weight (0 follows the theme).
type fontWeightOption struct {
	labelKey string
	weight   int
}

// fontWeightOptions are the available font weight dropdown levels, in the same order as the UI.
var fontWeightOptions = []fontWeightOption{
	{Label_Option_Default, 0},
	{Label_Option_WeightRegular, 400},
	{Label_Option_WeightMedium, 500},
	{Label_Option_WeightSemiBold, 600},
	{Label_Option_WeightBold, 700},
}

// languageLabels are the display names for the settings page language options, prebuilt once in the registry's stable order.
var languageLabels = func() []string {
	langs := i18n.Languages()
	labels := make([]string, len(langs))
	for i, l := range langs {
		labels[i] = l.Label
	}
	return labels
}()

// languageIndex maps a config language code to a Segmented index.
func languageIndex(code string) int {
	normalized := i18n.Normalize(code)
	for i, l := range i18n.Languages() {
		if l.Code == normalized {
			return i
		}
	}
	return 0
}

// languageCode maps a Segmented index to a language code; out-of-range values fall back to the default language.
func languageCode(index int) string {
	langs := i18n.Languages()
	if index < 0 || index >= len(langs) {
		return i18n.DefaultLanguage
	}
	return langs[index].Code
}

func (a *App) settingsView(c *myui.Context) {
	s := &a.set
	if !s.loaded {
		a.loadSettings()
	}

	t := c.Theme()
	myui.Column(c).Fill().Grow(1).Gap(t.Space(2)).Children(func() {
		a.settingsTabBar(c)
		myui.Scroll(c).Fill().Grow(1).Children(func() {
			myui.Column(c).Gap(t.Space(2)).Children(func() {
				// Keyed by tab: switching fades the panel in without leaving the
				// old copy over the new controls. Messages stay outside it, so a
				// save result does not fade with the tab.
				body := myui.Column(c).Key(s.tab).FillWidth().Gap(t.Space(2)).
					Transition(motionSwap)
				body.Children(func() {
					switch s.tab {
					case 0:
						a.settingsGeneralView(c)
					case 1:
						a.settingsCollectionView(c)
					case 2:
						a.settingsSQLView(c)
					case 3:
						a.settingsAppearanceView(c)
					default:
						a.settingsAboutView(c)
					}
				})
				a.settingsMessages(c)
			})
		})
	})
}

// settingsTabBar is the settings navigation: accent pills with an icon each,
// the same shape as the SQL result tabs and the Variables tabs.
func (a *App) settingsTabBar(c *myui.Context) {
	s := &a.set
	t := c.Theme()
	tabs := []struct {
		key  string
		icon *myui.SVG
	}{
		{Label_SettingsTab_General, lucide.Settings2()},
		{Label_SettingsTab_Collection, lucide.HardDrive()},
		{Label_SettingsTab_SQL, lucide.Database()},
		{Label_SettingsTab_Appearance, lucide.Palette()},
		{Label_SettingsTab_About, lucide.Info()},
	}
	myui.Row(c).FillWidth().Gap(t.Space(0.5)).AlignItems(myui.Center).Children(func() {
		for i, tab := range tabs {
			i := i
			active := s.tab == i
			pill := myui.ButtonBase(c).Label(a.t(tab.key)).
				Gap(t.Space(1)).Padding(t.Space(1.25), t.Space(2)).Radius(t.Radius).
				AlignItems(myui.Center).Transition(motionColor)
			switch {
			case active:
				pill.Background(t.Accent.Alpha(0.14))
			case pill.Hovered():
				pill.Background(t.SurfaceHover)
			}
			if pill.Clicked() {
				s.tab = i
			}
			pill.Children(func() {
				color := t.TextMuted
				if active {
					color = t.Accent
				}
				myui.Icon(c, tab.icon).Size(14, 14).TextColor(color).Shrink(0)
				txt := myui.Text(c, a.t(tab.key)).FontSize(t.FontSize - 1).SingleLine()
				if active {
					txt.Bold().TextColor(t.Accent)
				} else {
					txt.TextColor(t.TextMuted)
				}
			})
		}
	})
}

// settingsGeneralView: language and autostart (both apply immediately).
func (a *App) settingsGeneralView(c *myui.Context) {
	s := &a.set
	t := c.Theme()
	card(c, func() {
		sectionHead(c, lucide.Power(), a.t(Label_Section_Startup))
		optionForm(c, func() {
			optionFieldDescription(c, a.t(Label_Field_Language), a.t(Msg_AppliedImmediately_Language), func() myui.Element {
				return naturalRow(c, func() {
					segment := segmented(c, &s.languageIdx, languageLabels...).
						Label(a.t(Label_Field_Language))
					if segment.Changed() {
						a.changeLanguage(s.languageIdx)
					}
				})
			})
			optionField(c, a.t(Label_Field_Autostart), func() myui.Element {
				return naturalRow(c, func() {
					sw := myui.Switch(c, &s.autostart).
						Label(a.t(Label_Field_Autostart)).
						Disabled(!s.autostartSupported)
					if sw.Changed() && s.autostartSupported {
						a.changeAutostart(s.autostart)
					}
				})
			})
		})
		if !s.autostartSupported {
			mutedText(c, a.t(Hint_AutostartUnsupported)).FontSize(t.FontSize - 2)
		}
	})

	card(c, func() {
		sectionHead(c, lucide.Archive(), a.t(Label_Section_DataRetention))
		mutedText(c, a.t(Hint_DataRetention)).FontSize(t.FontSize - 2)
	})
}

// settingsCollectionView: queue/batch writes, rotation, and application logs (some require a restart after saving).
func (a *App) settingsCollectionView(c *myui.Context) {
	s := &a.set
	t := c.Theme()
	card(c, func() {
		sectionHead(c, lucide.Layers(), a.t(Label_Section_QueueBatch))
		optionForm(c, func() {
			optionFieldError(c, a.t(Label_Field_QueueSize), s.fieldErr["queue_size"], func() myui.Element {
				return myui.TextInput(c, &s.queueSize).Label(a.t(Label_Field_QueueSize))
			})
			optionFieldError(c, a.t(Label_Field_BatchSize), s.fieldErr["batch_size"], func() myui.Element {
				return myui.TextInput(c, &s.batchSize).Label(a.t(Label_Field_BatchSize))
			})
			optionFieldError(c, a.t(Label_Field_BatchInterval), s.fieldErr["batch_interval"], func() myui.Element {
				return myui.TextInput(c, &s.batchInterval).Label(a.t(Label_Field_BatchInterval))
			})
			optionFieldError(c, a.t(Label_Field_WALPages), s.fieldErr["wal_pages"], func() myui.Element {
				return myui.TextInput(c, &s.walPages).Label(a.t(Label_Field_WALPages))
			})
		})
	})

	card(c, func() {
		sectionHead(c, lucide.CalendarClock(), a.t(Label_Section_Rotation))
		optionForm(c, func() {
			optionFieldError(c, a.t(Label_Field_CronFormat), s.fieldErr["cron"], func() myui.Element {
				return myui.TextInput(c, &s.cron).Label(a.t(Label_Field_Cron)).Placeholder("0 0 1 * *")
			})
			optionFieldError(c, a.t(Label_Field_SizeThresholdOff), s.fieldErr["max_size"], func() myui.Element {
				return myui.TextInput(c, &s.maxSizeMB).Label(a.t(Label_Field_SizeThreshold))
			})
		})
		mutedText(c, a.t(Hint_CronValidation)).FontSize(t.FontSize - 2)
	})

	card(c, func() {
		sectionHead(c, lucide.ScrollText(), a.t(Label_Section_AppLog))
		optionForm(c, func() {
			optionField(c, a.t(Label_Field_LogLevelRestart), func() myui.Element {
				sel := myui.Select(c, &s.logLevelSel, a.logLevelLabels()).
					Label(a.t(Label_Field_LogLevel))
				if sel.Changed() {
					s.logLevel = a.logLevelValue(s.logLevelSel)
				}
				return sel
			})
			optionFieldError(c, a.t(Label_Field_LogKeepDaysRestart), s.fieldErr["log_keep_days"], func() myui.Element {
				return myui.TextInput(c, &s.logKeepDays).Label(a.t(Label_Field_LogKeepDays))
			})
		})
	})

	// Log Viewer row limit: applies to both the list and the Hub ring buffer; once exceeded, the oldest rows
	// are removed from the table and memory; applies immediately after saving, no restart needed.
	card(c, func() {
		sectionHead(c, lucide.List(), a.t(Label_Section_LogViewer))
		optionForm(c, func() {
			optionFieldError(c, a.t(Label_Field_LogViewerRows), s.fieldErr["log_viewer_rows"], func() myui.Element {
				return myui.TextInput(c, &s.logViewerRows).Label(a.t(Label_Field_LogViewerRows))
			})
		})
		mutedText(c, a.t(Hint_LogViewerRows)).FontSize(t.FontSize - 2)
	})

	a.settingsSaveBar(c)
}

// settingsSQLView: SQL timeout and max rows (take effect after saving).
func (a *App) settingsSQLView(c *myui.Context) {
	s := &a.set
	card(c, func() {
		sectionHead(c, lucide.Database(), a.t(Label_Page_SQLExplorer))
		optionForm(c, func() {
			optionFieldError(c, a.t(Label_Field_SQLTimeoutSec), s.fieldErr["sql_timeout"], func() myui.Element {
				return myui.TextInput(c, &s.sqlTimeout).Label(a.t(Label_Field_SQLTimeout))
			})
			optionFieldError(c, a.t(Label_Field_SQLMaxRows), s.fieldErr["sql_max_rows"], func() myui.Element {
				return myui.TextInput(c, &s.sqlMaxRows).Label(a.t(Label_Field_SQLMaxRows))
			})
		})
	})
	a.settingsSaveBar(c)
}

// settingsSaveBar provides save/reload buttons (shown only for save-based categories).
// Save is the accent primary action; Reload is the bordered secondary.
func (a *App) settingsSaveBar(c *myui.Context) {
	myui.Row(c).FillWidth().Gap(c.Theme().Space(1.5)).AlignItems(myui.Center).Children(func() {
		if accentButton(c, a.t(Label_Button_SaveSettings), lucide.Save()).Clicked() {
			a.saveSettings()
		}
		if secondaryButton(c, a.t(Label_Button_Reload), lucide.RotateCcw()).Clicked() {
			a.loadSettings()
		}
	})
}

// settingsMessages shows unified error/success messages at the bottom of the page.
func (a *App) settingsMessages(c *myui.Context) {
	s := &a.set
	if s.err != "" {
		noticeStrip(c, s.err, true)
	}
	if s.msg != "" {
		noticeStrip(c, s.msg, false)
	}
}

// settingsAppearanceView: theme, font, density, data display, and status bar (all apply immediately).
func (a *App) settingsAppearanceView(c *myui.Context) {
	s := &a.set
	t := c.Theme()
	card(c, func() {
		sectionHead(c, lucide.Palette(), a.t(Label_Section_Appearance))
		optionForm(c, func() {
			// Theme color: circular swatches; clicking switches immediately and persists.
			optionField(c, a.t(Label_Field_ThemeColor), func() myui.Element {
				return myui.Row(c).Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
					for i, tc := range themeColors {
						hex := tc.Light
						if t.Dark {
							hex = tc.Dark
						}
						swatch := myui.Button(c, "").Label(a.t(tc.Name)).
							Size(28, 28).Padding(0).Radius(14).
							Background(myui.Hex(hex)).Transition(motionColor)
						if s.themeColorIdx == i {
							swatch.BorderWidth(2, 2, 2, 2).BorderColor(t.Text)
						} else if swatch.Hovered() {
							// Unselected swatches darken their border on hover, giving feedback consistent with other buttons.
							swatch.BorderWidth(2, 2, 2, 2).BorderColor(t.TextMuted)
						} else {
							swatch.BorderWidth(1, 1, 1, 1).BorderColor(t.Border)
						}
						if swatch.Clicked() {
							a.changeThemeColor(i)
						}
					}
				})
			})

			optionField(c, a.t(Label_Field_AppearanceMode), func() myui.Element {
				return naturalRow(c, func() {
					appearanceIdx := appearanceIndex(s.ui.Appearance)
					segment := segmented(c, &appearanceIdx,
						a.t(Label_Appearance_FollowSystem),
						a.t(Label_Appearance_Light),
						a.t(Label_Appearance_Dark),
					).Label(a.t(Label_Field_AppearanceMode))
					if segment.Changed() {
						a.changeAppearanceMode(appearanceIdx)
					}
				})
			})

			optionField(c, a.t(Label_Field_Font), func() myui.Element {
				sel := myui.Select(c, &s.fontSel, s.fontOptions).Label(a.t(Label_Field_Font))
				if sel.Changed() {
					a.changeFontSelection()
				}
				return sel
			})
			optionField(c, a.t(Label_Field_FontSize), func() myui.Element {
				sel := myui.Select(c, &s.fontSizeSel, a.fontSizeOptions()).Label(a.t(Label_Field_FontSize))
				if sel.Changed() {
					a.changeFontSizeSelection()
				}
				return sel
			})
			optionField(c, a.t(Label_Field_FontWeight), func() myui.Element {
				sel := myui.Select(c, &s.fontWeightSel, a.fontWeightLabels()).Label(a.t(Label_Field_FontWeight))
				if sel.Changed() {
					a.changeFontWeightSelection()
				}
				return sel
			})
			optionField(c, a.t(Label_Field_LineHeight), func() myui.Element {
				sel := myui.Select(c, &s.lineHeightSel, a.lineHeightOptions()).Label(a.t(Label_Field_LineHeight))
				if sel.Changed() {
					a.changeLineHeightSelection()
				}
				return sel
			})
		})
	})

	card(c, func() {
		sectionHead(c, lucide.LayoutGrid(), a.t(Label_Section_Interface))
		optionForm(c, func() {
			optionField(c, a.t(Label_Field_Density), func() myui.Element {
				densityIdx := densityIndex(s.ui.Density)
				segment := segmented(c, &densityIdx,
					a.t(Label_Density_Compact),
					a.t(Label_Density_Standard),
					a.t(Label_Density_Comfortable),
				).Label(a.t(Label_Field_Density))
				if segment.Changed() {
					a.changeDensity(densityIdx)
				}
				return segment
			})

			optionField(c, a.t(Label_Field_ZebraRows), func() myui.Element {
				return naturalRow(c, func() {
					zebra := s.ui.ZebraRows
					sw := myui.Switch(c, &zebra).Label(a.t(Label_Field_ZebraRows))
					if sw.Changed() {
						next := s.ui
						next.ZebraRows = zebra
						a.applyUIPreferences(next)
					}
				})
			})
			optionField(c, a.t(Label_Field_TableView), func() myui.Element {
				return naturalRow(c, func() {
					tableView := s.ui.TableView
					sw := myui.Switch(c, &tableView).Label(a.t(Label_Field_TableView))
					if sw.Changed() {
						next := s.ui
						next.TableView = tableView
						a.applyUIPreferences(next)
					}
				})
			})
			optionField(c, a.t(Label_Field_TabularNumbers), func() myui.Element {
				return naturalRow(c, func() {
					tnum := s.ui.TabularNumbers
					sw := myui.Switch(c, &tnum).Label(a.t(Label_Field_TabularNumbers))
					if sw.Changed() {
						next := s.ui
						next.TabularNumbers = tnum
						a.applyUIPreferences(next)
					}
				})
			})

			optionField(c, a.t(Label_Field_StatusBarMode), func() myui.Element {
				return naturalRow(c, func() {
					statusIdx := statusBarIndex(s.ui.StatusBarMode)
					segment := segmented(c, &statusIdx,
						a.t(Label_StatusBar_Standard),
						a.t(Label_StatusBar_Compact),
					).Label(a.t(Label_Field_StatusBarMode))
					if segment.Changed() {
						a.changeStatusBarMode(statusIdx)
					}
				})
			})
		})
		mutedText(c, a.t(Msg_AppliedImmediately_Appearance)).FontSize(t.FontSize - 2)
	})
}

// settingsAboutView shows the application version and public repository.
func (a *App) settingsAboutView(c *myui.Context) {
	t := c.Theme()
	card(c, func() {
		sectionHead(c, lucide.Info(), a.t(Label_Section_About))
		// Brand row: the app icon beside its name and version, as a product card.
		myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1.5)).Children(func() {
			if src := AppIconSource(); src != nil {
				myui.Image(c, src).Size(40, 40).Fit(myui.Contain).Shrink(0)
			} else {
				iconTile(c, lucide.ScrollText(), 40, 20)
			}
			myui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(0.5)).Children(func() {
				myui.Text(c, a.t(Label_About_Project)).FontSize(t.FontSize + 2).FontWeight(600).SingleLine()
				myui.Row(c).AlignItems(myui.Center).Children(func() {
					tagChip(c, a.version)
				})
			})
		})
		optionForm(c, func() {
			optionField(c, a.t(Label_About_Repository), func() myui.Element {
				return naturalRow(c, func() {
					myui.Link(c, RepositoryURL, RepositoryURL)
				})
			})
		})
	})
	a.settingsUpdateView(c)
}

// appearanceIndex maps an appearance mode to a Segmented index.
func appearanceIndex(mode string) int {
	switch normalizeAppearanceMode(mode) {
	case appearanceLight:
		return 1
	case appearanceDark:
		return 2
	default:
		return 0
	}
}

// appearanceModeFromIndex maps a Segmented index to an appearance mode.
func appearanceModeFromIndex(idx int) string {
	switch idx {
	case 1:
		return appearanceLight
	case 2:
		return appearanceDark
	default:
		return appearanceSystem
	}
}

// densityIndex / statusBarIndex map enums to option indexes.
func densityIndex(v string) int {
	v = normalizeDensity(v)
	for i, d := range densityValues {
		if d == v {
			return i
		}
	}
	return 1
}

func statusBarIndex(v string) int {
	v = normalizeStatusBarMode(v)
	for i, m := range statusBarValues {
		if m == v {
			return i
		}
	}
	return 0
}

func (a *App) loadSettings() {
	s := &a.set
	// Set only through this function: the first settingsView frame and the "Reload" button share this entry point,
	// avoiding the button setting loaded=false first and then loading again on the next frame (double load).
	s.loaded = true
	v := a.ctrl.Settings()
	s.queueSize = strconv.Itoa(v.QueueSize)
	s.batchSize = strconv.Itoa(v.BatchSize)
	s.batchInterval = strconv.Itoa(v.BatchIntervalMS)
	s.walPages = strconv.Itoa(v.WALAutoCheckpoint)
	s.cron = v.Cron
	s.maxSizeMB = strconv.FormatFloat(v.MaxSizeMB, 'f', -1, 64)
	s.logLevel = v.LogLevel
	s.logLevelSel = a.logLevelLabel(v.LogLevel)
	s.logKeepDays = strconv.Itoa(v.LogKeepDays)
	s.sqlTimeout = strconv.Itoa(v.SQLTimeoutSeconds)
	s.sqlMaxRows = strconv.Itoa(v.SQLMaxRows)
	s.logViewerRows = strconv.Itoa(v.LogViewerRows)
	s.languageIdx = languageIndex(v.Language)
	a.upd.channelIdx = updateChannelIndex(v.UpdateChannel)
	a.upd.channelLoaded = true
	a.loadUIPreferences(v.UI)
	s.fieldErr = map[string]string{}
	s.msg = ""
	s.err = ""

	s.autostartSupported = a.ctrl.AutostartSupported()
	if s.autostartSupported {
		if enabled, err := a.ctrl.AutostartEnabled(); err != nil {
			s.err = fmt.Sprintf(a.t(Msg_AutostartReadFailed), err)
		} else {
			s.autostart = enabled
		}
	}
}

// rebuildFontOptions rebuilds the font dropdown options: the first item is the localized "System Default",
// followed by the available font families; the currently preferred font is appended and kept if it has been uninstalled.
// The options cache localized text, so they are rebuilt by applyLanguage after a hot language switch.
func (a *App) rebuildFontOptions() {
	s := &a.set
	s.fontOptions = append([]string{a.t(Label_Option_SystemDefault)}, fontFamilyNames()...)
	if f := s.ui.Font; f != "" && !containsString(s.fontOptions, f) {
		s.fontOptions = append(s.fontOptions, f)
	}
}

// loadUIPreferences writes display preferences into the edit state (all control selections are derived from the preferences).
func (a *App) loadUIPreferences(p UIPreferences) {
	s := &a.set
	p = normalizeUIPreferences(p)
	s.ui = p

	s.themeColorIdx = 0
	for i, tc := range themeColors {
		if tc.ID == p.ThemeColor {
			s.themeColorIdx = i
			break
		}
	}
	// Font dropdown: "System Default" first, then the available font families; uninstalled fonts are appended and kept.
	a.rebuildFontOptions()
	if p.Font != "" {
		s.fontSel = p.Font
	} else {
		s.fontSel = a.t(Label_Option_SystemDefault)
	}
	s.fontSizeSel = a.t(Label_Option_Default)
	if p.FontSize > 0 {
		s.fontSizeSel = strconv.Itoa(int(p.FontSize))
	}
	s.fontWeightSel = a.fontWeightLabel(p.FontWeight)
	s.lineHeightSel = a.t(Label_Option_Default)
	if p.LineHeight > 0 {
		s.lineHeightSel = formatLineHeight(p.LineHeight)
	}
}

// changeLanguage persists and switches the language immediately (hot switch).
// A failed switch rolls the segmented selection back so the control matches
// the language actually in effect.
func (a *App) changeLanguage(index int) {
	code := languageCode(index)
	if err := a.ctrl.SetLanguage(code); err != nil {
		a.set.err = err.Error()
		a.set.languageIdx = languageIndex(a.ctrl.Settings().Language)
		return
	}
	a.applyLanguage(code)
	a.set.msg = a.t(Msg_AppliedImmediately_Language)
	a.set.err = ""
}

// fontSizeOptions returns the font size dropdown candidates ("Default" first, including the current custom value).
func (a *App) fontSizeOptions() []string {
	opts := append([]string{a.t(Label_Option_Default)}, fontSizeChoices...)
	if s := &a.set; s.fontSizeSel != "" {
		for _, o := range opts {
			if o == s.fontSizeSel {
				return opts
			}
		}
		opts = append(opts, s.fontSizeSel)
	}
	return opts
}

// lineHeightOptions returns the line height candidates: default + preset levels + other valid values from config.
func (a *App) lineHeightOptions() []string {
	opts := append([]string{a.t(Label_Option_Default)}, lineHeightChoices...)
	if s := &a.set; s.ui.LineHeight > 0 {
		v := formatLineHeight(s.ui.LineHeight)
		for _, o := range opts {
			if o == v {
				return opts
			}
		}
		opts = append(opts, v)
	}
	return opts
}

// formatLineHeight formats the line height with two decimals, eliminating float32 round-trip noise.
func formatLineHeight(v float32) string {
	rounded := math.Round(float64(v)*100) / 100
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

// parseLineHeightSelection parses the line height dropdown label into a multiplier (default/invalid is 0).
func (a *App) parseLineHeightSelection(sel string) float32 {
	sel = strings.TrimSpace(sel)
	if sel == "" || sel == a.t(Label_Option_Default) {
		return 0
	}
	v, err := strconv.ParseFloat(sel, 32)
	if err != nil || !config.ValidUILineHeight(v) {
		return 0
	}
	return float32(math.Round(v*100) / 100)
}

// fontWeightLabels returns the candidate labels for the font weight dropdown (translated into the current language).
func (a *App) fontWeightLabels() []string {
	labels := make([]string, 0, len(fontWeightOptions)+1)
	for _, opt := range fontWeightOptions {
		labels = append(labels, a.t(opt.labelKey))
	}
	w := a.set.ui.FontWeight
	if w <= 0 {
		return labels
	}
	for _, opt := range fontWeightOptions {
		if opt.weight == w {
			return labels
		}
	}
	return append(labels, strconv.Itoa(w))
}

// fontWeightValue maps the current font weight dropdown label back to a weight value; unknown labels fall back to 0.
func (a *App) fontWeightValue(label string) int {
	for _, opt := range fontWeightOptions {
		if a.t(opt.labelKey) == label {
			return opt.weight
		}
	}
	if n, err := strconv.Atoi(strings.TrimSpace(label)); err == nil {
		return normalizeFontWeight(n)
	}
	return 0
}

// fontWeightLabel returns the dropdown label for a weight value in the current language.
func (a *App) fontWeightLabel(weight int) string {
	if weight <= 0 {
		return a.t(Label_Option_Default)
	}
	for _, opt := range fontWeightOptions {
		if opt.weight == weight {
			return a.t(opt.labelKey)
		}
	}
	return strconv.Itoa(weight)
}

// fontFamilyNames returns the system's available font family names (sorted).
func fontFamilyNames() []string {
	families := myui.FontFamilies()
	out := make([]string, 0, len(families))
	for _, f := range families {
		out = append(out, f.Name)
	}
	return out
}

// changeThemeColor switches the built-in theme color (persists immediately and applies hot).
func (a *App) changeThemeColor(idx int) {
	if idx < 0 || idx >= len(themeColors) {
		return
	}
	next := a.set.ui
	next.ThemeColor = themeColors[idx].ID
	a.applyUIPreferences(next)
}

// changeAppearanceMode switches the appearance mode (follow system/light/dark).
func (a *App) changeAppearanceMode(idx int) {
	next := a.set.ui
	next.Appearance = appearanceModeFromIndex(idx)
	a.applyUIPreferences(next)
}

// changeFontSelection applies a new font dropdown selection ("System Default" maps to an empty string).
func (a *App) changeFontSelection() {
	next := a.set.ui
	if a.set.fontSel == a.t(Label_Option_SystemDefault) {
		next.Font = ""
	} else {
		next.Font = a.set.fontSel
	}
	a.applyUIPreferences(next)
}

// changeFontSizeSelection applies a new font size dropdown selection (non-numeric labels count as following the default).
func (a *App) changeFontSizeSelection() {
	next := a.set.ui
	if n, err := strconv.Atoi(strings.TrimSpace(a.set.fontSizeSel)); err == nil && n > 0 {
		next.FontSize = float32(n)
	} else {
		next.FontSize = 0
	}
	a.applyUIPreferences(next)
}

// changeFontWeightSelection applies a new font weight dropdown selection.
func (a *App) changeFontWeightSelection() {
	next := a.set.ui
	next.FontWeight = a.fontWeightValue(a.set.fontWeightSel)
	a.applyUIPreferences(next)
}

// changeLineHeightSelection applies a new line height dropdown selection.
func (a *App) changeLineHeightSelection() {
	next := a.set.ui
	next.LineHeight = a.parseLineHeightSelection(a.set.lineHeightSel)
	a.applyUIPreferences(next)
}

// changeDensity applies the UI density.
func (a *App) changeDensity(idx int) {
	if idx < 0 || idx >= len(densityValues) {
		return
	}
	next := a.set.ui
	next.Density = densityValues[idx]
	a.applyUIPreferences(next)
}

// changeStatusBarMode applies the status bar mode.
func (a *App) changeStatusBarMode(idx int) {
	if idx < 0 || idx >= len(statusBarValues) {
		return
	}
	next := a.set.ui
	next.StatusBarMode = statusBarValues[idx]
	a.applyUIPreferences(next)
}

// applyUIPreferences persists and hot-applies display preferences; restores the previous selection on failure.
func (a *App) applyUIPreferences(next UIPreferences) {
	s := &a.set
	if err := a.changeUIPreferences(next); err != nil {
		s.err = fmt.Sprintf(a.t(Msg_AppearanceSaveFailed), err)
		s.msg = ""
		a.loadUIPreferences(s.ui)
		return
	}
	a.loadUIPreferences(a.currentUIPreferences())
	s.err = ""
	s.msg = a.t(Msg_AppearanceSaved)
}

// changeAutostart applies the autostart-on-login setting immediately.
func (a *App) changeAutostart(enabled bool) {
	if err := a.ctrl.SetAutostart(enabled); err != nil {
		a.set.autostart = !enabled
		a.set.err = fmt.Sprintf(a.t(Msg_AutostartSetFailed), err)
		return
	}
	a.set.msg = a.t(Msg_AutostartUpdated)
	a.set.err = ""
}

// saveSettings validates and saves non-live settings; display preferences go through their own immediate setters.
func (a *App) saveSettings() {
	s := &a.set
	s.err = ""
	s.msg = ""
	s.fieldErr = map[string]string{}

	intField := func(key, name, v string) (int, bool) {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			s.fieldErr[key] = fmt.Sprintf(a.t(Fmt_ErrNotInteger), name)
			return 0, false
		}
		return n, true
	}

	queueSize, ok := intField("queue_size", a.t(Label_Field_QueueSize), s.queueSize)
	if !ok {
		return
	}
	batchSize, ok := intField("batch_size", a.t(Label_Field_BatchSize), s.batchSize)
	if !ok {
		return
	}
	batchInterval, ok := intField("batch_interval", a.t(Label_Field_BatchInterval), s.batchInterval)
	if !ok {
		return
	}
	walPages, ok := intField("wal_pages", a.t(Label_Field_WALPages), s.walPages)
	if !ok {
		return
	}
	keepDays, ok := intField("log_keep_days", a.t(Label_Field_LogKeepDays), s.logKeepDays)
	if !ok {
		return
	}
	sqlTimeout, ok := intField("sql_timeout", a.t(Label_Field_SQLTimeoutGeneric), s.sqlTimeout)
	if !ok {
		return
	}
	maxRows, ok := intField("sql_max_rows", a.t(Label_Field_SQLMaxRows), s.sqlMaxRows)
	if !ok {
		return
	}
	logRows, ok := intField("log_viewer_rows", a.t(Label_Field_LogViewerRows), s.logViewerRows)
	if !ok {
		return
	}
	if logRows < config.MinLogViewerMaxRows || logRows > config.MaxLogViewerMaxRows {
		s.fieldErr["log_viewer_rows"] = fmt.Sprintf(a.t(Msg_LogViewerRowsInvalid),
			config.MinLogViewerMaxRows, config.MaxLogViewerMaxRows)
		return
	}
	maxSize, err := strconv.ParseFloat(strings.TrimSpace(s.maxSizeMB), 64)
	if err != nil {
		s.fieldErr["max_size"] = a.t(Msg_SizeThresholdInvalid)
		return
	}

	settings := Settings{
		QueueSize:         queueSize,
		BatchSize:         batchSize,
		BatchIntervalMS:   batchInterval,
		WALAutoCheckpoint: walPages,
		Cron:              strings.TrimSpace(s.cron),
		MaxSizeMB:         maxSize,
		LogLevel:          s.logLevel,
		LogKeepDays:       keepDays,
		SQLTimeoutSeconds: sqlTimeout,
		SQLMaxRows:        maxRows,
		LogViewerRows:     logRows,
		Language:          languageCode(s.languageIdx),
		UpdateChannel:     updateChannelValue(a.upd.channelIdx),
		UI:                a.currentUIPreferences(),
	}
	if err := a.ctrl.SaveSettings(settings); err != nil {
		s.err = err.Error()
		return
	}
	// The row limit takes effect immediately after saving: trims the existing list synchronously and frees memory of evicted rows.
	if a.trimRawRows(a.rawLogRowLimit()) {
		a.refreshRawVisible()
	}
	s.msg = a.t(Msg_SettingsSaved)
}
