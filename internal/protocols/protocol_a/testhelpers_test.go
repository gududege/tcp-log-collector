package protocol_a

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"testing"

	"tcp-log-collector/internal/plugin"
)

// testBufferSize is the bufio.Reader buffer size used in tests, matching the
// production receive loop's tcp.readerBufferSize (larger than the max frame size).
const testBufferSize = 4096

// testPayload builds a valid Payload (without Length, without STX/ETX,
// starting with the ',' separator between Length and Event Time).
func testPayload(eventTime, level, object, event, desc string) []byte {
	body := "," + eventTime + "," + level + "," + object + "," + event + "," + desc
	if 3+len(body) > MaxFrameLength {
		panic("test payload too large")
	}
	return []byte(body)
}

// testFrame builds a complete frame: STX + 3-digit Length + Payload + ETX.
func testFrame(eventTime, level, object, event, desc string) []byte {
	payload := testPayload(eventTime, level, object, event, desc)
	total := 3 + len(payload)
	out := make([]byte, 0, total+2)
	out = append(out, STX)
	out = append(out, fmt.Sprintf("%03d", total)...)
	out = append(out, payload...)
	out = append(out, ETX)
	return out
}

// rawFrame builds a frame from raw payload bytes (used for cases such as an invalid Length).
func rawFrame(payload ...[]byte) []byte {
	out := []byte{STX}
	for _, p := range payload {
		out = append(out, p...)
	}
	out = append(out, ETX)
	return out
}

// oneByteReader returns only 1 byte per Read, simulating packet fragmentation.
type oneByteReader struct {
	data []byte
}

func (r *oneByteReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	p[0] = r.data[0]
	r.data = r.data[1:]
	return 1, nil
}

// readAllFrames reads until an error occurs and returns the frames read plus the terminating error.
func readAllFrames(t *testing.T, r io.Reader, opts plugin.FramerConfig) ([][]byte, error) {
	t.Helper()
	f := NewFramer(opts)
	br := bufio.NewReaderSize(r, testBufferSize)
	var frames [][]byte
	for i := 0; i < 1000; i++ {
		payload, err := f.ReadFrame(br)
		if err != nil {
			return frames, err
		}
		frames = append(frames, payload)
	}
	t.Fatalf("frame count exceeded the limit; possible infinite loop")
	return nil, nil
}

// garbage builds a prefix of "garbage bytes" for tests.
func garbage(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = 0x41 + byte(i%26)
	}
	return b
}

func concatBytes(parts ...[]byte) []byte {
	return bytes.Join(parts, nil)
}
