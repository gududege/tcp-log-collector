package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"tcp-log-collector/internal/plugin"
	"tcp-log-collector/internal/stats"
	"tcp-log-collector/internal/storage"
)

// Default parameters (spec 7.2 / 7.3).
const (
	DefaultBatchSize     = 500
	DefaultBatchInterval = 500 * time.Millisecond
	DefaultRetryInterval = 500 * time.Millisecond
	DefaultMaxAttempts   = 3

	// Matches protocol_a's receive_time storage format (UTC, no Z suffix),
	// with a decimal point before milliseconds: yyyy-MM-ddThh:mm:ss.fff.
	receivedAtLayout = "2006-01-02T15:04:05.000"
)

// Commit notifies a successful commit (spec 9.3 live refresh).
type Commit struct {
	File   string
	LastID int64
	At     time.Time
}

// WriterOptions configures the batch writer.
type WriterOptions struct {
	Queue *Queue
	// Registry provides protocol plugins (schema creation and batch writes).
	// Uses plugin.Default when nil.
	Registry      *plugin.Registry
	Storage       *storage.Manager
	BatchSize     int
	BatchInterval time.Duration
	RetryInterval time.Duration
	MaxAttempts   int
	Logger        *slog.Logger
	Stats         *stats.Counters
	Alerts        *AlertStore
}

// Writer is the single database-writing goroutine: it batches, groups by
// protocol, commits serially, and handles rotation.
type Writer struct {
	opts  WriterOptions
	batch []Message

	commitMu sync.Mutex
	commit   Commit
	commitCh chan struct{}
}

// NewWriter creates a Writer.
func NewWriter(opts WriterOptions) *Writer {
	if opts.BatchSize <= 0 {
		opts.BatchSize = DefaultBatchSize
	}
	if opts.BatchInterval <= 0 {
		opts.BatchInterval = DefaultBatchInterval
	}
	if opts.RetryInterval <= 0 {
		opts.RetryInterval = DefaultRetryInterval
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = DefaultMaxAttempts
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Stats == nil {
		opts.Stats = stats.New()
	}
	if opts.Registry == nil {
		opts.Registry = plugin.Default
	}
	return &Writer{
		opts:     opts,
		commitCh: make(chan struct{}),
	}
}

// Run consumes the central queue until it is closed, draining any remaining
// messages before returning. ctx is passed to MaybeRotate / BeginTx / retry
// sleeps: once cancelled, the remaining batches are discarded because their
// writes fail. The only current caller passes Background, so draining is not
// affected by cancellation (spec chapter 8 requires the Writer to drain the
// queue before exiting).
func (w *Writer) Run(ctx context.Context) error {
	timer := time.NewTimer(w.opts.BatchInterval)
	defer timer.Stop()

	for {
		select {
		case m, ok := <-w.opts.Queue.Chan():
			if !ok {
				w.flush(ctx)
				return nil
			}
			w.batch = append(w.batch, m)
			if len(w.batch) >= w.opts.BatchSize {
				w.flush(ctx)
				resetTimer(timer, w.opts.BatchInterval)
			}
		case <-timer.C:
			w.flush(ctx)
			timer.Reset(w.opts.BatchInterval)
		}
	}
}

// Notify returns a channel that is closed after the next commit (a new one is
// created for every commit).
func (w *Writer) Notify() <-chan struct{} {
	w.commitMu.Lock()
	defer w.commitMu.Unlock()
	return w.commitCh
}

// LastCommit returns information about the most recent successful commit.
func (w *Writer) LastCommit() Commit {
	w.commitMu.Lock()
	defer w.commitMu.Unlock()
	return w.commit
}

// flush runs at a batch boundary: it first writes the current batch to the
// active file, grouped by protocol, then attempts rotation (spec 7.4: commit
// the current batch to the old file -> checkpoint the old file -> create a new
// file, with subsequent batches written to the new file). It returns
// immediately when there is nothing to write, avoiding empty database files
// while idle or during shutdown.
func (w *Writer) flush(ctx context.Context) {
	if len(w.batch) == 0 {
		return
	}
	batch := w.batch
	w.batch = nil

	groups := make(map[string][]Message, 4)
	for _, m := range batch {
		groups[m.Protocol] = append(groups[m.Protocol], m)
	}
	protocols := make([]string, 0, len(groups))
	for name := range groups {
		protocols = append(protocols, name)
	}
	sort.Strings(protocols)
	for _, name := range protocols {
		w.writeGroup(ctx, name, groups[name])
	}

	if _, err := w.opts.Storage.MaybeRotate(ctx); err != nil {
		// Manager has already logged and raised an alert; keep writing to the
		// current file.
		w.opts.Logger.Warn("rotation at batch boundary failed; continuing with the current file", "error", err)
	}
}

// writeGroup writes one protocol group; a failure is retried up to MaxAttempts
// times in total, after which the whole group is discarded.
func (w *Writer) writeGroup(ctx context.Context, protocol string, msgs []Message) {
	records := make([]plugin.LogRecord, len(msgs))
	for i, m := range msgs {
		records[i] = m.Record
	}

	p, err := w.opts.Registry.Lookup(protocol)
	if err != nil {
		w.discard(protocol, records, err)
		return
	}

	var lastErr error
	for attempt := 1; attempt <= w.opts.MaxAttempts; attempt++ {
		db := w.opts.Storage.DB()
		if db == nil {
			lastErr = errors.New("database connection unavailable")
		} else {
			var lastID int64
			lastID, lastErr = w.writeTx(ctx, db, p, records)
			if lastErr == nil {
				w.opts.Stats.WrittenRecords.Add(int64(len(records)))
				w.publish(Commit{File: w.opts.Storage.File(), LastID: lastID, At: time.Now()})
				return
			}
			w.opts.Stats.WriteFailures.Add(1)
		}
		if attempt < w.opts.MaxAttempts {
			w.opts.Logger.Warn("write failed, preparing to retry",
				"protocol", protocol, "attempt", attempt,
				"records", len(records), "error", lastErr)
			// Wait for the retry interval with select: a cancelled ctx ends the
			// wait early, so shutdown does not spend an extra interval on a
			// pointless retry.
			timer := time.NewTimer(w.opts.RetryInterval)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
			}
		}
	}

	w.discard(protocol, records, lastErr)
}

func (w *Writer) writeTx(ctx context.Context, db *sql.DB, p plugin.ProtocolPlugin, records []plugin.LogRecord) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	lastID, err := p.WriteBatch(ctx, tx, records)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit tx: %w", err)
	}
	return lastID, nil
}

// discard logs the drop, increments counters, and raises an alert that awaits
// acknowledgement.
func (w *Writer) discard(protocol string, records []plugin.LogRecord, err error) {
	n := len(records)
	w.opts.Stats.DroppedRecords.Add(int64(n))

	var from, to time.Time
	for _, rec := range records {
		at := rec.Meta().ReceiveTime
		if from.IsZero() || at.Before(from) {
			from = at
		}
		if to.IsZero() || at.After(to) {
			to = at
		}
	}

	w.opts.Logger.Error("consecutive write failures; batch discarded",
		"protocol", protocol,
		"records", n,
		"receive_time_from", formatReceiveTime(from),
		"receive_time_to", formatReceiveTime(to),
		"error", err)

	if w.opts.Alerts != nil {
		// The alert carries only the i18n template and its arguments; the UI
		// renders the text in the current language.
		w.opts.Alerts.Add(AlertWriteDiscard,
			"Msg_Alert_WriteDiscarded",
			protocol, n, formatReceiveTime(from), formatReceiveTime(to), err)
	}
}

func formatReceiveTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format(receivedAtLayout)
}

// publish publishes a commit notification and wakes waiters.
func (w *Writer) publish(c Commit) {
	w.commitMu.Lock()
	w.commit = c
	old := w.commitCh
	w.commitCh = make(chan struct{})
	w.commitMu.Unlock()
	close(old)
}

func resetTimer(t *time.Timer, d time.Duration) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	t.Reset(d)
}
