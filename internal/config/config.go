// Package config reads, validates and persists the single configuration
// document (config.json). The file holds settings, the connection list and
// saved queries, and lives in the data root directory (<program dir>/data).
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"tcp-log-collector/internal/i18n"
	"tcp-log-collector/internal/storage"
)

// Defaults, from spec chapters 7 and 9.
const (
	DefaultQueueSize         = 10000
	DefaultBatchSize         = 500
	DefaultBatchIntervalMS   = 500
	DefaultCron              = "0 0 1 * *"
	DefaultMaxSizeMB         = 0 // disabled
	DefaultLogLevel          = "info"
	DefaultLogKeepDays       = 14
	DefaultWALAutoCheckpoint = 500
	DefaultSQLTimeoutSeconds = 30
	DefaultSQLMaxRows        = 10000
	DefaultLanguage          = i18n.DefaultLanguage
	// An empty DefaultThemeColor means the Onevra default accent color.
	DefaultThemeColor = ""
	// An empty DefaultUIFont means the system default font.
	DefaultUIFont = ""
	// A DefaultUIFontSize of 0 means follow the theme default font size.
	DefaultUIFontSize = 0.0
	// A DefaultUIFontWeight of 0 means follow the theme default font weight.
	DefaultUIFontWeight = 0
	// A DefaultUILineHeight of 0 means follow the theme default line height.
	DefaultUILineHeight = 0.0
	// MinUILineHeight / MaxUILineHeight are the valid range for the line height multiplier.
	MinUILineHeight = 1.0
	MaxUILineHeight = 2.0
	// DefaultUIAppearance is the default light appearance.
	DefaultUIAppearance = "light"
	// UpdateChannel selects which releases Settings → About offers: stable
	// skips prereleases and test version numbers; test accepts them.
	UpdateChannelStable  = "stable"
	UpdateChannelTest    = "test"
	DefaultUpdateChannel = UpdateChannelStable
	// Display-only settings: UI density, zebra rows, table view, tabular numbers and status bar mode.
	DefaultUIDensity        = "standard"
	DefaultUIZebraRows      = true
	DefaultUITableView      = false
	DefaultUITabularNumbers = true
	DefaultUIStatusBarMode  = "standard"

	// Maximum number of rows the Log Viewer keeps in memory (adjustable in Settings).
	// The upper bound matches the in-memory ring buffer so the UI never shows more
	// rows than can be traced back.
	DefaultLogViewerMaxRows = 500
	MinLogViewerMaxRows     = 50
	MaxLogViewerMaxRows     = 5000

	// ConfigFileName is the filename of the single configuration document
	// (located in the data root directory).
	ConfigFileName = "config.json"
	// ConfigVersion is the structure version of the configuration document; bump
	// it on structural changes and migrate in NormalizeAll.
	ConfigVersion = 4
)

// Valid values for UI density and status bar mode.
const (
	UIDensityCompact     = "compact"
	UIDensityStandard    = "standard"
	UIDensityComfortable = "comfortable"

	UIStatusBarStandard = "standard"
	UIStatusBarCompact  = "compact"
)

// Rotation is the rotation config shared by database files and raw packet logs.
type Rotation struct {
	Cron      string  `json:"cron"`
	MaxSizeMB float64 `json:"max_size_mb"`
}

// Log is the application log config.
type Log struct {
	Level    string `json:"level"`
	KeepDays int    `json:"keep_days"`
}

// SQLExplorer is the SQL query page config.
type SQLExplorer struct {
	TimeoutSeconds int `json:"timeout_seconds"`
	MaxRows        int `json:"max_rows"`
}

// LogViewer is the Log Viewer page config.
type LogViewer struct {
	// WriteToLog writes raw TCP packets to logs_*.log in the same format when true.
	WriteToLog bool `json:"write_to_log"`
	// MaxRows is the maximum number of rows kept by the list and the in-memory
	// buffer; the oldest rows are evicted beyond it.
	MaxRows int `json:"max_rows"`
}

// App is the complete structure of config.json: settings, connections and saved
// queries merged into one document; every change is written back atomically as
// a whole through this structure, so multiple files cannot overwrite each other.
type App struct {
	Version int `json:"version"`

	QueueSize         int         `json:"queue_size"`
	BatchSize         int         `json:"batch_size"`
	BatchIntervalMS   int         `json:"batch_interval_ms"`
	Rotation          Rotation    `json:"rotation"`
	Log               Log         `json:"log"`
	WALAutoCheckpoint int         `json:"wal_autocheckpoint"`
	SQLExplorer       SQLExplorer `json:"sql_explorer"`
	// LogViewer is the Log Viewer page config (whether raw packets are written
	// to a log file).
	LogViewer LogViewer `json:"log_viewer"`
	// Language is the UI language code; valid values are defined by the locale
	// registry in internal/i18n.
	Language string `json:"language"`
	// UpdateChannel is the update channel shown in Settings → About: "stable"
	// or "test".
	UpdateChannel string `json:"update_channel"`
	// ThemeColor is a built-in theme color ID (empty means the Onevra default accent color).
	ThemeColor string `json:"theme_color"`
	// UIFont is the UI font family (empty means the system default font).
	UIFont string `json:"ui_font"`
	// UIFontSize is the UI font size (0 means follow the theme default).
	UIFontSize float64 `json:"ui_font_size"`
	// UIFontWeight is the UI text weight (0 means follow the theme default; otherwise 100-900).
	UIFontWeight int `json:"ui_font_weight"`
	// UILineHeight is the line height multiplier (0 means follow the theme default; otherwise 1.0-2.0).
	UILineHeight float64 `json:"ui_line_height"`
	// UIAppearance is the appearance mode: "system" / "light" / "dark".
	UIAppearance string `json:"ui_appearance"`
	// UIDensity is the UI density: "compact" / "standard" / "comfortable".
	UIDensity string `json:"ui_density"`
	// UIZebraRows controls whether data lists/tables show zebra striping.
	UIZebraRows bool `json:"ui_zebra_rows"`
	// UITableView controls whether the log browser uses a table view with resizable columns.
	UITableView bool `json:"ui_table_view"`
	// UITabularNumbers controls whether numbers use tabular (monospaced) figures.
	UITabularNumbers bool `json:"ui_tabular_numbers"`
	// UIStatusBarMode is the status bar mode: "standard" / "compact".
	UIStatusBarMode string `json:"ui_status_bar_mode"`

	// Connections is the list of TCP connections.
	Connections Connections `json:"connections"`
	// SavedQueries holds the common queries saved in SQL Explorer (names are unique, case-insensitively).
	SavedQueries []SavedQuery `json:"saved_queries"`
	// Variables is the Variables page config (PLC tabs / connections / variables).
	Variables Variables `json:"variables"`
	// SQLSession stores the SQL Explorer Basic/Advanced workspace between runs.
	// It never contains query results or result tabs.
	SQLSession *SQLSession `json:"sql_session,omitempty"`
}

// Default returns the default config.
func Default() App {
	return App{
		Version:         ConfigVersion,
		QueueSize:       DefaultQueueSize,
		BatchSize:       DefaultBatchSize,
		BatchIntervalMS: DefaultBatchIntervalMS,
		Rotation: Rotation{
			Cron:      DefaultCron,
			MaxSizeMB: DefaultMaxSizeMB,
		},
		Log: Log{
			Level:    DefaultLogLevel,
			KeepDays: DefaultLogKeepDays,
		},
		WALAutoCheckpoint: DefaultWALAutoCheckpoint,
		SQLExplorer: SQLExplorer{
			TimeoutSeconds: DefaultSQLTimeoutSeconds,
			MaxRows:        DefaultSQLMaxRows,
		},
		LogViewer: LogViewer{
			MaxRows: DefaultLogViewerMaxRows,
		},
		Language:      DefaultLanguage,
		UpdateChannel: DefaultUpdateChannel,
		ThemeColor:    DefaultThemeColor,
		UIFont:        DefaultUIFont,
		UIFontSize:    DefaultUIFontSize,
		UIFontWeight:  DefaultUIFontWeight,
		UILineHeight:  DefaultUILineHeight,
		UIAppearance:  DefaultUIAppearance,

		UIDensity:        DefaultUIDensity,
		UIZebraRows:      DefaultUIZebraRows,
		UITableView:      DefaultUITableView,
		UITabularNumbers: DefaultUITabularNumbers,
		UIStatusBarMode:  DefaultUIStatusBarMode,

		Connections: Connections{
			Version: ConnectionsVersion,
			Items:   []Connection{},
		},
		SavedQueries: []SavedQuery{},
		Variables: Variables{
			Version: VariablesVersion,
			Tabs:    []VarTab{},
		},
	}
}

// Clone returns a deep copy with independent slices, so a caller modifying an
// in-memory snapshot does not interfere with what is written to disk.
func (a App) Clone() App {
	c := a
	c.Connections.Items = append([]Connection(nil), a.Connections.Items...)
	c.SavedQueries = append([]SavedQuery(nil), a.SavedQueries...)
	c.Variables = a.Variables.Clone()
	if a.SQLSession != nil {
		s := a.SQLSession.Clone()
		c.SQLSession = &s
	}
	return c
}

// NormalizeLanguage normalizes a language code to a code in the locale registry;
// unknown values fall back to the default language.
func NormalizeLanguage(s string) string {
	return i18n.Normalize(s)
}

// NormalizeUpdateChannel returns the stable or test update channel; unknown
// values fall back to stable. "beta" is the old name of the test channel.
func NormalizeUpdateChannel(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case UpdateChannelTest, "beta":
		return UpdateChannelTest
	default:
		return UpdateChannelStable
	}
}

// ValidUIFontWeight reports whether the weight is valid: 0 means follow the
// theme default, anything else must be within 100-900.
func ValidUIFontWeight(w int) bool {
	return w == 0 || (w >= 100 && w <= 900)
}

// ValidUILineHeight reports whether the line height multiplier is valid: 0 means
// follow the theme default, anything else must be within 1.0-2.0.
func ValidUILineHeight(h float64) bool {
	return h == 0 || (h >= MinUILineHeight && h <= MaxUILineHeight)
}

// ValidLogViewerMaxRows reports whether the Log Viewer row limit is within the
// allowed range.
func ValidLogViewerMaxRows(n int) bool {
	return n >= MinLogViewerMaxRows && n <= MaxLogViewerMaxRows
}

// ValidUIDensity reports whether the UI density is valid.
func ValidUIDensity(v string) bool {
	switch v {
	case UIDensityCompact, UIDensityStandard, UIDensityComfortable:
		return true
	}
	return false
}

// ValidUIStatusBarMode reports whether the status bar mode is valid.
func ValidUIStatusBarMode(v string) bool {
	switch v {
	case UIStatusBarStandard, UIStatusBarCompact:
		return true
	}
	return false
}

// NormalizeUIDensity normalizes the UI density to a valid value; empty/invalid
// values fall back to the default, and a non-empty invalid value also returns
// false so the caller can record a warning.
func NormalizeUIDensity(v string) (string, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return DefaultUIDensity, true
	}
	if ValidUIDensity(v) {
		return v, true
	}
	return DefaultUIDensity, false
}

// NormalizeUIStatusBarMode normalizes the status bar mode to a valid value.
func NormalizeUIStatusBarMode(v string) (string, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return DefaultUIStatusBarMode, true
	}
	if ValidUIStatusBarMode(v) {
		return v, true
	}
	return DefaultUIStatusBarMode, false
}

// applyUIv2Defaults fills in the new display fields for old documents with
// config version < 2. Bools that default to true must be assigned here and
// cannot rely on the Go zero value.
func (a *App) applyUIv2Defaults() {
	a.UIDensity = DefaultUIDensity
	a.UIZebraRows = DefaultUIZebraRows
	a.UITableView = DefaultUITableView
	a.UITabularNumbers = DefaultUITabularNumbers
	a.UIStatusBarMode = DefaultUIStatusBarMode
}

// Load reads <path> (usually <data root>/config.json). If the file does not
// exist, it writes the default config and returns it; the returned warnings
// describe invalid fields that were rolled back to defaults.
func Load(path string) (App, []string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return App{}, nil, fmt.Errorf("read %s: %w", path, err)
		}
		cfg := Default()
		if err := Save(path, cfg); err != nil {
			return cfg, nil, err
		}
		return cfg, nil, nil
	}
	var cfg App
	if err := json.Unmarshal(data, &cfg); err != nil {
		return App{}, nil, fmt.Errorf("parse %s: %w", path, err)
	}
	warnings := cfg.Normalize()
	return cfg, warnings, nil
}

// Save atomically writes config.json (temp file + rename).
func Save(path string, cfg App) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config dir %s: %w", dir, err)
	}
	if cfg.Version == 0 {
		cfg.Version = ConfigVersion
	}
	if cfg.Connections.Version == 0 {
		cfg.Connections.Version = ConnectionsVersion
	}
	if cfg.Connections.Items == nil {
		cfg.Connections.Items = []Connection{}
	}
	if cfg.SavedQueries == nil {
		cfg.SavedQueries = []SavedQuery{}
	}
	if cfg.Variables.Version == 0 {
		cfg.Variables.Version = VariablesVersion
	}
	if cfg.Variables.Tabs == nil {
		cfg.Variables.Tabs = []VarTab{}
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

// Normalize falls back to defaults for zero/invalid settings and returns the
// corresponding warnings.
func (a *App) Normalize() []string {
	var warnings []string
	// Fill in defaults for the fields added in v2 based on the old version
	// number; an explicit false saved by the user in a v2 document is preserved.
	if a.Version < 2 {
		a.applyUIv2Defaults()
	}
	fixInt := func(name string, v *int, def, min int) {
		if *v < min {
			warnings = append(warnings, fmt.Sprintf("%s=%d is invalid, fell back to %d", name, *v, def))
			*v = def
		}
	}
	fixInt("queue_size", &a.QueueSize, DefaultQueueSize, 1)
	fixInt("batch_size", &a.BatchSize, DefaultBatchSize, 1)
	fixInt("batch_interval_ms", &a.BatchIntervalMS, DefaultBatchIntervalMS, 1)
	fixInt("wal_autocheckpoint", &a.WALAutoCheckpoint, DefaultWALAutoCheckpoint, 1)
	fixInt("log.keep_days", &a.Log.KeepDays, DefaultLogKeepDays, 1)
	fixInt("sql_explorer.timeout_seconds", &a.SQLExplorer.TimeoutSeconds, DefaultSQLTimeoutSeconds, 1)
	fixInt("sql_explorer.max_rows", &a.SQLExplorer.MaxRows, DefaultSQLMaxRows, 1)
	if !ValidLogViewerMaxRows(a.LogViewer.MaxRows) {
		warnings = append(warnings, fmt.Sprintf("log_viewer.max_rows=%d is invalid, fell back to %d",
			a.LogViewer.MaxRows, DefaultLogViewerMaxRows))
		a.LogViewer.MaxRows = DefaultLogViewerMaxRows
	}

	if a.Rotation.MaxSizeMB < 0 {
		warnings = append(warnings, fmt.Sprintf("rotation.max_size_mb=%.3f is invalid, fell back to 0 (disabled)", a.Rotation.MaxSizeMB))
		a.Rotation.MaxSizeMB = 0
	}
	if a.Rotation.Cron == "" {
		a.Rotation.Cron = DefaultCron
	} else if _, err := storage.ParseCron(a.Rotation.Cron); err != nil {
		warnings = append(warnings, fmt.Sprintf("rotation.cron=%q is invalid (%v), fell back to %q", a.Rotation.Cron, err, DefaultCron))
		a.Rotation.Cron = DefaultCron
	}

	if a.Language == "" {
		a.Language = DefaultLanguage
	} else if code, ok := i18n.Resolve(a.Language); ok {
		// Normalize case, underscore and subtag differences (e.g. en-US) to the
		// language codes in the registry.
		a.Language = code
	} else {
		warnings = append(warnings, fmt.Sprintf("language=%q is invalid, fell back to %q", a.Language, DefaultLanguage))
		a.Language = DefaultLanguage
	}

	switch strings.ToLower(strings.TrimSpace(a.UpdateChannel)) {
	case UpdateChannelStable:
		a.UpdateChannel = UpdateChannelStable
	case UpdateChannelTest, "beta":
		a.UpdateChannel = UpdateChannelTest
	default:
		if strings.TrimSpace(a.UpdateChannel) != "" {
			warnings = append(warnings, fmt.Sprintf("update_channel=%q is invalid, fell back to %q", a.UpdateChannel, DefaultUpdateChannel))
		}
		a.UpdateChannel = DefaultUpdateChannel
	}

	if a.Log.Level == "" {
		a.Log.Level = DefaultLogLevel
	} else {
		switch strings.ToLower(strings.TrimSpace(a.Log.Level)) {
		case "debug", "info", "warn", "warning", "error":
		default:
			warnings = append(warnings, fmt.Sprintf("log.level=%q is invalid, fell back to %q", a.Log.Level, DefaultLogLevel))
			a.Log.Level = DefaultLogLevel
		}
	}

	a.ThemeColor = strings.TrimSpace(a.ThemeColor)
	a.UIFont = strings.TrimSpace(a.UIFont)
	if a.UIFontSize < 0 || a.UIFontSize > 100 {
		warnings = append(warnings, fmt.Sprintf("ui_font_size=%.1f is invalid, fell back to 0 (follow default)", a.UIFontSize))
		a.UIFontSize = DefaultUIFontSize
	}
	if !ValidUIFontWeight(a.UIFontWeight) {
		warnings = append(warnings, fmt.Sprintf("ui_font_weight=%d is invalid, fell back to 0 (follow default)", a.UIFontWeight))
		a.UIFontWeight = DefaultUIFontWeight
	}
	if !ValidUILineHeight(a.UILineHeight) {
		warnings = append(warnings, fmt.Sprintf("ui_line_height=%.2f is invalid, fell back to 0 (follow default)", a.UILineHeight))
		a.UILineHeight = DefaultUILineHeight
	}
	// An empty appearance uses the default light mode; an explicit system is kept
	// as system (old configs must not be rewritten).
	switch mode := strings.ToLower(strings.TrimSpace(a.UIAppearance)); mode {
	case "light", "dark", "system":
		a.UIAppearance = mode
	case "":
		a.UIAppearance = DefaultUIAppearance
	default:
		warnings = append(warnings, fmt.Sprintf("ui_appearance=%q is invalid, fell back to %q", a.UIAppearance, DefaultUIAppearance))
		a.UIAppearance = DefaultUIAppearance
	}
	if d, ok := NormalizeUIDensity(a.UIDensity); ok {
		a.UIDensity = d
	} else {
		warnings = append(warnings, fmt.Sprintf("ui_density=%q is invalid, fell back to %q", a.UIDensity, DefaultUIDensity))
		a.UIDensity = d
	}
	if m, ok := NormalizeUIStatusBarMode(a.UIStatusBarMode); ok {
		a.UIStatusBarMode = m
	} else {
		warnings = append(warnings, fmt.Sprintf("ui_status_bar_mode=%q is invalid, fell back to %q", a.UIStatusBarMode, DefaultUIStatusBarMode))
		a.UIStatusBarMode = m
	}
	if a.SQLSession != nil {
		warnings = append(warnings, a.SQLSession.Normalize()...)
	}
	return warnings
}

// NormalizeAll normalizes the whole configuration document: version, settings,
// connections and saved queries. It returns the warnings and whether a write
// back is needed; the caller writes back once at startup.
func (a *App) NormalizeAll() ([]string, bool) {
	var warnings []string
	dirty := false

	// Run Normalize under the old version number first (the fields added in v2
	// need the old version check), then bump the version.
	switch {
	case a.Version == 0:
		dirty = true
	case a.Version > ConfigVersion:
		warnings = append(warnings, fmt.Sprintf("config version %d is newer than the supported %d; unknown fields will be ignored", a.Version, ConfigVersion))
	case a.Version < ConfigVersion:
		warnings = append(warnings, fmt.Sprintf("config version %d upgraded to %d", a.Version, ConfigVersion))
	}

	if warns := a.Normalize(); len(warns) > 0 {
		warnings = append(warnings, warns...)
		dirty = true
	}

	if a.Version < ConfigVersion {
		a.Version = ConfigVersion
		dirty = true
	}

	if a.Connections.Version == 0 {
		a.Connections.Version = ConnectionsVersion
		dirty = true
	}
	if warns := a.Connections.Normalize(); len(warns) > 0 {
		warnings = append(warnings, warns...)
		dirty = true
	}
	// Historical configs may contain duplicate names: append sequence numbers
	// automatically to avoid a failed start (new connections are still validated
	// strictly).
	if warns := EnsureUniqueNames(a.Connections.Items); len(warns) > 0 {
		warnings = append(warnings, warns...)
		dirty = true
	}
	if a.Connections.Items == nil {
		a.Connections.Items = []Connection{}
		dirty = true
	}

	queries, warns, changed := NormalizeSavedQueries(a.SavedQueries)
	if changed {
		dirty = true
	}
	if len(warns) > 0 {
		warnings = append(warnings, warns...)
	}
	a.SavedQueries = queries

	if warns := a.Variables.Normalize(); len(warns) > 0 {
		warnings = append(warnings, warns...)
		dirty = true
	}

	return warnings, dirty
}
