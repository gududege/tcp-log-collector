package pipeline

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"tcp-log-collector/internal/protocols/protocol_a"
)

func testMessage(desc string) Message {
	return Message{
		Protocol: protocol_a.ProtocolName,
		Record: protocol_a.Record{
			ConnID:      "c1",
			Source:      "c1@127.0.0.1:1234",
			ReceiveTime: time.Now().UTC(),
			EventTime:   "2026-11-05T21:49:00.123",
			EventLevel:  "Info",
			Object:      "PLC1",
			Event:       "E100",
			Description: desc,
			HexPayload:  "4142",
		},
	}
}

func TestQueueBlocksWhenFull(t *testing.T) {
	q := NewQueue(2)
	if err := q.Push(context.Background(), testMessage("1")); err != nil {
		t.Fatal(err)
	}
	if err := q.Push(context.Background(), testMessage("2")); err != nil {
		t.Fatal(err)
	}
	if got := q.Len(); got != 2 {
		t.Fatalf("Len = %d, want 2", got)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if err := q.Push(ctx, testMessage("3")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a full queue should block until ctx times out, err = %v", err)
	}

	// Consuming one message should allow enqueueing to continue.
	<-q.Chan()
	if err := q.Push(context.Background(), testMessage("4")); err != nil {
		t.Fatalf("enqueue after consuming failed: %v", err)
	}
}

func TestQueueConcurrentProducers(t *testing.T) {
	const producers = 5
	const perProducer = 200
	q := NewQueue(producers * perProducer)

	var wg sync.WaitGroup
	for p := 0; p < producers; p++ {
		wg.Add(1)
		go func(p int) {
			defer wg.Done()
			for i := 0; i < perProducer; i++ {
				if err := q.Push(context.Background(), testMessage("x")); err != nil {
					t.Errorf("Push: %v", err)
					return
				}
			}
		}(p)
	}
	wg.Wait()

	count := 0
	for count < producers*perProducer {
		select {
		case <-q.Chan():
			count++
		case <-time.After(2 * time.Second):
			t.Fatalf("received only %d messages", count)
		}
	}
	if q.Len() != 0 {
		t.Errorf("queue not drained: %d", q.Len())
	}
}

func TestQueuePushBlockingIgnoresCanceledContext(t *testing.T) {
	q := NewQueue(1)
	// Fill the queue first so Push can only block on ctx.
	q.PushBlocking(testMessage("1"))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := q.Push(ctx, testMessage("2")); !errors.Is(err, context.Canceled) {
		t.Fatalf("full queue + cancelled ctx: err = %v, want context.Canceled", err)
	}

	// Frames already read during shutdown (ctx cancelled) should still be
	// enqueueable.
	<-q.Chan()
	if err := q.PushBlocking(testMessage("2")); err != nil {
		t.Fatalf("PushBlocking: %v", err)
	}
	if q.Len() != 1 {
		t.Errorf("Len = %d, want 1", q.Len())
	}
}

func TestQueueCloseSemantics(t *testing.T) {
	q := NewQueue(2)
	q.PushBlocking(testMessage("1"))
	q.Close()
	q.Close() // idempotent

	if err := q.Push(context.Background(), testMessage("2")); !errors.Is(err, ErrQueueClosed) {
		t.Errorf("Push after close: err = %v, want ErrQueueClosed", err)
	}
	if err := q.PushBlocking(testMessage("3")); !errors.Is(err, ErrQueueClosed) {
		t.Errorf("PushBlocking after close: err = %v, want ErrQueueClosed", err)
	}

	// Already enqueued messages should still be readable.
	if _, ok := <-q.Chan(); !ok {
		t.Fatalf("buffered messages should be readable")
	}
	if _, ok := <-q.Chan(); ok {
		t.Fatalf("queue should already be closed")
	}
}

// TestPushBlockingUnblockedByAbort is a regression test: after the Writer exits
// (Abort), a sender blocked in PushBlocking must be unblocked; otherwise, if
// the Writer dies unexpectedly while the queue is full, a stuck Receiver would
// prevent graceful shutdown from ever completing.
func TestPushBlockingUnblockedByAbort(t *testing.T) {
	q := NewQueue(1)
	m := testMessage("m")
	if err := q.PushBlocking(m); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- q.PushBlocking(m) }()
	// Give the sender a moment to block.
	time.Sleep(50 * time.Millisecond)
	q.Abort()

	select {
	case err := <-done:
		if !errors.Is(err, ErrQueueAborted) {
			t.Errorf("err = %v, want ErrQueueAborted", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PushBlocking was not unblocked by Abort")
	}

	// Abort is idempotent.
	q.Abort()
}
