package ui

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"tcp-log-collector/internal/app"
	"tcp-log-collector/internal/autostart"
	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/logging"
	"tcp-log-collector/internal/plc"
	"tcp-log-collector/internal/storage"
)

// maxOpenDBs is the cache limit for SQL read-only connections: evict the oldest database files by
// least-recently-used time to avoid unbounded growth of open connections during long runs (especially with size-based rotation).
const maxOpenDBs = 8

// maxCachedCounts bounds the row-count cache: one entry per distinct (file, statement) pair.
const maxCachedCounts = 64

// countKey identifies a cached total: the database file plus the statement whose rows it counts
// (with ORDER BY stripped, since ordering never changes the count).
type countKey struct {
	path string
	stmt string
}

// countEntry is the total row count of one statement together with the PRAGMA data_version it was
// counted at. The read connections never write, so data_version only changes when another
// connection (the batch writer) commits: an equal version therefore means the cached total still
// describes the file, and a different one invalidates it. data_version is a per-connection value
// that may only be compared with readings from the same connection, so both the reading and the
// COUNT run on one pinned connection per file (see countConns).
type countEntry struct {
	total       int64
	dataVersion int64
	usedAt      time.Time
}

// Backend is the real Controller implementation: read-only queries use a separate mode=ro connection.
type Backend struct {
	app *app.App

	mu       sync.Mutex
	dbs      map[string]*sql.DB
	dbUsedAt map[string]time.Time
	// countConns pins one connection of each read pool for counting: data_version is meaningful
	// only on the connection that read it, so the COUNT and its version must come from the same
	// physical connection every time. The remaining pool connections serve the page SELECT.
	countConns map[string]*sql.Conn
	closed     bool

	countMu sync.Mutex
	counts  map[countKey]countEntry

	// pageGate admits one paged query at a time. Its COUNT runs on the file's pinned count
	// connection while the page SELECT uses the pool, so a second paged request must wait rather
	// than contend for both.
	pageGate chan struct{}
}

// NewController creates a controller on top of an initialized (not yet started) backend.
func NewController(a *app.App) *Backend {
	return &Backend{
		app:        a,
		dbs:        make(map[string]*sql.DB),
		dbUsedAt:   make(map[string]time.Time),
		countConns: make(map[string]*sql.Conn),
		counts:     make(map[countKey]countEntry),
		pageGate:   make(chan struct{}, 1),
	}
}

// Status aggregates Dashboard data.
func (b *Backend) Status() Status {
	snap := b.app.Stats().Snapshot()
	// The shutdown flow sets store to nil (UI polling races with Stop): default to an empty snapshot.
	db := storage.Snapshot{}
	if store := b.app.Storage(); store != nil {
		db = store.Snapshot()
	}
	writer := b.app.Writer()
	commit := writer.LastCommit()

	alerts := b.app.Alerts().List()
	out := make([]Alert, 0, len(alerts))
	for _, a := range alerts {
		out = append(out, Alert{
			ID: a.ID, Kind: string(a.Kind), Key: a.Key, Args: a.Args,
			Count: a.Count, CreatedAt: a.CreatedAt, Acknowledged: a.Acknowledged,
		})
	}

	serverCount, clientCount, activeConns := 0, 0, 0
	for _, c := range b.app.Connections() {
		if c.State != "stopped" {
			switch c.Config.Type {
			case config.ConnectionServer:
				serverCount++
			case config.ConnectionClient:
				clientCount++
			}
		}
		activeConns += c.ActiveConns
	}

	// Uptime is the collector's running time (not the UI session time).
	var uptime time.Duration
	if startedAt, ok := b.app.StartedAt(); ok {
		uptime = time.Since(startedAt).Truncate(time.Second)
	}
	status := Status{
		Running:        b.app.Running(),
		ListenAddr:     b.app.ListenAddr(),
		Uptime:         uptime,
		ServerCount:    serverCount,
		ClientCount:    clientCount,
		ActiveConns:    activeConns,
		ReceivedTotal:  snap.ReceivedTotal,
		ReceivedRate:   snap.ReceivedRate,
		QueueLen:       b.app.Queue().Len(),
		QueueCap:       b.app.Queue().Cap(),
		DBFile:         db.File,
		DBPath:         db.FilePath,
		DBSizeMB:       db.SizeMB,
		NextRotation:   db.NextRotation,
		DataDir:        b.app.RootDir(),
		WrittenRecords: snap.WrittenRecords,
		DroppedRecords: snap.DroppedRecords,
		WriteFailures:  snap.WriteFailures,
		LastCommitID:   commit.LastID,
		LastCommitAt:   commit.At,
		Resyncs:        snap.Resyncs,
		DiscardedBytes: snap.DiscardedBytes,
		ParseFailures:  snap.ParseFailures,
		ConnErrors:     snap.ConnErrors,
		IdleTimeouts:   snap.IdleTimeouts,
		Alerts:         out,
	}
	if !status.Running {
		// When the collector is not running, zero the client count just like the server count to avoid contradictory display.
		status.ServerCount = 0
		status.ClientCount = 0
	}
	return status
}

// Files returns all database files in the data directory.
func (b *Backend) Files() []DBFile {
	files, err := storage.ListFiles(b.app.DataLogDir())
	if err != nil {
		b.app.Logger().Warn("failed to scan data directory", "error", err)
		return nil
	}
	out := make([]DBFile, 0, len(files))
	for _, f := range files {
		out = append(out, DBFile{Name: f.Name, Path: f.Path, CreatedAt: f.CreatedAt, SizeMB: f.SizeMB})
	}
	return out
}

// AckAlert acknowledges a single alert.
func (b *Backend) AckAlert(id int64) bool { return b.app.Alerts().Ack(id) }

// AckAllAlerts acknowledges all alerts.
func (b *Backend) AckAllAlerts() int { return b.app.Alerts().AckAll() }

// Stop closes read-only connections and shuts down the backend gracefully.
func (b *Backend) Stop() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	dbs := make([]*sql.DB, 0, len(b.dbs))
	for _, db := range b.dbs {
		dbs = append(dbs, db)
	}
	conns := make([]*sql.Conn, 0, len(b.countConns))
	for _, conn := range b.countConns {
		conns = append(conns, conn)
	}
	b.dbs = make(map[string]*sql.DB)
	b.dbUsedAt = make(map[string]time.Time)
	b.countConns = make(map[string]*sql.Conn)
	b.mu.Unlock()

	b.countMu.Lock()
	b.counts = make(map[countKey]countEntry)
	b.countMu.Unlock()

	// The pinned connection belongs to its pool: close it first so closing the pool cannot wait
	// for a connection that is still checked out.
	for _, conn := range conns {
		_ = conn.Close()
	}
	for _, db := range dbs {
		_ = db.Close()
	}
	_ = b.app.Stop()
}

// SaveQuery saves a favorite query of the given kind to config.json; returns
// ErrQueryExists if the name already exists in that kind.
func (b *Backend) SaveQuery(ctx context.Context, kind, name, stmt string) error {
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	if closed {
		return errors.New("controller stopped")
	}
	if err := b.app.SaveQuery(kind, name, stmt); err != nil {
		if errors.Is(err, config.ErrQueryExists) {
			return ErrQueryExists
		}
		return err
	}
	return nil
}

// SavedQueries returns all saved queries of both kinds (sorted by kind then name).
func (b *Backend) SavedQueries(ctx context.Context) ([]SavedQuery, error) {
	list := b.app.SavedQueries()
	out := make([]SavedQuery, 0, len(list))
	for _, q := range list {
		out = append(out, SavedQuery{Name: q.Name, SQL: q.SQL, Kind: q.Kind})
	}
	return out, nil
}

// DeleteSavedQuery removes a saved query of the given kind by name from config.json.
func (b *Backend) DeleteSavedQuery(ctx context.Context, kind, name string) error {
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	if closed {
		return errors.New("controller stopped")
	}
	return b.app.DeleteSavedQuery(kind, name)
}

// resolveDB resolves a file name to an absolute path under the data directory.
func (b *Backend) resolveDB(file string) (string, error) {
	if file != "" {
		name := filepath.Base(file)
		if name != file {
			return "", fmt.Errorf("invalid database file name: %q", file)
		}
		path := filepath.Join(b.app.DataLogDir(), name)
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("database file not found: %w", err)
		}
		return path, nil
	}
	store := b.app.Storage()
	if store == nil {
		return "", errors.New("application is shutting down")
	}
	path := store.FilePath()
	if path == "" {
		return "", errors.New("no current database file")
	}
	return path, nil
}

// readDB opens (or reuses) a read-only connection; connections are LRU-cached by last-used time,
// and when the count exceeds maxOpenDBs the least recently used database file is closed and evicted.
// Each file also pins one connection for counting, so cached totals are keyed by a data_version that
// is comparable across queries (see countEntry).
func (b *Backend) readDB(path string) (*sql.DB, error) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, errors.New("application is shutting down")
	}
	if db, ok := b.dbs[path]; ok {
		b.dbUsedAt[path] = time.Now()
		b.mu.Unlock()
		return db, nil
	}
	b.mu.Unlock()

	db, err := storage.OpenReadOnly(context.Background(), path)
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("pin count connection %s: %w", path, err)
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		_ = conn.Close()
		_ = db.Close()
		return nil, errors.New("application is shutting down")
	}
	if existing, ok := b.dbs[path]; ok {
		b.dbUsedAt[path] = time.Now()
		b.mu.Unlock()
		_ = conn.Close()
		_ = db.Close()
		return existing, nil
	}
	b.dbs[path] = db
	b.dbUsedAt[path] = time.Now()
	b.countConns[path] = conn
	// The current path was just used, so it cannot be selected for eviction.
	type evicted struct {
		path string
		conn *sql.Conn
		db   *sql.DB
	}
	var old []evicted
	for len(b.dbs) > maxOpenDBs {
		oldestPath, oldestAt := "", time.Time{}
		for p, at := range b.dbUsedAt {
			if _, ok := b.dbs[p]; !ok {
				continue
			}
			if oldestAt.IsZero() || at.Before(oldestAt) {
				oldestPath, oldestAt = p, at
			}
		}
		if oldestPath == "" || oldestPath == path {
			break
		}
		old = append(old, evicted{path: oldestPath, conn: b.countConns[oldestPath], db: b.dbs[oldestPath]})
		delete(b.dbs, oldestPath)
		delete(b.dbUsedAt, oldestPath)
		delete(b.countConns, oldestPath)
	}
	b.mu.Unlock()

	// Close outside the lock: a pinned connection is only returned to the pool once its last
	// query finishes, and closing the pool then waits for it.
	for _, e := range old {
		if e.conn != nil {
			_ = e.conn.Close()
		}
		if e.db != nil {
			_ = e.db.Close()
		}
		b.dropCounts(e.path)
	}
	return db, nil
}

// countConn returns the connection pinned for counting a file, or nil when the file is not open.
func (b *Backend) countConn(path string) *sql.Conn {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.countConns[path]
}

// dropCounts discards the cached totals of one database file (the handle is being closed).
func (b *Backend) dropCounts(path string) {
	b.countMu.Lock()
	defer b.countMu.Unlock()
	for key := range b.counts {
		if key.path == path {
			delete(b.counts, key)
		}
	}
}

// cachedTotal returns the cached row count of a statement when it was counted at the current
// data_version; ok=false means the count must be run again.
func (b *Backend) cachedTotal(path, stmt string, dataVersion int64) (total int64, ok bool) {
	key := countKey{path: path, stmt: stmt}
	b.countMu.Lock()
	defer b.countMu.Unlock()
	entry, ok := b.counts[key]
	if !ok || entry.dataVersion != dataVersion {
		return 0, false
	}
	entry.usedAt = time.Now()
	b.counts[key] = entry
	return entry.total, true
}

// storeTotal caches a row count measured at dataVersion, evicting the least recently used entry
// when the cache is full.
func (b *Backend) storeTotal(path, stmt string, dataVersion, total int64) {
	b.countMu.Lock()
	defer b.countMu.Unlock()
	if b.counts == nil {
		b.counts = make(map[countKey]countEntry)
	}
	if len(b.counts) >= maxCachedCounts {
		var oldest countKey
		var oldestAt time.Time
		for key, entry := range b.counts {
			if oldestAt.IsZero() || entry.usedAt.Before(oldestAt) {
				oldest, oldestAt = key, entry.usedAt
			}
		}
		delete(b.counts, oldest)
	}
	b.counts[countKey{path: path, stmt: stmt}] = countEntry{
		total: total, dataVersion: dataVersion, usedAt: time.Now(),
	}
}

// rowQuery is the read side shared by *sql.DB and *sql.Conn.
type rowQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// readDataVersion reads the data_version of the database. It must run on the same connection as
// the counts it validates: SQLite documents the value as a per-connection property that is only
// meaningful when compared with another reading from that connection.
func readDataVersion(ctx context.Context, q rowQuery) (int64, error) {
	var version int64
	if err := q.QueryRowContext(ctx, "PRAGMA data_version").Scan(&version); err != nil {
		return 0, err
	}
	return version, nil
}

// RawLogSince returns raw packets and connection events with a sequence number greater than seq (oldest first).
func (b *Backend) RawLogSince(seq uint64) []RawEntry {
	hub := b.app.RawLog()
	if hub == nil {
		return nil
	}
	entries := hub.Since(seq)
	if len(entries) == 0 {
		return nil
	}
	out := make([]RawEntry, len(entries))
	for i, e := range entries {
		out[i] = RawEntry{
			Seq: e.Seq, Time: e.Time, Source: e.Source,
			Kind: e.Kind, Data: e.Data, Text: e.Text,
		}
	}
	return out
}

// ClearRawLog clears the raw packet in-memory buffer and returns the current maximum sequence number.
// Log files are unaffected: the Hub first writes unpublished records to the log file, then frees memory.
func (b *Backend) ClearRawLog() uint64 {
	hub := b.app.RawLog()
	var seq uint64
	if hub != nil {
		seq = hub.Clear()
	}
	// Trigger GC asynchronously and return the freed heap to the OS: doing it synchronously would block the UI thread,
	// while async lets memory drop in Task Manager soon after Clear.
	go debug.FreeOSMemory()
	return seq
}

// WriteToLogOn reports whether raw packet log file writing is enabled.
func (b *Backend) WriteToLogOn() bool {
	hub := b.app.RawLog()
	return hub != nil && hub.FileEnabled()
}

// SetWriteToLog enables/disables raw packet log file writing: persist config first, and on
// enable failure (directory not writable, invalid cron) roll back config and return the error.
func (b *Backend) SetWriteToLog(on bool) error {
	if err := b.app.UpdateConfig(func(cfg *config.App) {
		cfg.LogViewer.WriteToLog = on
	}); err != nil {
		return err
	}
	hub := b.app.RawLog()
	if hub == nil {
		return errors.New("raw packet component is not initialized")
	}
	if !on {
		hub.DisableFile()
		return nil
	}
	cfg := b.app.Config()
	if err := hub.EnableFile(b.app.DataLogDir(), cfg.Rotation.Cron, cfg.Rotation.MaxSizeMB); err != nil {
		_ = b.app.UpdateConfig(func(cfg *config.App) {
			cfg.LogViewer.WriteToLog = false
		})
		return err
	}
	return nil
}

// RunSQL executes a query on a read-only connection with a timeout and maximum row limit.
func (b *Backend) RunSQL(ctx context.Context, file string, stmt string, timeout time.Duration, maxRows int) (QueryResult, error) {
	stmt = strings.TrimSpace(stmt)
	if stmt == "" {
		return QueryResult{}, errors.New("SQL must not be empty")
	}
	path, err := b.resolveDB(file)
	if err != nil {
		return QueryResult{}, err
	}
	db, err := b.readDB(path)
	if err != nil {
		return QueryResult{}, err
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if maxRows <= 0 {
		maxRows = 10000
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	result, err := scanQuery(ctx, db, stmt, maxRows)
	result.Elapsed = time.Since(start)
	return result, err
}

// RunSQLPage executes a paged query on a read-only connection: the total comes from a COUNT over
// the statement with ORDER BY stripped (cached per file and data_version), and the page itself from
// LIMIT/OFFSET; handwritten SQL is safely treated as a subquery so the total and pages stay consistent.
func (b *Backend) RunSQLPage(ctx context.Context, file, stmt string, page, pageSize int, timeout time.Duration) (QueryResult, error) {
	stmt = normalizeSQL(stmt)
	if stmt == "" {
		return QueryResult{}, errors.New("SQL must not be empty")
	}
	path, err := b.resolveDB(file)
	if err != nil {
		return QueryResult{}, err
	}
	db, err := b.readDB(path)
	if err != nil {
		return QueryResult{}, err
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 100
	}
	if pageSize > maxSQLPageSize {
		pageSize = maxSQLPageSize
	}
	// The maximum return rows in Settings is the global cap (default 10000, limiting a single page's rows only).
	if maxRows := b.Settings().SQLMaxRows; maxRows > 0 && pageSize > maxRows {
		pageSize = maxRows
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	// One paged query at a time: it counts on the file's pinned connection while the page SELECT
	// uses the pool, so a second request would only contend for the same connections.
	select {
	case b.pageGate <- struct{}{}:
	case <-ctx.Done():
		return QueryResult{}, ctx.Err()
	}
	defer func() { <-b.pageGate }()

	// ORDER BY cannot change the number of matched rows, so the count statement drops it: the
	// subquery then flattens and SQLite answers the count from the narrowest index instead of
	// scanning the whole table. The stripped statement doubles as the cache key.
	countStmt, countKeyStmt := countStatement(stmt)
	// The count and the data_version that validates its cache entry must come from one physical
	// connection: SQLite's data_version is per connection and only comparable with itself.
	var counter rowQuery
	conn := b.countConn(path)
	pinned := conn != nil
	if pinned {
		counter = conn
	} else {
		counter = db // the file was evicted meanwhile: count correctly, just do not cache
	}
	dataVersion, versionErr := readDataVersion(ctx, counter)
	var total int64
	cached := false
	if pinned && versionErr == nil {
		total, cached = b.cachedTotal(path, countKeyStmt, dataVersion)
	}

	offset := int64(page-1) * int64(pageSize)
	pageStmt := stmt
	if hasLimitClause(stmt) {
		// If handwritten SQL already has a LIMIT, it cannot be appended again; let the outer subquery handle paging.
		// Cross-page ordering comes from the ORDER BY inside the subquery: SQLite materializes sorted results,
		// so the order is stable in practice, but the SQL standard gives no guarantee for an unordered outer query (best-effort).
		pageStmt = "SELECT * FROM (\n" + stmt + "\n)"
	}
	pagedStmt := pageStmt + "\nLIMIT ? OFFSET ?"

	var result QueryResult
	var pageErr error
	if cached {
		result, pageErr = scanQuery(ctx, db, pagedStmt, 0, pageSize, offset)
	} else {
		// Both statements read the same file: run them at the same time, the count on the pinned
		// connection and the page on the pool, so the request waits for the slower one.
		var countErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			countErr = counter.QueryRowContext(ctx, countStmt).Scan(&total)
		}()
		go func() {
			defer wg.Done()
			result, pageErr = scanQuery(ctx, db, pagedStmt, 0, pageSize, offset)
		}()
		wg.Wait()
		stripped := countErr == nil
		if !stripped {
			// Statements the ORDER BY stripper cannot rewrite safely (comments and other edge
			// cases) still have a correct, if slower, count: wrap the statement as it is.
			total = 0
			if err := counter.QueryRowContext(ctx, countFallbackStatement(stmt)).Scan(&total); err != nil {
				return QueryResult{}, fmt.Errorf("failed to count rows: %w", countErr)
			}
		}
		if pinned && versionErr == nil && stripped {
			b.storeTotal(path, countKeyStmt, dataVersion, total)
		}
	}
	result.Total = total
	result.Page = page
	result.PageSize = pageSize
	result.Elapsed = time.Since(start)
	return result, pageErr
}

// maxSQLPageSize is the per-page row limit (prevents fetching too much data at once).
const maxSQLPageSize = 5000

// normalizeSQL trims leading/trailing whitespace and trailing semicolons (the paging wrapper requires a single statement).
func normalizeSQL(stmt string) string {
	stmt = strings.TrimSpace(stmt)
	for strings.HasSuffix(stmt, ";") {
		stmt = strings.TrimSpace(strings.TrimSuffix(stmt, ";"))
	}
	return stmt
}

// hasLimitClause reports whether the statement already contains LIMIT (used to decide the paging wrapper).
func hasLimitClause(stmt string) bool {
	for _, f := range strings.Fields(strings.ToLower(stmt)) {
		if f == "limit" {
			return true
		}
	}
	return false
}

// scanQuery executes a query and scans the result into a string matrix, reading at most maxRows rows (0 means unlimited).
func scanQuery(ctx context.Context, db *sql.DB, stmt string, maxRows int, args ...any) (QueryResult, error) {
	rows, err := db.QueryContext(ctx, stmt, args...)
	if err != nil {
		return QueryResult{}, err
	}
	defer func() { _ = rows.Close() }()

	types, err := rows.ColumnTypes()
	if err != nil {
		return QueryResult{}, err
	}
	result := QueryResult{Columns: make([]QueryColumn, len(types))}
	for i, ct := range types {
		result.Columns[i] = QueryColumn{Name: ct.Name(), Type: ct.DatabaseTypeName()}
	}

	values := make([]any, len(types))
	ptrs := make([]any, len(types))
	for i := range values {
		ptrs[i] = &values[i]
	}

	for rows.Next() {
		if maxRows > 0 && len(result.Rows) >= maxRows {
			result.Truncated = true
			break
		}
		if err := rows.Scan(ptrs...); err != nil {
			return result, err
		}
		cells := make([]string, len(values))
		for i, v := range values {
			cells[i] = cellString(v)
		}
		result.Rows = append(result.Rows, cells)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	return result, nil
}

// Tables lists the business tables in a database file (excluding sqlite_ internal tables and schema_meta).
func (b *Backend) Tables(ctx context.Context, file string) ([]string, error) {
	path, err := b.resolveDB(file)
	if err != nil {
		return nil, err
	}
	db, err := b.readDB(path)
	if err != nil {
		return nil, err
	}
	ctx, cancel := b.queryContext(ctx)
	defer cancel()

	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name <> 'schema_meta'
		ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// TableColumns returns a table's column info (name, type, primary key flag).
func (b *Backend) TableColumns(ctx context.Context, file, table string) ([]TableColumn, error) {
	path, err := b.resolveDB(file)
	if err != nil {
		return nil, err
	}
	db, err := b.readDB(path)
	if err != nil {
		return nil, err
	}
	ctx, cancel := b.queryContext(ctx)
	defer cancel()

	var n int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type IN ('table','view') AND name = ?`, table).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, fmt.Errorf("table does not exist: %s", table)
	}

	rows, err := db.QueryContext(ctx, `PRAGMA table_info(`+quoteIdent(table)+`)`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []TableColumn
	for rows.Next() {
		var (
			cid       int
			name      string
			ctype     string
			notNull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dfltValue, &pk); err != nil {
			return nil, err
		}
		out = append(out, TableColumn{Name: name, Type: ctype, PK: pk > 0})
	}
	return out, rows.Err()
}

// queryContext returns a read-only query Context with the default SQL timeout.
func (b *Backend) queryContext(ctx context.Context) (context.Context, context.CancelFunc) {
	timeout := time.Duration(b.Settings().SQLTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return context.WithTimeout(ctx, timeout)
}

// quoteIdent wraps an identifier in double quotes for statements such as PRAGMA that cannot be parameterized.
func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func cellString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(t)
	case string:
		return t
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	case time.Time:
		return t.Format(time.RFC3339Nano)
	default:
		return fmt.Sprint(t)
	}
}

// Settings always builds a snapshot from the latest in-memory config and never caches, so an old form snapshot
// cannot overwrite immediate settings such as language/appearance.
func (b *Backend) Settings() Settings {
	cfg := b.app.Config()
	return Settings{
		QueueSize:         cfg.QueueSize,
		BatchSize:         cfg.BatchSize,
		BatchIntervalMS:   cfg.BatchIntervalMS,
		WALAutoCheckpoint: cfg.WALAutoCheckpoint,
		Cron:              cfg.Rotation.Cron,
		MaxSizeMB:         cfg.Rotation.MaxSizeMB,
		LogLevel:          cfg.Log.Level,
		LogKeepDays:       cfg.Log.KeepDays,
		SQLTimeoutSeconds: cfg.SQLExplorer.TimeoutSeconds,
		SQLMaxRows:        cfg.SQLExplorer.MaxRows,
		LogViewerRows:     cfg.LogViewer.MaxRows,
		Language:          cfg.Language,
		UpdateChannel:     config.NormalizeUpdateChannel(cfg.UpdateChannel),
		UI: UIPreferences{
			ThemeColor:     cfg.ThemeColor,
			Font:           cfg.UIFont,
			FontSize:       float32(cfg.UIFontSize),
			FontWeight:     cfg.UIFontWeight,
			LineHeight:     float32(cfg.UILineHeight),
			Appearance:     cfg.UIAppearance,
			Density:        cfg.UIDensity,
			ZebraRows:      cfg.UIZebraRows,
			TableView:      cfg.UITableView,
			TabularNumbers: cfg.UITabularNumbers,
			StatusBarMode:  cfg.UIStatusBarMode,
		},
	}
}

// SQLSession returns a copy of the persisted SQL Explorer workspace.
func (b *Backend) SQLSession() config.SQLSession { return b.app.SQLSession() }

// SaveSQLSession persists the SQL Explorer workspace (conditions, Advanced
// draft and mode) through the shared config write path.
func (b *Backend) SaveSQLSession(session config.SQLSession) error {
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	if closed {
		return errors.New("controller stopped")
	}
	return b.app.SaveSQLSession(session)
}

// SetLanguage persists the UI language (the UI applies the hot-swap immediately).
func (b *Backend) SetLanguage(language string) error {
	return b.app.SetLanguage(language)
}

// SetUpdateChannel persists the update channel selected in Settings → About.
func (b *Backend) SetUpdateChannel(channel string) error {
	channel = config.NormalizeUpdateChannel(channel)
	return b.app.UpdateConfig(func(cfg *config.App) {
		cfg.UpdateChannel = channel
	})
}

// SetUIPreferences validates and persists all display-only preferences at once.
// Invalid theme colors/fonts fall back to the default; out-of-range font size, weight, and line height fall back to 0;
// an empty or invalid appearance mode falls back to the default light mode, while an explicit system is kept.
func (b *Backend) SetUIPreferences(p UIPreferences) error {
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
	if !config.ValidUIFontWeight(p.FontWeight) {
		p.FontWeight = config.DefaultUIFontWeight
	}
	if !config.ValidUILineHeight(float64(p.LineHeight)) {
		p.LineHeight = float32(config.DefaultUILineHeight)
	}
	mode := strings.ToLower(strings.TrimSpace(p.Appearance))
	if !ValidAppearance(mode) {
		mode = config.DefaultUIAppearance
	}
	density, _ := config.NormalizeUIDensity(p.Density)
	statusBar, _ := config.NormalizeUIStatusBarMode(p.StatusBarMode)

	if err := b.app.UpdateConfig(func(cfg *config.App) {
		cfg.ThemeColor = p.ThemeColor
		cfg.UIFont = p.Font
		cfg.UIFontSize = float64(p.FontSize)
		cfg.UIFontWeight = p.FontWeight
		cfg.UILineHeight = float64(p.LineHeight)
		cfg.UIAppearance = mode
		cfg.UIDensity = density
		cfg.UIZebraRows = p.ZebraRows
		cfg.UITableView = p.TableView
		cfg.UITabularNumbers = p.TabularNumbers
		cfg.UIStatusBarMode = statusBar
	}); err != nil {
		return err
	}
	b.app.Logger().Info("appearance settings updated", "theme_color", p.ThemeColor, "font", p.Font,
		"font_size", p.FontSize, "font_weight", p.FontWeight, "line_height", p.LineHeight,
		"appearance", mode, "density", density, "zebra_rows", p.ZebraRows,
		"table_view", p.TableView, "tabular_numbers", p.TabularNumbers,
		"status_bar_mode", statusBar)
	return nil
}

// AutostartSupported reports whether the current platform supports launch at startup.
func (b *Backend) AutostartSupported() bool { return autostart.Supported() }

// AutostartEnabled reports whether launch at startup is configured.
func (b *Backend) AutostartEnabled() (bool, error) { return autostart.Enabled() }

// SetAutostart enables or disables launch at startup.
func (b *Backend) SetAutostart(enabled bool) error {
	if !autostart.Supported() {
		return autostart.ErrUnsupported
	}
	b.app.Logger().Info("autostart setting changed", "enabled", enabled)
	return autostart.Set(enabled)
}

// SaveSettings validates and persists config; rotation parameters take effect immediately, other parameters need a restart.
func (b *Backend) SaveSettings(s Settings) error {
	s.Cron = strings.TrimSpace(s.Cron)
	s.LogLevel = strings.TrimSpace(s.LogLevel)

	if s.QueueSize <= 0 || s.BatchSize <= 0 || s.BatchIntervalMS <= 0 {
		return errors.New("queue capacity, batch size, and batch interval must be greater than 0")
	}
	if s.WALAutoCheckpoint <= 0 {
		return errors.New("WAL checkpoint pages must be greater than 0")
	}
	if s.LogKeepDays <= 0 {
		return errors.New("log retention days must be greater than 0")
	}
	if s.SQLTimeoutSeconds <= 0 || s.SQLMaxRows <= 0 {
		return errors.New("SQL timeout and maximum return rows must be greater than 0")
	}
	if !config.ValidLogViewerMaxRows(s.LogViewerRows) {
		return fmt.Errorf("log display rows must be between %d and %d",
			config.MinLogViewerMaxRows, config.MaxLogViewerMaxRows)
	}
	if s.MaxSizeMB < 0 {
		return errors.New("file size threshold cannot be negative")
	}
	if _, err := logging.ParseLevel(s.LogLevel); err != nil {
		return err
	}
	if _, err := storage.ParseCron(s.Cron); err != nil {
		return err
	}

	// Hot-update and persist rotation config first (failure rolls back the runtime), then write the other settings,
	// so an invalid rotation does not leave a half-updated state with other settings already written.
	if err := b.app.SetRotation(s.Cron, s.MaxSizeMB); err != nil {
		return err
	}
	// Update in-memory config and persist via UpdateConfig, so later config entry points
	// (such as language switching) cannot overwrite the file with a stale in-memory copy and roll back user settings.
	err := b.app.UpdateConfig(func(cfg *config.App) {
		cfg.QueueSize = s.QueueSize
		cfg.BatchSize = s.BatchSize
		cfg.BatchIntervalMS = s.BatchIntervalMS
		cfg.WALAutoCheckpoint = s.WALAutoCheckpoint
		cfg.Log = config.Log{Level: s.LogLevel, KeepDays: s.LogKeepDays}
		cfg.SQLExplorer = config.SQLExplorer{TimeoutSeconds: s.SQLTimeoutSeconds, MaxRows: s.SQLMaxRows}
		cfg.LogViewer.MaxRows = s.LogViewerRows
	})
	if err != nil {
		return err
	}
	// The row limit also constrains the Hub's ring buffer: limiting only UI rows would leave old
	// packets in Hub memory and fail to reduce memory usage.
	if hub := b.app.RawLog(); hub != nil {
		hub.SetCapacity(s.LogViewerRows)
	}
	return nil
}

// Protocols returns the registered protocol names.
func (b *Backend) Protocols() []string { return b.app.Protocols() }

// NextConnectionID generates a new connection ID.
func (b *Backend) NextConnectionID() string { return b.app.NextConnectionID() }

// Connections returns runtime snapshots of all connections.
func (b *Backend) Connections() []Connection {
	statuses := b.app.Connections()
	out := make([]Connection, 0, len(statuses))
	for _, st := range statuses {
		peers := make([]Peer, 0, len(st.Peers))
		for _, p := range st.Peers {
			peers = append(peers, Peer{RemoteAddr: p.RemoteAddr, ConnectedAt: p.ConnectedAt, Received: p.Received})
		}
		out = append(out, Connection{
			ID:                 st.Config.ID,
			Name:               st.Config.Name,
			Type:               string(st.Config.Type),
			Protocol:           st.Config.Protocol,
			Enabled:            st.Config.Enabled,
			LocalIP:            st.Config.LocalIP,
			LocalPort:          st.Config.LocalPort,
			RemoteIP:           st.Config.RemoteIP,
			RemotePort:         st.Config.RemotePort,
			ReconnectInitialMS: st.Config.ReconnectInitialMS,
			ReconnectMaxMS:     st.Config.ReconnectMaxMS,
			IdleTimeoutMS:      st.Config.IdleTimeoutMS,
			Status:             st.State,
			LocalAddr:          st.LocalAddr,
			RemoteAddr:         st.RemoteAddr,
			ActiveConns:        st.ActiveConns,
			Peers:              peers,
			ReceivedTotal:      st.ReceivedTotal,
			ConnErrors:         st.ConnErrors,
			LastError:          st.LastError,
			NextRetryAt:        st.NextRetryAt,
		})
	}
	return out
}

// SaveConnection saves a connection config (returns an error while running).
func (b *Backend) SaveConnection(c Connection) error {
	return b.app.SaveConnection(b.toConfig(c))
}

// DeleteConnection deletes a connection (returns an error while running).
func (b *Backend) DeleteConnection(id string) error { return b.app.DeleteConnection(id) }

// StartConnection starts a connection.
func (b *Backend) StartConnection(id string) error { return b.app.StartConnection(id) }

// StopConnection stops a connection.
func (b *Backend) StopConnection(id string) error { return b.app.StopConnection(id) }

// VariableTabs returns the Variables page config (tabs/connections/variables).
func (b *Backend) VariableTabs() config.Variables { return b.app.VariableTabs() }

// SaveVariableTabs validates and persists the whole Variables section.
func (b *Backend) SaveVariableTabs(v config.Variables) error { return b.app.SaveVariableTabs(v) }

// ConnectPLC dials a PLC connection in the background; poll PLCStatuses for state.
func (b *Backend) ConnectPLC(id string) error { return b.app.ConnectPLC(id) }

// DisconnectPLC stops a PLC connection.
func (b *Backend) DisconnectPLC(id string) error { return b.app.DisconnectPLC(id) }

// PLCStatuses returns the runtime snapshots of all PLC connections.
func (b *Backend) PLCStatuses() []plc.Status { return b.app.PLCStatuses() }

// ReadPLCVar performs one manual variable read (background).
func (b *Backend) ReadPLCVar(connID, varID string) error { return b.app.ReadPLCVar(connID, varID) }

// WritePLCVar writes one variable value (background; read-back follows).
func (b *Backend) WritePLCVar(connID, varID, value string) error {
	return b.app.WritePLCVar(connID, varID, value)
}

// PausePLCVar pauses or resumes the auto poll of one variable.
func (b *Backend) PausePLCVar(connID, varID string, paused bool) error {
	return b.app.PausePLCVar(connID, varID, paused)
}

// BrowseOPCUA lists one level of the OPC UA address space; it may block on
// network IO and must be called off the UI thread.
func (b *Backend) BrowseOPCUA(connID, parent string) ([]plc.BrowseNode, error) {
	return b.app.BrowseOPCUA(connID, parent)
}

// OPCUANodeType resolves the UI data type of one OPC UA node; it may block on
// network IO and must be called off the UI thread.
func (b *Backend) OPCUANodeType(connID, nodeID string) (string, bool, string, error) {
	return b.app.OPCUANodeType(connID, nodeID)
}

func (b *Backend) toConfig(c Connection) config.Connection {
	conn := config.Connection{
		ID:                 strings.TrimSpace(c.ID),
		Name:               strings.TrimSpace(c.Name),
		Type:               config.ConnectionType(strings.TrimSpace(c.Type)),
		LocalIP:            strings.TrimSpace(c.LocalIP),
		LocalPort:          c.LocalPort,
		RemoteIP:           strings.TrimSpace(c.RemoteIP),
		RemotePort:         c.RemotePort,
		Protocol:           strings.TrimSpace(c.Protocol),
		Enabled:            c.Enabled,
		ReconnectInitialMS: c.ReconnectInitialMS,
		ReconnectMaxMS:     c.ReconnectMaxMS,
		IdleTimeoutMS:      c.IdleTimeoutMS,
	}
	return conn
}
