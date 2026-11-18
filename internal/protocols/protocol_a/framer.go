package protocol_a

import (
	"bufio"
	"fmt"

	"tcp-log-collector/internal/plugin"
)

// Framer reads Protocol A frames from a byte stream.
//
// Implementation notes (spec 5.3): validate with Peek only and Discard after
// validation passes; any candidate-frame error discards only that single STX
// byte, after which the stream is scanned byte by byte for the next STX.
// Protocol errors never close the connection; only I/O errors / EOF are
// returned to the caller. The bufio.Reader buffer is created by the Receiver
// (at least 4096, larger than the maximum frame size).
type Framer struct {
	framing *plugin.Framing
}

// Framer implements the optional FrameFlusher capability: the Receiver settles
// the unfinished resync window when the connection ends.
var _ plugin.FrameFlusher = (*Framer)(nil)

// NewFramer creates a frame reader. Defaults for the intra-frame timeout and
// rate limiting are applied centrally by plugin.NewFraming.
func NewFramer(cfg plugin.FramerConfig) *Framer {
	return &Framer{framing: plugin.NewFraming(cfg, DefaultFrameTimeout)}
}

// Flush settles the last unfinished resync window when the connection ends.
func (f *Framer) Flush() { f.framing.Flush() }

// ReadFrame reads one complete frame and returns the Payload (without the 3
// Length characters, without STX/ETX, and starting with the ',' separator
// between Length and Event Time).
// Protocol errors are absorbed internally by resynchronization and are not returned.
func (f *Framer) ReadFrame(r *bufio.Reader) ([]byte, error) {
	f.framing.ClearDeadline()
	for {
		b, err := r.Peek(1)
		if err != nil && len(b) == 0 {
			return nil, err
		}
		if b[0] != STX {
			if err := f.framing.Drop(r, 1); err != nil {
				return nil, err
			}
			continue
		}

		payload, ok, fatal := f.tryFrame(r)
		if fatal != nil {
			return nil, fatal
		}
		if ok {
			f.framing.FinishResync()
			return payload, nil
		}

		// Candidate frame failed: treat this STX as a pseudo STX, discard 1 byte,
		// and continue resynchronizing.
		if err := f.framing.Drop(r, 1); err != nil {
			return nil, err
		}
	}
}

// tryFrame attempts to read a candidate frame at the current position (the
// next byte is known to be STX).
// ok=false means the candidate frame failed but the connection is still usable
// and the caller should discard that STX.
// fatal != nil means an I/O error (EOF, closed connection, etc.) and receiving
// should stop.
func (f *Framer) tryFrame(r *bufio.Reader) (payload []byte, ok bool, fatal error) {
	defer f.framing.ClearDeadline()

	head, err := f.framing.PeekTimed(r, 4)
	if err != nil {
		if plugin.IsTimeout(err) {
			if f.framing.FatalTimeout() {
				// The intra-frame deadline was clamped by the idle timeout: propagate
				// it as an I/O error so the Receiver treats it as a read idle timeout
				// and it is not counted as a resync.
				return nil, false, err
			}
			f.framing.Fail("frame header read timeout")
			return nil, false, nil
		}
		return nil, false, err
	}
	if !isASCIIDigits(head[1:4]) {
		f.framing.Fail("length is not 3 ASCII digits")
		return nil, false, nil
	}
	length := int(head[1]-'0')*100 + int(head[2]-'0')*10 + int(head[3]-'0')
	if length < MinFrameLength || length > MaxFrameLength {
		f.framing.Fail(fmt.Sprintf("length out of range (%d)", length))
		return nil, false, nil
	}

	total := length + 2 // STX + Length + Payload + ETX (Payload already includes the separator and excludes Length)
	frame, err := f.framing.PeekTimed(r, total)
	if err != nil {
		if plugin.IsTimeout(err) {
			if f.framing.FatalTimeout() {
				return nil, false, err
			}
			f.framing.Fail(fmt.Sprintf("candidate frame read timeout (need %d bytes, buffered %d)", total, len(frame)))
			return nil, false, nil
		}
		return nil, false, err
	}
	if frame[total-1] != ETX {
		f.framing.Fail(fmt.Sprintf("ETX mismatch (0x%02X)", frame[total-1]))
		return nil, false, nil
	}

	// Length includes its own 3 bytes; Payload is the Length-3 bytes following
	// the Length field, starting with the ',' separator between Length and
	// Event Time.
	payload = make([]byte, length-3)
	copy(payload, frame[4:total-1])
	if _, err := r.Discard(total); err != nil {
		return nil, false, err
	}
	return payload, true, nil
}

func isASCIIDigits(b []byte) bool {
	for _, c := range b {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
