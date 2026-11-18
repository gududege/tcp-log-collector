// Package pipeline owns the central queue, batch writes, alerts, and commit
// notifications.
package pipeline

import (
	"context"
	"errors"
	"sync"

	"tcp-log-collector/internal/plugin"
)

// ErrQueueClosed indicates that the queue has been closed (only possible during
// shutdown).
var ErrQueueClosed = errors.New("central queue is closed")

// ErrQueueAborted indicates that the consumer (Writer) has exited: data pushed
// afterwards has no consumer, so PushBlocking unblocks and returns this error.
var ErrQueueAborted = errors.New("Writer exited; enqueue aborted")

// Message is one message in the central queue: a protocol name plus the
// plugin-specific record (which carries the source metadata).
type Message struct {
	Protocol string
	Record   plugin.LogRecord
}

// Queue is the central queue shared by all Receivers. When full it blocks the
// sender (backpressure) and never silently drops data.
type Queue struct {
	ch     chan Message
	mu     sync.RWMutex
	closed bool
	// done is closed after the Writer exits (Abort): when the queue is full and
	// the Writer has exited, Receivers blocked in PushBlocking are unblocked so
	// graceful shutdown cannot hang.
	done      chan struct{}
	abortOnce sync.Once
}

// NewQueue creates a queue with the given capacity (10000 when <= 0).
func NewQueue(capacity int) *Queue {
	if capacity <= 0 {
		capacity = 10000
	}
	return &Queue{ch: make(chan Message, capacity), done: make(chan struct{})}
}

// Push enqueues a message; it blocks while the queue is full, returns ctx.Err()
// when ctx is cancelled, and ErrQueueAborted when the Writer has exited.
func (q *Queue) Push(ctx context.Context, m Message) error {
	q.mu.RLock()
	defer q.mu.RUnlock()
	if q.closed {
		return ErrQueueClosed
	}
	select {
	case q.ch <- m:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-q.done:
		return ErrQueueAborted
	}
}

// PushBlocking enqueues a message and ignores ctx cancellation (used during
// shutdown, where frames already read must still be enqueued). If the Writer
// has exited (Abort), it returns ErrQueueAborted to unblock the sender.
func (q *Queue) PushBlocking(m Message) error {
	q.mu.RLock()
	defer q.mu.RUnlock()
	if q.closed {
		return ErrQueueClosed
	}
	select {
	case q.ch <- m:
		return nil
	case <-q.done:
		return ErrQueueAborted
	}
}

// Chan returns the read-only message channel.
func (q *Queue) Chan() <-chan Message { return q.ch }

// Len returns the current backlog length.
func (q *Queue) Len() int { return len(q.ch) }

// Cap returns the queue capacity.
func (q *Queue) Cap() int { return cap(q.ch) }

// Close closes the queue, indicating that no more producers will push.
func (q *Queue) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.closed = true
	close(q.ch)
}

// Abort marks that the consumer (Writer) has exited, unblocking senders that
// are stuck on a full queue. Called by App after the Writer goroutine returns;
// on the normal shutdown path it is a harmless no-op.
func (q *Queue) Abort() {
	q.abortOnce.Do(func() { close(q.done) })
}

// Closed reports whether the queue has been closed.
func (q *Queue) Closed() bool {
	q.mu.RLock()
	defer q.mu.RUnlock()
	return q.closed
}
