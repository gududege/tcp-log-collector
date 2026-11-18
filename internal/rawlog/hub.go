package rawlog

import (
	"errors"
	"log/slog"
	"sort"
	"sync"
	"time"

	"tcp-log-collector/internal/logging"
)

// Default parameters.
const (
	// DefaultCapacity is the number of most recent records kept in memory.
	DefaultCapacity = 5000
	// DefaultBatchSize is the maximum number of records per flush batch.
	DefaultBatchSize = 10
	// DefaultBatchInterval is the maximum time the oldest record may wait.
	DefaultBatchInterval = time.Second
	// maxPending limits the number of cached records awaiting flush: when the
	// downstream (disk) stays blocked, new records are dropped to keep receive
	// goroutines from exhausting memory; the drop count is reported in an
	// aggregated warning on the next successful flush.
	maxPending = 8192
)

// EntryKind distinguishes data entries from connection event entries.
// KindData is the zero value, so existing Entry literals still default to data entries.
type EntryKind uint8

const (
	// KindData is the raw bytes of a single socket Read.
	KindData EntryKind = iota
	// KindMessage is a TCP connection open/close event.
	KindMessage
)

// Entry is one raw TCP record or connection event.
type Entry struct {
	// Seq is assigned in arrival order during batch flush, starting at 1 and
	// monotonically increasing.
	Seq uint64
	// Time is when the socket read / connection event occurred (converted to local time for display).
	Time time.Time
	// Source has the form connection_name@remote_ip:port.
	Source string
	// Kind selects Data when it is KindData and Text when it is KindMessage.
	Kind EntryKind
	// Data is the raw bytes returned by this socket Read (copied by Publish).
	Data []byte
	// Text is the MSG body (without the time and source prefix).
	Text string
}

// Options configures a Hub.
type Options struct {
	// Capacity is the ring buffer capacity; <=0 uses DefaultCapacity.
	Capacity int
	// BatchSize is the number of records per flush batch; <=0 uses DefaultBatchSize.
	BatchSize int
	// BatchInterval is the maximum wait time; <=0 uses DefaultBatchInterval.
	BatchInterval time.Duration
	Logger        *slog.Logger
	// Now allows tests to inject a clock; nil uses time.Now.
	Now func() time.Time
}

// Hub collects raw messages from all connections: records first enter the
// pending buffer and are published as a batch to the in-memory ring buffer and
// the log file once either BatchSize records are pending or the oldest one has
// waited BatchInterval.
//
// Each connection's receive goroutine calls Publish directly; it only appends
// under a lock and performs no formatting or I/O.
type Hub struct {
	opts    Options
	limiter *logging.RateLimiter

	mu      sync.Mutex
	pending []Entry
	ring    []Entry
	nextSeq uint64
	dropped int64
	closed  bool

	file    *fileWriter
	fileCfg fileConfig

	wake chan struct{}
	done chan struct{}
	wg   sync.WaitGroup
}

type fileConfig struct {
	dir       string
	cron      string
	maxSizeMB float64
}

// New creates a Hub and starts the batch flush goroutine.
func New(opts Options) *Hub {
	if opts.Capacity <= 0 {
		opts.Capacity = DefaultCapacity
	}
	if opts.BatchSize <= 0 {
		opts.BatchSize = DefaultBatchSize
	}
	if opts.BatchInterval <= 0 {
		opts.BatchInterval = DefaultBatchInterval
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	h := &Hub{
		opts:    opts,
		limiter: logging.NewRateLimiter(5),
		ring:    make([]Entry, 0, opts.Capacity),
		wake:    make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
	h.wg.Add(1)
	go h.run()
	return h
}

// Publish appends one raw record. data is copied, so the caller may reuse the read buffer.
func (h *Hub) Publish(source string, at time.Time, data []byte) {
	if len(data) == 0 {
		return
	}
	buf := make([]byte, len(data))
	copy(buf, data)
	h.enqueue(Entry{Time: at, Source: source, Kind: KindData, Data: buf})
}

// PublishMessage appends a MSG record (single line, no HEX) that shares the
// same batch pipeline as data entries.
func (h *Hub) PublishMessage(source string, at time.Time, text string) {
	h.enqueue(Entry{Time: at, Source: source, Kind: KindMessage, Text: text})
}

// PublishConnection appends a TCP connection open/close event.
// opened=true means the connection was established, false means it was closed.
func (h *Hub) PublishConnection(source string, at time.Time, opened bool) {
	h.PublishMessage(source, at, ConnectionText(source, opened))
}

// enqueue is the single entry point for all records: pending limit, drop accounting, and batch wakeup.
func (h *Hub) enqueue(entry Entry) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	if len(h.pending) >= maxPending {
		h.dropped++
		h.mu.Unlock()
		return
	}
	first := len(h.pending) == 0
	h.pending = append(h.pending, entry)
	full := len(h.pending) >= h.opts.BatchSize
	h.mu.Unlock()

	// The first record wakes the flush goroutine to start the timeout timer;
	// a full batch flushes immediately.
	if first || full {
		select {
		case h.wake <- struct{}{}:
		default:
		}
	}
}

// Since returns records with Seq greater than seq (oldest to newest). The
// returned Entries are read-only; Data is shared with the ring buffer and must
// not be modified by the caller.
func (h *Hub) Since(seq uint64) []Entry {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.ring) == 0 {
		return nil
	}
	i := sort.Search(len(h.ring), func(i int) bool { return h.ring[i].Seq > seq })
	if i >= len(h.ring) {
		return nil
	}
	out := make([]Entry, len(h.ring)-i)
	copy(out, h.ring[i:])
	return out
}

// LatestSeq returns the largest published sequence number (0 means no records yet).
func (h *Hub) LatestSeq() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.nextSeq
}

// SetCapacity adjusts the capacity of the in-memory ring buffer (corresponding
// to the Log Viewer row count setting). When shrinking, only the newest n
// records are kept; a new slice is allocated instead of shifting in place, so
// the old backing array no longer references the Data of evicted records.
// Changing capacity does not affect log file writing.
func (h *Hub) SetCapacity(n int) {
	if n <= 0 {
		n = DefaultCapacity
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.opts.Capacity = n
	if len(h.ring) <= n {
		return
	}
	trimmed := make([]Entry, n)
	copy(trimmed, h.ring[len(h.ring)-n:])
	h.ring = trimmed
}

// Clear empties the in-memory ring buffer and returns the current largest
// sequence number. Before clearing, pending records are published and written
// to the log file (if enabled), so Clear only affects the in-memory data
// available for UI backtracking; sequence numbers do not rewind, and new
// records keep incrementing. The returned sequence number can be used as a new
// baseline for incremental pulls.
func (h *Hub) Clear() uint64 {
	h.flush()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ring = nil
	return h.nextSeq
}

// FileEnabled reports whether log file writing is enabled.
func (h *Hub) FileEnabled() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.file != nil
}

// EnableFile enables log file writing and immediately creates the current file;
// it returns an error when the directory is not writable or cron is invalid
// (the caller should roll back the toggle). It also returns an error when the
// Hub is closed (during application shutdown): otherwise a fileWriter would be
// installed that can never be Closed, leaking a handle until the process exits.
func (h *Hub) EnableFile(dir, cronExpr string, maxSizeMB float64) error {
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return errors.New("rawlog: hub is closed, cannot enable log file")
	}
	fw, err := openFileWriter(fileWriterOptions{
		Dir:       dir,
		Cron:      cronExpr,
		MaxSizeMB: maxSizeMB,
		Logger:    h.opts.Logger,
		Now:       h.opts.Now,
	})
	if err != nil {
		return err
	}
	h.mu.Lock()
	old := h.file
	h.file = fw
	h.fileCfg = fileConfig{dir: dir, cron: cronExpr, maxSizeMB: maxSizeMB}
	h.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return nil
}

// DisableFile turns off log file writing (the current file is flushed and closed).
func (h *Hub) DisableFile() {
	h.mu.Lock()
	old := h.file
	h.file = nil
	h.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

// SetRotation hot-updates the rotation rules; when no file is open it only
// records them for the next EnableFile.
func (h *Hub) SetRotation(cronExpr string, maxSizeMB float64) error {
	sched, err := parseSchedule(cronExpr)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.fileCfg.cron = cronExpr
	h.fileCfg.maxSizeMB = maxSizeMB
	fw := h.file
	h.mu.Unlock()
	if fw != nil {
		fw.SetSchedule(sched, maxSizeMB)
	}
	return nil
}

// Close stops the flush goroutine, publishes any unflushed records, and closes
// the file; it may be called repeatedly.
func (h *Hub) Close() {
	h.mu.Lock()
	first := !h.closed
	h.closed = true
	fw := h.file
	h.file = nil
	h.mu.Unlock()

	if first {
		close(h.done)
		h.wg.Wait()
	}
	// Close the file even when this is not the first call (e.g. a leftover handle
	// from a race between close and re-enable), to avoid leaking handles.
	if fw != nil {
		_ = fw.Close()
	}
}

// run is the batch flush goroutine: flush immediately when a batch is full,
// otherwise wait until the oldest record is due.
func (h *Hub) run() {
	defer h.wg.Done()
	for {
		h.mu.Lock()
		n := len(h.pending)
		var oldest time.Time
		if n > 0 {
			oldest = h.pending[0].Time
		}
		h.mu.Unlock()

		if n >= h.opts.BatchSize {
			h.flush()
			continue
		}

		var timer *time.Timer
		var timerC <-chan time.Time
		if n > 0 {
			wait := oldest.Add(h.opts.BatchInterval).Sub(h.opts.Now())
			if wait <= 0 {
				// The oldest record has exceeded the wait limit (e.g. publishing
				// resumed after being blocked): flush immediately.
				h.flush()
				continue
			}
			timer = time.NewTimer(wait)
			timerC = timer.C
		}

		select {
		case <-h.done:
			if timer != nil {
				timer.Stop()
			}
			h.flush()
			return
		case <-h.wake:
		case <-timerC:
			// Timer fired: loop back to the top to flush.
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

// flush publishes the whole pending batch to the ring buffer and writes it to the log file.
func (h *Hub) flush() {
	h.mu.Lock()
	if len(h.pending) == 0 {
		h.mu.Unlock()
		return
	}
	batch := h.pending
	h.pending = nil
	for i := range batch {
		h.nextSeq++
		batch[i].Seq = h.nextSeq
	}
	h.ring = append(h.ring, batch...)
	if over := len(h.ring) - h.opts.Capacity; over > 0 {
		h.ring = append(h.ring[:0], h.ring[over:]...)
	}
	dropped := h.dropped
	h.dropped = 0
	fw := h.file
	h.mu.Unlock()

	if dropped > 0 && h.limiter.Allow() {
		h.opts.Logger.Warn("raw log buffer full; some records dropped", "dropped", dropped)
	}
	if fw != nil {
		fw.Write(batch, h.opts.Now())
	}
}
