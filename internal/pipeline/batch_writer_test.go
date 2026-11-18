package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"tcp-log-collector/internal/plugin"
	"tcp-log-collector/internal/protocols/protocol_a"
	"tcp-log-collector/internal/stats"
	"tcp-log-collector/internal/storage"
)

// fakePlugin injects write failures or transient failures.
type fakePlugin struct {
	name  string
	write func(ctx context.Context, tx *sql.Tx, records []plugin.LogRecord) (int64, error)
}

func (f *fakePlugin) Name() string { return f.name }

func (f *fakePlugin) NewFramer(cfg plugin.FramerConfig) plugin.Framer { return nil }

func (f *fakePlugin) Parse(frame []byte, meta plugin.RecordMeta) (plugin.LogRecord, error) {
	return nil, errors.New("not used")
}

func (f *fakePlugin) InitSchema(ctx context.Context, db *sql.DB) error { return nil }

func (f *fakePlugin) WriteBatch(ctx context.Context, tx *sql.Tx, records []plugin.LogRecord) (int64, error) {
	return f.write(ctx, tx, records)
}

func (f *fakePlugin) Table() string { return "logs_" + f.name }

type harness struct {
	dir     string
	store   *storage.Manager
	queue   *Queue
	writer  *Writer
	alerts  *AlertStore
	stats   *stats.Counters
	done    chan error
	runOnce sync.Once
}

type harnessOptions struct {
	queueCap      int
	batchSize     int
	batchInterval time.Duration
	maxSizeMB     float64
	plugins       []plugin.ProtocolPlugin
}

func newHarness(t *testing.T, o harnessOptions) *harness {
	t.Helper()
	dir := t.TempDir()
	logger := slog.New(slog.NewTextHandler(testWriter{t}, &slog.HandlerOptions{Level: slog.LevelError}))

	registry := plugin.NewRegistry()
	registry.MustRegister(protocol_a.New())
	for _, p := range o.plugins {
		registry.MustRegister(p)
	}

	store, err := storage.OpenManager(context.Background(), storage.ManagerOptions{
		Dir:               dir,
		CronExpr:          "0 0 1 * *",
		MaxSizeMB:         o.maxSizeMB,
		WALAutoCheckpoint: 1000,
		Logger:            logger,
		InitSchema:        registry.InitSchemaAll,
	})
	if err != nil {
		t.Fatalf("OpenManager: %v", err)
	}

	if o.queueCap == 0 {
		o.queueCap = 100
	}
	q := NewQueue(o.queueCap)
	alerts := NewAlertStore()
	st := stats.New()

	w := NewWriter(WriterOptions{
		Queue:         q,
		Storage:       store,
		Registry:      registry,
		BatchSize:     o.batchSize,
		BatchInterval: o.batchInterval,
		RetryInterval: time.Millisecond,
		MaxAttempts:   3,
		Logger:        logger,
		Stats:         st,
		Alerts:        alerts,
	})

	h := &harness{
		dir:    dir,
		store:  store,
		queue:  q,
		writer: w,
		alerts: alerts,
		stats:  st,
		done:   make(chan error, 1),
	}
	go func() { h.done <- w.Run(context.Background()) }()

	t.Cleanup(func() { h.stop(t) })
	return h
}

// stop closes the queue and waits for the Writer to drain and exit.
func (h *harness) stop(t *testing.T) {
	t.Helper()
	h.runOnce.Do(func() {
		h.queue.Close()
		select {
		case <-h.done:
		case <-time.After(10 * time.Second):
			t.Errorf("Writer did not exit within the timeout")
		}
		_ = h.store.Close(context.Background())
	})
}

func (h *harness) push(t *testing.T, msgs ...Message) {
	t.Helper()
	for _, m := range msgs {
		if err := h.queue.Push(context.Background(), m); err != nil {
			t.Fatalf("Push: %v", err)
		}
	}
}

func (h *harness) countRows(t *testing.T) int {
	t.Helper()
	rows, err := countRowsInFile(h.store.FilePath())
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	return rows
}

func countRowsInFile(path string) (int, error) {
	db, err := storage.OpenReadOnly(context.Background(), path)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + protocol_a.TableName).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

func waitFor(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("wait timed out: %s", desc)
}

func msg(desc string) Message {
	rec := protocol_a.Record{
		ConnID:      "c1",
		Source:      "c1@127.0.0.1:1234",
		ReceiveTime: time.Now().UTC(),
		EventTime:   "2026-11-05T21:49:00.123",
		EventLevel:  "Info",
		Object:      "PLC1",
		Event:       "E100",
		Description: desc,
		HexPayload:  "4142",
	}
	return Message{Protocol: protocol_a.ProtocolName, Record: rec}
}

func msgFor(protocol, desc string) Message {
	m := msg(desc)
	m.Protocol = protocol
	return m
}

func TestWriterFlushesAtBatchSize(t *testing.T) {
	h := newHarness(t, harnessOptions{batchSize: 5, batchInterval: 5 * time.Second})
	for i := 0; i < 5; i++ {
		h.push(t, msg(fmt.Sprintf("%d", i)))
	}
	waitFor(t, 2*time.Second, "reaching BatchSize triggers a write", func() bool { return h.countRows(t) == 5 })
}

func TestWriterFlushesAtBatchInterval(t *testing.T) {
	h := newHarness(t, harnessOptions{batchSize: 1000, batchInterval: 30 * time.Millisecond})
	h.push(t, msg("only"))
	waitFor(t, 2*time.Second, "reaching BatchInterval triggers a write", func() bool { return h.countRows(t) == 1 })
}

func TestWriterPublishesCommit(t *testing.T) {
	h := newHarness(t, harnessOptions{batchSize: 1000, batchInterval: 20 * time.Millisecond})
	ch := h.writer.Notify()
	h.push(t, msg("a"), msg("b"))

	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("commit notification not received")
	}
	commit := h.writer.LastCommit()
	if commit.LastID != 2 {
		t.Errorf("LastCommit.LastID = %d, want 2", commit.LastID)
	}
	if commit.File != filepath.Base(h.store.FilePath()) {
		t.Errorf("LastCommit.File = %q", commit.File)
	}
}

func TestWriterDiscardsAfterRetriesAndContinues(t *testing.T) {
	var failCalls int
	var mu sync.Mutex
	failing := &fakePlugin{name: "failing", write: func(ctx context.Context, tx *sql.Tx, records []plugin.LogRecord) (int64, error) {
		mu.Lock()
		failCalls++
		mu.Unlock()
		return 0, errors.New("boom")
	}}

	h := newHarness(t, harnessOptions{
		batchSize: 6, batchInterval: 20 * time.Millisecond,
		plugins: []plugin.ProtocolPlugin{failing},
	})

	for i := 0; i < 3; i++ {
		h.push(t, msg(fmt.Sprintf("ok-%d", i)))
		h.push(t, msgFor("failing", "bad"))
	}

	waitFor(t, 3*time.Second, "healthy protocol written and failing protocol discarded", func() bool {
		return h.stats.DroppedRecords.Load() == 3 && h.countRows(t) == 3
	})

	mu.Lock()
	calls := failCalls
	mu.Unlock()
	if calls != 3 {
		t.Errorf("failing write call count = %d, want 3 (first attempt + 2 retries)", calls)
	}
	active := h.alerts.Active()
	if len(active) != 1 || active[0].Kind != AlertWriteDiscard {
		t.Fatalf("unexpected alerts: %+v", active)
	}
	if h.stats.DroppedRecords.Load() != 3 {
		t.Errorf("dropped records = %d, want 3", h.stats.DroppedRecords.Load())
	}

	// The Writer should keep processing subsequent batches.
	h.push(t, msg("after-1"), msg("after-2"))
	waitFor(t, 2*time.Second, "writing continues after a failure", func() bool { return h.countRows(t) == 5 })

	if !h.alerts.Ack(active[0].ID) {
		t.Fatalf("Ack failed")
	}
	if len(h.alerts.Active()) != 0 {
		t.Errorf("active alerts remain after acknowledgement")
	}
}

func TestWriterRetrySucceedsOnSecondAttempt(t *testing.T) {
	var calls int
	var mu sync.Mutex
	flaky := &fakePlugin{name: "flaky", write: func(ctx context.Context, tx *sql.Tx, records []plugin.LogRecord) (int64, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			return 0, errors.New("transient")
		}
		return protocol_a.New().WriteBatch(ctx, tx, records)
	}}
	h := newHarness(t, harnessOptions{
		batchSize: 1000, batchInterval: 10 * time.Millisecond,
		plugins: []plugin.ProtocolPlugin{flaky},
	})
	h.push(t, msgFor("flaky", "a"))

	waitFor(t, 2*time.Second, "write succeeds after retry", func() bool { return h.countRows(t) == 1 })
	if h.stats.WriteFailures.Load() != 1 {
		t.Errorf("WriteFailures = %d, want 1", h.stats.WriteFailures.Load())
	}
	if h.stats.DroppedRecords.Load() != 0 {
		t.Errorf("records should not be dropped")
	}
	if len(h.alerts.Active()) != 0 {
		t.Errorf("no alert should be raised")
	}
}

func TestWriterDrainsQueueOnClose(t *testing.T) {
	h := newHarness(t, harnessOptions{batchSize: 1000, batchInterval: time.Hour})
	for i := 0; i < 7; i++ {
		h.push(t, msg(fmt.Sprintf("%d", i)))
	}
	h.queue.Close()
	select {
	case err := <-h.done:
		if err != nil {
			t.Fatalf("Writer exit error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Writer did not exit")
	}
	if n := h.countRows(t); n != 7 {
		t.Errorf("%d rows written after draining, want 7", n)
	}
	h.runOnce.Do(func() { _ = h.store.Close(context.Background()) })
	h.done <- nil
}

func TestWriterRotationDoesNotLoseBatches(t *testing.T) {
	h := newHarness(t, harnessOptions{
		batchSize: 5, batchInterval: 10 * time.Millisecond, maxSizeMB: 0.02,
	})
	const total = 40
	for i := 0; i < total; i++ {
		h.push(t, msg(fmt.Sprintf("%d", i)))
	}

	waitFor(t, 8*time.Second, "all records written across rotations", func() bool {
		return countAllFiles(t, h.dir) == total
	})

	files, err := storage.ListFiles(h.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 2 {
		t.Fatalf("expected a rotation, got %d files", len(files))
	}
}

func countAllFiles(t *testing.T, dir string) int {
	t.Helper()
	files, err := storage.ListFiles(dir)
	if err != nil {
		return 0
	}
	sum := 0
	for _, f := range files {
		n, err := countRowsInFile(f.Path)
		if err != nil {
			return 0
		}
		sum += n
	}
	return sum
}

// testWriter writes test logs to testing.T to avoid polluting the output.
type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Logf("%s", p)
	return len(p), nil
}
