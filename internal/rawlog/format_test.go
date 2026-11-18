package rawlog

import (
	"strings"
	"testing"
	"time"
)

func TestASCIINonPrintableReplaced(t *testing.T) {
	in := []byte{0x41, 0x00, 0x0A, 0x1F, 0x7F, 0x20, 0x7E}
	if got, want := ASCII(in), "A.... ~"; got != want {
		t.Fatalf("ASCII = %q, want %q", got, want)
	}
	if got := ASCII(nil); got != "" {
		t.Fatalf("ASCII(nil) = %q, want empty", got)
	}
}

func TestHexUpperSpaced(t *testing.T) {
	if got, want := Hex([]byte{0x00, 0x1A, 0xFF}), "00 1A FF"; got != want {
		t.Fatalf("Hex = %q, want %q", got, want)
	}
	if got := Hex(nil); got != "" {
		t.Fatalf("Hex(nil) = %q, want empty", got)
	}
}

func TestFormatTimeLocalMilliseconds(t *testing.T) {
	at := time.Date(2026, 11, 8, 12, 0, 0, 123*int(time.Millisecond), time.Local)
	if got, want := FormatTime(at), "2026-11-08T12:00:00.123"; got != want {
		t.Fatalf("FormatTime = %q, want %q", got, want)
	}
}

func TestEntryHeaderAndLine(t *testing.T) {
	at := time.Date(2026, 11, 8, 12, 0, 0, 0, time.Local)
	e := Entry{Seq: 3, Time: at, Source: "c1@1.2.3.4:5", Data: []byte("hi")}

	wantHeader := "2026-11-08T12:00:00.000 c1@1.2.3.4:5 DAT ---> <2> hi"
	if got := e.Header(); got != wantHeader {
		t.Fatalf("Header = %q, want %q", got, wantHeader)
	}
	if got, want := e.HexLine(), "[68 69]"; got != want {
		t.Fatalf("HexLine = %q, want %q", got, want)
	}
	wantLine := wantHeader + "\n[68 69]\n"
	if got := e.Line(); got != wantLine {
		t.Fatalf("Line = %q, want %q", got, wantLine)
	}
	if lines := strings.Split(strings.TrimSuffix(e.Line(), "\n"), "\n"); len(lines) != 2 {
		t.Fatalf("Line should be two lines, got %d lines: %q", len(lines), e.Line())
	}
}

func TestHeaderLengthCountsRawBytes(t *testing.T) {
	e := Entry{Time: time.Now(), Source: "s", Data: []byte{0xAA, 0xBB, 0xCC}}
	if !strings.Contains(e.Header(), "<3>") {
		t.Fatalf("Header does not contain the byte count 3: %q", e.Header())
	}
}

func TestConnectionText(t *testing.T) {
	if got, want := ConnectionText("c1@1.2.3.4:5", true), "MSG TCP connection to c1@1.2.3.4:5 opened!"; got != want {
		t.Fatalf("opened = %q, want %q", got, want)
	}
	if got, want := ConnectionText("c1@1.2.3.4:5", false), "MSG TCP connection to c1@1.2.3.4:5 closed!"; got != want {
		t.Fatalf("closed = %q, want %q", got, want)
	}
}

func TestMessageHeaderAndLine(t *testing.T) {
	at := time.Date(2026, 11, 8, 12, 0, 0, 7*int(time.Millisecond), time.Local)
	source := "c1@1.2.3.4:5"
	e := Entry{Time: at, Source: source, Kind: KindMessage, Text: ConnectionText(source, true)}

	want := "2026-11-08T12:00:00.007 " + source + " " +
		"MSG TCP connection to " + source + " opened!"
	if got := e.Header(); got != want {
		t.Fatalf("Header = %q, want %q", got, want)
	}
	if got := e.HexLine(); got != "" {
		t.Fatalf("MSG must not have a HEX line: %q", got)
	}
	if got := e.Line(); got != want+"\n" {
		t.Fatalf("MSG line should be a single line: %q", got)
	}
}
