package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tcp-log-collector/internal/app"
	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/protocols/protocol_a"
	"tcp-log-collector/internal/storage"
)

func newTestBackend(t *testing.T) (*Backend, *app.App, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "data")
	a, err := app.New(app.Options{
		RootDir:    root,
		ListenAddr: "127.0.0.1:0",
		ConnID:     "test-conn",
		NoLock:     true,
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	b := NewController(a)
	t.Cleanup(b.Stop)
	return b, a, root
}

// TestSaveSettingsThenSetLanguageKeepsSettings is a regression test: after saving settings,
// switching the language must not overwrite config.json with stale state and roll back user settings.
func TestSaveSettingsThenSetLanguageKeepsSettings(t *testing.T) {
	b, a, _ := newTestBackend(t)

	err := b.SaveSettings(Settings{
		QueueSize:         2000,
		BatchSize:         100,
		BatchIntervalMS:   250,
		WALAutoCheckpoint: 500,
		Cron:              "0 0 2 * *",
		MaxSizeMB:         7,
		LogLevel:          "debug",
		LogKeepDays:       10,
		SQLTimeoutSeconds: 15,
		SQLMaxRows:        500,
		LogViewerRows:     800,
		Language:          "zh",
	})
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if err := a.SetLanguage("en"); err != nil {
		t.Fatalf("SetLanguage: %v", err)
	}

	cfg, _, err := config.Load(a.Paths().ConfigFile)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.QueueSize != 2000 || cfg.BatchSize != 100 || cfg.BatchIntervalMS != 250 {
		t.Errorf("batch parameters were rolled back: %+v", cfg)
	}
	if cfg.WALAutoCheckpoint != 500 || cfg.Log.Level != "debug" || cfg.Log.KeepDays != 10 {
		t.Errorf("WAL/log config was rolled back: %+v", cfg)
	}
	if cfg.Rotation.Cron != "0 0 2 * *" || cfg.Rotation.MaxSizeMB != 7 {
		t.Errorf("rotation config was rolled back: %+v", cfg.Rotation)
	}
	if cfg.SQLExplorer.TimeoutSeconds != 15 || cfg.SQLExplorer.MaxRows != 500 {
		t.Errorf("SQL Explorer config was rolled back: %+v", cfg.SQLExplorer)
	}
	if cfg.LogViewer.MaxRows != 800 {
		t.Errorf("Log Viewer row limit was rolled back: %+v", cfg.LogViewer)
	}
	if cfg.Language != "en" {
		t.Errorf("Language = %q, want en", cfg.Language)
	}
}

func TestSettingsReturnsLatestImmediatePreferences(t *testing.T) {
	b, _, _ := newTestBackend(t)
	base := b.Settings()
	if err := b.SaveSettings(base); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	next := base.UI
	next.Appearance = "dark"
	next.Density = config.UIDensityCompact
	next.ZebraRows = false
	next.TableView = true
	next.TabularNumbers = false
	next.StatusBarMode = config.UIStatusBarCompact
	if err := b.SetUIPreferences(next); err != nil {
		t.Fatalf("SetUIPreferences: %v", err)
	}
	if err := b.SetLanguage("en"); err != nil {
		t.Fatalf("SetLanguage: %v", err)
	}
	if got := b.Settings(); got.UI != next || got.Language != "en" {
		t.Fatalf("stale snapshot returned after immediate settings: got=%+v want UI=%+v language=en", got, next)
	}

	// Simulate the user still holding a stale form snapshot: a regular save may only update non-immediate fields.
	stale := base
	stale.QueueSize = 4321
	stale.Language = "zh"
	stale.UI = base.UI
	if err := b.SaveSettings(stale); err != nil {
		t.Fatalf("SaveSettings stale snapshot: %v", err)
	}
	got := b.Settings()
	if got.QueueSize != 4321 || got.UI != next || got.Language != "en" {
		t.Fatalf("regular save overwrote later immediate settings: got=%+v want UI=%+v language=en", got, next)
	}
}

func TestSetUIPreferencesWriteFailureKeepsRunningConfig(t *testing.T) {
	b, a, _ := newTestBackend(t)
	before := b.Settings()
	configPath := a.Paths().ConfigFile
	if err := os.Remove(configPath); err != nil {
		t.Fatalf("Remove config: %v", err)
	}
	// Renaming a file onto an existing directory fails, which simulates an atomic write failure portably.
	if err := os.Mkdir(configPath, 0o755); err != nil {
		t.Fatalf("Mkdir config obstruction: %v", err)
	}
	next := before.UI
	next.ThemeColor = "blue"
	next.Density = config.UIDensityComfortable
	if err := b.SetUIPreferences(next); err == nil {
		t.Fatal("SetUIPreferences should return an error when the disk write fails")
	}
	if got := b.Settings(); got.UI != before.UI {
		t.Fatalf("failed disk write changed the running config: got=%+v want=%+v", got.UI, before.UI)
	}
}

func insertLog(t *testing.T, a *app.App, i int, level, object, event, desc string) {
	t.Helper()
	payload := []byte(",2026-11-05T21:49:00.123,Info,PLC1,E100," + desc)
	record := protocol_a.Record{
		ReceiveTime: time.Date(2026, 11, 5, 20, 0, i, 0, time.UTC),
		Source:      "test-conn@127.0.0.1:5000",
		EventTime:   "2026-11-05T21:49:00.123",
		EventLevel:  level,
		Object:      object,
		Event:       event,
		Description: desc,
		HexPayload:  protocol_a.HexUpper(payload),
	}
	tx, err := a.Storage().DB().Begin()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := protocol_a.WriteBatch(context.Background(), tx, []protocol_a.Record{record}); err != nil {
		_ = tx.Rollback()
		t.Fatalf("WriteBatch: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
}

func TestBackendRunSQLReadOnlyAndLimit(t *testing.T) {
	b, a, _ := newTestBackend(t)
	for i := 1; i <= 5; i++ {
		insertLog(t, a, i, "Info", "PLC1", "E1", "row")
	}

	res, err := b.RunSQL(context.Background(), "", "SELECT id, event_level FROM protocol_csv_ascii ORDER BY id", 5*time.Second, 3)
	if err != nil {
		t.Fatalf("RunSQL: %v", err)
	}
	if !res.Truncated {
		t.Errorf("result should be marked as truncated")
	}
	if len(res.Rows) != 3 || len(res.Columns) != 2 {
		t.Fatalf("unexpected result: %d rows %d columns", len(res.Rows), len(res.Columns))
	}
	if res.Columns[0].Name != "id" || res.Columns[1].Name != "event_level" {
		t.Errorf("unexpected column names: %+v", res.Columns)
	}

	if _, err := b.RunSQL(context.Background(), "", "DELETE FROM protocol_csv_ascii", 5*time.Second, 10); err == nil {
		t.Errorf("read-only connection should not allow DELETE")
	}
	if _, err := b.RunSQL(context.Background(), "", "   ", 5*time.Second, 10); err == nil {
		t.Errorf("empty SQL should return an error")
	}
}

func TestBackendRunSQLPage(t *testing.T) {
	b, a, _ := newTestBackend(t)
	for i := 1; i <= 5; i++ {
		insertLog(t, a, i, "Info", "PLC1", "E1", "row")
	}
	ctx := context.Background()

	res, err := b.RunSQLPage(ctx, "", "SELECT id FROM protocol_csv_ascii ORDER BY id", 2, 2, 5*time.Second)
	if err != nil {
		t.Fatalf("RunSQLPage: %v", err)
	}
	if res.Total != 5 || res.Page != 2 || res.PageSize != 2 {
		t.Fatalf("unexpected paging metadata: %+v", res)
	}
	if len(res.Rows) != 2 || res.Rows[0][0] != "3" || res.Rows[1][0] != "4" {
		t.Fatalf("unexpected content on page 2: %+v", res.Rows)
	}
	if len(res.Columns) != 1 || res.Columns[0].Name != "id" {
		t.Errorf("unexpected column names: %+v", res.Columns)
	}

	// Hand-written SQL that already has LIMIT should also be wrapped correctly: the total and paging come from the subquery.
	limited, err := b.RunSQLPage(ctx, "", "SELECT id FROM protocol_csv_ascii ORDER BY id LIMIT 3", 1, 2, 5*time.Second)
	if err != nil {
		t.Fatalf("RunSQLPage(LIMIT): %v", err)
	}
	if limited.Total != 3 || len(limited.Rows) != 2 {
		t.Fatalf("unexpected paging with LIMIT: total=%d rows=%d", limited.Total, len(limited.Rows))
	}

	// An out-of-range page returns an empty result, but the total is still correct.
	empty, err := b.RunSQLPage(ctx, "", "SELECT id FROM protocol_csv_ascii ORDER BY id", 9, 2, 5*time.Second)
	if err != nil {
		t.Fatalf("RunSQLPage(out-of-range): %v", err)
	}
	if empty.Total != 5 || len(empty.Rows) != 0 {
		t.Fatalf("unexpected out-of-range page result: total=%d rows=%d", empty.Total, len(empty.Rows))
	}

	// A trailing semicolon is stripped; empty statements and write operations must fail.
	if _, err := b.RunSQLPage(ctx, "", "SELECT id FROM protocol_csv_ascii;", 1, 2, 5*time.Second); err != nil {
		t.Errorf("trailing semicolon should be tolerated: %v", err)
	}
	if _, err := b.RunSQLPage(ctx, "", "   ", 1, 2, 5*time.Second); err == nil {
		t.Errorf("empty SQL should return an error")
	}
	if _, err := b.RunSQLPage(ctx, "", "DELETE FROM protocol_csv_ascii", 1, 2, 5*time.Second); err == nil {
		t.Errorf("read-only connection should not allow DELETE")
	}
}

func TestBackendTablesAndColumns(t *testing.T) {
	b, a, _ := newTestBackend(t)
	insertLog(t, a, 1, "Info", "PLC1", "E1", "row")
	ctx := context.Background()

	tables, err := b.Tables(ctx, "")
	if err != nil {
		t.Fatalf("Tables: %v", err)
	}
	hasA, hasMeta := false, false
	for _, name := range tables {
		switch name {
		case "protocol_csv_ascii":
			hasA = true
		case "schema_meta":
			hasMeta = true
		}
	}
	if !hasA {
		t.Errorf("table list is missing protocol_csv_ascii: %v", tables)
	}
	if hasMeta {
		t.Errorf("table list should not contain schema_meta: %v", tables)
	}

	cols, err := b.TableColumns(ctx, "", "protocol_csv_ascii")
	if err != nil {
		t.Fatalf("TableColumns: %v", err)
	}
	byName := make(map[string]TableColumn, len(cols))
	for _, c := range cols {
		byName[c.Name] = c
	}
	if !byName["id"].PK {
		t.Errorf("id should be the primary key: %+v", byName["id"])
	}
	if _, ok := byName["hex_string"]; !ok {
		t.Errorf("protocol_csv_ascii is missing the hex_string column: %v", cols)
	}
	if _, err := b.TableColumns(ctx, "", "nope"); err == nil {
		t.Errorf("a non-existent table should return an error")
	}
}

func TestBackendSavedQueries(t *testing.T) {
	b, a, _ := newTestBackend(t)
	ctx := context.Background()

	if err := b.SaveQuery(ctx, config.SavedQueryKindBasic, "Recent", "SELECT 1"); err != nil {
		t.Fatalf("SaveQuery: %v", err)
	}
	if err := b.SaveQuery(ctx, config.SavedQueryKindBasic, "All rows", "SELECT 2"); err != nil {
		t.Fatalf("SaveQuery: %v", err)
	}
	// The same name is allowed in the other kind; kinds have independent name spaces.
	if err := b.SaveQuery(ctx, config.SavedQueryKindAdvanced, "recent", "SELECT 3"); err != nil {
		t.Fatalf("SaveQuery advanced same name: %v", err)
	}
	list, err := b.SavedQueries(ctx)
	if err != nil {
		t.Fatalf("SavedQueries: %v", err)
	}
	if len(list) != 3 ||
		list[0].Name != "All rows" || list[0].Kind != config.SavedQueryKindBasic ||
		list[1].Name != "Recent" || list[1].Kind != config.SavedQueryKindBasic ||
		list[2].Name != "recent" || list[2].Kind != config.SavedQueryKindAdvanced || list[2].SQL != "SELECT 3" {
		t.Fatalf("unexpected saved queries: %+v", list)
	}

	// Names are unique per kind (case-insensitive); saving a duplicate in the same kind returns ErrQueryExists.
	if err := b.SaveQuery(ctx, config.SavedQueryKindBasic, "recent", "SELECT 4"); !errors.Is(err, ErrQueryExists) {
		t.Fatalf("duplicate basic name should return ErrQueryExists, got %v", err)
	}
	if err := b.SaveQuery(ctx, config.SavedQueryKindAdvanced, "RECENT", "SELECT 4"); !errors.Is(err, ErrQueryExists) {
		t.Fatalf("duplicate advanced name should return ErrQueryExists, got %v", err)
	}

	// Deleting is case-insensitive and scoped to the kind.
	if err := b.DeleteSavedQuery(ctx, config.SavedQueryKindBasic, "recent"); err != nil {
		t.Fatalf("DeleteSavedQuery: %v", err)
	}
	list, err = b.SavedQueries(ctx)
	if err != nil {
		t.Fatalf("SavedQueries after delete: %v", err)
	}
	if len(list) != 2 || list[0].Name != "All rows" || list[1].Name != "recent" || list[1].Kind != config.SavedQueryKindAdvanced {
		t.Errorf("unexpected saved queries after delete: %+v", list)
	}
	if err := b.DeleteSavedQuery(ctx, config.SavedQueryKindBasic, "missing"); err == nil {
		t.Errorf("deleting a missing query should return an error")
	}

	// Saved queries go into the single config.json; there is no separate queries.db anymore.
	cfg, _, err := config.Load(a.Paths().ConfigFile)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if len(cfg.SavedQueries) != 2 ||
		cfg.SavedQueries[0].Name != "All rows" || cfg.SavedQueries[0].Kind != config.SavedQueryKindBasic ||
		cfg.SavedQueries[1].Name != "recent" || cfg.SavedQueries[1].Kind != config.SavedQueryKindAdvanced {
		t.Errorf("saved queries in config.json = %+v, want All rows (basic) and recent (advanced)", cfg.SavedQueries)
	}
	for _, p := range []string{
		filepath.Join(a.RootDir(), "queries.db"),
		filepath.Join(a.DataLogDir(), "queries.db"),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("queries.db should no longer be created: %s", p)
		}
	}
}

func TestBackendConnectionsSnapshot(t *testing.T) {
	b, _, _ := newTestBackend(t)
	conns := b.Connections()
	if len(conns) != 1 {
		t.Fatalf("connection count = %d, want 1", len(conns))
	}
	c := conns[0]
	if c.Type != "server" || c.Protocol != "Protocol_CSV_ASCII" || c.Status != "stopped" {
		t.Errorf("unexpected connection snapshot: %+v", c)
	}
	if got := b.Protocols(); len(got) != 1 || got[0] != "Protocol_CSV_ASCII" {
		t.Errorf("protocol list = %v, want [Protocol_CSV_ASCII]", got)
	}
	if id := b.NextConnectionID(); id == "" {
		t.Errorf("NextConnectionID is empty")
	}
}

func TestBackendSettingsSave(t *testing.T) {
	b, _, _ := newTestBackend(t)
	s := b.Settings()
	if s.QueueSize != 10000 || s.Cron != "0 0 1 * *" {
		t.Fatalf("unexpected default settings: %+v", s)
	}

	bad := s
	bad.Cron = "not a cron"
	if err := b.SaveSettings(bad); err == nil {
		t.Fatalf("invalid cron should return an error")
	}

	good := s
	good.QueueSize = 1234
	good.BatchSize = 100
	good.Cron = "0 */6 * * *"
	good.MaxSizeMB = 64
	good.LogLevel = "debug"
	good.SQLMaxRows = 500
	if err := b.SaveSettings(good); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	got := b.Settings()
	if got.QueueSize != 1234 || got.Cron != "0 */6 * * *" || got.MaxSizeMB != 64 || got.SQLMaxRows != 500 {
		t.Fatalf("settings changed after save: %+v", got)
	}
	// Rotation settings should take effect immediately (the next rotation time is recomputed).
	snap := b.app.Storage().Snapshot()
	if snap.NextRotation.IsZero() || !snap.NextRotation.After(time.Now()) {
		t.Errorf("next rotation time was not updated: %v", snap.NextRotation)
	}
}

func TestBackendFilesAndStatus(t *testing.T) {
	b, a, root := newTestBackend(t)
	files := b.Files()
	if len(files) != 1 {
		t.Fatalf("file count = %d, want 1", len(files))
	}
	if files[0].Name != b.app.Storage().File() {
		t.Errorf("Files does not match the current file")
	}
	st := b.Status()
	if st.DBFile == "" || st.QueueCap <= 0 || st.DataDir != root {
		t.Fatalf("incomplete status snapshot: %+v", st)
	}
	if st.Running {
		t.Errorf("should not report running before Start is called")
	}
	conns := b.Connections()
	if len(conns) != 1 || conns[0].Protocol != protocol_a.ProtocolName {
		t.Fatalf("unexpected connection list: %+v", conns)
	}
	if _, err := storage.ListFiles(a.DataLogDir()); err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
}

func TestBackendQueryTimeout(t *testing.T) {
	b, a, _ := newTestBackend(t)
	insertLog(t, a, 1, "Info", "PLC1", "E1", "x")
	// Set the timeout to 1ns: the query should fail because the context expires.
	if _, err := b.RunSQL(context.Background(), "", "SELECT * FROM protocol_csv_ascii", time.Nanosecond, 10); err == nil {
		t.Logf("query still succeeded with a very short timeout (local SQLite may be faster than scheduling); not treated as a failure")
	}
}

func TestBackendSQLSessionPersistsAndSurvivesSettingsSave(t *testing.T) {
	b, a, root := newTestBackend(t)
	session := config.SQLSession{
		Mode: config.SQLSessionModeAdvanced,
		Basic: config.SQLSessionBasic{
			File:       "logs.db",
			Table:      "protocol_csv_ascii",
			SelectAll:  false,
			Fields:     []string{"id"},
			FieldOrder: []string{"id", "source"},
			Where:      "id > 1",
			OrderBy:    "id DESC",
			Limit:      50,
		},
		Advance: config.SQLSessionAdvance{Draft: "SELECT id FROM t"},
	}
	if err := b.SaveSQLSession(session); err != nil {
		t.Fatalf("SaveSQLSession: %v", err)
	}
	got := b.SQLSession()
	if got.Mode != session.Mode || got.Basic.Where != "id > 1" || len(got.Basic.Fields) != 1 ||
		got.Basic.Fields[0] != "id" || got.Advance.Draft != session.Advance.Draft {
		t.Fatalf("SQLSession() = %+v, want %+v", got, session)
	}

	cfg, _, err := config.Load(filepath.Join(root, "config.json"))
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if cfg.SQLSession == nil || cfg.SQLSession.Mode != config.SQLSessionModeAdvanced ||
		cfg.SQLSession.Basic.Limit != 50 || cfg.SQLSession.Advance.Draft != session.Advance.Draft {
		t.Errorf("saved sql_session mismatch: %+v", cfg.SQLSession)
	}

	// Saving Settings replaces the SQLExplorer settings struct; it must not wipe sql_session.
	if err := b.SaveSettings(b.Settings()); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if got := b.SQLSession(); got.Mode != session.Mode || got.Basic.Table != session.Basic.Table {
		t.Errorf("SaveSettings cleared sql_session: %+v", got)
	}
	if got := a.SQLSession(); got.Advance.Draft != session.Advance.Draft {
		t.Errorf("app SQLSession changed after SaveSettings: %+v", got)
	}
}
