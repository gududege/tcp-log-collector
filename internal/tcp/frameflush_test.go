package tcp

import (
	"context"
	"net"
	"testing"
	"time"

	"tcp-log-collector/internal/pipeline"
	"tcp-log-collector/internal/protocols/protocol_a"
	"tcp-log-collector/internal/stats"
)

// When a Receiver exits, FrameFlusher settles the unfinished resync window:
// for a connection that disconnects after sending only garbage, the discarded bytes must still be counted.
func TestReceiverFlushesResyncOnDisconnect(t *testing.T) {
	q := pipeline.NewQueue(10)
	st := stats.New()
	srv := NewServer(ServerOptions{
		ConnID:       "flush-conn",
		ListenAddr:   "127.0.0.1:0",
		Plugin:       protocol_a.New(),
		Queue:        q,
		Stats:        st,
		Logger:       testLogger(),
		FrameTimeout: time.Second,
	})
	if err := srv.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Stop()

	conn, err := net.DialTimeout("tcp", srv.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	// 8 bytes of garbage (no STX) followed by an immediate disconnect: the receive loop never reads a valid frame.
	if _, err := conn.Write([]byte("garbage!")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	_ = conn.Close()

	waitForCond(t, 2*time.Second, "connection closed and discarded bytes settled", func() bool {
		return st.ActiveConns.Load() == 0 && st.DiscardedBytes.Load() == 8
	})
	if got := st.Resyncs.Load(); got != 0 {
		t.Errorf("pure garbage bytes must not count as resyncs: %d", got)
	}
}
