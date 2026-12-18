package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/plc"
	"tcp-log-collector/internal/rawlog"
)

// fakeController is an in-memory backend used by UI tests.
type fakeController struct {
	mu sync.Mutex

	status Status
	files  []DBFile

	// rawEntries simulates raw messages already published by rawlog.Hub.
	rawEntries []RawEntry
	// writeToLog simulates the log-file write switch; writeLogErr makes enabling it fail.
	writeToLog  bool
	writeLogErr error

	sqlRes  QueryResult
	sqlErr  error
	tables  []string
	columns []TableColumn
	// lastSQLStmt records the SQL of the most recent paged query for page-building assertions.
	lastSQLStmt string
	// sqlCalls records every paged statement in order; sqlResults/sqlErrs script per-statement results.
	sqlCalls   []string
	sqlResults map[string]QueryResult
	sqlErrs    map[string]error
	settings   Settings
	saved      *Settings
	prefsErr   error // when non-nil, SetUIPreferences returns it (test failure path)
	conns      []Connection
	ackCount   int
	stopCount  int

	protocols []string
	nextID    string

	// savedVars records the last variables section passed to SaveVariableTabs;
	// connectedPLC records the last ConnectPLC target.
	savedVars    *config.Variables
	connectedPLC string
	// plcStatuses is what PLCStatuses reports; pausedPLC records the last
	// PausePLCVar toggles (by variable ID); writtenPLC the last writes.
	plcStatuses []plc.Status
	pausedPLC   map[string]bool
	writtenPLC  map[string]string
	// browseNodes is the fake OPC UA address space (parent node ID → children);
	// nodeTypes maps a fake node ID to its resolved UI data type; nodeRejects
	// maps one to a rejection reason (plc.BrowseRejectStruct/Array).
	browseNodes map[string][]plc.BrowseNode
	nodeTypes   map[string]string
	nodeRejects map[string]string
	savedConn   *Connection
	saveErr     error
	startedID   string
	stoppedID   string
	deletedID   string

	language           string
	savedUpdateChannel string
	updateChannelErr   error
	autostartSupported bool
	autostart          bool
	autostartSet       *bool

	savedQueries      []SavedQuery
	saveQueryErr      error
	sqlSession        config.SQLSession
	savedSQLSessions  []config.SQLSession
	saveSQLSessionErr error
	deleteQueryErr    error
	lastSavedName     string
	lastSavedSQL      string
	lastSavedKind     string
	deletedQueryName  string
	deletedQueryKind  string
}

func (f *fakeController) Status() Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *fakeController) Files() []DBFile {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]DBFile(nil), f.files...)
}

func (f *fakeController) AckAlert(id int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.status.Alerts {
		if f.status.Alerts[i].ID == id {
			f.status.Alerts[i].Acknowledged = true
			return true
		}
	}
	return false
}

func (f *fakeController) AckAllAlerts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for i := range f.status.Alerts {
		if !f.status.Alerts[i].Acknowledged {
			f.status.Alerts[i].Acknowledged = true
			n++
		}
	}
	f.ackCount += n
	return n
}

func (f *fakeController) RawLogSince(seq uint64) []RawEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []RawEntry
	for _, e := range f.rawEntries {
		if e.Seq > seq {
			out = append(out, e)
		}
	}
	return out
}

// ClearRawLog clears the test raw messages and returns the largest sequence before clearing.
func (f *fakeController) ClearRawLog() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	var latest uint64
	for _, e := range f.rawEntries {
		if e.Seq > latest {
			latest = e.Seq
		}
	}
	f.rawEntries = nil
	return latest
}

func (f *fakeController) WriteToLogOn() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writeToLog
}

func (f *fakeController) SetWriteToLog(on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeLogErr != nil {
		return f.writeLogErr
	}
	f.writeToLog = on
	return nil
}

func (f *fakeController) RunSQL(ctx context.Context, file, stmt string, timeout time.Duration, maxRows int) (QueryResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sqlErr != nil {
		return QueryResult{}, f.sqlErr
	}
	return f.sqlRes, nil
}

func (f *fakeController) RunSQLPage(ctx context.Context, file, stmt string, page, pageSize int, timeout time.Duration) (QueryResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastSQLStmt = stmt
	f.sqlCalls = append(f.sqlCalls, stmt)
	if err := f.sqlErrs[stmt]; err != nil {
		return QueryResult{}, err
	}
	if f.sqlErr != nil {
		return QueryResult{}, f.sqlErr
	}
	res := f.sqlRes
	if scripted, ok := f.sqlResults[stmt]; ok {
		res = scripted
	}
	res.Page, res.PageSize = page, pageSize
	if res.Total == 0 {
		res.Total = int64(len(res.Rows))
	}
	return res, nil
}

func (f *fakeController) Tables(ctx context.Context, file string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.tables) == 0 {
		return []string{"protocol_csv_ascii"}, nil
	}
	return append([]string(nil), f.tables...), nil
}

func (f *fakeController) TableColumns(ctx context.Context, file, table string) ([]TableColumn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.columns) > 0 {
		return append([]TableColumn(nil), f.columns...), nil
	}
	return []TableColumn{
		{Name: "id", Type: "INTEGER", PK: true},
		{Name: "receive_time", Type: "TEXT"},
		{Name: "source", Type: "TEXT"},
		{Name: "event_time", Type: "TEXT"},
		{Name: "event_level", Type: "TEXT"},
		{Name: "object", Type: "TEXT"},
		{Name: "event", Type: "TEXT"},
		{Name: "description", Type: "TEXT"},
		{Name: "hex_string", Type: "TEXT"},
	}, nil
}

func (f *fakeController) SaveQuery(ctx context.Context, kind, name, stmt string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saveQueryErr != nil {
		return f.saveQueryErr
	}
	kind, _ = config.NormalizeSavedQueryKind(kind)
	for _, q := range f.savedQueries {
		if q.Kind == kind && strings.EqualFold(q.Name, name) {
			return ErrQueryExists
		}
	}
	f.lastSavedName, f.lastSavedSQL, f.lastSavedKind = name, stmt, kind
	f.savedQueries = append(f.savedQueries, SavedQuery{Name: name, SQL: stmt, Kind: kind})
	return nil
}

func (f *fakeController) SavedQueries(ctx context.Context) ([]SavedQuery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]SavedQuery(nil), f.savedQueries...), nil
}

func (f *fakeController) DeleteSavedQuery(ctx context.Context, kind, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteQueryErr != nil {
		return f.deleteQueryErr
	}
	kind, _ = config.NormalizeSavedQueryKind(kind)
	for i, q := range f.savedQueries {
		if q.Kind == kind && strings.EqualFold(q.Name, name) {
			f.savedQueries = append(f.savedQueries[:i], f.savedQueries[i+1:]...)
			f.deletedQueryName = name
			f.deletedQueryKind = kind
			return nil
		}
	}
	return errors.New("saved query not found")
}

func (f *fakeController) Settings() Settings {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.settings
}

func (f *fakeController) SaveSettings(s Settings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := s
	f.saved = &cp
	f.settings = s
	return nil
}

func (f *fakeController) SetLanguage(language string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.language = language
	f.settings.Language = language
	return nil
}

func (f *fakeController) SetUpdateChannel(channel string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.updateChannelErr != nil {
		return f.updateChannelErr
	}
	f.savedUpdateChannel = channel
	f.settings.UpdateChannel = channel
	return nil
}

func (f *fakeController) SetUIPreferences(p UIPreferences) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.prefsErr != nil {
		return f.prefsErr
	}
	f.settings.UI = p
	return nil
}

func (f *fakeController) AutostartSupported() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.autostartSupported
}

func (f *fakeController) AutostartEnabled() (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.autostart, nil
}

func (f *fakeController) SetAutostart(enabled bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.autostart = enabled
	v := enabled
	f.autostartSet = &v
	return nil
}

func (f *fakeController) Protocols() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.protocols) == 0 {
		return []string{"Protocol_CSV_ASCII"}
	}
	return append([]string(nil), f.protocols...)
}

func (f *fakeController) Connections() []Connection {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Connection(nil), f.conns...)
}

func (f *fakeController) NextConnectionID() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.nextID != "" {
		return f.nextID
	}
	return "conn-9"
}

func (f *fakeController) SaveConnection(c Connection) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saveErr != nil {
		return f.saveErr
	}
	cp := c
	f.savedConn = &cp
	replaced := false
	for i := range f.conns {
		if f.conns[i].ID == c.ID {
			c.Status = "stopped"
			f.conns[i] = c
			replaced = true
			break
		}
	}
	if !replaced {
		c.Status = "stopped"
		f.conns = append(f.conns, c)
	}
	return nil
}

func (f *fakeController) DeleteConnection(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletedID = id
	for i := range f.conns {
		if f.conns[i].ID == id {
			f.conns = append(f.conns[:i], f.conns[i+1:]...)
			break
		}
	}
	return nil
}

func (f *fakeController) StartConnection(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startedID = id
	return nil
}

func (f *fakeController) StopConnection(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stoppedID = id
	for i := range f.conns {
		if f.conns[i].ID == id {
			f.conns[i].Status = "stopped"
		}
	}
	return nil
}

func (f *fakeController) SQLSession() config.SQLSession {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sqlSession.Clone()
}

func (f *fakeController) SaveSQLSession(session config.SQLSession) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saveSQLSessionErr != nil {
		return f.saveSQLSessionErr
	}
	cp := session.Clone()
	f.sqlSession = cp
	f.savedSQLSessions = append(f.savedSQLSessions, cp)
	return nil
}

func (f *fakeController) Stop() {
	f.mu.Lock()
	f.stopCount++
	f.mu.Unlock()
}

// PLC stubs of the Variables page: UI tests do not exercise PLC IO.
func (f *fakeController) VariableTabs() config.Variables {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.savedVars != nil {
		return f.savedVars.Clone()
	}
	return config.Variables{}
}

func (f *fakeController) SaveVariableTabs(v config.Variables) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.savedVars = &v
	return nil
}

func (f *fakeController) ConnectPLC(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connectedPLC = id
	return nil
}

func (f *fakeController) DisconnectPLC(id string) error { return nil }

func (f *fakeController) PLCStatuses() []plc.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.plcStatuses
}

func (f *fakeController) ReadPLCVar(connID, varID string) error { return nil }

func (f *fakeController) WritePLCVar(connID, varID, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writtenPLC == nil {
		f.writtenPLC = map[string]string{}
	}
	f.writtenPLC[varID] = value
	return nil
}

func (f *fakeController) PausePLCVar(connID, varID string, paused bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pausedPLC == nil {
		f.pausedPLC = map[string]bool{}
	}
	f.pausedPLC[varID] = paused
	return nil
}

func (f *fakeController) BrowseOPCUA(connID, parent string) ([]plc.BrowseNode, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.browseNodes[parent], nil
}

func (f *fakeController) OPCUANodeType(connID, nodeID string) (string, bool, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if reason, ok := f.nodeRejects[nodeID]; ok {
		return "", false, reason, nil
	}
	typ, ok := f.nodeTypes[nodeID]
	if !ok {
		return "", false, "", nil
	}
	return typ, true, "", nil
}

// testScheduler queues background results for the test to run on the main goroutine.
type testScheduler struct {
	mu    sync.Mutex
	queue []func()
}

func (s *testScheduler) Post(fn func()) {
	s.mu.Lock()
	s.queue = append(s.queue, fn)
	s.mu.Unlock()
}

func (s *testScheduler) Drain() {
	s.mu.Lock()
	q := s.queue
	s.queue = nil
	s.mu.Unlock()
	for _, fn := range q {
		fn()
	}
}

func newUIForTest(t *testing.T, f *fakeController, opts ...Options) (*App, *myui.Tester, *testScheduler) {
	t.Helper()
	if f.settings.QueueSize == 0 {
		// Most UI tests assert Chinese copy, so the fixture opts into zh
		// explicitly; the product default is English (TestUIDefaultsToEnglish).
		f.settings = Settings{
			QueueSize: 10000, BatchSize: 500, BatchIntervalMS: 500, WALAutoCheckpoint: 1000,
			Cron: "0 0 1 * *", MaxSizeMB: 0, LogLevel: "info", LogKeepDays: 14,
			SQLTimeoutSeconds: 30, SQLMaxRows: 10000, LogViewerRows: 500, Language: "zh",
			UI: UIPreferences{
				Appearance: "light", Density: "standard", ZebraRows: true,
				TableView: false, TabularNumbers: true, StatusBarMode: "standard",
			},
		}
	}
	app := New(f, opts...)
	sched := &testScheduler{}
	app.SetUpdateFunc(sched.Post)
	tt := myui.NewTester(app.View, 1280, 800)
	return app, tt, sched
}

func pump(t *testing.T, tt *myui.Tester, sched *testScheduler, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if sched != nil {
			sched.Drain()
		}
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting: %s", desc)
}

func TestDashboardShowsStatsAndAcksAlerts(t *testing.T) {
	f := &fakeController{
		status: Status{
			Running: true, ListenAddr: "127.0.0.1:9000",
			ServerCount: 1, ActiveConns: 2,
			ReceivedTotal: 1234, ReceivedRate: 10.5,
			QueueLen: 3, QueueCap: 10000,
			DBFile: "logs_20261105_100000.db", DBSizeMB: 2.5,
			NextRotation:   time.Now().Add(time.Hour),
			DataDir:        "/tmp/data",
			WrittenRecords: 1200, Resyncs: 4, DiscardedBytes: 128, ParseFailures: 2, ConnErrors: 1,
			Alerts: []Alert{{
				ID:   1,
				Kind: "write_discard",
				Key:  Msg_Alert_WriteDiscarded,
				Args: []any{"protocol_a", 5, "2026-11-05T20:00:00Z", "2026-11-05T20:01:00Z", errors.New("disk error")},
			}},
		},
	}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()

	if !tt.HasText("仪表盘") {
		t.Fatalf("Dashboard was not rendered: %v", tt.Texts())
	}
	if !tt.HasText("1,234") {
		t.Errorf("received total is not displayed")
	}
	if !tt.HasText("logs_20261105_100000.db") {
		t.Errorf("current database file is not displayed")
	}
	if !tt.HasText("协议 protocol_a 的 5 条日志写入失败已被丢弃") {
		t.Errorf("alert content is not displayed")
	}

	if err := tt.Click("全部确认"); err != nil {
		t.Fatalf("Click: %v", err)
	}
	pump(t, tt, sched, "alert acknowledged", func() bool {
		return !tt.HasText("协议 protocol_a 的 5 条日志写入失败已被丢弃")
	})
	f.mu.Lock()
	acked := f.ackCount
	f.mu.Unlock()
	if acked != 1 {
		t.Errorf("AckAllAlerts call count = %d, want 1", acked)
	}
}

// pumpRaw advances the virtual clock while driving UI frames, waiting for raw message polling to take effect.
func pumpRaw(t *testing.T, tt *myui.Tester, sched *testScheduler, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		sched.Drain()
		tt.Advance(rawLogPollInterval)
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting: %s", desc)
}

func rawHeader(e RawEntry) string {
	return rawlog.Entry{
		Time: e.Time, Source: e.Source, Kind: e.Kind,
		Data: e.Data, Text: e.Text,
	}.Header()
}

// rawHex returns the [HEX] line of a DAT entry.
func rawHex(e RawEntry) string {
	return rawlog.Entry{Kind: rawlog.KindData, Data: e.Data}.HexLine()
}

// clickRawChevron toggles the HEX chevron at the start of a list row via its accessible name.
func clickRawChevron(t *testing.T, tt *myui.Tester, header string) {
	t.Helper()
	if !tt.HasText(header) {
		t.Fatalf("row not found: %s", header)
	}
	if err := tt.Click("收起 HEX"); err == nil {
		tt.Frame()
		return
	}
	if err := tt.Click("展开 HEX"); err != nil {
		t.Fatalf("click HEX chevron: %v", err)
	}
	tt.Frame()
}

// TestLogViewerRendersRawEntries verifies fixed-format rendering and HEX chevron interaction.
func TestLogViewerRendersRawEntries(t *testing.T) {
	at := time.Date(2026, 11, 8, 12, 0, 0, 0, time.Local)
	first := RawEntry{Seq: 1, Time: at, Source: "c1@127.0.0.1:5000", Data: []byte("hello")}
	second := RawEntry{Seq: 2, Time: at.Add(time.Millisecond), Source: "c2@127.0.0.1:5001", Data: []byte{'a', 0x00, 0x0A, 'b'}}
	f := &fakeController{
		status:     Status{Running: true, DBFile: "logs.db", QueueCap: 10},
		rawEntries: []RawEntry{first, second},
	}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("日志浏览"); err != nil {
		t.Fatalf("Click Log Viewer: %v", err)
	}

	header1 := rawHeader(first)
	pumpRaw(t, tt, sched, "raw message rendering", func() bool {
		return tt.HasText(header1) && tt.HasText(rawHeader(second))
	})
	if !tt.HasText("DAT ---> <5> hello") {
		t.Errorf("length and ASCII were not displayed in the fixed format: %v", tt.Texts())
	}
	if !tt.HasText("2026-11-08T12:00:00.000") {
		t.Errorf("receive time should use the yyyy-mm-ddThh:mm:ss.fff format: %v", tt.Texts())
	}
	if !tt.HasText("a..b") {
		t.Errorf("non-printable characters were not replaced with '.': %v", tt.Texts())
	}

	hex := rawHex(first)
	// The detail pane shows the HEX of the last row (second) by default; first should stay collapsed.
	if tt.HasText(hex) {
		t.Errorf("the HEX line should be collapsed by default: %v", tt.Texts())
	}
	clickRawChevron(t, tt, header1)
	if !tt.HasText(hex) {
		t.Errorf("HEX should expand after clicking the chevron: %v", tt.Texts())
	}
	clickRawChevron(t, tt, header1)
	if tt.HasText(hex) {
		t.Errorf("clicking again should collapse the HEX: %v", tt.Texts())
	}

	if err := tt.Click("暂停实时刷新"); err != nil {
		t.Fatalf("Click pause: %v", err)
	}
	tt.Frame()
	if !tt.HasText("恢复实时刷新") {
		t.Errorf("button did not toggle after pausing")
	}
}

// TestLogViewerRendersConnectionMessages verifies that MSG entries render on one line
// and cannot be collapsed, and that mixed DAT entries do not affect them.
func TestLogViewerRendersConnectionMessages(t *testing.T) {
	at := time.Date(2026, 11, 8, 12, 0, 0, 250*int(time.Millisecond), time.Local)
	source := "PLC@127.0.0.1:9000"
	msg := RawEntry{
		Seq: 1, Time: at, Source: source,
		Kind: rawlog.KindMessage, Text: rawlog.ConnectionText(source, true),
	}
	dat := RawEntry{
		Seq: 2, Time: at.Add(time.Millisecond), Source: source,
		Kind: rawlog.KindData, Data: []byte("hi"),
	}
	f := &fakeController{
		status:     Status{Running: true, DBFile: "logs.db", QueueCap: 10},
		rawEntries: []RawEntry{msg, dat},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("日志浏览"); err != nil {
		t.Fatalf("Click Log Viewer: %v", err)
	}
	pumpRaw(t, tt, sched, "MSG and DAT rendering", func() bool {
		return tt.HasText(rawHeader(msg)) && tt.HasText(rawHeader(dat))
	})

	if !tt.HasText("MSG TCP connection to " + source + " opened!") {
		t.Errorf("connection-opened MSG is not displayed: %v", tt.Texts())
	}
	if !tt.HasText("DAT ---> <2> hi") {
		t.Errorf("DAT row is not displayed: %v", tt.Texts())
	}

	// Clicking a MSG row should select it without creating an expanded state.
	if err := tt.Click(rawHeader(msg)); err != nil {
		t.Fatalf("Click MSG row: %v", err)
	}
	tt.Frame()
	if len(app.logs.expanded) != 0 {
		t.Errorf("MSG rows should not be collapsible: %v", app.logs.expanded)
	}
	if app.logs.selected != 0 {
		t.Errorf("selected row after clicking MSG = %d, want 0", app.logs.selected)
	}

	// DAT rows can still expand to bracketed HEX via the chevron.
	clickRawChevron(t, tt, rawHeader(dat))
	if !app.logs.expanded[dat.Seq] {
		t.Errorf("the DAT row chevron should expand: %v", app.logs.expanded)
	}
	if !tt.HasText("[68 69]") {
		t.Errorf("expanded DAT rows should show [HEX]: %v", tt.Texts())
	}
}

// TestLogViewerFilterPauseAndWriteToLog verifies source filtering, pause-on-append, and the write switch.
func TestLogViewerFilterPauseAndWriteToLog(t *testing.T) {
	at := time.Date(2026, 11, 8, 12, 0, 0, 0, time.Local)
	mk := func(seq uint64, source, text string) RawEntry {
		return RawEntry{Seq: seq, Time: at.Add(time.Duration(seq) * time.Millisecond), Source: source, Data: []byte(text)}
	}
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs.db", QueueCap: 10},
		rawEntries: []RawEntry{
			mk(1, "c1@127.0.0.1:5000", "alpha"),
			mk(2, "c2@127.0.0.1:5001", "bravo"),
		},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("日志浏览"); err != nil {
		t.Fatalf("Click Log Viewer: %v", err)
	}

	header1 := rawHeader(f.rawEntries[0])
	pumpRaw(t, tt, sched, "initial rendering", func() bool {
		return tt.HasText(header1) && tt.HasText(rawHeader(f.rawEntries[1]))
	})

	// Fuzzy source filter (case-insensitive)
	if err := tt.Click("来源"); err != nil {
		t.Fatalf("Click source input: %v", err)
	}
	tt.Frame()
	tt.Type("C2")
	tt.Frame()
	if tt.HasText(header1) {
		t.Errorf("c1 should not be displayed after filtering: %v", tt.Texts())
	}
	if !tt.HasText(rawHeader(f.rawEntries[1])) {
		t.Errorf("c2 should be displayed after filtering: %v", tt.Texts())
	}

	// Pause: new entries are still appended, but follow-tail is turned off
	if err := tt.Click("暂停实时刷新"); err != nil {
		t.Fatalf("Click pause: %v", err)
	}
	tt.Frame()
	if app.logs.list.FollowEnd {
		t.Errorf("should not follow the tail after pausing")
	}
	f.mu.Lock()
	f.rawEntries = append(f.rawEntries, mk(3, "c2@127.0.0.1:5001", "charlie"))
	third := f.rawEntries[len(f.rawEntries)-1]
	f.mu.Unlock()
	pumpRaw(t, tt, sched, "still appending while paused", func() bool { return tt.HasText(rawHeader(third)) })
	if !tt.HasText("（已暂停）") {
		t.Errorf("paused state is not displayed: %v", tt.Texts())
	}

	// Resuming follows the tail again
	if err := tt.Click("恢复实时刷新"); err != nil {
		t.Fatalf("Click resume: %v", err)
	}
	tt.Frame()
	if !app.logs.list.FollowEnd {
		t.Errorf("should follow the tail after resuming")
	}

	// Write-to-log checkbox
	if err := tt.Click("保存日志"); err != nil {
		t.Fatalf("Click write to log: %v", err)
	}
	if !f.WriteToLogOn() {
		t.Errorf("checking the box should enable log-file writing")
	}
	if err := tt.Click("保存日志"); err != nil {
		t.Fatalf("Click write to log again: %v", err)
	}
	if f.WriteToLogOn() {
		t.Errorf("unchecking the box should disable log-file writing")
	}
}

// TestLogViewerClearKeepsStreaming verifies that Clear only resets the display area
// and counters, does not reset lastSeq, and new data keeps appending.
func TestLogViewerClearKeepsStreaming(t *testing.T) {
	at := time.Date(2026, 11, 8, 12, 0, 0, 0, time.Local)
	mk := func(seq uint64, text string) RawEntry {
		return RawEntry{
			Seq: seq, Time: at.Add(time.Duration(seq) * time.Millisecond),
			Source: "c1@127.0.0.1:5000", Kind: rawlog.KindData, Data: []byte(text),
		}
	}
	first, second := mk(1, "alpha"), mk(2, "bravo")
	f := &fakeController{
		status:     Status{Running: true, DBFile: "logs.db", QueueCap: 10},
		rawEntries: []RawEntry{first, second},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("日志浏览"); err != nil {
		t.Fatalf("Click Log Viewer: %v", err)
	}
	header1 := rawHeader(first)
	pumpRaw(t, tt, sched, "initial rendering", func() bool {
		return tt.HasText(header1) && tt.HasText(rawHeader(second))
	})
	if !tt.HasText("共 2 条，10 字节") {
		t.Errorf("unexpected stats: %v", tt.Texts())
	}

	if err := tt.Click("清空"); err != nil {
		t.Fatalf("Click clear: %v", err)
	}
	tt.Frame()
	if len(app.logs.rows) != 0 || len(app.logs.visible) != 0 {
		t.Errorf("%d/%d entries remain after clearing", len(app.logs.rows), len(app.logs.visible))
	}
	if app.logs.selected != -1 {
		t.Errorf("selected row after clearing = %d, want -1", app.logs.selected)
	}
	if !tt.HasText("共 0 条，0 字节") {
		t.Errorf("stats were not reset after clearing: %v", tt.Texts())
	}
	if tt.HasText(header1) {
		t.Errorf("old entries should not be displayed after clearing: %v", tt.Texts())
	}

	// lastSeq is not reset: the next new entry keeps appending.
	f.mu.Lock()
	f.rawEntries = append(f.rawEntries, mk(3, "gamma"))
	third := f.rawEntries[len(f.rawEntries)-1]
	f.mu.Unlock()
	pumpRaw(t, tt, sched, "keep appending after clearing", func() bool { return tt.HasText(rawHeader(third)) })
	if !tt.HasText("共 1 条，5 字节") {
		t.Errorf("unexpected stats for the new entry: %v", tt.Texts())
	}
}

// TestLogViewerDetailFollowsLatest verifies that the detail pane defaults to the last row
// and switches on click, and that new data always moves the selection back to the newest row.
func TestLogViewerDetailFollowsLatest(t *testing.T) {
	at := time.Date(2026, 11, 8, 12, 0, 0, 0, time.Local)
	mk := func(seq uint64, text string) RawEntry {
		return RawEntry{
			Seq: seq, Time: at.Add(time.Duration(seq) * time.Millisecond),
			Source: "c1@127.0.0.1:5000", Kind: rawlog.KindData, Data: []byte(text),
		}
	}
	first, second, third := mk(1, "one"), mk(2, "two"), mk(3, "three")
	f := &fakeController{
		status:     Status{Running: true, DBFile: "logs.db", QueueCap: 10},
		rawEntries: []RawEntry{first, second, third},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("日志浏览"); err != nil {
		t.Fatalf("Click Log Viewer: %v", err)
	}
	pumpRaw(t, tt, sched, "initial rendering", func() bool {
		return tt.HasText(rawHeader(first)) && tt.HasText(rawHeader(third))
	})
	if app.logs.selected != 2 {
		t.Fatalf("the last row should be selected initially, got %d", app.logs.selected)
	}
	if !tt.HasText(rawHex(third)) {
		t.Errorf("detail should show the last row's HEX: %v", tt.Texts())
	}
	// Automatically following the last row does not trigger a one-off highlight.
	if !app.logs.selAt.IsZero() {
		t.Errorf("automatic following should not trigger a highlight: %v", app.logs.selAt)
	}

	// Click a middle row: the list selects it, the detail pane switches to it, and one highlight is triggered.
	if err := tt.Click(rawHeader(second)); err != nil {
		t.Fatalf("Click second row: %v", err)
	}
	tt.Frame()
	if app.logs.selected != 1 {
		t.Errorf("selected row after clicking = %d, want 1", app.logs.selected)
	}
	if app.logs.selAt.IsZero() {
		t.Error("a user click should trigger the selection highlight")
	}
	if !tt.HasText(rawHeader(second)) {
		t.Errorf("row text should not disappear after selection: %v", tt.Texts())
	}
	if !tt.HasText(rawHex(second)) {
		t.Errorf("detail should show the second row's HEX: %v", tt.Texts())
	}
	if tt.HasText(rawHex(third)) {
		t.Errorf("detail should no longer show the last row's HEX: %v", tt.Texts())
	}

	// New data arrives: always jump to the last row.
	f.mu.Lock()
	f.rawEntries = append(f.rawEntries, mk(4, "four"))
	fourth := f.rawEntries[len(f.rawEntries)-1]
	f.mu.Unlock()
	pumpRaw(t, tt, sched, "new data jumps to the last row", func() bool { return tt.HasText(rawHeader(fourth)) })
	if app.logs.selected != 3 {
		t.Errorf("the last row should be selected after new data, got %d", app.logs.selected)
	}
	if !app.logs.selAt.IsZero() {
		t.Errorf("automatic following should not keep a highlight timestamp: %v", app.logs.selAt)
	}
	if !tt.HasText(rawHex(fourth)) {
		t.Errorf("detail should show the new last row's HEX: %v", tt.Texts())
	}
}

// TestLogViewerDragSelectAndCopy verifies cross-row drag selection with the left button and right-click copy.
func TestLogViewerDragSelectAndCopy(t *testing.T) {
	at := time.Date(2026, 11, 8, 12, 0, 0, 0, time.Local)
	mk := func(seq uint64, text string) RawEntry {
		return RawEntry{
			Seq: seq, Time: at.Add(time.Duration(seq) * time.Millisecond),
			Source: "c1@127.0.0.1:5000", Kind: rawlog.KindData, Data: []byte(text),
		}
	}
	first, second, third := mk(1, "aa"), mk(2, "bb"), mk(3, "cc")
	f := &fakeController{
		status:     Status{Running: true, DBFile: "logs.db", QueueCap: 10},
		rawEntries: []RawEntry{first, second, third},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("日志浏览"); err != nil {
		t.Fatalf("Click Log Viewer: %v", err)
	}
	pumpRaw(t, tt, sched, "initial rendering", func() bool {
		return tt.HasText(rawHeader(first)) && tt.HasText(rawHeader(third))
	})

	r1, ok := tt.Find(rawHeader(first))
	if !ok {
		t.Fatal("first row not found")
	}
	r2, ok := tt.Find(rawHeader(second))
	if !ok {
		t.Fatal("second row not found")
	}
	tt.Press(r1.X+r1.W/2, r1.Y+r1.H/2)
	tt.Move(r2.X+r2.W/2, r2.Y+r2.H/2)
	tt.Frame()
	tt.Release(r2.X+r2.W/2, r2.Y+r2.H/2)
	tt.Frame()
	if got := app.logs.chosen.Len(); got != 2 {
		t.Fatalf("drag selected %d rows, want 2", got)
	}

	want := rawHeader(first) + "\n" + rawHex(first) + "\n" +
		rawHeader(second) + "\n" + rawHex(second)
	if got := app.copyRawText(0); got != want {
		t.Errorf("copied content = %q, want %q", got, want)
	}
}

// TestLogViewerSingleLineWidth verifies that long ASCII lines do not wrap and produce a horizontal scroll width.
func TestLogViewerSingleLineWidth(t *testing.T) {
	at := time.Date(2026, 11, 8, 12, 0, 0, 0, time.Local)
	long := strings.Repeat("A", 300)
	entry := RawEntry{Seq: 1, Time: at, Source: "c1@127.0.0.1:5000", Kind: rawlog.KindData, Data: []byte(long)}
	f := &fakeController{
		status:     Status{Running: true, DBFile: "logs.db", QueueCap: 10},
		rawEntries: []RawEntry{entry},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("日志浏览"); err != nil {
		t.Fatalf("Click Log Viewer: %v", err)
	}
	pumpRaw(t, tt, sched, "long line rendering", func() bool { return tt.HasText(rawHeader(entry)) })
	if app.logs.visibleMaxWidth < 800 {
		t.Errorf("visibleMaxWidth = %v, long lines should produce a horizontal scroll width", app.logs.visibleMaxWidth)
	}
}

// TestSelectionBorderColors verifies that the border contrast color follows the theme
// and falls back to the text color when the accent is too close to the background.
func TestSelectionBorderColors(t *testing.T) {
	light := myui.LightTheme()
	light.Surface = myui.RGB(252, 251, 249)
	light.Text = myui.RGB(51, 51, 47)
	light.Accent = myui.RGB(189, 72, 27)

	base := selectionBorderColor(light)
	d := colorLuminance(base) - colorLuminance(light.Surface)
	if d < 0 {
		d = -d
	}
	if d < 0.25 {
		t.Errorf("insufficient border-to-background contrast: %v", base)
	}
	flash := selectionFlashColor(light)
	if flash.R == base.R && flash.G == base.G && flash.B == base.B {
		t.Errorf("highlight color should differ from the static border color: %v", flash)
	}

	// When a custom light accent is close to the surface color, fall back to the text color to stay visible.
	light.Accent = myui.RGB(250, 249, 247)
	got := selectionBorderColor(light)
	if got.R != light.Text.R || got.G != light.Text.G || got.B != light.Text.B {
		t.Errorf("should fall back to the text color when accent contrast is insufficient, got %v", got)
	}
}

// TestLogViewerDetailSelectsAsciiAndHex verifies that the detail pane's ASCII and [HEX]
// belong to the same selection container and can be selected across lines and copied at once.
func TestLogViewerDetailSelectsAsciiAndHex(t *testing.T) {
	at := time.Date(2026, 11, 8, 12, 0, 0, 0, time.Local)
	entry := RawEntry{
		Seq: 1, Time: at, Source: "c1@127.0.0.1:5000",
		Kind: rawlog.KindData, Data: []byte("hi"),
	}
	f := &fakeController{
		status:     Status{Running: true, DBFile: "logs.db", QueueCap: 10},
		rawEntries: []RawEntry{entry},
	}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("日志浏览"); err != nil {
		t.Fatalf("Click Log Viewer: %v", err)
	}
	pumpRaw(t, tt, sched, "detail rendering", func() bool { return tt.HasText(rawHeader(entry)) })

	hex := rawHex(entry)
	hr, ok := tt.Find(hex)
	if !ok {
		t.Fatalf("detail HEX not found: %v", tt.Texts())
	}
	// The detail header is above the HEX: drag from the left of the header to the end of the HEX line to select across two lines.
	x0, y0 := hr.X+2, hr.Y-12
	x1, y1 := hr.X+hr.W-2, hr.Y+hr.H/2
	tt.Press(x0, y0)
	tt.Move(x1, y1)
	tt.Frame()
	tt.Release(x1, y1)
	tt.Frame()
	tt.Command("copy")
	tt.Frame()
	clip := tt.Clipboard()
	if !strings.Contains(clip, "DAT --->") || !strings.Contains(clip, hex) {
		t.Fatalf("cross-line selection did not include both ASCII and HEX: %q", clip)
	}
}

func TestSQLExplorerRunsAndShowsResult(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
		sqlRes: QueryResult{
			Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}, {Name: "descr", Type: "TEXT"}},
			Rows:    [][]string{{"7", "alpha"}},
			Elapsed: 3 * time.Millisecond,
		},
	}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	if err := tt.Click("查询"); err != nil {
		t.Fatalf("Click query: %v", err)
	}
	pump(t, tt, sched, "SQL result display", func() bool {
		return tt.HasText("alpha")
	})
	// The column types live in the header now; the row-number column leads the table.
	if !tt.HasText("INTEGER") || !tt.HasText("TEXT") {
		t.Errorf("column types are not shown in the header: %v", tt.Texts())
	}
	if !tt.HasText("#") {
		t.Errorf("the row-number column is missing: %v", tt.Texts())
	}
}

func TestSQLWhereCompletionPopup(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load log table columns", func() bool { return len(app.sql.columns) > 0 })

	r, ok := tt.Find("WHERE")
	if !ok {
		t.Fatalf("WHERE input not found: %v", tt.Texts())
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	tt.Type("re")
	pump(t, tt, sched, "completion candidates", func() bool { return tt.HasText("receive_time") })

	if err := tt.Click("receive_time"); err != nil {
		t.Fatalf("Click candidate: %v", err)
	}
	tt.Frame()
	if tt.HasText("Tab") {
		t.Errorf("the completion popup should close after accepting a candidate: %v", tt.Texts())
	}
	if app.sql.where != "receive_time " {
		t.Errorf("WHERE after clicking a candidate = %q, want %q", app.sql.where, "receive_time ")
	}
	// The caret should be at the end: further typed characters must be appended at the end.
	tt.Type("X")
	tt.Frame()
	if app.sql.where != "receive_time X" {
		t.Errorf("WHERE after clicking a candidate and typing = %q, want %q", app.sql.where, "receive_time X")
	}

	// Accept with the Tab key: clear, retype re, then pressing Tab should insert receive_time.
	app.sql.where = ""
	tt.Frame()
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	tt.Type("re")
	pump(t, tt, sched, "completion candidates (Tab)", func() bool { return tt.HasText("receive_time") })
	tt.Key(0, myui.KeyTab)
	tt.Frame()
	if app.sql.where != "receive_time " {
		t.Errorf("WHERE after accepting with Tab = %q, want %q", app.sql.where, "receive_time ")
	}
	tt.Type("Y")
	tt.Frame()
	if app.sql.where != "receive_time Y" {
		t.Errorf("WHERE after accepting with Tab and typing = %q, want %q", app.sql.where, "receive_time Y")
	}
}

func TestSQLStatementTabCompletionMovesCaret(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load log table columns", func() bool { return len(app.sql.columns) > 0 })

	if err := tt.Click("SQL 语句"); err != nil {
		t.Fatalf("Click status SQL: %v", err)
	}
	tt.Frame()
	e := &app.sql.stmtEditor
	e.draft = ""
	tt.Frame()
	tt.Type("SEL")
	pump(t, tt, sched, "statement completion candidates", func() bool { return tt.HasText("SELECT") })
	tt.Key(0, myui.KeyTab)
	tt.Frame()
	if e.draft != "SELECT " {
		t.Fatalf("draft after accepting with Tab = %q, want %q", e.draft, "SELECT ")
	}
	// The next frame after the key event applies the caret position and pulls focus back to the editor.
	tt.Frame()
	if !tt.Focused("SQL 语句") {
		t.Fatalf("focus is not in the SQL editor after accepting with Tab")
	}
	// The caret should be after the completed word: further typed characters must be appended after it.
	tt.Type("X")
	tt.Frame()
	if e.draft != "SELECT X" {
		t.Fatalf("draft after accepting with Tab and typing = %q, want %q", e.draft, "SELECT X")
	}
}

func TestSQLFilterDialogAddsRuleAndValidates(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
	}
	_, tt, _ := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	tt.Frame()
	// The "Conditions" button was removed; the icon button left of the WHERE input opens the advanced filter dialog directly.
	if err := tt.Click("高级条件"); err != nil {
		t.Fatalf("Click advanced filter: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"筛选条件", "添加条件", "应用条件", "重置条件"} {
		if !tt.HasText(want) {
			t.Errorf("dialog is missing %q: %v", want, tt.Texts())
		}
	}

	if err := tt.Click("添加条件"); err != nil {
		t.Fatalf("Click add condition: %v", err)
	}
	tt.Frame()
	if !tt.HasText("AND") {
		t.Errorf("rule row was not rendered (missing the AND connector): %v", tt.Texts())
	}
	if err := tt.Click("应用条件"); err != nil {
		t.Fatalf("Click apply conditions: %v", err)
	}
	tt.Frame()
	if !tt.HasText("条件不完整") {
		t.Errorf("a rule with an empty value should report incomplete: %v", tt.Texts())
	}

	if err := tt.Click("取消"); err != nil {
		t.Fatalf("Click cancel: %v", err)
	}
	tt.Frame()
	if tt.HasText("应用条件") {
		t.Errorf("the dialog should close after canceling")
	}
}

func TestSQLStatementEditorDialog(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load columns", func() bool { return len(app.sql.columns) > 0 })
	original := app.sql.stmt
	originalWhere, originalOrder := app.sql.where, app.sql.orderBy

	// The readonly SQL in the table status bar opens a modal with one main clause per line.
	if err := tt.Click("SQL 语句"); err != nil {
		t.Fatalf("Click status SQL: %v", err)
	}
	tt.Frame()
	e := &app.sql.stmtEditor
	if !e.open {
		t.Fatalf("SQL editor dialog did not open")
	}
	wantDraft := "SELECT *\nFROM \"protocol_csv_ascii\"\nORDER BY id DESC\nLIMIT 100\nOFFSET 0"
	if e.draft != wantDraft {
		t.Errorf("initial draft =\n%q\nwant\n%q", e.draft, wantDraft)
	}
	if !tt.HasText("编辑 SQL 语句") {
		t.Errorf("dialog title not shown: %v", tt.Texts())
	}

	// Cancel closes the dialog and leaves the statement unchanged.
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("Click cancel: %v", err)
	}
	tt.Frame()
	if e.open || app.sql.stmt != original {
		t.Errorf("cancel should close and keep the statement: open=%v stmt=%q", e.open, app.sql.stmt)
	}

	// Editing in the modal never feeds back into the Basic query bar or Basic statement.
	if err := tt.Click("SQL 语句"); err != nil {
		t.Fatalf("Click status SQL again: %v", err)
	}
	tt.Frame()
	edited := "SELECT id\nFROM \"protocol_csv_ascii\"\nWHERE id > 1\nLIMIT 10"
	e.draft = edited
	tt.Frame()
	if app.sql.stmt != original || app.sql.where != originalWhere || app.sql.orderBy != originalOrder {
		t.Errorf("modal edit leaked into Basic state: stmt=%q where=%q order=%q", app.sql.stmt, app.sql.where, app.sql.orderBy)
	}

	// Query in new tab switches to Advanced, inserts the edited statement and creates a new tab.
	if err := tt.Click("在新页面中查询"); err != nil {
		t.Fatalf("Click Query in new tab: %v", err)
	}
	pump(t, tt, sched, "query in new tab", func() bool {
		return app.sql.queryMode == sqlModeAdvanced && len(app.sql.tabs) == 1 && !app.activeSQLTab().running
	})
	if app.sql.stmtEditor.open {
		t.Errorf("dialog stayed open after Query in new tab")
	}
	if app.sql.stmt != original || app.sql.where != originalWhere || app.sql.orderBy != originalOrder {
		t.Errorf("Basic query bar changed after Query in new tab: stmt=%q where=%q order=%q", app.sql.stmt, app.sql.where, app.sql.orderBy)
	}
	if app.sql.advanceDraft != edited {
		t.Errorf("Advanced draft = %q, want edited statement", app.sql.advanceDraft)
	}
	tab := app.activeSQLTab()
	if tab == nil || tab.fromBasic {
		t.Fatalf("active tab should be the new Advanced tab: %+v", tab)
	}
	if tab.baseStmt != edited {
		t.Errorf("tab statement = %q, want %q", tab.baseStmt, edited)
	}
	if !tab.hasResult {
		t.Errorf("new tab did not receive a result")
	}
	if f.lastSQLStmt != edited {
		t.Errorf("executed SQL = %q, want %q", f.lastSQLStmt, edited)
	}
	if !tt.HasText("查询") || !tt.HasText("在新页面中查询") || !tt.HasText("查询所有") {
		t.Errorf("Advanced controls missing after switching: %v", tt.Texts())
	}
}

func TestSQLStatementEditorDialogCompletion(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load columns", func() bool { return len(app.sql.columns) > 0 })

	if err := tt.Click("SQL 语句"); err != nil {
		t.Fatalf("Click status SQL: %v", err)
	}
	tt.Frame()
	e := &app.sql.stmtEditor
	if !e.open {
		t.Fatalf("SQL editor dialog did not open")
	}

	e.draft = ""
	tt.Frame()
	tt.Type("SEL")
	pump(t, tt, sched, "modal keyword completion", func() bool { return tt.HasText("SELECT") })
	tt.Key(0, myui.KeyTab)
	tt.Frame()
	tt.Frame()
	if e.draft != "SELECT " {
		t.Fatalf("draft after accepting with Tab = %q, want %q", e.draft, "SELECT ")
	}
	tt.Type("X")
	tt.Frame()
	if e.draft != "SELECT X" {
		t.Fatalf("draft after accepting with Tab and typing = %q, want %q", e.draft, "SELECT X")
	}

	// Enter accepts an unfinished field name instead of inserting a newline.
	e.draft = ""
	tt.Frame()
	tt.Type("SELECT * FROM t WHERE rec")
	pump(t, tt, sched, "modal field completion", func() bool { return tt.HasText("receive_time") })
	tt.Key(0, myui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if e.draft != "SELECT * FROM t WHERE receive_time " {
		t.Fatalf("draft after accepting with Enter = %q", e.draft)
	}
	// With the completion overlay closed, Enter keeps inserting a newline.
	tt.Key(0, myui.KeyEnter)
	tt.Frame()
	if !strings.Contains(e.draft, "\n") {
		t.Errorf("Enter after closing completion did not insert a newline: %q", e.draft)
	}
}

func TestSQLSaveQueryDialog(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load columns", func() bool { return len(app.sql.columns) > 0 })

	if err := tt.Click("保存查询"); err != nil {
		t.Fatalf("Click save query: %v", err)
	}
	tt.Frame()
	if !tt.HasText("查询名称") {
		t.Fatalf("save dialog was not shown: %v", tt.Texts())
	}

	// An empty name should show a warning and keep the dialog open.
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("Click save: %v", err)
	}
	tt.Frame()
	if !tt.HasText("请输入查询名称") {
		t.Fatalf("empty name did not produce a warning: %v", tt.Texts())
	}
	if !app.sql.queries.saveOpen {
		t.Fatalf("an empty name should not close the dialog")
	}

	// Saving succeeds after entering a name.
	if err := tt.Click("查询名称"); err != nil {
		t.Fatalf("Click query name: %v", err)
	}
	tt.Frame()
	tt.Type("Recent warnings")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("Click save: %v", err)
	}
	pump(t, tt, sched, "save query", func() bool { return !app.sql.queries.saveOpen })
	if f.lastSavedName != "Recent warnings" {
		t.Errorf("saved name = %q", f.lastSavedName)
	}
	if f.lastSavedKind != config.SavedQueryKindBasic {
		t.Errorf("saved kind = %q, want basic", f.lastSavedKind)
	}
	if !strings.Contains(f.lastSavedSQL, "SELECT") {
		t.Errorf("unexpected saved SQL: %q", f.lastSavedSQL)
	}

	// Duplicate name: show a warning and keep the dialog open.
	f.saveQueryErr = ErrQueryExists
	if err := tt.Click("保存查询"); err != nil {
		t.Fatalf("Click save query: %v", err)
	}
	tt.Frame()
	if err := tt.Click("查询名称"); err != nil {
		t.Fatalf("Click query name: %v", err)
	}
	tt.Frame()
	tt.Type("dup")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("Click save: %v", err)
	}
	pump(t, tt, sched, "duplicate name warning", func() bool { return tt.HasText("该查询名称已存在") })
	if !app.sql.queries.saveOpen {
		t.Errorf("a duplicate name should not close the dialog")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("Click cancel: %v", err)
	}
	tt.Frame()
}

func TestSQLLoadSavedQuery(t *testing.T) {
	const saved = "SELECT * FROM protocol_csv_ascii WHERE event_level = 'Warn'"
	f := &fakeController{
		status:       Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:        []DBFile{{Name: "logs_20261105_100000.db"}},
		savedQueries: []SavedQuery{{Name: "Warnings", SQL: saved, Kind: "basic"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load columns", func() bool { return len(app.sql.columns) > 0 })

	if err := tt.Click("加载"); err != nil {
		t.Fatalf("Click load: %v", err)
	}
	pump(t, tt, sched, "saved query list", func() bool { return tt.HasText("Warnings") })
	if err := tt.Click("Warnings"); err != nil {
		t.Fatalf("Click saved query: %v", err)
	}
	tt.Frame()
	// After loading, the statement is parsed back into the query bar: the body is kept, a paging tail is appended, and it runs once.
	if app.sql.baseStmt != saved || !strings.HasPrefix(app.sql.stmt, saved) ||
		!strings.Contains(app.sql.stmt, "LIMIT ") {
		t.Errorf("unexpected statement after loading: stmt=%q base=%q", app.sql.stmt, app.sql.baseStmt)
	}
	if app.sql.tableSel != "protocol_csv_ascii" || app.sql.where != "event_level = 'Warn'" {
		t.Errorf("query bar was not synced after loading: table=%q where=%q", app.sql.tableSel, app.sql.where)
	}
	if app.sql.parseWarn {
		t.Errorf("a parseable statement should not be marked as a parse failure")
	}
	if tt.HasText("已保存的查询") {
		t.Errorf("the menu should close after loading")
	}
}

func TestSQLDeleteSavedQueryConfirmation(t *testing.T) {
	const saved = "SELECT * FROM protocol_csv_ascii WHERE event_level = 'Warn'"
	f := &fakeController{
		status:       Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:        []DBFile{{Name: "logs_20261105_100000.db"}},
		savedQueries: []SavedQuery{{Name: "Warnings", SQL: saved, Kind: "basic"}},
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "load columns", func() bool { return len(app.sql.columns) > 0 })

	if err := tt.Click("加载"); err != nil {
		t.Fatalf("Click load: %v", err)
	}
	pump(t, tt, sched, "saved query list", func() bool { return tt.HasText("Warnings") })

	// Clicking the delete symbol asks for confirmation; canceling keeps the query.
	if err := tt.Click("删除查询"); err != nil {
		t.Fatalf("Click delete query: %v", err)
	}
	tt.Frame()
	if !app.sql.queries.deleteOpen || !tt.HasText("确定删除查询「Warnings」？此操作不可撤销。") {
		t.Fatalf("delete confirmation dialog was not shown: %v", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("Click cancel: %v", err)
	}
	tt.Frame()
	if app.sql.queries.deleteOpen || f.deletedQueryName != "" {
		t.Errorf("cancel should keep the query: open=%v deleted=%q", app.sql.queries.deleteOpen, f.deletedQueryName)
	}

	// Confirming deletes the query and updates the cached list.
	if err := tt.Click("加载"); err != nil {
		t.Fatalf("Click load again: %v", err)
	}
	pump(t, tt, sched, "saved query list again", func() bool { return tt.HasText("Warnings") })
	if err := tt.Click("删除查询"); err != nil {
		t.Fatalf("Click delete query again: %v", err)
	}
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("Click delete: %v", err)
	}
	pump(t, tt, sched, "delete saved query", func() bool { return f.deletedQueryName == "Warnings" })
	if f.deletedQueryKind != config.SavedQueryKindBasic {
		t.Errorf("deleted kind = %q, want basic", f.deletedQueryKind)
	}
	tt.Frame()
	if len(app.sql.queries.saved) != 0 {
		t.Errorf("cached saved queries = %+v, want empty", app.sql.queries.saved)
	}
	if !tt.HasText("已删除查询「Warnings」") {
		t.Errorf("delete toast was not shown: %v", tt.Texts())
	}
}

func TestSQLExportMenu(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs_20261105_100000.db", QueueCap: 10000},
		files:  []DBFile{{Name: "logs_20261105_100000.db"}},
		sqlRes: QueryResult{
			Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}},
			Rows:    [][]string{{"1"}},
		},
	}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "SQL results", func() bool { return tt.HasText("INTEGER") })

	if err := tt.Click("导出"); err != nil {
		t.Fatalf("Click export: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"CSV（逗号分隔）", "Excel（XLSX）", "JSON", "Markdown"} {
		if !tt.HasText(want) {
			t.Errorf("export menu is missing %q: %v", want, tt.Texts())
		}
	}
	// Close the menu to avoid triggering the native save dialog.
	tt.Key(0, myui.KeyEscape)
	tt.Frame()
	if tt.HasText("CSV（逗号分隔）") {
		t.Errorf("the export menu should close after Esc")
	}
}

func TestSettingsSave(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("设置"); err != nil {
		t.Fatalf("Click Settings: %v", err)
	}
	// Save-type settings live on the "Capture & Storage" tab, so switch tabs first.
	if err := tt.Click("采集与存储"); err != nil {
		t.Fatalf("Click Capture & Storage tab: %v", err)
	}
	// The save button is reachable by scrolling in a normal 1280x800 viewport.
	if err := tt.Click("保存设置"); err != nil {
		t.Fatalf("Click save settings: %v", err)
	}
	pump(t, tt, sched, "save success message", func() bool {
		return tt.HasText("已保存：轮转配置立即生效；数据目录、队列/批量、日志级别需重启应用后生效。")
	})

	f.mu.Lock()
	saved := f.saved
	f.mu.Unlock()
	if saved == nil || saved.QueueSize != 10000 || saved.Cron != "0 0 1 * *" {
		t.Fatalf("unexpected saved settings: %+v", saved)
	}
}

func TestSettingsAboutShowsVersionAndRepository(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	app, tt, _ := newUIForTest(t, f, Options{Version: "1.2.3"})
	tt.Frame()

	if err := tt.Click(app.t(Label_Page_Settings)); err != nil {
		t.Fatalf("Click Settings: %v", err)
	}
	if err := tt.Click(app.t(Label_SettingsTab_About)); err != nil {
		t.Fatalf("Click About tab: %v", err)
	}
	tt.Frame()

	if !tt.HasText("1.2.3") {
		t.Errorf("About tab does not show the version: %v", tt.Texts())
	}
	if !tt.HasText(RepositoryURL) {
		t.Errorf("About tab does not show the repository URL: %v", tt.Texts())
	}
	if err := tt.Click(RepositoryURL); err != nil {
		t.Fatalf("Click repository link: %v", err)
	}
	tt.Frame()
	opened := tt.OpenedURLs()
	if len(opened) != 1 || opened[0] != RepositoryURL {
		t.Errorf("opened URLs = %v, want [%s]", opened, RepositoryURL)
	}
}

func TestConnectionsPageShowsConfigAndPeers(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		conns: []Connection{{
			ID: "server-1", Name: "server-1", Type: "server", Protocol: "Protocol_CSV_ASCII",
			Status: "running", Enabled: true,
			LocalIP: "127.0.0.1", LocalPort: 9000, LocalAddr: "127.0.0.1:9000",
			ActiveConns: 1, ReceivedTotal: 42,
			ReconnectInitialMS: 1000, ReconnectMaxMS: 30000,
			Peers: []Peer{{RemoteAddr: "10.0.0.1:5000", Received: 42, ConnectedAt: time.Now()}},
		}},
	}
	app, tt, _ := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("连接"); err != nil {
		t.Fatalf("Click Connections: %v", err)
	}
	tt.Frame()
	if err := tt.Click("server-1"); err != nil {
		t.Fatalf("select connection: %v", err)
	}
	tt.Frame()

	if !tt.HasText("运行中") {
		t.Errorf("running status is not displayed: %v", tt.Texts())
	}
	if !tt.HasText("127.0.0.1:9000") {
		t.Errorf("listen address is not displayed")
	}
	if !tt.HasText("10.0.0.1:5000") {
		t.Errorf("remote client list is not displayed")
	}
	if !tt.HasText("运行中：需先停止才能编辑/删除") {
		t.Errorf("the editing restriction hint for running connections is missing")
	}

	app.Stop()
	app.Stop()
	f.mu.Lock()
	n := f.stopCount
	f.mu.Unlock()
	if n != 1 {
		t.Errorf("Stop call count = %d, want 1", n)
	}
}

func TestConnectionsCreateAndSave(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("连接"); err != nil {
		t.Fatalf("Click Connections: %v", err)
	}
	if err := tt.Click("新建连接"); err != nil {
		t.Fatalf("Click new connection: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存连接"); err != nil {
		t.Fatalf("Click save connection: %v", err)
	}
	pump(t, tt, sched, "save connection", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.savedConn != nil
	})

	f.mu.Lock()
	saved := f.savedConn
	f.mu.Unlock()
	if saved == nil {
		t.Fatalf("SaveConnection was not called")
	}
	if saved.ID != "conn-9" || saved.Type != "server" || saved.Protocol != "Protocol_CSV_ASCII" {
		t.Errorf("unexpected saved content: %+v", saved)
	}
	if saved.LocalPort != 9000 || saved.ReconnectInitialMS != 1000 || saved.ReconnectMaxMS != 30000 {
		t.Errorf("unexpected defaults: %+v", saved)
	}
	if !tt.HasText("已保存连接配置") {
		t.Errorf("save success message is missing: %v", tt.Texts())
	}
}

func TestConnectionsStartButton(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		conns: []Connection{{
			ID: "c1", Name: "c1", Type: "server", Protocol: "Protocol_CSV_ASCII",
			Status: "stopped", Enabled: true, LocalIP: "127.0.0.1", LocalPort: 9100,
			LocalAddr: "127.0.0.1:9100",
		}},
	}
	_, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("c1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("启动连接"); err != nil {
		t.Fatalf("Click start connection: %v", err)
	}
	pump(t, tt, sched, "start connection", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.startedID == "c1"
	})
}

// TestEnglishUIRendersNoChinese ensures no Chinese copy remains on any page in English mode.
func TestEnglishUIRendersNoChinese(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs.db", QueueCap: 1, DataDir: "/tmp/data"},
		settings: Settings{
			QueueSize: 10000, BatchSize: 500, BatchIntervalMS: 500, WALAutoCheckpoint: 1000,
			Cron: "0 0 1 * *", LogLevel: "info", LogKeepDays: 14,
			SQLTimeoutSeconds: 30, SQLMaxRows: 10000, LogViewerRows: 500, Language: "en",
		},
		autostartSupported: true,
	}
	_, tt, _ := newUIForTest(t, f)
	tt.SetSize(1280, 1800)
	tt.Frame()

	// Language options show each language's native name (such as the Chinese label), which is data rather than untranslated copy.
	languageNames := make(map[string]bool, len(languageLabels))
	for _, label := range languageLabels {
		languageNames[label] = true
	}
	pages := []string{"Dashboard", "Connections", "Log Viewer", "SQL Explorer", "Protocols", "Settings"}
	for _, page := range pages {
		if err := tt.Click(page); err != nil {
			t.Fatalf("navigate to %s: %v", page, err)
		}
		tt.Frame()
		for _, text := range tt.Texts() {
			if languageNames[text] {
				continue
			}
			if containsCJK(text) {
				t.Errorf("page %s still contains Chinese in English mode: %q", page, text)
			}
		}
	}
}

func containsCJK(s string) bool {
	for _, r := range s {
		if r >= 0x4e00 && r <= 0x9fff {
			return true
		}
	}
	return false
}

func TestLanguageHotSwitch(t *testing.T) {
	f := &fakeController{
		status:             Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		autostartSupported: true,
	}
	app, tt, _ := newUIForTest(t, f)
	tt.SetSize(1280, 1800)
	tt.Frame()
	// newUIForTest explicitly starts in Chinese; the product default is covered
	// by TestUIDefaultsToEnglish.
	if !tt.HasText("仪表盘") {
		t.Fatalf("expected the Chinese test fixture: %v", tt.Texts())
	}

	if err := tt.Click("设置"); err != nil {
		t.Fatalf("Click Settings: %v", err)
	}
	tt.Frame()
	if err := tt.Click("English"); err != nil {
		t.Fatalf("Click English: %v", err)
	}
	tt.Frame()

	if app.lang != langEN {
		t.Errorf("UI language = %q, want en", app.lang)
	}
	f.mu.Lock()
	lang := f.language
	f.mu.Unlock()
	if lang != "en" {
		t.Errorf("SetLanguage(%q), want en", lang)
	}
	if !tt.HasText("Dashboard") {
		t.Errorf("English navigation is not shown after switching: %v", tt.Texts())
	}
	if !tt.HasText("Start with Windows (current user)") {
		t.Errorf("the settings page did not switch to English")
	}
}

// TestLanguageFallbackAndUnknownLocale verifies missing copy, unknown-language
// fallback, and that the language reaches the shell's localization source.
func TestLanguageFallbackAndUnknownLocale(t *testing.T) {
	f := &fakeController{
		status:   Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		settings: Settings{Language: "zh"},
	}
	app, _, _ := newUIForTest(t, f)
	if got := app.t("No_Such_Key"); got != "No_Such_Key" {
		t.Errorf("missing copy should ultimately fall back to the key itself, got %q", got)
	}
	app.applyLanguage("en")
	if got := app.ClosingTitle(); got != "TCP Log Collector (closing...)" {
		t.Errorf("English closing title = %q", got)
	}
	if app.lang != langEN {
		t.Errorf("shell locale language = %q, want %q", app.lang, langEN)
	}
	app.applyLanguage("unknown-Locale")
	if got := app.ClosingTitle(); got != "TCP Log Collector (closing...)" {
		t.Errorf("an unknown language should fall back to the default English, got %q", got)
	}
}

// TestMygoLocaleTag verifies the app code to catalog tag mapping: MyGo and
// Onevra ship Chinese as "zh-Hans", so a bare "zh" must not reach them.
func TestMygoLocaleTag(t *testing.T) {
	for code, want := range map[string]string{
		"zh": "zh-Hans",
		"en": "en",
		"":   "",
	} {
		if got := mygoLocaleTag(code); got != want {
			t.Errorf("mygoLocaleTag(%q) = %q, want %q", code, got, want)
		}
	}
}

// TestUIDefaultsToEnglish verifies the product default when config has no
// language value; newUIForTest's fixture is Chinese to keep the other UI tests
// focused on localized copy.
func TestUIDefaultsToEnglish(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		settings: Settings{
			QueueSize: 10000, BatchSize: 500, BatchIntervalMS: 500, WALAutoCheckpoint: 1000,
			Cron: "0 0 1 * *", LogLevel: "info", LogKeepDays: 14,
			SQLTimeoutSeconds: 30, SQLMaxRows: 10000, LogViewerRows: 500,
			UI: UIPreferences{
				Appearance: "light", Density: "standard", ZebraRows: true,
				TableView: false, TabularNumbers: true, StatusBarMode: "standard",
			},
		},
	}
	app, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if app.lang != langEN {
		t.Fatalf("UI language = %q, want en", app.lang)
	}
	if !tt.HasText("Dashboard") {
		t.Fatalf("English navigation is not shown: %v", tt.Texts())
	}
}

func TestAutostartToggle(t *testing.T) {
	f := &fakeController{
		status:             Status{Running: true, DBFile: "logs.db", QueueCap: 1},
		autostartSupported: true,
	}
	_, tt, _ := newUIForTest(t, f)
	tt.SetSize(1280, 1800)
	tt.Frame()
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	sw, ok := tt.AccessByRole(myui.RoleSwitch, "开机自启（当前用户）")
	if !ok {
		t.Fatal("autostart switch not found")
	}
	tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	tt.Frame()

	f.mu.Lock()
	set := f.autostartSet
	f.mu.Unlock()
	if set == nil || !*set {
		t.Fatalf("autostart was not enabled: %v", set)
	}
}

func TestNavigationToAllPages(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	_, tt, _ := newUIForTest(t, f)
	tt.Frame()
	for _, page := range []string{"连接", "日志浏览", "SQL 查询", "设置", "仪表盘"} {
		if err := tt.Click(page); err != nil {
			t.Fatalf("navigate to %s: %v", page, err)
		}
		if !tt.HasText(page) {
			t.Errorf("page title is not displayed: %s", page)
		}
	}
}

// TestAppearanceHotSwitch verifies the appearance controls on the settings page:
// theme color swatches and the appearance mode apply to the UI live after a click and persist.
func TestAppearanceHotSwitch(t *testing.T) {
	f := &fakeController{status: Status{Running: true, DBFile: "logs.db", QueueCap: 1}}
	app, tt, _ := newUIForTest(t, f)
	tt.Frame()

	if err := tt.Click("设置"); err != nil {
		t.Fatalf("Click Settings: %v", err)
	}
	// The settings page is organized into tabs; switch to the appearance tab first.
	if err := tt.Click("外观"); err != nil {
		t.Fatalf("Click appearance tab: %v", err)
	}
	tt.Frame()
	if err := tt.Click("蓝色"); err != nil {
		t.Fatalf("Click blue swatch: %v", err)
	}
	tt.Frame()
	if app.appear.prefs.ThemeColor != "blue" {
		t.Errorf("live-applied theme color = %q, want blue", app.appear.prefs.ThemeColor)
	}
	if err := tt.Click("深色"); err != nil {
		t.Fatalf("Click dark mode: %v", err)
	}
	tt.Frame()
	if app.appear.prefs.Appearance != "dark" {
		t.Errorf("live-applied appearance mode = %q, want dark", app.appear.prefs.Appearance)
	}
	f.mu.Lock()
	savedTheme, savedMode := f.settings.UI.ThemeColor, f.settings.UI.Appearance
	f.mu.Unlock()
	if savedTheme != "blue" || savedMode != "dark" {
		t.Errorf("SetAppearance persisted = (%q, %q), want (blue, dark)", savedTheme, savedMode)
	}
}
