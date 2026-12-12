package ui

import (
	"strings"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/theme"

	"tcp-log-collector/internal/config"
)

// This file implements the "appearance" settings:
//   - Built-in theme colors (modeled on mixmusic's built-in theme config): each theme color
//     derives a complete light/dark palette from the accent color (background/surface/hover/
//     pressed/border/text/muted text/accent shades/selection/focus ring all coordinate with
//     the theme color), instead of merely overlaying an accent color;
//   - Appearance mode (follow system/light/dark): hot-switched via mygo.Theme.SetSource,
//     which can force dark mode;
//   - Font/font size/weight/line spacing hot-swap.
//
// App.Theme runs every frame as the Shell's Theme callback, so appearance changes take effect on the next frame.

// ThemeColor is a built-in theme color: one accent color each for light/dark appearance
// (brightened in dark mode to preserve contrast, matching Onevra's approach); the whole palette is derived from the accent.
type ThemeColor struct {
	ID    string
	Name  string // English key, translated via a.t when displayed (see internal/i18n/locales/*.json)
	Light string
	Dark  string
}

// themeColors is the list of built-in theme colors; the first entry is the Onevra default (keeps Onevra's original palette).
var themeColors = []ThemeColor{
	{ID: "", Name: Label_Color_Default, Light: "#bd481b", Dark: "#ed986e"},
	{ID: "blue", Name: Label_Color_Blue, Light: "#2563eb", Dark: "#60a5fa"},
	{ID: "cyan", Name: Label_Color_Cyan, Light: "#0891b2", Dark: "#22d3ee"},
	{ID: "green", Name: Label_Color_Green, Light: "#059669", Dark: "#34d399"},
	{ID: "violet", Name: Label_Color_Violet, Light: "#7c3aed", Dark: "#a78bfa"},
	{ID: "rose", Name: Label_Color_Rose, Light: "#e11d48", Dark: "#fb7185"},
	{ID: "orange", Name: Label_Color_Orange, Light: "#ea580c", Dark: "#fb923c"},
	{ID: "slate", Name: Label_Color_Slate, Light: "#475569", Dark: "#94a3b8"},
}

// themeColorByID returns the built-in theme color; unknown IDs fall back to the default.
func themeColorByID(id string) ThemeColor {
	for _, tc := range themeColors {
		if tc.ID == id {
			return tc
		}
	}
	return themeColors[0]
}

// ValidThemeColor reports whether id is a built-in theme color (an empty string means default and is valid).
func ValidThemeColor(id string) bool {
	for _, tc := range themeColors {
		if tc.ID == id {
			return true
		}
	}
	return false
}

// ValidUIFont reports whether the font family is available (an empty string means the system default font and is valid).
func ValidUIFont(family string) bool {
	if family == "" {
		return true
	}
	for _, f := range myui.FontFamilies() {
		if f.Name == family {
			return true
		}
	}
	return false
}

// normalizeFontWeight clamps the font weight to a valid value: 0 (follow the theme) or 100–900;
// anything else falls back to 0.
func normalizeFontWeight(w int) int {
	if !config.ValidUIFontWeight(w) {
		return config.DefaultUIFontWeight
	}
	return w
}

// normalizeLineHeight clamps the line height multiplier to a valid value: 0 (follow the theme) or 1.0–2.0;
// anything else falls back to 0.
func normalizeLineHeight(h float32) float32 {
	if !config.ValidUILineHeight(float64(h)) {
		return float32(config.DefaultUILineHeight)
	}
	return h
}

// Appearance modes (values accepted by mygo.Theme.SetSource).
const (
	appearanceSystem = "system"
	appearanceLight  = "light"
	appearanceDark   = "dark"
)

// ValidAppearance reports whether the appearance mode is valid (exactly three values; arbitrary
// illegal strings are no longer normalized to system).
func ValidAppearance(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case appearanceSystem, appearanceLight, appearanceDark:
		return true
	}
	return false
}

func normalizeAppearanceMode(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case appearanceLight:
		return appearanceLight
	case appearanceDark:
		return appearanceDark
	case appearanceSystem:
		return appearanceSystem
	default:
		return config.DefaultUIAppearance
	}
}

// normalizeDensity / normalizeStatusBarMode clamp the enums to valid values.
func normalizeDensity(s string) string {
	v, _ := config.NormalizeUIDensity(s)
	return v
}

func normalizeStatusBarMode(s string) string {
	v, _ := config.NormalizeUIStatusBarMode(s)
	return v
}

// densitySpacing maps UI density to theme Spacing (the common unit for controls/row heights).
func densitySpacing(density string) float32 {
	switch normalizeDensity(density) {
	case config.UIDensityCompact:
		return 3
	case config.UIDensityComfortable:
		return 5
	default:
		return 4
	}
}

// normalizeUIPreferences clamps display preferences from any source to persistable, renderable values.
func normalizeUIPreferences(p UIPreferences) UIPreferences {
	p.ThemeColor = strings.TrimSpace(p.ThemeColor)
	if p.ThemeColor != "" && !ValidThemeColor(p.ThemeColor) {
		p.ThemeColor = ""
	}
	p.Font = strings.TrimSpace(p.Font)
	if p.Font != "" && !ValidUIFont(p.Font) {
		p.Font = ""
	}
	if p.FontSize < 0 || p.FontSize > 100 {
		p.FontSize = 0
	}
	p.FontWeight = normalizeFontWeight(p.FontWeight)
	p.LineHeight = normalizeLineHeight(p.LineHeight)
	p.Appearance = normalizeAppearanceMode(p.Appearance)
	p.Density = normalizeDensity(p.Density)
	p.StatusBarMode = normalizeStatusBarMode(p.StatusBarMode)
	return p
}

// preferencesFromSettings extracts display preferences from a Controller snapshot.
func preferencesFromSettings(s Settings) UIPreferences {
	return normalizeUIPreferences(s.UI)
}

// appearance is the current appearance state; initial values are read from config on the first frame,
// then hot-updated by changeUIPreferences on the Settings page.
type appearance struct {
	ready bool
	prefs UIPreferences
}

// currentUIPreferences returns the currently effective display preferences (read from config on the first frame).
func (a *App) currentUIPreferences() UIPreferences {
	a.initAppearance()
	return a.appear.prefs
}

// ApplyThemeSource applies the appearance mode to mygo (including native chrome).
// SetSource dispatches to the main thread internally, so it can be called from any goroutine.
func ApplyThemeSource(mode string) {
	switch normalizeAppearanceMode(mode) {
	case appearanceLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	case appearanceDark:
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

// Theme is the Shell's Theme callback: overlays appearance settings on the Onevra palette.
func (a *App) Theme(c *myui.Context) *myui.Theme {
	t := theme.Onevra(c)
	a.applyAppearance(c, t)
	// Every popup menu — the result table's header and cell menus, the log viewer's copy menu, and
	// the text inputs' editing menu — is drawn in the window with the app's theme. The system's own
	// menu styling would stand out beside the rest of the UI. The Shell calls this hook every frame,
	// so the setting is in force for every region and every menu.
	c.SetMenuPresentation(myui.PopoverMenus)
	return t
}

// initAppearance reads appearance state from config on the first frame and sets the mygo
// light/dark source from the persisted appearance mode (which can force dark mode).
func (a *App) initAppearance() {
	if a.appear.ready {
		return
	}
	a.appear = appearance{ready: true, prefs: preferencesFromSettings(a.ctrl.Settings())}
	a.applyThemeSource()
}

// applyThemeSource applies the appearance mode to mygo (also affecting native chrome).
// Skipped on the windowless (test) path.
func (a *App) applyThemeSource() {
	if a.win == nil {
		return
	}
	ApplyThemeSource(a.appear.prefs.Appearance)
}

// applyAppearance overlays the theme color palette, font, and density on the Onevra base palette.
func (a *App) applyAppearance(c *myui.Context, t *myui.Theme) {
	a.initAppearance()
	p := a.appear.prefs
	if tc := themeColorByID(p.ThemeColor); tc.ID != "" {
		applyPalette(t, tc)
	}
	if p.Font != "" {
		t.Font = p.Font
	}
	if p.FontSize > 0 {
		t.FontSize = p.FontSize
	}
	t.Spacing = densitySpacing(p.Density)
}

// applyTextMetrics overlays the current appearance's font weight and line height multiplier on the region root element.
// mygo.Theme only carries font family and size, with no weight/line-height fields; mygo text styles inherit
// along the ancestor chain, so setting FontWeight/LineHeight on the region root applies to all text in that
// subtree that does not explicitly specify them (elements with explicit Bold etc. keep their own settings).
func (a *App) applyTextMetrics(el myui.Element) myui.Element {
	a.initAppearance()
	if a.appear.prefs.FontWeight > 0 {
		el = el.FontWeight(a.appear.prefs.FontWeight)
	}
	if a.appear.prefs.LineHeight > 0 {
		el = el.LineHeight(a.appear.prefs.LineHeight)
	}
	return el
}

// palette is the complete set of colors derived from a theme color.
type palette struct {
	Background     myui.Color
	Surface        myui.Color
	SurfaceHover   myui.Color
	SurfacePressed myui.Color
	Border         myui.Color
	Text           myui.Color
	TextMuted      myui.Color
	Accent         myui.Color
	AccentHover    myui.Color
	AccentPressed  myui.Color
	AccentText     myui.Color
	Selection      myui.Color
	Focus          myui.Color
	Scrollbar      myui.Color
}

// applyPalette overrides the Onevra base palette with the theme color's full light/dark palette.
// The Danger/Warning/Success semantic colors keep the Onevra base values and do not change with the theme color.
func applyPalette(t *myui.Theme, tc ThemeColor) {
	accent := myui.Hex(tc.Light)
	if t.Dark {
		accent = myui.Hex(tc.Dark)
	}
	p := paletteFrom(accent, t.Dark)
	t.Background = p.Background
	t.Surface = p.Surface
	t.SurfaceHover = p.SurfaceHover
	t.SurfacePressed = p.SurfacePressed
	t.Border = p.Border
	t.Text = p.Text
	t.TextMuted = p.TextMuted
	t.Accent = p.Accent
	t.AccentHover = p.AccentHover
	t.AccentPressed = p.AccentPressed
	t.AccentText = p.AccentText
	t.Selection = p.Selection
	t.Focus = p.Focus
	t.Scrollbar = p.Scrollbar
	t.Radius = 8
}

// paletteFrom derives the complete palette from the accent color:
//   - Light: a near-white base tinted with a small amount of the accent hue, with text in a
//     darkened ink of the same hue;
//   - Dark: a charcoal base tinted with the accent hue and brightened by level (surface > hover >
//     pressed > border), matching the hierarchy of Onevra DarkPalette.
func paletteFrom(accent myui.Color, dark bool) palette {
	white := myui.RGB(255, 255, 255)
	black := myui.RGB(0, 0, 0)
	if !dark {
		text := accent.Mix(black, 0.78)
		return palette{
			Background:     white.Mix(accent, 0.06),
			Surface:        white.Mix(accent, 0.03),
			SurfaceHover:   white.Mix(accent, 0.14),
			SurfacePressed: white.Mix(accent, 0.22),
			Border:         white.Mix(accent, 0.18).Mix(black, 0.05),
			Text:           text,
			TextMuted:      accent.Mix(black, 0.50),
			Accent:         accent,
			AccentHover:    accent.Mix(black, 0.12),
			AccentPressed:  accent.Mix(black, 0.25),
			AccentText:     white,
			Selection:      accent.Alpha(0.22),
			Focus:          accent.Alpha(0.55),
			Scrollbar:      text.Alpha(0.30),
		}
	}
	// Dark hierarchy: start from the Onevra charcoal base, tint with the accent hue, and brighten level by level.
	tint := func(step float32) myui.Color {
		return myui.Hex("#211f1c").Mix(accent, 0.06).Mix(white, step)
	}
	text := myui.Hex("#eeeae2").Mix(accent, 0.04)
	return palette{
		Background:     tint(0),
		Surface:        tint(0.035),
		SurfaceHover:   tint(0.075),
		SurfacePressed: tint(0.115),
		Border:         tint(0.19),
		Text:           text,
		TextMuted:      myui.Hex("#bdb6aa").Mix(accent, 0.05),
		Accent:         accent,
		AccentHover:    accent.Mix(white, 0.12),
		AccentPressed:  accent.Mix(black, 0.12),
		AccentText:     myui.Hex("#1f2937"),
		Selection:      accent.Alpha(0.24),
		Focus:          accent.Alpha(0.8),
		Scrollbar:      text.Alpha(0.35),
	}
}

// changeUIPreferences validates and persists display preferences, then hot-applies them on success;
// on a write failure it returns an error and does not replace the current visual state.
func (a *App) changeUIPreferences(next UIPreferences) error {
	next = normalizeUIPreferences(next)
	if err := a.ctrl.SetUIPreferences(next); err != nil {
		return err
	}
	oldMode := a.appear.prefs.Appearance
	a.appear = appearance{ready: true, prefs: next}
	if oldMode != next.Appearance {
		a.applyThemeSource()
	}
	return nil
}
