package rawlog

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func TestHubFlushesWhenBatchSizeReached(t *testing.T) {
	h := New(Options{BatchSize: 10, BatchInterval: time.Hour, Logger: discardLogger()})
	defer h.Close()

	at := time.Now()
	for i := 0; i < 9; i++ {
		h.Publish("s", at, []byte{byte(i)})
	}
	time.Sleep(60 * time.Millisecond)
	if got := len(h.Since(0)); got != 0 {
		t.Fatalf("must not publish before a full batch; got %d records", got)
	}

	h.Publish("s", at, []byte{9})
	waitUntil(t, "whole batch published", func() bool { return len(h.Since(0)) == 10 })

	for i, e := range h.Since(0) {
		if e.Seq != uint64(i+1) {
			t.Fatalf("Seq is not contiguous: record %d = %d", i, e.Seq)
		}
	}
}

func TestHubFlushesOnBatchIntervalAndKeepsReceiveTime(t *testing.T) {
	h := New(Options{BatchSize: 10, BatchInterval: 30 * time.Millisecond, Logger: discardLogger()})
	defer h.Close()

	at := time.Date(2026, 11, 8, 12, 0, 0, 123000000, time.Local)
	h.Publish("c1@127.0.0.1:1", at, []byte("abc"))
	h.Publish("c1@127.0.0.1:1", at.Add(time.Millisecond), []byte("de"))

	waitUntil(t, "flush on batch interval", func() bool { return len(h.Since(0)) == 2 })
	entries := h.Since(0)
	if !entries[0].Time.Equal(at) {
		t.Fatalf("receive time was rewritten: %v, want %v", entries[0].Time, at)
	}
	if got := entries[0].Source; got != "c1@127.0.0.1:1" {
		t.Fatalf("Source = %q", got)
	}
	if got := string(entries[1].Data); got != "de" {
		t.Fatalf("Data = %q", got)
	}
}

func TestHubSinceIsIncremental(t *testing.T) {
	h := New(Options{BatchSize: 1, BatchInterval: time.Hour, Logger: discardLogger()})
	defer h.Close()

	h.Publish("s", time.Now(), []byte("a"))
	h.Publish("s", time.Now(), []byte("b"))
	waitUntil(t, "two records published", func() bool { return h.LatestSeq() == 2 })

	got := h.Since(1)
	if len(got) != 1 || got[0].Seq != 2 {
		t.Fatalf("Since(1) = %+v, want only Seq 2", got)
	}
	if tail := h.Since(2); tail != nil {
		t.Fatalf("Since(2) should be empty, got %+v", tail)
	}
}

func TestHubRingCapacityDropsOldest(t *testing.T) {
	h := New(Options{Capacity: 5, BatchSize: 1, BatchInterval: time.Hour, Logger: discardLogger()})
	defer h.Close()

	for i := 0; i < 8; i++ {
		h.Publish("s", time.Now(), []byte{byte(i)})
	}
	waitUntil(t, "8 records published", func() bool { return h.LatestSeq() == 8 })

	got := h.Since(0)
	if len(got) != 5 {
		t.Fatalf("ring buffer should keep 5 records, got %d", len(got))
	}
	for i, e := range got {
		if want := uint64(i + 4); e.Seq != want {
			t.Fatalf("record %d Seq = %d, want %d", i, e.Seq, want)
		}
	}
}

func TestHubSetCapacityTrimsToNewest(t *testing.T) {
	h := New(Options{Capacity: 10, BatchSize: 1, BatchInterval: time.Hour, Logger: discardLogger()})
	defer h.Close()

	for i := 0; i < 10; i++ {
		h.Publish("s", time.Now(), []byte{byte(i)})
	}
	waitUntil(t, "10 records published", func() bool { return h.LatestSeq() == 10 })

	h.SetCapacity(3)
	got := h.Since(0)
	if len(got) != 3 {
		t.Fatalf("after shrinking, 3 records should remain, got %d", len(got))
	}
	for i, e := range got {
		if want := uint64(i + 8); e.Seq != want {
			t.Fatalf("record %d Seq = %d, want %d", i, e.Seq, want)
		}
	}
}

func TestHubClearDropsRingAndKeepsSeqMonotonic(t *testing.T) {
	h := New(Options{Capacity: 10, BatchSize: 1, BatchInterval: time.Hour, Logger: discardLogger()})
	defer h.Close()

	for i := 0; i < 3; i++ {
		h.Publish("s", time.Now(), []byte{byte(i)})
	}
	waitUntil(t, "3 records published", func() bool { return h.LatestSeq() == 3 })

	if seq := h.Clear(); seq != 3 {
		t.Fatalf("Clear returned sequence = %d, want 3", seq)
	}
	if got := h.Since(0); got != nil {
		t.Fatalf("ring buffer should be empty after Clear, got %+v", got)
	}
	h.Publish("s", time.Now(), []byte("new"))
	waitUntil(t, "publishing continues after Clear", func() bool { return h.LatestSeq() == 4 })
	if got := h.Since(3); len(got) != 1 || got[0].Seq != 4 {
		t.Fatalf("only new records should be returned after Clear: %+v", got)
	}
}

func TestHubPublishesConnectionMessagesInSameBatch(t *testing.T) {
	h := New(Options{BatchSize: 3, BatchInterval: time.Hour, Logger: discardLogger()})
	defer h.Close()

	source := "PLC@127.0.0.1:9000"
	at := time.Now()
	h.PublishConnection(source, at, true)
	h.Publish(source, at.Add(time.Millisecond), []byte("hi"))
	if got := len(h.Since(0)); got != 0 {
		t.Fatalf("must not publish before a full batch; got %d records", got)
	}
	h.PublishConnection(source, at.Add(2*time.Millisecond), false)

	waitUntil(t, "DAT and MSG published in the same batch", func() bool { return len(h.Since(0)) == 3 })
	entries := h.Since(0)
	for i, e := range entries {
		if e.Seq != uint64(i+1) {
			t.Fatalf("Seq is not contiguous: record %d = %d", i, e.Seq)
		}
	}
	if entries[0].Kind != KindMessage || entries[2].Kind != KindMessage {
		t.Fatalf("first and last entries should be MSG: %+v", entries)
	}
	if entries[1].Kind != KindData || string(entries[1].Data) != "hi" {
		t.Fatalf("middle entry should be DAT: %+v", entries[1])
	}
	if got, want := entries[0].Text, ConnectionText(source, true); got != want {
		t.Fatalf("opened text = %q, want %q", got, want)
	}
	if got, want := entries[2].Text, ConnectionText(source, false); got != want {
		t.Fatalf("closed text = %q, want %q", got, want)
	}
	if !strings.Contains(entries[0].Line(), " opened!\n") ||
		strings.Count(entries[0].Line(), "\n") != 1 {
		t.Fatalf("MSG should be a single line: %q", entries[0].Line())
	}
	if !strings.Contains(entries[1].Line(), "DAT ---> <2> hi\n[68 69]\n") {
		t.Fatalf("DAT line format mismatch: %q", entries[1].Line())
	}
}

func TestHubCloseFlushesPending(t *testing.T) {
	h := New(Options{BatchSize: 100, BatchInterval: time.Hour, Logger: discardLogger()})
	h.Publish("s", time.Now(), []byte("x"))
	h.Close()

	if got := h.Since(0); len(got) != 1 {
		t.Fatalf("pending records should be published after Close, got %d", len(got))
	}
	// Idempotent
	h.Close()
}
