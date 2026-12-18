// Package ui implements the mygo native desktop interface (no WebView) and decouples it from the background collection pipeline:
// pages depend only on the Controller interface defined in this file; see backend.go for the real implementation.
package ui

import (
	"context"
	"errors"
	"time"

	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/plc"
	"tcp-log-collector/internal/rawlog"
)

// Alert is one alert in the Dashboard alerts area.
// Key is the i18n message identifier (the key in the locale files), and Args are template arguments.
type Alert struct {
	ID           int64
	Kind         string
	Key          string
	Args         []any
	Count        int64
	CreatedAt    time.Time
	Acknowledged bool
}

// Status is the runtime status snapshot required by the Dashboard.
type Status struct {
	Running bool

	ListenAddr string
	Uptime     time.Duration

	ServerCount   int
	ClientCount   int
	ActiveConns   int
	ReceivedTotal int64
	ReceivedRate  float64
	QueueLen      int
	QueueCap      int

	DBFile       string
	DBPath       string
	DBSizeMB     float64
	NextRotation time.Time
	// DataDir is the fixed data root directory (<program dir>/data); display-only and not configurable.
	DataDir string

	WrittenRecords int64
	DroppedRecords int64
	WriteFailures  int64
	LastCommitID   int64
	LastCommitAt   time.Time

	Resyncs        int64
	DiscardedBytes int64
	ParseFailures  int64
	ConnErrors     int64
	IdleTimeouts   int64

	Alerts []Alert
}

// DBFile is a database file in the data directory.
type DBFile struct {
	Name      string
	Path      string
	CreatedAt time.Time
	SizeMB    float64
}

// RawEntry is one record in the Log Viewer:
// KindData is the raw bytes from a single socket Read (may contain partial packets, coalesced packets, or garbage bytes),
// KindMessage is a TCP connection established/closed event (single line, no HEX).
type RawEntry struct {
	Seq    uint64
	Time   time.Time
	Source string
	Kind   rawlog.EntryKind
	Data   []byte
	Text   string
}

// QueryColumn is one column of a SQL query result.
type QueryColumn struct {
	Name string
	Type string
}

// QueryResult is the execution result of the SQL Explorer.
type QueryResult struct {
	Columns []QueryColumn
	Rows    [][]string
	// Truncated is used only by the non-paged RunSQL (the result was truncated by maxRows).
	Truncated bool
	// Total is the total number of rows matched by the paged query (-1 if unknown); Page/PageSize echo the paging parameters.
	Total    int64
	Page     int
	PageSize int
	Elapsed  time.Duration
}

// TableColumn describes one column of a database table (for SQL page completion and column type display).
type TableColumn struct {
	Name string
	Type string
	PK   bool
}

// SavedQuery is a favorite query saved on the SQL page. Kind is "basic" or
// "advanced" and scopes both its name space and its Load list.
type SavedQuery struct {
	Name string
	SQL  string
	Kind string
}

// ErrQueryExists indicates that the query name already exists when saving.
var ErrQueryExists = errors.New("query name already exists")

// UIPreferences holds display-only preferences: theme, font, and data presentation.
// Config stores only stable enums/raw values, never translated text.
type UIPreferences struct {
	// ThemeColor is the built-in theme color ID (empty means the default accent color).
	ThemeColor string
	// Font is the UI font family (empty means the system default font).
	Font string
	// FontSize is the UI font size (0 means follow the theme default).
	FontSize float32
	// FontWeight is the UI text weight (0 means follow the theme default; otherwise 100–900).
	FontWeight int
	// LineHeight is the line height multiplier (0 means follow the theme default; otherwise 1.0–2.0).
	LineHeight float32
	// Appearance is the appearance mode: "system" / "light" / "dark".
	Appearance string
	// Density is the UI density: compact / standard / comfortable.
	Density string
	// ZebraRows controls zebra striping for data lists/tables.
	ZebraRows bool
	// TableView controls whether the log viewer uses a resizable-column table view.
	TableView bool
	// TabularNumbers controls tabular (monospaced) digit glyphs for numeric values.
	TabularNumbers bool
	// StatusBarMode is the status bar mode: standard / compact.
	StatusBarMode string
}

// Settings is the editable configuration on the Settings page (the directory is fixed to <program dir>/data and is not editable).
type Settings struct {
	QueueSize         int
	BatchSize         int
	BatchIntervalMS   int
	WALAutoCheckpoint int

	Cron      string
	MaxSizeMB float64

	LogLevel    string
	LogKeepDays int

	SQLTimeoutSeconds int
	SQLMaxRows        int

	// LogViewerRows is the maximum number of rows retained by the Log Viewer list and the in-memory buffer.
	LogViewerRows int

	// Language is the language code in the i18n locale registry.
	Language string

	// UpdateChannel is the update channel shown in Settings → About: stable
	// or beta.
	UpdateChannel string

	// UI holds theme, font, and data presentation preferences.
	UI UIPreferences
}

// Peer is a remote client under a Server connection.
type Peer struct {
	RemoteAddr  string
	ConnectedAt time.Time
	Received    int64
}

// Connection is both the edit draft for the Connections page and a runtime snapshot.
type Connection struct {
	ID       string
	Name     string
	Type     string // "server" / "client"
	Protocol string
	Enabled  bool

	LocalIP    string
	LocalPort  int
	RemoteIP   string
	RemotePort int

	ReconnectInitialMS int
	ReconnectMaxMS     int
	IdleTimeoutMS      int

	Status        string // stopped / running / connecting / connected / backoff
	LocalAddr     string
	RemoteAddr    string
	ActiveConns   int
	Peers         []Peer
	ReceivedTotal int64
	ConnErrors    int64
	LastError     string
	NextRetryAt   time.Time
}

// Controller is the UI's only entry point to the backend. Implementations must be concurrency-safe and must not block the UI thread.
type Controller interface {
	Status() Status
	Files() []DBFile
	AckAlert(id int64) bool
	AckAllAlerts() int

	// RawLogSince returns raw TCP packets with a sequence number greater than seq (oldest first).
	RawLogSince(seq uint64) []RawEntry
	// ClearRawLog clears the raw packet in-memory buffer and returns the current maximum sequence number.
	// Log files are unaffected; the returned sequence becomes the new baseline for subsequent incremental fetches.
	ClearRawLog() uint64
	// WriteToLogOn reports whether raw packet log file writing is enabled.
	WriteToLogOn() bool
	// SetWriteToLog enables/disables log file writing and persists the config.
	SetWriteToLog(on bool) error

	RunSQL(ctx context.Context, file string, stmt string, timeout time.Duration, maxRows int) (QueryResult, error)
	// RunSQLPage executes a paged query: COUNT for the total, LIMIT/OFFSET for the current page.
	RunSQLPage(ctx context.Context, file string, stmt string, page, pageSize int, timeout time.Duration) (QueryResult, error)
	// Tables lists the business tables in a database file (excluding sqlite_ internal tables and schema_meta).
	Tables(ctx context.Context, file string) ([]string, error)
	// TableColumns returns a table's column info (name, type, primary key flag).
	TableColumns(ctx context.Context, file, table string) ([]TableColumn, error)
	// SaveQuery saves a favorite query of the given kind; returns ErrQueryExists if the name already exists in that kind.
	SaveQuery(ctx context.Context, kind, name, stmt string) error
	// DeleteSavedQuery removes a saved query of the given kind by name.
	DeleteSavedQuery(ctx context.Context, kind, name string) error
	// SavedQueries returns all saved queries of both kinds (sorted by kind then name).
	SavedQueries(ctx context.Context) ([]SavedQuery, error)
	// SQLSession returns the persisted Basic/Advanced SQL Explorer workspace.
	SQLSession() config.SQLSession
	// SaveSQLSession persists the workspace without results or result tabs.
	SaveSQLSession(session config.SQLSession) error

	Settings() Settings
	SaveSettings(s Settings) error
	SetLanguage(language string) error
	// SetUpdateChannel persists the update channel (stable or beta).
	SetUpdateChannel(channel string) error
	// SetUIPreferences persists all display-only preferences (the UI applies the hot-swap immediately).
	SetUIPreferences(p UIPreferences) error

	AutostartSupported() bool
	AutostartEnabled() (bool, error)
	SetAutostart(enabled bool) error

	Protocols() []string
	Connections() []Connection
	NextConnectionID() string
	SaveConnection(c Connection) error
	DeleteConnection(id string) error
	StartConnection(id string) error
	StopConnection(id string) error

	// Variables page (PLC S7 / OPC UA variable read/write). Connections are
	// never dialed automatically: ConnectPLC is the only explicit entry.
	VariableTabs() config.Variables
	SaveVariableTabs(v config.Variables) error
	ConnectPLC(id string) error
	DisconnectPLC(id string) error
	// PLCStatuses returns the runtime snapshots (state + latest values) to poll.
	PLCStatuses() []plc.Status
	ReadPLCVar(connID, varID string) error
	WritePLCVar(connID, varID, value string) error
	// PausePLCVar pauses or resumes the auto poll of one variable (the read
	// button toggle); it returns quickly and is safe on the UI thread.
	PausePLCVar(connID, varID string, paused bool) error
	// BrowseOPCUA lists one level of the address space below parent (empty =
	// Objects). It may block on network IO — call it off the UI thread.
	BrowseOPCUA(connID, parent string) ([]plc.BrowseNode, error)
	// OPCUANodeType resolves the data type of one node. A node that cannot be
	// bound returns typ "" with selectable false; reason names why (struct or
	// array) so the UI can show a targeted hint. May block — call off the UI
	// thread.
	OPCUANodeType(connID, nodeID string) (typ string, selectable bool, reason string, err error)

	Stop()
}
