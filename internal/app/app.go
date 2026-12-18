// Package app wires together config, logging, storage, the queue, the Writer
// and the Connection Manager, and performs graceful shutdown in the order
// defined by spec chapter 8.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/logging"
	"tcp-log-collector/internal/pipeline"
	"tcp-log-collector/internal/plc"
	"tcp-log-collector/internal/plugin"
	_ "tcp-log-collector/internal/protocols/all"
	"tcp-log-collector/internal/protocols/protocol_a"
	"tcp-log-collector/internal/rawlog"
	"tcp-log-collector/internal/stats"
	"tcp-log-collector/internal/storage"
	"tcp-log-collector/internal/tcp"
)

// Defaults.
const (
	DefaultListenAddr = "127.0.0.1:9000"
	DefaultConnID     = "server-1"
	shutdownTimeout   = 30 * time.Second
)

// Options configures the application.
type Options struct {
	// RootDir overrides the data root directory (default <executable dir>/data).
	// It is only used for test injection and is not exposed by the CLI or UI.
	RootDir string
	// ListenAddr / ConnID are only used to seed a default Server connection
	// when the config file contains no connections.
	ListenAddr string
	ConnID     string
	// NoLock skips the single-instance lock when true (for tests).
	NoLock bool
	// Console controls whether logs are also written to the console.
	Console bool
}

// App is a fully assembled runtime instance.
type App struct {
	opts   Options
	cfg    config.App
	paths  config.Paths
	logger *slog.Logger

	logCloser io.Closer
	lock      *Lock

	stats    *stats.Counters
	alerts   *pipeline.AlertStore
	queue    *pipeline.Queue
	store    *storage.Manager
	writer   *pipeline.Writer
	registry *plugin.Registry
	manager  *tcp.Manager
	rawLog   *rawlog.Hub
	plcMgr   *plc.Manager

	// saveMu serializes config file writes: settings, connections and saved
	// queries share a single document.
	saveMu sync.Mutex

	mu        sync.Mutex
	started   bool
	startedAt time.Time
	writerErr chan error
	stopOnce  sync.Once
	stopErr   error
}

// ErrAlreadyStarted indicates that Start was called more than once.
var ErrAlreadyStarted = errors.New("collector is already running")

// New loads the config and assembles all components (without starting network listeners).
func New(opts Options) (*App, error) {
	if opts.ListenAddr == "" {
		opts.ListenAddr = DefaultListenAddr
	}
	if opts.ConnID == "" {
		opts.ConnID = DefaultConnID
	}

	paths, err := config.ResolvePaths(opts.RootDir)
	if err != nil {
		return nil, err
	}
	if err := paths.Ensure(); err != nil {
		return nil, err
	}

	// Take the single-instance lock first so two processes cannot initialize
	// and write config.json at the same time.
	var lock *Lock
	if !opts.NoLock {
		if lock, err = AcquireLock(paths.Root); err != nil {
			return nil, err
		}
	}

	cfg, warnings, err := config.Load(paths.ConfigFile)
	if err != nil {
		if lock != nil {
			lock.Release()
		}
		return nil, err
	}

	logger, closer, err := logging.New(logging.Options{
		Dir:      paths.AppLogDir,
		Level:    cfg.Log.Level,
		KeepDays: cfg.Log.KeepDays,
		Console:  opts.Console,
	})
	if err != nil {
		if lock != nil {
			lock.Release()
		}
		return nil, err
	}
	for _, w := range warnings {
		logger.Warn("invalid config value, fell back to default", "detail", w)
	}

	a := &App{
		opts:      opts,
		paths:     paths,
		logger:    logger,
		logCloser: closer,
		lock:      lock,
		stats:     stats.New(),
		alerts:    pipeline.NewAlertStore(),
		registry:  plugin.Default,
		rawLog:    rawlog.New(rawlog.Options{Capacity: cfg.LogViewer.MaxRows, Logger: logger}),
		plcMgr:    plc.NewManager(logger),
	}

	// Connections: on first start, seed a default Server connection from the
	// CLI flags.
	seeded := false
	if len(cfg.Connections.Items) == 0 {
		cfg.Connections = config.SeedConnections(opts.ListenAddr, opts.ConnID, protocol_a.ProtocolName)
		seeded = true
		logger.Info("generated default connection config", "file", paths.ConfigFile, "connection", opts.ConnID)
	} else {
		logger.Info("loaded connection config", "file", paths.ConfigFile, "count", len(cfg.Connections.Items))
	}

	// Normalize settings, connections and saved queries together, then write
	// the result back only once.
	warns, dirty := cfg.NormalizeAll()
	for _, w := range warns {
		logger.Warn("config corrected", "detail", w)
	}
	// Validate before persisting: invalid config (including a first-run seed) is
	// never written to disk — otherwise the next start would load the same
	// invalid config and fail repeatedly, recoverable only by hand-editing
	// config.json.
	if err := cfg.Connections.Validate(a.registry.Names()); err != nil {
		a.releaseResources()
		return nil, fmt.Errorf("%s validation failed: %w", config.ConfigFileName, err)
	}
	if seeded || dirty {
		if err := config.Save(paths.ConfigFile, cfg); err != nil {
			logger.Warn("failed to save normalized config", "error", err)
		}
	}
	a.cfg = cfg

	// One-time migration of legacy database files at startup: the Writer is not
	// open yet, so this process has exclusive write access. On failure only log
	// a warning and leave the marker missing so the next start retries.
	if _, err := storage.MigrateDir(context.Background(), paths.DataLogDir, paths.Root,
		cfg.WALAutoCheckpoint, storage.DataFormatVersion, a.registry.InitSchemaAll, logger); err != nil {
		logger.Warn("legacy database file migration incomplete, will retry on next start", "error", err)
	}

	initCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	store, err := storage.OpenManager(initCtx, storage.ManagerOptions{
		Dir:               paths.DataLogDir,
		CronExpr:          cfg.Rotation.Cron,
		MaxSizeMB:         cfg.Rotation.MaxSizeMB,
		WALAutoCheckpoint: cfg.WALAutoCheckpoint,
		Logger:            logger,
		InitSchema:        a.registry.InitSchemaAll,
		OnWarning: func(kind, key string, args ...any) {
			a.alerts.Add(pipeline.AlertKind(kind), key, args...)
		},
	})
	if err != nil {
		a.releaseResources()
		return nil, fmt.Errorf("initialize storage: %w", err)
	}
	a.store = store

	a.queue = pipeline.NewQueue(cfg.QueueSize)
	a.writer = pipeline.NewWriter(pipeline.WriterOptions{
		Queue:         a.queue,
		Registry:      a.registry,
		Storage:       store,
		BatchSize:     cfg.BatchSize,
		BatchInterval: time.Duration(cfg.BatchIntervalMS) * time.Millisecond,
		Logger:        logger,
		Stats:         a.stats,
		Alerts:        a.alerts,
	})
	a.manager = tcp.NewManager(tcp.ManagerOptions{
		Queue:       a.queue,
		Stats:       a.stats,
		Logger:      logger,
		Registry:    a.registry,
		OnRawData:   a.rawLog.Publish,
		OnConnEvent: a.rawLog.PublishConnection,
	})
	if err := a.manager.SetConnections(cfg.Connections.Items); err != nil {
		a.releaseResources()
		return nil, err
	}

	// Restore "Write to log" from config: on failure only log a warning; neither
	// collection nor UI startup is affected.
	if cfg.LogViewer.WriteToLog {
		if err := a.rawLog.EnableFile(paths.DataLogDir, cfg.Rotation.Cron, cfg.Rotation.MaxSizeMB); err != nil {
			logger.Warn("failed to restore raw packet log writing", "error", err)
		}
	}

	logger.Info("application initialized",
		"root_dir", paths.Root,
		"config_file", paths.ConfigFile,
		"app_log_dir", paths.AppLogDir,
		"data_log_dir", paths.DataLogDir,
		"db_file", store.File(),
		"connections", len(cfg.Connections.Items),
		"protocols", a.registry.Names(),
		"queue_size", cfg.QueueSize,
		"batch_size", cfg.BatchSize,
		"batch_interval_ms", cfg.BatchIntervalMS,
		"rotation_cron", cfg.Rotation.Cron,
		"rotation_max_size_mb", cfg.Rotation.MaxSizeMB)
	return a, nil
}

// Start starts all enabled connections and the Writer (non-blocking).
// Network components and the Writer are managed by Manager/Stop and take no
// external ctx.
func (a *App) Start() error {
	a.mu.Lock()
	if a.started {
		a.mu.Unlock()
		return ErrAlreadyStarted
	}
	a.started = true
	a.startedAt = time.Now()
	// Publish writerErr and started in the same critical section: otherwise a
	// Stop landing in the window between the two reads started=true and
	// writerErr=nil, skips waiting for the Writer, closes the queue/database,
	// and only then does the Writer start, silently dropping pending batches.
	writerErr := make(chan error, 1)
	a.writerErr = writerErr
	a.mu.Unlock()

	started, err := a.manager.StartAllEnabled()
	if err != nil {
		a.logger.Warn("some connections failed to start", "started", started, "error", err)
	}

	go func() {
		err := a.writer.Run(context.Background())
		// Unblock Receivers stuck on a full queue once the Writer exits:
		// otherwise, if the Writer dies while the queue is full, Receivers hang
		// in PushBlocking and graceful shutdown cannot complete. On a normal
		// shutdown (exit after draining) the call is a harmless no-op.
		a.queue.Abort()
		writerErr <- err
	}()

	a.logger.Info("collector started",
		"connections_started", started,
		"listen_addrs", a.ListenAddrs())
	return nil
}

// Running reports whether the collector is started and not yet stopped.
func (a *App) Running() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.started
}

// StartedAt returns when the collector was started (used by the Dashboard to
// compute uptime).
func (a *App) StartedAt() (time.Time, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.startedAt, a.started
}

// Run starts and blocks until ctx is cancelled, then shuts down in the order
// defined by spec chapter 8 (used in headless mode).
func (a *App) Run(ctx context.Context) error {
	if err := a.Start(); err != nil {
		return err
	}
	<-ctx.Done()
	a.logger.Info("received exit signal, starting graceful shutdown")
	return a.Stop()
}

// Stop performs a graceful shutdown; it is idempotent and may be called repeatedly.
func (a *App) Stop() error {
	a.stopOnce.Do(func() { a.stopErr = a.shutdownOnce() })
	return a.stopErr
}

func (a *App) shutdownOnce() error {
	a.mu.Lock()
	started := a.started
	writerErr := a.writerErr
	a.started = false
	a.mu.Unlock()

	if started {
		// Steps 1-4: stop listeners and reconnects, close connections, and wait
		// for all Receivers to exit. A Receiver may be blocked in PushBlocking
		// (queue full) waiting for the Writer to drain; if the Writer hangs
		// (database writes not responding instead of returning an error),
		// StopAll never returns and the writerStuck timeout below is never
		// reached. Add a watchdog: on timeout, force Abort on the queue to
		// unblock Receivers so shutdown can still reach the writerStuck branch.
		stopDone := make(chan struct{})
		go func() {
			select {
			case <-stopDone:
			case <-time.After(2 * shutdownTimeout):
				a.logger.Error("timed out waiting for Receivers to exit, forcing queue unblock")
				a.queue.Abort()
			}
		}()
		a.manager.StopAll()
		close(stopDone)
		// No more raw packets are produced: flush pending entries and close the
		// log file.
		a.rawLog.Close()
		// Steps 5-6: confirm there are no more producers, then close the central queue.
		a.queue.Close()
		// Steps 7-8: the Writer drains the remaining messages and commits the final batch.
		writerStuck := false
		if writerErr != nil {
			select {
			case err := <-writerErr:
				if err != nil {
					a.logger.Error("Writer returned an error on exit", "error", err)
				}
			case <-time.After(2 * shutdownTimeout):
				writerStuck = true
				a.logger.Error("timed out waiting for the Writer to exit")
			}
		}
		if writerStuck {
			// Closing concurrently while the Writer is still writing to the
			// database causes use-after-close: skip the final close; committed but
			// uncheckpointed data is recovered from the WAL on the next open. Clear
			// a.store so releaseResources does not Close it again.
			a.logger.Error("skipping final checkpoint and database close (Writer still running, uncommitted data may remain)")
			a.mu.Lock()
			a.store = nil
			a.mu.Unlock()
		} else {
			// Steps 9-10: final checkpoint and close SQLite.
			closeCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			if err := a.store.Close(closeCtx); err != nil {
				a.logger.Error("failed to close database", "error", err)
			}
			cancel()
		}

		snap := a.stats.Snapshot()
		a.logger.Info("collector stopped",
			"received_total", snap.ReceivedTotal,
			"written_records", snap.WrittenRecords,
			"dropped_records", snap.DroppedRecords,
			"resyncs", snap.Resyncs,
			"discarded_bytes", snap.DiscardedBytes,
			"parse_failures", snap.ParseFailures,
			"conn_errors", snap.ConnErrors,
			"idle_timeouts", snap.IdleTimeouts)
	}

	// PLC connections of the Variables page exist independently of the
	// collector's start state and are stopped on every shutdown.
	a.plcMgr.StopAll()

	a.releaseResources()
	return nil
}

// ListenAddrs returns the listen addresses of running Servers.
func (a *App) ListenAddrs() []string {
	var out []string
	for _, st := range a.manager.Snapshot() {
		if st.Config.Type == config.ConnectionServer && st.State == "running" {
			out = append(out, st.LocalAddr)
		}
	}
	return out
}

// ListenAddr returns the first running listen address (falls back to the CLI
// value when no instance is running).
func (a *App) ListenAddr() string {
	if addrs := a.ListenAddrs(); len(addrs) > 0 {
		return addrs[0]
	}
	return a.opts.ListenAddr
}

// Stats returns the counters.
func (a *App) Stats() *stats.Counters { return a.stats }

// Alerts returns the alert store.
func (a *App) Alerts() *pipeline.AlertStore { return a.alerts }

// Queue returns the central queue.
func (a *App) Queue() *pipeline.Queue { return a.queue }

// Writer returns the batch writer.
func (a *App) Writer() *pipeline.Writer { return a.writer }

// Storage returns the storage manager; it returns nil after the app shuts down
// (callers must nil-check).
func (a *App) Storage() *storage.Manager {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.store
}

// Registry returns the protocol registry.
func (a *App) Registry() *plugin.Registry { return a.registry }

// RawLog returns the raw TCP packet hub (used by the Log Viewer); it returns
// nil after the app shuts down.
func (a *App) RawLog() *rawlog.Hub {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.rawLog
}

// Protocols returns the registered protocol names.
func (a *App) Protocols() []string { return a.registry.Names() }

// Config returns a deep copy of the currently effective config.
func (a *App) Config() config.App {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.Clone()
}

// applyConfig is the only path for persisting config: read current -> apply
// changes -> atomic write -> replace in memory on success. saveMu is held
// throughout so settings, connections and saved queries cannot overwrite each
// other (lost updates).
func (a *App) applyConfig(mutate func(*config.App) error) error {
	a.saveMu.Lock()
	defer a.saveMu.Unlock()

	a.mu.Lock()
	cfg := a.cfg.Clone()
	a.mu.Unlock()

	if err := mutate(&cfg); err != nil {
		return err
	}
	if err := config.Save(a.paths.ConfigFile, cfg); err != nil {
		return err
	}

	a.mu.Lock()
	a.cfg = cfg
	a.mu.Unlock()
	return nil
}

// UpdateConfig persists and applies a single config change: mutate builds the
// new value from the current in-memory config, and memory is updated after a
// successful write. All config changes (Settings, language switch, etc.) must
// go through this path so callers cannot overwrite the file with a stale copy
// and silently roll back settings the user already saved.
func (a *App) UpdateConfig(mutate func(*config.App)) error {
	return a.applyConfig(func(c *config.App) error {
		mutate(c)
		return nil
	})
}

// Paths returns the fixed directory layout.
func (a *App) Paths() config.Paths { return a.paths }

// RootDir returns the data root directory (<program dir>/data).
func (a *App) RootDir() string { return a.paths.Root }

// DataLogDir returns the directory holding the SQLite database file and raw
// packet logs (<data>/logs).
func (a *App) DataLogDir() string { return a.paths.DataLogDir }

// AppLogDir returns the application log directory (<data>/app-logs).
func (a *App) AppLogDir() string { return a.paths.AppLogDir }

// Logger returns the application logger.
func (a *App) Logger() *slog.Logger { return a.logger }

// SetRotation hot-updates and persists the rotation config. If applying it at
// runtime fails, it rolls back to the old values so the file and the runtime
// state cannot diverge. Raw packet logs and the database share the same cron
// expression and size threshold.
func (a *App) SetRotation(cronExpr string, maxSizeMB float64) error {
	if _, err := storage.ParseCron(cronExpr); err != nil {
		return err
	}
	store := a.Storage()
	if store == nil {
		return errors.New("application is closed")
	}
	old := a.Config().Rotation

	if err := store.SetRotation(cronExpr, maxSizeMB); err != nil {
		return err
	}
	rawLog := a.RawLog()
	if rawLog != nil {
		if err := rawLog.SetRotation(cronExpr, maxSizeMB); err != nil {
			_ = store.SetRotation(old.Cron, old.MaxSizeMB)
			return err
		}
	}
	if err := a.applyConfig(func(c *config.App) error {
		c.Rotation = config.Rotation{Cron: cronExpr, MaxSizeMB: maxSizeMB}
		return nil
	}); err != nil {
		_ = store.SetRotation(old.Cron, old.MaxSizeMB)
		if rawLog != nil {
			_ = rawLog.SetRotation(old.Cron, old.MaxSizeMB)
		}
		return err
	}
	return nil
}

// SaveQuery validates and saves a saved query of the given kind; a duplicate name
// in the same kind returns config.ErrQueryExists.
func (a *App) SaveQuery(kind, name, stmt string) error {
	return a.applyConfig(func(c *config.App) error {
		return c.AddSavedQuery(kind, name, stmt)
	})
}

// SavedQueries returns a copy of the saved queries (sorted by name).
func (a *App) SavedQueries() []config.SavedQuery {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.SavedQueryList()
}

// SQLSession returns a copy of the persisted SQL Explorer workspace.
func (a *App) SQLSession() config.SQLSession {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg.SQLSession == nil {
		return config.SQLSession{}
	}
	return a.cfg.SQLSession.Clone()
}

// SaveSQLSession normalizes and persists the SQL Explorer workspace through
// the shared config write path, replacing only the sql_session section.
func (a *App) SaveSQLSession(session config.SQLSession) error {
	if warnings := session.Normalize(); len(warnings) > 0 {
		for _, w := range warnings {
			a.logger.Warn("sql session normalized", "warning", w)
		}
	}
	return a.applyConfig(func(c *config.App) error {
		copy := session.Clone()
		c.SQLSession = &copy
		return nil
	})
}

// DeleteSavedQuery removes a saved query of the given kind by name and persists the change.
func (a *App) DeleteSavedQuery(kind, name string) error {
	return a.applyConfig(func(c *config.App) error {
		return c.RemoveSavedQuery(kind, name)
	})
}

// SetLanguage persists the UI language code (valid values come from the i18n
// locale registry).
func (a *App) SetLanguage(language string) error {
	normalized := config.NormalizeLanguage(language)
	if err := a.UpdateConfig(func(c *config.App) { c.Language = normalized }); err != nil {
		return err
	}
	a.logger.Info("UI language changed", "language", normalized)
	return nil
}

// Connections returns a runtime snapshot of all connections.
func (a *App) Connections() []tcp.ConnectionStatus { return a.manager.Snapshot() }

// ConnectionConfig returns a single connection's config.
func (a *App) ConnectionConfig(id string) (config.Connection, bool) {
	return a.manager.Config(id)
}

// NextConnectionID generates a new connection ID.
func (a *App) NextConnectionID() string {
	return config.NextConnectionID(a.manager.Connections())
}

// SaveConnection validates, applies and persists a connection config.
// A running connection returns tcp.ErrConnectionRunning; callers must stop it first.
func (a *App) SaveConnection(c config.Connection) error {
	if c.ID == "" {
		return errors.New("connection ID must not be empty")
	}
	c.Normalize()
	items := a.manager.Connections()
	replaced := false
	for i := range items {
		if items[i].ID == c.ID {
			items[i] = c
			replaced = true
			break
		}
	}
	if !replaced {
		items = append(items, c)
	}
	if err := (config.Connections{Items: items}).Validate(a.registry.Names()); err != nil {
		return err
	}
	if replaced {
		if err := a.manager.Update(c); err != nil {
			return err
		}
	} else {
		if err := a.manager.Add(c); err != nil {
			return err
		}
	}
	return a.saveConnections()
}

// DeleteConnection deletes and persists a connection; a running connection
// returns tcp.ErrConnectionRunning.
func (a *App) DeleteConnection(id string) error {
	if err := a.manager.Delete(id); err != nil {
		return err
	}
	return a.saveConnections()
}

// StartConnection starts a single connection.
func (a *App) StartConnection(id string) error { return a.manager.Start(id) }

// StopConnection stops a single connection.
func (a *App) StopConnection(id string) error { return a.manager.Stop(id) }

// saveConnections writes the runtime connection list back to the connections
// section of config.json.
func (a *App) saveConnections() error {
	items := a.manager.Connections()
	return a.applyConfig(func(c *config.App) error {
		c.Connections = config.Connections{
			Version: config.ConnectionsVersion,
			Items:   items,
		}
		return nil
	})
}

// VariableTabs returns a deep copy of the Variables page config.
func (a *App) VariableTabs() config.Variables {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.Variables.Clone()
}

// SaveVariableTabs validates and persists the whole Variables section (the UI
// edits tabs/connections/variables as one document). Afterwards the live PLC
// manager is synced: deleted connections stop, variable changes update their
// pollers. Running connections are never touched by a save.
func (a *App) SaveVariableTabs(v config.Variables) error {
	if v.Version == 0 {
		v.Version = config.VariablesVersion
	}
	// Normalize repairs are worth a log line: they mean the UI handed over a
	// document that needed fixing (or config.json was hand-edited).
	for _, w := range v.Normalize() {
		a.logger.Warn("variables config normalized on save", "detail", w)
	}
	if err := v.Validate(); err != nil {
		return err
	}
	if err := a.applyConfig(func(c *config.App) error {
		c.Variables = v
		return nil
	}); err != nil {
		return err
	}
	a.syncPLCManager()
	return nil
}

// syncPLCManager reconciles the live PLC connections with the saved config.
func (a *App) syncPLCManager() {
	cfg := a.Config()
	known := make(map[string]bool)
	for _, tab := range cfg.Variables.Tabs {
		for _, conn := range tab.Connections {
			known[conn.ID] = true
			a.plcMgr.SetVars(conn.ID, conn.Variables)
		}
	}
	for _, st := range a.plcMgr.Statuses() {
		if !known[st.ID] {
			a.plcMgr.Stop(st.ID)
		}
	}
}

// plcParams collects the parameter snapshot and variables of one connection.
func (a *App) plcParams(id string) (plc.Params, []config.VarDef, bool) {
	cfg := a.Config()
	for _, tab := range cfg.Variables.Tabs {
		for _, conn := range tab.Connections {
			if conn.ID == id {
				p := plc.Params{Protocol: conn.Protocol, S7: conn.S7, OPCUA: conn.OPCUA, Name: conn.Name}
				return p, conn.Variables, true
			}
		}
	}
	return plc.Params{}, nil, false
}

// ConnectPLC dials the PLC connection of the Variables page (background;
// the state is reported via PLCStatuses). Connections are never started
// automatically: only this explicit call connects.
func (a *App) ConnectPLC(id string) error {
	p, vars, ok := a.plcParams(id)
	if !ok {
		return fmt.Errorf("connection %s not found", id)
	}
	a.plcMgr.Start(id, p, vars)
	return nil
}

// DisconnectPLC stops the PLC connection (no-op when not running).
func (a *App) DisconnectPLC(id string) error {
	a.plcMgr.Stop(id)
	return nil
}

// PLCStatuses returns the runtime snapshots of all PLC connections.
func (a *App) PLCStatuses() []plc.Status { return a.plcMgr.Statuses() }

// ReadPLCVar performs one manual variable read (background; the value lands
// in the polled status).
func (a *App) ReadPLCVar(connID, varID string) error { return a.plcMgr.ReadVar(connID, varID) }

// WritePLCVar parses and writes one variable value (background; the read-back
// value lands in the polled status).
func (a *App) WritePLCVar(connID, varID, value string) error {
	return a.plcMgr.WriteVar(connID, varID, value)
}

// PausePLCVar pauses or resumes the auto poll of one variable (the read
// button toggle); it only flips manager state and returns immediately.
func (a *App) PausePLCVar(connID, varID string, paused bool) error {
	a.plcMgr.SetPause(connID, varID, paused)
	return nil
}

// BrowseOPCUA lists one level of the OPC UA address space below parent
// (empty = the Objects folder). A connected session is reused; otherwise a
// temporary session is dialed and closed. This call is synchronous and may
// block for up to the dial timeout — callers must not run it on the UI thread.
func (a *App) BrowseOPCUA(connID, parent string) ([]plc.BrowseNode, error) {
	p, _, ok := a.plcParams(connID)
	if !ok {
		return nil, fmt.Errorf("connection %s not found", connID)
	}
	return a.plcMgr.Browse(connID, p, parent)
}

// OPCUANodeType resolves the UI data type of one OPC UA node (same session
// reuse rules as BrowseOPCUA).
func (a *App) OPCUANodeType(connID, nodeID string) (string, bool, string, error) {
	p, _, ok := a.plcParams(connID)
	if !ok {
		return "", false, "", fmt.Errorf("connection %s not found", connID)
	}
	return a.plcMgr.NodeType(connID, p, nodeID)
}

// releaseResources closes storage and releases the single-instance lock and the
// log file; it is safe to call repeatedly. The rawLog/store fields are guarded
// by a.mu (the UI thread reads Status/RawLogSince concurrently); the Close calls
// themselves run outside the lock to avoid blocking other a.mu users.
func (a *App) releaseResources() {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	a.mu.Lock()
	rawLog := a.rawLog
	store := a.store
	a.rawLog = nil
	a.store = nil
	a.mu.Unlock()
	if rawLog != nil {
		rawLog.Close()
	}
	if store != nil {
		_ = store.Close(ctx)
	}
	if a.lock != nil {
		a.lock.Release()
		a.lock = nil
	}
	if a.logCloser != nil {
		_ = a.logCloser.Close()
		a.logCloser = nil
	}
}
