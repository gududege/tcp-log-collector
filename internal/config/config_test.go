package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// configPath returns the config.json path inside a temp directory.
func configPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), ConfigFileName)
}

func TestLoadCreatesDefaultConfig(t *testing.T) {
	path := configPath(t)
	cfg, warnings, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("default config should not produce warnings: %v", warnings)
	}
	if cfg.QueueSize != DefaultQueueSize || cfg.BatchSize != DefaultBatchSize {
		t.Errorf("default values mismatch: %+v", cfg)
	}
	if cfg.LogViewer.MaxRows != DefaultLogViewerMaxRows {
		t.Errorf("Log Viewer row default = %d, want %d", cfg.LogViewer.MaxRows, DefaultLogViewerMaxRows)
	}
	if cfg.Language != "en" {
		t.Errorf("default UI language = %q, want en", cfg.Language)
	}
	if cfg.Rotation.Cron != DefaultCron || cfg.Rotation.MaxSizeMB != 0 {
		t.Errorf("rotation defaults mismatch: %+v", cfg.Rotation)
	}
	if cfg.Version != ConfigVersion {
		t.Errorf("version = %d, want %d", cfg.Version, ConfigVersion)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("config.json was not created: %v", err)
	}
}

func TestLoadInvalidValuesFallback(t *testing.T) {
	path := configPath(t)
	raw := `{
		"queue_size": 0,
		"batch_size": -5,
		"batch_interval_ms": 0,
		"rotation": {"cron": "bad cron", "max_size_mb": -1},
		"log": {"level": "verbose", "keep_days": 0},
		"wal_autocheckpoint": 0,
		"sql_explorer": {"timeout_seconds": 0, "max_rows": -1}
	}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, warnings, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(warnings) < 8 {
		t.Errorf("expected several fallback warnings, got %d: %v", len(warnings), warnings)
	}
	if cfg.QueueSize != DefaultQueueSize || cfg.BatchSize != DefaultBatchSize ||
		cfg.BatchIntervalMS != DefaultBatchIntervalMS {
		t.Errorf("batch parameters were not rolled back: %+v", cfg)
	}
	if cfg.Rotation.Cron != DefaultCron || cfg.Rotation.MaxSizeMB != 0 {
		t.Errorf("rotation parameters were not rolled back: %+v", cfg.Rotation)
	}
	if cfg.Log.Level != DefaultLogLevel || cfg.Log.KeepDays != DefaultLogKeepDays {
		t.Errorf("log parameters were not rolled back: %+v", cfg.Log)
	}
	if cfg.WALAutoCheckpoint != DefaultWALAutoCheckpoint {
		t.Errorf("wal_autocheckpoint was not rolled back: %d", cfg.WALAutoCheckpoint)
	}
	if cfg.SQLExplorer.TimeoutSeconds != DefaultSQLTimeoutSeconds || cfg.SQLExplorer.MaxRows != DefaultSQLMaxRows {
		t.Errorf("SQL parameters were not rolled back: %+v", cfg.SQLExplorer)
	}
}

// TestNormalizeFontWeightAndLineHeight verifies the valid ranges and fallbacks
// for appearance weight/line height.
func TestNormalizeFontWeightAndLineHeight(t *testing.T) {
	cfg := Default()
	cfg.UIFontWeight = 50
	cfg.UILineHeight = 2.5
	warnings := cfg.Normalize()
	if cfg.UIFontWeight != DefaultUIFontWeight || cfg.UILineHeight != DefaultUILineHeight {
		t.Fatalf("out-of-range appearance parameters were not rolled back: weight=%d lineHeight=%.2f", cfg.UIFontWeight, cfg.UILineHeight)
	}
	if len(warnings) < 2 {
		t.Errorf("expected one warning each for weight and line height, got %v", warnings)
	}

	cfg = Default()
	cfg.UIFontWeight = 600
	cfg.UILineHeight = 1.4
	if warnings := cfg.Normalize(); len(warnings) != 0 {
		t.Errorf("valid weight/line height should not produce warnings: %v", warnings)
	}
	if cfg.UIFontWeight != 600 || cfg.UILineHeight != 1.4 {
		t.Errorf("valid values were overwritten: weight=%d lineHeight=%.2f", cfg.UIFontWeight, cfg.UILineHeight)
	}
}

// TestNormalizeLogViewerMaxRows verifies the valid range and fallback for the
// Log Viewer row limit.
func TestNormalizeLogViewerMaxRows(t *testing.T) {
	cfg := Default()
	cfg.LogViewer.MaxRows = 0
	if warnings := cfg.Normalize(); len(warnings) == 0 {
		t.Fatal("0 should produce a fallback warning")
	}
	if cfg.LogViewer.MaxRows != DefaultLogViewerMaxRows {
		t.Fatalf("0 was not rolled back to the default: %d", cfg.LogViewer.MaxRows)
	}

	cfg = Default()
	cfg.LogViewer.MaxRows = MaxLogViewerMaxRows
	if warnings := cfg.Normalize(); len(warnings) != 0 {
		t.Fatalf("valid upper bound should not produce warnings: %v", warnings)
	}
	if cfg.LogViewer.MaxRows != MaxLogViewerMaxRows {
		t.Fatalf("valid value was overwritten: %d", cfg.LogViewer.MaxRows)
	}
}

// TestNormalizeUpdateChannel verifies the default, valid values and fallback.
func TestNormalizeUpdateChannel(t *testing.T) {
	cfg := Default()
	cfg.UpdateChannel = ""
	if warnings := cfg.Normalize(); len(warnings) != 0 {
		t.Fatalf("empty channel should silently default: %v", warnings)
	}
	if cfg.UpdateChannel != DefaultUpdateChannel {
		t.Fatalf("empty channel = %q, want %q", cfg.UpdateChannel, DefaultUpdateChannel)
	}

	cfg = Default()
	cfg.UpdateChannel = "BETA"
	if warnings := cfg.Normalize(); len(warnings) != 0 {
		t.Fatalf("valid channel produced warnings: %v", warnings)
	}
	if cfg.UpdateChannel != UpdateChannelTest {
		t.Fatalf("channel = %q, want %q", cfg.UpdateChannel, UpdateChannelTest)
	}

	cfg = Default()
	cfg.UpdateChannel = "nightly"
	if warnings := cfg.Normalize(); len(warnings) == 0 {
		t.Fatal("invalid channel should produce a fallback warning")
	}
	if cfg.UpdateChannel != DefaultUpdateChannel {
		t.Fatalf("invalid channel = %q, want %q", cfg.UpdateChannel, DefaultUpdateChannel)
	}

	if got := NormalizeUpdateChannel(" beta "); got != UpdateChannelTest {
		t.Fatalf("NormalizeUpdateChannel(beta) = %q, want test", got)
	}
	if got := NormalizeUpdateChannel(" test "); got != UpdateChannelTest {
		t.Fatalf("NormalizeUpdateChannel(test) = %q", got)
	}
	if got := NormalizeUpdateChannel("other"); got != UpdateChannelStable {
		t.Fatalf("NormalizeUpdateChannel(other) = %q", got)
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	path := configPath(t)
	cfg := Default()
	cfg.QueueSize = 1234
	cfg.Rotation.Cron = "0 */6 * * *"
	cfg.Rotation.MaxSizeMB = 128.5
	cfg.Log.Level = "debug"
	cfg.Connections.Items = []Connection{{
		ID:                 "conn-1",
		Name:               "PLC A",
		Type:               ConnectionServer,
		LocalPort:          9000,
		Protocol:           DefaultProtocol,
		ReconnectInitialMS: DefaultReconnectInitialMS,
		ReconnectMaxMS:     DefaultReconnectMaxMS,
	}}
	cfg.SavedQueries = []SavedQuery{{Name: "recent errors", SQL: "SELECT * FROM logs_a", Kind: SavedQueryKindBasic}}

	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, warnings, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings: %v", warnings)
	}
	if got.QueueSize != 1234 || got.Rotation.Cron != "0 */6 * * *" ||
		got.Rotation.MaxSizeMB != 128.5 || got.Log.Level != "debug" {
		t.Errorf("round trip mismatch: %+v", got)
	}
	if len(got.Connections.Items) != 1 || got.Connections.Items[0].Name != "PLC A" {
		t.Errorf("connections did not survive the round trip: %+v", got.Connections)
	}
	if len(got.SavedQueries) != 1 || got.SavedQueries[0].Name != "recent errors" || got.SavedQueries[0].Kind != SavedQueryKindBasic {
		t.Errorf("saved queries did not survive the round trip: %+v", got.SavedQueries)
	}
}

func TestNormalizeAllMigratesVersionAndConnections(t *testing.T) {
	cfg := App{
		QueueSize: DefaultQueueSize,
		Rotation:  Rotation{Cron: DefaultCron},
		Log:       Log{Level: DefaultLogLevel, KeepDays: DefaultLogKeepDays},
		Connections: Connections{Items: []Connection{
			{ID: "c1", Name: "dup"},
			{ID: "c2", Name: "dup"},
		}},
		SavedQueries: []SavedQuery{{Name: "  q  ", SQL: " SELECT 1 "}, {Name: "Q", SQL: "SELECT 2"}},
	}
	warnings, dirty := cfg.NormalizeAll()
	if !dirty {
		t.Fatalf("should be marked as needing a write back")
	}
	if len(warnings) == 0 {
		t.Errorf("should produce normalization warnings")
	}
	if cfg.Version != ConfigVersion {
		t.Errorf("version was not upgraded: %d", cfg.Version)
	}
	if cfg.Connections.Version != ConnectionsVersion {
		t.Errorf("connections.version was not upgraded: %d", cfg.Connections.Version)
	}
	if cfg.Connections.Items[1].Name != "dup (2)" {
		t.Errorf("duplicate connection was not renamed: %+v", cfg.Connections.Items)
	}
	if len(cfg.SavedQueries) != 1 || cfg.SavedQueries[0].Name != "q" || cfg.SavedQueries[0].SQL != "SELECT 1" || cfg.SavedQueries[0].Kind != SavedQueryKindBasic {
		t.Errorf("saved queries were not normalized: %+v", cfg.SavedQueries)
	}
}

func TestUIV2DefaultsAndLegacyMigration(t *testing.T) {
	for _, tc := range []struct {
		name       string
		version    int
		appearance string
	}{
		{name: "v0 empty appearance uses light", version: 0, appearance: ""},
		{name: "v1 explicit system is preserved", version: 1, appearance: "system"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := configPath(t)
			raw := fmt.Sprintf(`{"version":%d,"ui_appearance":%q}`, tc.version, tc.appearance)
			if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
				t.Fatal(err)
			}
			cfg, _, err := Load(path)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			wantAppearance := DefaultUIAppearance
			if tc.appearance != "" {
				wantAppearance = tc.appearance
			}
			if cfg.UIAppearance != wantAppearance || cfg.UIDensity != DefaultUIDensity ||
				!cfg.UIZebraRows || cfg.UITableView || !cfg.UITabularNumbers ||
				cfg.UIStatusBarMode != DefaultUIStatusBarMode {
				t.Fatalf("old config UI defaults migrated incorrectly: %+v", cfg)
			}
			if _, dirty := cfg.NormalizeAll(); !dirty || cfg.Version != ConfigVersion {
				t.Fatalf("old config should be upgraded to v2: version=%d dirty=%v", cfg.Version, dirty)
			}
		})
	}
}

func TestUIV2ExplicitFalseAndInvalidEnums(t *testing.T) {
	path := configPath(t)
	cfg := Default()
	cfg.UIAppearance = "system"
	cfg.UIZebraRows = false
	cfg.UITabularNumbers = false
	cfg.UIDensity = UIDensityComfortable
	cfg.UIStatusBarMode = UIStatusBarCompact
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, warnings, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("valid v2 config should not be rolled back: %v", warnings)
	}
	if got.UIAppearance != "system" || got.UIZebraRows || got.UITabularNumbers ||
		got.UIDensity != UIDensityComfortable || got.UIStatusBarMode != UIStatusBarCompact {
		t.Fatalf("explicit v2 UI values were overwritten: %+v", got)
	}

	got.UIDensity = "huge"
	got.UIStatusBarMode = "hidden"
	got.UIAppearance = "sepia"
	warnings = got.Normalize()
	if got.UIDensity != DefaultUIDensity || got.UIStatusBarMode != DefaultUIStatusBarMode ||
		got.UIAppearance != DefaultUIAppearance || len(warnings) != 3 {
		t.Fatalf("invalid UI enums were not rolled back correctly: %+v warnings=%v", got, warnings)
	}
}

func TestLoadCorruptFileReturnsError(t *testing.T) {
	path := configPath(t)
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(path); err == nil {
		t.Fatalf("a corrupt config should return an error")
	}
}

func TestResolvePaths(t *testing.T) {
	root := t.TempDir()
	paths, err := ResolvePaths(root)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if paths.Root != root {
		t.Errorf("Root = %q, want %q", paths.Root, root)
	}
	if paths.ConfigFile != filepath.Join(root, ConfigFileName) {
		t.Errorf("ConfigFile = %q", paths.ConfigFile)
	}
	if paths.AppLogDir != filepath.Join(root, "app-logs") {
		t.Errorf("AppLogDir = %q", paths.AppLogDir)
	}
	if paths.DataLogDir != filepath.Join(root, "logs") {
		t.Errorf("DataLogDir = %q", paths.DataLogDir)
	}
	if err := paths.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	for _, d := range []string{paths.Root, paths.AppLogDir, paths.DataLogDir} {
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			t.Errorf("directory was not created: %s", d)
		}
	}
}

func TestDefaultRootUnderExecutable(t *testing.T) {
	root, err := DefaultRoot()
	if err != nil {
		t.Fatalf("DefaultRoot: %v", err)
	}
	if !filepath.IsAbs(root) || filepath.Base(root) != "data" {
		t.Fatalf("default data root mismatch: %q", root)
	}
}

func TestLanguageNormalizationUsesRegistry(t *testing.T) {
	cases := []struct{ in, want string }{
		{"zh", "zh"}, {"ZH", "zh"}, {"zh-CN", "zh"},
		{"en", "en"}, {"EN_us", "en"}, {"en-GB", "en"},
		{"ja", DefaultLanguage}, {"", DefaultLanguage}, {"english", DefaultLanguage},
	}
	for _, tc := range cases {
		if got := NormalizeLanguage(tc.in); got != tc.want {
			t.Errorf("NormalizeLanguage(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLoadLanguageSubtagAndUnknownFallback(t *testing.T) {
	path := configPath(t)
	if err := os.WriteFile(path, []byte(`{"language": "en-GB"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, warnings, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Language != "en" {
		t.Errorf("a language code with a subtag should normalize to en, got %q", cfg.Language)
	}
	for _, w := range warnings {
		if strings.Contains(w, "language") {
			t.Errorf("a valid language code should not produce a fallback warning: %q", w)
		}
	}

	path2 := configPath(t)
	if err := os.WriteFile(path2, []byte(`{"language": "ja-JP"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg2, warnings2, err := Load(path2)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg2.Language != DefaultLanguage {
		t.Errorf("unknown language should fall back to %q, got %q", DefaultLanguage, cfg2.Language)
	}
	warned := false
	for _, w := range warnings2 {
		if strings.Contains(w, "language") {
			warned = true
		}
	}
	if !warned {
		t.Errorf("unknown language fallback should produce a warning: %v", warnings2)
	}
}
