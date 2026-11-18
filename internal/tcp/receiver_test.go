package tcp

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"tcp-log-collector/internal/pipeline"
	"tcp-log-collector/internal/protocols/protocol_a"
	"tcp-log-collector/internal/stats"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func startTestServer(t *testing.T, mutate ...func(*ServerOptions)) (*Server, *stats.Counters, *pipeline.Queue) {
	t.Helper()
	q := pipeline.NewQueue(100)
	st := stats.New()
	opts := ServerOptions{
		ConnID:       "test-conn",
		ListenAddr:   "127.0.0.1:0",
		Plugin:       protocol_a.New(),
		Queue:        q,
		Stats:        st,
		Logger:       testLogger(),
		FrameTimeout: 300 * time.Millisecond,
	}
	for _, m := range mutate {
		m(&opts)
	}
	srv := NewServer(opts)
	if err := srv.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(srv.Stop)
	return srv, st, q
}

// testPayload builds a Payload (without Length, STX/ETX, starting with the ',' separator).
func testPayload(eventTime, level, object, event, desc string) []byte {
	return []byte("," + eventTime + "," + level + "," + object + "," + event + "," + desc)
}

func testFrame(eventTime, level, object, event, desc string) []byte {
	p := testPayload(eventTime, level, object, event, desc)
	out := []byte{protocol_a.STX}
	out = append(out, fmt.Sprintf("%03d", 3+len(p))...)
	out = append(out, p...)
	return append(out, protocol_a.ETX)
}

func dial(t *testing.T, srv *Server) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", srv.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func readMessages(t *testing.T, q *pipeline.Queue, n int, timeout time.Duration) []pipeline.Message {
	t.Helper()
	var out []pipeline.Message
	deadline := time.After(timeout)
	for len(out) < n {
		select {
		case m := <-q.Chan():
			out = append(out, m)
		case <-deadline:
			t.Fatalf("only received %d/%d messages", len(out), n)
		}
	}
	return out
}

func TestReceiverEnqueuesParsedFrames(t *testing.T) {
	srv, st, q := startTestServer(t)
	conn := dial(t, srv)

	frames := bytes.Join([][]byte{
		testFrame("2026-11-05T21:49:00.001", "Info", "PLC1", "E1", "first"),
		testFrame("2026-11-05T21:49:00.002", "Warn", "PLC2", "E2", "second,with,commas"),
		testFrame("2026-11-05T21:49:00.003", "Error", "PLC3", "E3", ""),
	}, nil)
	if _, err := conn.Write(frames); err != nil {
		t.Fatalf("Write: %v", err)
	}

	msgs := readMessages(t, q, 3, 3*time.Second)
	for i, m := range msgs {
		if m.Protocol != protocol_a.ProtocolName {
			t.Errorf("message %d protocol = %q", i, m.Protocol)
		}
		r := recordOf(t, m)
		if r.ConnID != "test-conn" {
			t.Errorf("ConnID = %q", r.ConnID)
		}
		if !strings.HasPrefix(r.Source, "test-conn@127.0.0.1:") {
			t.Errorf("Source = %q, expected format connection_name@remote_ip:port (falls back to ID when the name is empty)", r.Source)
		}
		if r.ReceiveTime.IsZero() || r.ReceiveTime.Location() != time.UTC {
			t.Errorf("ReceiveTime = %v, should be UTC", r.ReceiveTime)
		}
		if meta := m.Record.Meta(); meta.Source != r.Source || meta.ConnID != r.ConnID {
			t.Errorf("Meta does not match record: %+v", meta)
		}
	}
	if got := recordOf(t, msgs[1]).Description; got != "second,with,commas" {
		t.Errorf("Description = %q", got)
	}
	if got := recordOf(t, msgs[2]).Description; got != "" {
		t.Errorf("Description should be empty")
	}
	if st.ReceivedTotal.Load() != 3 {
		t.Errorf("ReceivedTotal = %d, want 3", st.ReceivedTotal.Load())
	}
	if st.ParseFailures.Load() != 0 {
		t.Errorf("ParseFailures = %d, want 0", st.ParseFailures.Load())
	}
}

func TestReceiverIgnoresParseFailuresAndResyncs(t *testing.T) {
	srv, st, q := startTestServer(t)
	conn := dial(t, srv)

	// A frame with an empty Event Time (parse failure) should be discarded, not enqueued.
	bad := testFrame("", "Info", "PLC1", "E100", "empty event time")
	// garbage + fake STX + invalid Length + valid frame.
	garbage := []byte("garbage")
	pseudo := []byte{protocol_a.STX, 'X', 'Y', 'Z'}
	good := testFrame("2026-11-05T21:49:00.001", "Info", "PLC1", "E1", "good")

	data := bytes.Join([][]byte{bad, garbage, pseudo, good}, nil)
	if _, err := conn.Write(data); err != nil {
		t.Fatalf("Write: %v", err)
	}

	msgs := readMessages(t, q, 1, 3*time.Second)
	if got := recordOf(t, msgs[0]).Description; got != "good" {
		t.Errorf("should receive only the valid frame, got %q", got)
	}
	if st.ParseFailures.Load() != 1 {
		t.Errorf("ParseFailures = %d, want 1", st.ParseFailures.Load())
	}
	if st.Resyncs.Load() != 1 {
		t.Errorf("Resyncs = %d, want 1", st.Resyncs.Load())
	}
	if q.Len() != 0 {
		t.Errorf("parse-failure frames must not be enqueued, %d remaining", q.Len())
	}
	if st.ReceivedTotal.Load() != 1 {
		t.Errorf("ReceivedTotal = %d, want 1", st.ReceivedTotal.Load())
	}
}

func TestReceiverSurvivesProtocolErrors(t *testing.T) {
	srv, st, q := startTestServer(t)
	conn := dial(t, srv)

	// After sending several kinds of protocol errors in a row, the connection should still work normally.
	for i := 0; i < 3; i++ {
		_, _ = conn.Write([]byte{protocol_a.STX, 'A', 'B', 'C'})
	}
	_, _ = conn.Write([]byte{protocol_a.STX})
	_, _ = conn.Write(testFrame("2026-11-05T21:49:00.001", "Info", "PLC1", "E1", "still alive"))

	msgs := readMessages(t, q, 1, 3*time.Second)
	if got := recordOf(t, msgs[0]).Description; got != "still alive" {
		t.Errorf("Description = %q", got)
	}
	if st.ConnErrors.Load() != 0 {
		t.Errorf("protocol errors must not count as connection errors: %d", st.ConnErrors.Load())
	}
	if st.ActiveConns.Load() != 1 {
		t.Errorf("ActiveConns = %d, want 1", st.ActiveConns.Load())
	}
}

func TestReceiverByteByByteWrite(t *testing.T) {
	srv, _, q := startTestServer(t)
	conn := dial(t, srv)
	br := bufio.NewReader(bytes.NewReader(testFrame("2026-11-05T21:49:00.001", "Info", "PLC1", "E1", "slow")))

	buf := make([]byte, 1)
	for {
		_, err := br.Read(buf)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if _, err := conn.Write(buf); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	msgs := readMessages(t, q, 1, 3*time.Second)
	if got := recordOf(t, msgs[0]).Description; got != "slow" {
		t.Errorf("Description = %q", got)
	}
}

func TestServerStopClosesReceivers(t *testing.T) {
	q := pipeline.NewQueue(10)
	st := stats.New()
	srv := NewServer(ServerOptions{
		ConnID:       "test-conn",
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
	conn, err := net.DialTimeout("tcp", srv.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	waitForCond(t, time.Second, "connection established", func() bool { return st.ActiveConns.Load() == 1 })

	done := make(chan struct{})
	go func() { srv.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("Stop did not return before the timeout")
	}
	if st.ActiveConns.Load() != 0 {
		t.Errorf("ActiveConns after Stop = %d", st.ActiveConns.Load())
	}
	// The port should already be closed.
	if c, err := net.DialTimeout("tcp", srv.Addr().String(), 300*time.Millisecond); err == nil {
		_ = c.Close()
		t.Errorf("a connection can still be established after Stop")
	}
}

func recordOf(t *testing.T, m pipeline.Message) protocol_a.Record {
	t.Helper()
	r, ok := m.Record.(protocol_a.Record)
	if !ok {
		t.Fatalf("record type = %T, want protocol_a.Record", m.Record)
	}
	return r
}

func waitForCond(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting: %s", desc)
}

// TestReceiverEmitsRawSocketBytes verifies the raw message side channel: the bytes of each socket Read
// are called back before parsing, so garbage data (which necessarily fails parsing) is visible too.
func TestReceiverEmitsRawSocketBytes(t *testing.T) {
	q := pipeline.NewQueue(100)
	st := stats.New()

	var mu sync.Mutex
	var chunks [][]byte
	var sources []string
	var times []time.Time
	rawLen := func() int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, c := range chunks {
			n += len(c)
		}
		return n
	}
	joined := func() []byte {
		mu.Lock()
		defer mu.Unlock()
		var out []byte
		for _, c := range chunks {
			out = append(out, c...)
		}
		return out
	}

	srv := NewServer(ServerOptions{
		ConnID:       "raw-conn",
		ConnName:     "PLC-Raw",
		ListenAddr:   "127.0.0.1:0",
		Plugin:       protocol_a.New(),
		Queue:        q,
		Stats:        st,
		Logger:       testLogger(),
		FrameTimeout: 300 * time.Millisecond,
		OnRawData: func(source string, at time.Time, data []byte) {
			cp := append([]byte(nil), data...)
			mu.Lock()
			chunks = append(chunks, cp)
			sources = append(sources, source)
			times = append(times, at)
			mu.Unlock()
		},
	})
	if err := srv.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(srv.Stop)

	conn := dial(t, srv)
	garbage := []byte("!!not-a-frame!!")
	if _, err := conn.Write(garbage); err != nil {
		t.Fatalf("Write: %v", err)
	}
	waitForCond(t, 3*time.Second, "garbage byte callback", func() bool { return rawLen() >= len(garbage) })
	if got := joined(); !bytes.Equal(got, garbage) {
		t.Fatalf("raw bytes = %q, want %q", got, garbage)
	}
	if st.ParseFailures.Load() != 0 || q.Len() != 0 {
		t.Fatalf("garbage bytes must not produce parse records: parse_failures=%d queue=%d",
			st.ParseFailures.Load(), q.Len())
	}

	frame := testFrame("2026-11-05T21:49:00.001", "Info", "PLC1", "E1", "raw")
	if _, err := conn.Write(frame); err != nil {
		t.Fatalf("Write: %v", err)
	}
	waitForCond(t, 3*time.Second, "complete frame callback", func() bool {
		return rawLen() >= len(garbage)+len(frame)
	})
	got := joined()
	if !bytes.Equal(got, append(append([]byte(nil), garbage...), frame...)) {
		t.Fatalf("raw bytes did not preserve STX/ETX completely: %q", got)
	}

	mu.Lock()
	defer mu.Unlock()
	for i, s := range sources {
		if !strings.HasPrefix(s, "PLC-Raw@127.0.0.1:") {
			t.Fatalf("source #%d = %q", i, s)
		}
		if times[i].IsZero() || times[i].Location() != time.UTC {
			t.Fatalf("receive time #%d = %v, should be UTC", i, times[i])
		}
	}
}

// TestServerSourceUsesConnectionName verifies that the source prefix uses the connection name rather than the connection ID,
// and that ConnID remains unchanged (used by slog and frame read configuration).
func TestServerSourceUsesConnectionName(t *testing.T) {
	srv, _, q := startTestServer(t, func(o *ServerOptions) {
		o.ConnName = "PLC 主站"
	})
	conn := dial(t, srv)
	if _, err := conn.Write(testFrame("2026-11-05T21:49:00.001", "Info", "PLC1", "E1", "named")); err != nil {
		t.Fatalf("Write: %v", err)
	}

	msgs := readMessages(t, q, 1, 3*time.Second)
	r := recordOf(t, msgs[0])
	if r.ConnID != "test-conn" {
		t.Errorf("ConnID = %q, should keep the connection ID", r.ConnID)
	}
	if !strings.HasPrefix(r.Source, "PLC 主站@127.0.0.1:") {
		t.Errorf("Source = %q, expected format connection_name@remote_ip:remote_port", r.Source)
	}
	if got := msgs[0].Record.Meta().Source; got != r.Source {
		t.Errorf("RecordMeta.Source = %q, want %q", got, r.Source)
	}
}

// TestServerEmitsConnectionEvents verifies that each accepted connection produces exactly one opened/closed event pair.
func TestServerEmitsConnectionEvents(t *testing.T) {
	type event struct {
		source string
		opened bool
	}
	var mu sync.Mutex
	var events []event

	srv, _, _ := startTestServer(t, func(o *ServerOptions) {
		o.ConnName = "PLC 主站"
		o.OnConnEvent = func(source string, at time.Time, opened bool) {
			mu.Lock()
			defer mu.Unlock()
			events = append(events, event{source: source, opened: opened})
		}
	})
	conn := dial(t, srv)
	waitForCond(t, 3*time.Second, "opened event", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(events) >= 1
	})
	if err := conn.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitForCond(t, 3*time.Second, "closed event", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(events) >= 2
	})

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 {
		t.Fatalf("event count = %d, want 2: %+v", len(events), events)
	}
	for i, e := range events {
		if !strings.HasPrefix(e.source, "PLC 主站@127.0.0.1:") {
			t.Errorf("event %d source = %q", i, e.source)
		}
	}
	if !events[0].opened || events[1].opened {
		t.Errorf("expected opened first, then closed: %+v", events)
	}
}

// TestSourceNameFallback covers the fallback to connection ID when the name is missing.
func TestSourceNameFallback(t *testing.T) {
	cases := []struct {
		name, connID, want string
	}{
		{name: "PLC A", connID: "c1", want: "PLC A"},
		{name: "  PLC A  ", connID: "c1", want: "PLC A"},
		{name: "", connID: "c1", want: "c1"},
		{name: "   ", connID: "c1", want: "c1"},
	}
	for _, tc := range cases {
		if got := sourceName(tc.name, tc.connID); got != tc.want {
			t.Errorf("sourceName(%q, %q) = %q, want %q", tc.name, tc.connID, got, tc.want)
		}
	}
}
