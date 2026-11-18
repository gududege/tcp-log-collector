package tcp

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"tcp-log-collector/internal/pipeline"
	"tcp-log-collector/internal/protocols/protocol_a"
	"tcp-log-collector/internal/stats"
)

func newTestClient(t *testing.T, opts ClientOptions) (*Client, *pipeline.Queue, *stats.Counters) {
	t.Helper()
	q := pipeline.NewQueue(100)
	st := stats.New()
	opts.Queue = q
	opts.Stats = st
	opts.Plugin = protocol_a.New()
	if opts.ConnID == "" {
		opts.ConnID = "client-1"
	}
	if opts.Logger == nil {
		opts.Logger = testLogger()
	}
	c := NewClient(opts)
	return c, q, st
}

func TestClientBackoffSequence(t *testing.T) {
	var mu sync.Mutex
	var sleeps []time.Duration
	var dials int
	recorded := make(chan struct{})

	c, _, st := newTestClient(t, ClientOptions{
		RemoteAddr:       "127.0.0.1:19999",
		ReconnectInitial: 100 * time.Millisecond,
		ReconnectMax:     time.Second,
		DialFunc: func(ctx context.Context, addr string) (net.Conn, error) {
			mu.Lock()
			dials++
			mu.Unlock()
			return nil, errors.New("connection refused")
		},
		SleepFunc: func(ctx context.Context, d time.Duration) bool {
			mu.Lock()
			sleeps = append(sleeps, d)
			n := len(sleeps)
			mu.Unlock()
			if n >= 6 {
				select {
				case <-recorded:
				default:
					close(recorded)
				}
			}
			return n < 6
		},
	})
	c.Start(context.Background())
	select {
	case <-recorded:
	case <-time.After(2 * time.Second):
		t.Fatalf("did not record 6 backoffs: %v", sleeps)
	}
	c.Stop() // wait for the connection loop to exit

	// Dial failures are still connection errors (distinct from normal disconnects/idle timeouts).
	if got := st.ConnErrors.Load(); got == 0 {
		t.Errorf("dial failures should be counted in ConnErrors")
	}

	mu.Lock()
	got := append([]time.Duration(nil), sleeps...)
	gotDials := dials
	mu.Unlock()

	want := []time.Duration{
		100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond,
		800 * time.Millisecond, time.Second, time.Second,
	}
	if len(got) != len(want) {
		t.Fatalf("backoff sequence length = %d, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("backoff #%d = %v, want %v", i+1, got[i], want[i])
		}
	}
	if gotDials != 6 {
		t.Errorf("Dial count = %d, want 6", gotDials)
	}
	if c.State() != StateStopped {
		t.Errorf("state after Stop = %q", c.State())
	}
	if c.LastError() == "" {
		t.Errorf("the most recent connection error should be recorded")
	}
}

func TestClientStartAfterStopIsRejected(t *testing.T) {
	// Regression: when Stop runs before Start, no goroutine may be started (in the old
	// double sync.Once implementation stopOnce was exhausted, so the reconnect loop
	// started later by Start could never be stopped).
	var dials atomic.Int32
	c, _, _ := newTestClient(t, ClientOptions{
		RemoteAddr:       "127.0.0.1:19998",
		ReconnectInitial: 20 * time.Millisecond,
		ReconnectMax:     20 * time.Millisecond,
		DialFunc: func(ctx context.Context, addr string) (net.Conn, error) {
			dials.Add(1)
			return nil, errors.New("connection refused")
		},
	})

	// Stop runs before Start: a later Start must be rejected.
	c.Stop()
	c.Start(context.Background())
	time.Sleep(100 * time.Millisecond)

	if n := dials.Load(); n != 0 {
		t.Errorf("Start after Stop should not dial, dials = %d", n)
	}
	if got := c.State(); got != StateStopped {
		t.Errorf("State = %q, want %q", got, StateStopped)
	}
	// Idempotent: calling Stop again is harmless.
	c.Stop()
}

func TestClientConnectsAndReadsFrames(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Write(testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E1", "from server"))
		time.Sleep(300 * time.Millisecond)
	}()

	c, q, st := newTestClient(t, ClientOptions{
		ConnName:         "Client 主站",
		RemoteAddr:       ln.Addr().String(),
		ReconnectInitial: 10 * time.Millisecond,
		ReconnectMax:     20 * time.Millisecond,
	})
	c.Start(context.Background())
	defer c.Stop()

	msgs := readMessages(t, q, 1, 3*time.Second)
	rec := recordOf(t, msgs[0])
	if rec.Description != "from server" {
		t.Errorf("Description = %q", rec.Description)
	}
	// Name differs from ID: the source prefix should be the connection name, not the default ID from newTestClient.
	wantSource := "Client 主站@" + ln.Addr().String()
	if rec.Source != wantSource {
		t.Errorf("Source = %q, want %q", rec.Source, wantSource)
	}
	if st.ReceivedTotal.Load() != 1 {
		t.Errorf("ReceivedTotal = %d", st.ReceivedTotal.Load())
	}
	c.Stop()
	<-srvDone
}

func TestClientReconnectsAfterDisconnect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var mu sync.Mutex
	accepted := 0
	go func() {
		for i := 0; i < 2; i++ {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			accepted++
			mu.Unlock()
			_, _ = conn.Write(testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E1", "round"))
			_ = conn.Close()
		}
	}()

	c, q, _ := newTestClient(t, ClientOptions{
		RemoteAddr:       ln.Addr().String(),
		ReconnectInitial: 5 * time.Millisecond,
		ReconnectMax:     10 * time.Millisecond,
	})
	c.Start(context.Background())
	defer c.Stop()

	msgs := readMessages(t, q, 2, 5*time.Second)
	if len(msgs) != 2 {
		t.Fatalf("message count = %d, want 2", len(msgs))
	}
	mu.Lock()
	n := accepted
	mu.Unlock()
	if n < 2 {
		t.Errorf("accept count = %d, want >= 2 (should reconnect automatically)", n)
	}
}

func TestClientStopCancelsReconnect(t *testing.T) {
	var mu sync.Mutex
	dials := 0
	c, _, _ := newTestClient(t, ClientOptions{
		RemoteAddr:       "127.0.0.1:19998",
		ReconnectInitial: 5 * time.Millisecond,
		ReconnectMax:     10 * time.Millisecond,
		DialFunc: func(ctx context.Context, addr string) (net.Conn, error) {
			mu.Lock()
			dials++
			mu.Unlock()
			return nil, errors.New("refused")
		},
	})
	c.Start(context.Background())
	time.Sleep(30 * time.Millisecond)
	c.Stop()

	mu.Lock()
	after := dials
	mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	later := dials
	mu.Unlock()
	if later != after {
		t.Errorf("still reconnecting after Stop: %d → %d", after, later)
	}
	if c.State() != StateStopped {
		t.Errorf("State = %q", c.State())
	}
}

func TestClientEOFNotCountedAsConnError(t *testing.T) {
	// A normal peer close (EOF) is not a connection error, but the client should keep reconnecting.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		// Accept only the first connection and close it immediately; later connections stay in the backlog.
		conn, err := ln.Accept()
		if err == nil {
			_ = conn.Close()
		}
	}()

	var dials atomic.Int32
	c, _, st := newTestClient(t, ClientOptions{
		RemoteAddr:       ln.Addr().String(),
		ReconnectInitial: 5 * time.Millisecond,
		ReconnectMax:     10 * time.Millisecond,
		DialFunc: func(ctx context.Context, addr string) (net.Conn, error) {
			dials.Add(1)
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		},
	})
	c.Start(context.Background())
	waitForCond(t, 2*time.Second, "reconnect after peer close", func() bool { return dials.Load() >= 2 })
	c.Stop()

	if got := st.ConnErrors.Load(); got != 0 {
		t.Errorf("a normal peer close must not count as a connection error: %d", got)
	}
	if c.State() != StateStopped {
		t.Errorf("State = %q", c.State())
	}
}

// TestClientEmitsConnectionEvents verifies that each successful dial/disconnect produces a pair of MSG events.
// Client idle timeouts only count in IdleTimeouts: the global ConnErrors must not increment again on reconnect
// (before the fix a single idle event was counted twice: +1 in Receiver, then +1 more before reconnecting).
func TestClientIdleTimeoutNotCountedAsConnError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var mu sync.Mutex
	var held []net.Conn
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			// Keep the connection open without sending data to trigger the client read idle timeout.
			mu.Lock()
			held = append(held, conn)
			mu.Unlock()
		}
	}()
	defer func() {
		mu.Lock()
		for _, conn := range held {
			_ = conn.Close()
		}
		mu.Unlock()
	}()

	c, _, st := newTestClient(t, ClientOptions{
		RemoteAddr:       ln.Addr().String(),
		IdleTimeout:      50 * time.Millisecond,
		FrameTimeout:     200 * time.Millisecond,
		ReconnectInitial: 5 * time.Millisecond,
		ReconnectMax:     10 * time.Millisecond,
	})
	c.Start(context.Background())
	waitForCond(t, 2*time.Second, "client idle timeout", func() bool {
		return st.IdleTimeouts.Load() >= 1
	})
	c.Stop()

	if got := st.ConnErrors.Load(); got != 0 {
		t.Errorf("idle timeout must not count in ConnErrors: %d", got)
	}
}

func TestClientEmitsConnectionEvents(t *testing.T) {
	type event struct {
		source string
		opened bool
	}
	events := make(chan event, 4)
	serverEnd, clientEnd := net.Pipe()
	var dials atomic.Int32

	c, _, _ := newTestClient(t, ClientOptions{
		ConnName:   "Client 名称",
		RemoteAddr: "127.0.0.1:9000",
		DialFunc: func(ctx context.Context, addr string) (net.Conn, error) {
			if dials.Add(1) == 1 {
				// Close the peer later so runReceiver reads EOF and triggers the disconnect event.
				go func() {
					time.Sleep(20 * time.Millisecond)
					_ = serverEnd.Close()
				}()
				return clientEnd, nil
			}
			return nil, errors.New("stop")
		},
		SleepFunc: func(ctx context.Context, d time.Duration) bool { return false },
		OnConnEvent: func(source string, at time.Time, opened bool) {
			select {
			case events <- event{source: source, opened: opened}:
			default:
			}
		},
	})
	c.Start(context.Background())
	defer c.Stop()

	var got []event
	deadline := time.After(3 * time.Second)
	for len(got) < 2 {
		select {
		case e := <-events:
			got = append(got, e)
		case <-deadline:
			t.Fatalf("only received %d connection events: %+v", len(got), got)
		}
	}
	const wantSource = "Client 名称@127.0.0.1:9000"
	for i, e := range got {
		if e.source != wantSource {
			t.Errorf("event %d source = %q, want %q", i, e.source, wantSource)
		}
	}
	if !got[0].opened || got[1].opened {
		t.Errorf("expected opened first, then closed: %+v", got)
	}
}
