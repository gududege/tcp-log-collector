// Package rawlog collects the raw message bytes and connection events read from
// TCP connections, presents them to the UI in a fixed format, and optionally
// writes them to text log files rotated by cron / size.
//
// The package does not depend on any protocol implementation: one data record is
// the byte block returned by a single socket Read (which may contain partial
// frames, coalesced frames, or garbage bytes), and the page uses it to judge
// whether the peer is sending valid logs.
package rawlog

import (
	"strconv"
	"strings"
	"time"
)

// TimeLayout is the receive time layout (local time zone, decimal point before milliseconds).
const TimeLayout = "2006-01-02T15:04:05.000"

const hexDigits = "0123456789ABCDEF"

// FormatTime returns the local time as yyyy-MM-ddThh:mm:ss.fff.
// The UI and the log files share it so the two timestamps of a record match exactly.
func FormatTime(t time.Time) string {
	return t.Local().Format(TimeLayout)
}

// ConnectionText returns the body of a connection event (without the receive time and source prefix).
func ConnectionText(source string, opened bool) string {
	state := "closed!"
	if opened {
		state = "opened!"
	}
	return "MSG TCP connection to " + source + " " + state
}

// ASCII renders raw bytes as single-line text: 0x20-0x7E are kept as is,
// everything else (including CR / LF / TAB / NUL) is replaced with '.', so a
// record always occupies exactly one line.
func ASCII(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(data))
	for _, c := range data {
		if c >= 0x20 && c <= 0x7E {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('.')
	}
	return b.String()
}

// Hex renders raw bytes as uppercase hexadecimal separated by single spaces.
func Hex(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(data)*3 - 1)
	for i, c := range data {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteByte(hexDigits[c>>4])
		b.WriteByte(hexDigits[c&0x0F])
	}
	return b.String()
}

// Header returns the first line in fixed format:
//   - DAT: {Receive Time} {Source} DAT ---> <{Byte Length}> {TCP ASCII Log}
//   - MSG: {Receive Time} {Source} {connection event body}
func (e Entry) Header() string {
	var b strings.Builder
	b.Grow(len(e.Source) + len(e.Data) + len(e.Text) + 48)
	b.WriteString(FormatTime(e.Time))
	b.WriteByte(' ')
	b.WriteString(e.Source)
	b.WriteByte(' ')
	if e.Kind == KindMessage {
		b.WriteString(e.Text)
		return b.String()
	}
	b.WriteString("DAT ---> <")
	b.WriteString(strconv.Itoa(len(e.Data)))
	b.WriteString("> ")
	b.WriteString(ASCII(e.Data))
	return b.String()
}

// HexLine returns the HEX line shown in the DAT record's collapsed area (wrapped
// in brackets); MSG returns an empty string.
func (e Entry) HexLine() string {
	if e.Kind == KindMessage {
		return ""
	}
	return "[" + Hex(e.Data) + "]"
}

// Line returns the complete text written to the log file (including the trailing newline):
// DAT is two lines (header + [HEX]); MSG is a single line.
func (e Entry) Line() string {
	if e.Kind == KindMessage {
		return e.Header() + "\n"
	}
	return e.Header() + "\n" + e.HexLine() + "\n"
}
