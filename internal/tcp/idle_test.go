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

func TestServerIdleTimeoutClosesConnection(t *testing.T) {
	q := pipeline.NewQueue(10)
	st := stats.New()
	srv := NewServer(ServerOptions{
		ConnID:       "idle-conn",
		ListenAddr:   "127.0.0.1:0",
		Plugin:       protocol_a.New(),
		Queue:        q,
		Stats:        st,
		Logger:       testLogger(),
		FrameTimeout: time.Second,
		IdleTimeout:  80 * time.Millisecond,
	})
	if err := srv.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Stop()

	conn, err := net.DialTimeout("tcp", srv.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	waitForCond(t, 2*time.Second, "connection established", func() bool { return st.ActiveConns.Load() == 1 })

	// Send no data; after IdleTimeout the server should close the connection.
	waitForCond(t, 3*time.Second, "idle timeout closes the connection", func() bool {
		return st.IdleTimeouts.Load() == 1 && st.ActiveConns.Load() == 0
	})
	// An idle timeout is a policy-driven close, counted only in IdleTimeouts and not merged into "connection errors".
	if got := st.ConnErrors.Load(); got != 0 {
		t.Errorf("ConnErrors = %d, want 0 (idle timeouts do not count as connection errors)", got)
	}
}

func TestServerIdleTimeoutResetsAfterFrame(t *testing.T) {
	q := pipeline.NewQueue(10)
	st := stats.New()
	srv := NewServer(ServerOptions{
		ConnID:       "idle-conn-2",
		ListenAddr:   "127.0.0.1:0",
		Plugin:       protocol_a.New(),
		Queue:        q,
		Stats:        st,
		Logger:       testLogger(),
		FrameTimeout: time.Second,
		IdleTimeout:  150 * time.Millisecond,
	})
	if err := srv.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Stop()

	conn, err := net.DialTimeout("tcp", srv.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	waitForCond(t, 2*time.Second, "connection established", func() bool { return st.ActiveConns.Load() == 1 })

	// Send a frame every 60ms; an active connection should not be closed.
	for i := 0; i < 4; i++ {
		if _, err := conn.Write(testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E1", "keepalive")); err != nil {
			t.Fatalf("Write: %v", err)
		}
		time.Sleep(60 * time.Millisecond)
	}
	if st.IdleTimeouts.Load() != 0 {
		t.Errorf("an active connection must not trigger an idle timeout: %d", st.IdleTimeouts.Load())
	}
	if st.ReceivedTotal.Load() != 4 {
		t.Errorf("ReceivedTotal = %d, want 4", st.ReceivedTotal.Load())
	}
}

// TestIdleTimeoutDuringCandidateFrameNotCountedAsResync is a regression test: when IdleTimeout is less than
// FrameTimeout and the idle deadline expires in the middle of a candidate frame, it should be treated as a
// read idle timeout close and not counted as a resync (before the fix, the clamped intra-frame timeout was
// misclassified as a candidate frame failure).
func TestIdleTimeoutDuringCandidateFrameNotCountedAsResync(t *testing.T) {
	q := pipeline.NewQueue(10)
	st := stats.New()
	srv := NewServer(ServerOptions{
		ConnID:       "idle-clamped",
		ListenAddr:   "127.0.0.1:0",
		Plugin:       protocol_a.New(),
		Queue:        q,
		Stats:        st,
		Logger:       testLogger(),
		FrameTimeout: 800 * time.Millisecond,
		IdleTimeout:  150 * time.Millisecond,
	})
	if err := srv.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Stop()

	conn, err := net.DialTimeout("tcp", srv.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	waitForCond(t, 2*time.Second, "connection established", func() bool { return st.ActiveConns.Load() == 1 })

	// Send only a frame header (STX + 3 Length characters) to leave the connection stuck mid candidate frame:
	// the intra-frame deadline is clamped to the idle boundary, so the timeout counts as an idle timeout, not a frame timeout.
	if _, err := conn.Write([]byte{0x02, '0', '5', '6'}); err != nil {
		t.Fatalf("Write: %v", err)
	}

	waitForCond(t, 3*time.Second, "idle close mid candidate frame", func() bool {
		return st.IdleTimeouts.Load() == 1 && st.ActiveConns.Load() == 0
	})
	if n := st.Resyncs.Load(); n != 0 {
		t.Errorf("idle timeout must not count as resync, Resyncs = %d", n)
	}
	if n := st.DiscardedBytes.Load(); n != 0 {
		t.Errorf("idle timeout must not discard buffered bytes, DiscardedBytes = %d", n)
	}
}

func TestServerPeersSnapshot(t *testing.T) {
	q := pipeline.NewQueue(10)
	st := stats.New()
	srv := NewServer(ServerOptions{
		ConnID:       "peers",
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
	defer conn.Close()
	waitForCond(t, 2*time.Second, "connection established", func() bool { return len(srv.Peers()) == 1 })

	if _, err := conn.Write(testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E1", "peer")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	waitForCond(t, 2*time.Second, "peer received frame", func() bool {
		peers := srv.Peers()
		return len(peers) == 1 && peers[0].Received == 1
	})
	peers := srv.Peers()
	if peers[0].RemoteAddr == "" || peers[0].ConnectedAt.IsZero() {
		t.Errorf("incomplete peer snapshot: %+v", peers[0])
	}
	if srv.ActiveConns() != 1 {
		t.Errorf("ActiveConns = %d", srv.ActiveConns())
	}
}
