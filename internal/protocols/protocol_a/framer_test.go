package protocol_a

import (
	"bufio"
	"bytes"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"tcp-log-collector/internal/plugin"
	"tcp-log-collector/internal/stats"
)

func TestReadSingleFrame(t *testing.T) {
	frames, err := readAllFrames(t, bytes.NewReader(testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "Motor started")), plugin.FramerConfig{})
	if err != io.EOF {
		t.Fatalf("err = %v, want io.EOF", err)
	}
	if len(frames) != 1 {
		t.Fatalf("frame count = %d, want 1", len(frames))
	}
	if !bytes.Equal(frames[0], testPayload("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "Motor started")) {
		t.Errorf("payload = %q", frames[0])
	}
}

func TestReadStickyFrames(t *testing.T) {
	data := concatBytes(
		testFrame("2026-11-05T21:49:00.001", "Info", "PLC1", "E1", "a"),
		testFrame("2026-11-05T21:49:00.002", "Warn", "PLC2", "E2", "b,b"),
		testFrame("2026-11-05T21:49:00.003", "Error", "PLC3", "E3", ""),
	)
	frames, err := readAllFrames(t, bytes.NewReader(data), plugin.FramerConfig{})
	if err != io.EOF {
		t.Fatalf("err = %v", err)
	}
	if len(frames) != 3 {
		t.Fatalf("frame count = %d, want 3", len(frames))
	}
	if !bytes.HasSuffix(frames[2], []byte(",")) {
		t.Errorf("frame 3 has an empty Description but should end with a comma: %q", frames[2])
	}
}

func TestReadByteByByte(t *testing.T) {
	data := concatBytes(
		testFrame("2026-11-05T21:49:00.001", "Info", "PLC1", "E1", "byte-by-byte"),
		testFrame("2026-11-05T21:49:00.002", "Info", "PLC2", "E2", "second"),
	)
	frames, err := readAllFrames(t, &oneByteReader{data: data}, plugin.FramerConfig{})
	if err != io.EOF {
		t.Fatalf("err = %v", err)
	}
	if len(frames) != 2 {
		t.Fatalf("frame count = %d, want 2", len(frames))
	}
}

func TestDescriptionContainsSTXAndETX(t *testing.T) {
	desc := "a\x02b\x03c\x02\x03"
	frame := testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", desc)
	frames, err := readAllFrames(t, bytes.NewReader(frame), plugin.FramerConfig{})
	if err != io.EOF {
		t.Fatalf("err = %v", err)
	}
	if len(frames) != 1 {
		t.Fatalf("frame count = %d, want 1", len(frames))
	}
	rec, perr := Parse(frames[0])
	if perr != nil {
		t.Fatalf("Parse: %v", perr)
	}
	if !strings.Contains(rec.Description, `\x02`) || !strings.Contains(rec.Description, `\x03`) {
		t.Errorf("Description was not escaped according to the rules: %q", rec.Description)
	}
}

func TestInvalidLengthResyncToNextFrame(t *testing.T) {
	cases := []struct {
		name    string
		badHead []byte
	}{
		{"non-digit", []byte{STX, 'A', '0', '5'}},
		{"with space", []byte{STX, '0', ' ', '5'}},
		{"000", []byte{STX, '0', '0', '0'}},
		{"001", []byte{STX, '0', '0', '1'}},
		{"002", []byte{STX, '0', '0', '2'}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := stats.New()
			data := concatBytes(c.badHead, garbage(10), testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "ok"))
			frames, err := readAllFrames(t, bytes.NewReader(data), plugin.FramerConfig{Stats: st})
			if err != io.EOF {
				t.Fatalf("err = %v", err)
			}
			if len(frames) != 1 {
				t.Fatalf("frame count = %d, want 1 (a valid frame should be found after resync)", len(frames))
			}
			if st.Resyncs.Load() != 1 {
				t.Errorf("resync count = %d, want 1", st.Resyncs.Load())
			}
			wantDiscarded := int64(len(c.badHead) + 10)
			if st.DiscardedBytes.Load() != wantDiscarded {
				t.Errorf("discarded bytes = %d, want %d", st.DiscardedBytes.Load(), wantDiscarded)
			}
		})
	}
}

func TestETXMismatchResync(t *testing.T) {
	st := stats.New()
	// The candidate frame declares 020 but ends at 0x04.
	candidate := append([]byte{STX}, []byte("020")...)
	candidate = append(candidate, bytes.Repeat([]byte("A"), 20)...)
	candidate = append(candidate, 0x04)
	data := concatBytes(candidate, testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "ok"))

	frames, err := readAllFrames(t, bytes.NewReader(data), plugin.FramerConfig{Stats: st})
	if err != io.EOF {
		t.Fatalf("err = %v", err)
	}
	if len(frames) != 1 {
		t.Fatalf("frame count = %d, want 1", len(frames))
	}
	if st.Resyncs.Load() != 1 {
		t.Errorf("resync count = %d, want 1", st.Resyncs.Load())
	}
	// Discarded bytes: pseudo STX + 3-digit Length + 20 content bytes + 0x04 = 25
	if got, want := st.DiscardedBytes.Load(), int64(25); got != want {
		t.Errorf("discarded bytes = %d, want %d", got, want)
	}
}

func TestMissingETXThenEOF(t *testing.T) {
	data := append([]byte{STX}, []byte("020")...)
	data = append(data, bytes.Repeat([]byte("B"), 20)...)
	frames, err := readAllFrames(t, bytes.NewReader(data), plugin.FramerConfig{})
	if err == nil {
		t.Fatalf("expected EOF, but read %d frames", len(frames))
	}
	if len(frames) != 0 {
		t.Fatalf("expected no frames, got %d", len(frames))
	}
}

func TestEmptyStreamReturnsEOF(t *testing.T) {
	_, err := readAllFrames(t, bytes.NewReader(nil), plugin.FramerConfig{})
	if err != io.EOF {
		t.Fatalf("err = %v, want io.EOF", err)
	}
}

func TestGarbagePrefixResync(t *testing.T) {
	st := stats.New()
	data := concatBytes(garbage(100), testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "ok"))
	frames, err := readAllFrames(t, bytes.NewReader(data), plugin.FramerConfig{Stats: st})
	if err != io.EOF {
		t.Fatalf("err = %v", err)
	}
	if len(frames) != 1 {
		t.Fatalf("frame count = %d, want 1", len(frames))
	}
	if got := st.DiscardedBytes.Load(); got != 100 {
		t.Errorf("discarded bytes = %d, want 100", got)
	}
}

func TestPseudoSTXInsideGarbage(t *testing.T) {
	st := stats.New()
	garbageWithSTX := []byte{'A', STX, 'B', 'C'}
	data := concatBytes(garbageWithSTX, testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "ok"))
	frames, err := readAllFrames(t, bytes.NewReader(data), plugin.FramerConfig{Stats: st})
	if err != io.EOF {
		t.Fatalf("err = %v", err)
	}
	if len(frames) != 1 {
		t.Fatalf("frame count = %d, want 1", len(frames))
	}
	if got := st.DiscardedBytes.Load(); got != int64(len(garbageWithSTX)) {
		t.Errorf("discarded bytes = %d, want %d", got, len(garbageWithSTX))
	}
}

// Flush settles the last unfinished alignment window when the connection ends:
// pure garbage bytes only count as discarded bytes; if a candidate frame failed,
// one resync is also counted.
func TestFramerFlushSettlesPendingResync(t *testing.T) {
	st := stats.New()
	f := NewFramer(plugin.FramerConfig{Stats: st})
	br := bufio.NewReaderSize(bytes.NewReader(concatBytes([]byte{STX, 'X', 'Y', 'Z'}, garbage(10))), testBufferSize)
	if _, err := f.ReadFrame(br); err != io.EOF {
		t.Fatalf("err = %v, want io.EOF", err)
	}
	if got := st.DiscardedBytes.Load(); got != 0 {
		t.Fatalf("DiscardedBytes before Flush = %d, want 0", got)
	}
	f.Flush()
	if got, want := st.DiscardedBytes.Load(), int64(14); got != want {
		t.Errorf("DiscardedBytes after Flush = %d, want %d", got, want)
	}
	if got := st.Resyncs.Load(); got != 1 {
		t.Errorf("Resyncs after Flush = %d, want 1", got)
	}

	// Pure garbage (no candidate frame failure) only accumulates bytes and does not count a resync.
	pure := stats.New()
	f2 := NewFramer(plugin.FramerConfig{Stats: pure})
	br2 := bufio.NewReaderSize(bytes.NewReader(garbage(7)), testBufferSize)
	if _, err := f2.ReadFrame(br2); err != io.EOF {
		t.Fatalf("err = %v, want io.EOF", err)
	}
	f2.Flush()
	if got := pure.DiscardedBytes.Load(); got != 7 {
		t.Errorf("DiscardedBytes after Flush of pure garbage = %d, want 7", got)
	}
	if got := pure.Resyncs.Load(); got != 0 {
		t.Errorf("pure garbage must not count a resync: %d", got)
	}
}

func TestMultipleProtocolErrorsDoNotCloseConnection(t *testing.T) {
	st := stats.New()
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	data := concatBytes(
		[]byte{STX, 'X', 'Y', 'Z'}, // invalid Length
		garbage(5),                 // garbage
		[]byte{STX, '0', '0', '9'}, // Length too small and content too short
		garbage(3),
		testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "ok"),
		testFrame("2026-11-05T21:49:00.124", "Info", "PLC1", "E101", "ok2"),
	)
	frames, err := readAllFrames(t, bytes.NewReader(data), plugin.FramerConfig{Stats: st, Logger: logger, ConnID: "c1"})
	if err != io.EOF {
		t.Fatalf("err = %v", err)
	}
	if len(frames) != 2 {
		t.Fatalf("frame count = %d, want 2", len(frames))
	}
	if st.Resyncs.Load() != 1 {
		t.Errorf("resync count = %d, want 1", st.Resyncs.Load())
	}
	// A resync window emits exactly one aggregated Warn. The message text is
	// owned by plugin.Framing, so count a stable structured field instead.
	if n := strings.Count(buf.String(), "preview_hex="); n != 1 {
		t.Errorf("resync log entries = %d, want 1\n%s", n, buf.String())
	}
	if !strings.Contains(buf.String(), "discarded_bytes=") || !strings.Contains(buf.String(), "reason=") {
		t.Errorf("resync log is missing required fields: %s", buf.String())
	}
}

func TestCandidateFrameTimeoutResyncs(t *testing.T) {
	srv, cli := net.Pipe()
	defer srv.Close()
	defer cli.Close()

	st := stats.New()
	var buf bytes.Buffer
	f := NewFramer(plugin.FramerConfig{
		ConnID:          "c-timeout",
		FrameTimeout:    40 * time.Millisecond,
		SetReadDeadline: srv.SetReadDeadline,
		Logger:          slog.New(slog.NewTextHandler(&buf, nil)),
		Stats:           st,
	})
	br := bufio.NewReaderSize(srv, testBufferSize)

	frame := testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "after timeout")
	go func() {
		// Write only the frame header, not the content, to trigger an intra-frame read timeout.
		_, _ = cli.Write([]byte{STX, '0', '2', '0'})
		time.Sleep(200 * time.Millisecond)
		_, _ = cli.Write(frame)
	}()

	deadline := time.Now().Add(3 * time.Second)
	done := make(chan struct{})
	var payload []byte
	var err error
	go func() {
		payload, err = f.ReadFrame(br)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Until(deadline)):
		t.Fatal("ReadFrame did not return before the timeout")
	}
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if !bytes.Equal(payload, testPayload("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "after timeout")) {
		t.Errorf("payload mismatch: %q", payload)
	}
	if st.Resyncs.Load() != 1 {
		t.Errorf("resync count = %d, want 1", st.Resyncs.Load())
	}
	if got := st.DiscardedBytes.Load(); got != 4 {
		t.Errorf("discarded bytes = %d, want 4", got)
	}
	if !strings.Contains(buf.String(), "timeout") {
		t.Errorf("log should contain the timeout reason: %s", buf.String())
	}
}

func TestMaxLengthFrame(t *testing.T) {
	const eventTime = "2026-11-05T21:49:00.123"
	const frameLength = MaxFrameLength
	prefix := 3 + len(","+eventTime+",Info,PLC1,E100,")
	desc := strings.Repeat("D", frameLength-prefix)
	payload := testPayload(eventTime, "Info", "PLC1", "E100", desc)
	if len(payload) != frameLength-3 {
		t.Fatalf("test sample Payload length = %d, want %d", len(payload), frameLength-3)
	}
	frames, err := readAllFrames(t, bytes.NewReader(testFrame(eventTime, "Info", "PLC1", "E100", desc)), plugin.FramerConfig{})
	if err != io.EOF {
		t.Fatalf("err = %v", err)
	}
	if len(frames) != 1 || len(frames[0]) != frameLength-3 {
		t.Fatalf("failed to read the %d-byte frame correctly: %d frames", frameLength, len(frames))
	}
}

func TestFrameHeaderSplitAcrossReads(t *testing.T) {
	frame := testFrame("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "split")
	// Write in segments to simulate TCP fragmentation.
	var parts [][]byte
	parts = append(parts, frame[:1])
	parts = append(parts, frame[1:3])
	parts = append(parts, frame[3:len(frame)-1])
	parts = append(parts, frame[len(frame)-1:])
	data := concatBytes(parts...)
	frames, err := readAllFrames(t, &oneByteReader{data: data}, plugin.FramerConfig{})
	if err != io.EOF {
		t.Fatalf("err = %v", err)
	}
	if len(frames) != 1 {
		t.Fatalf("frame count = %d, want 1", len(frames))
	}
}
