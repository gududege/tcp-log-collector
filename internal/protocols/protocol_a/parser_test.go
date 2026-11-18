package protocol_a

import (
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func TestParseNormal(t *testing.T) {
	payload := testPayload("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "Motor started")
	rec, err := Parse(payload)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if rec.EventTime != "2026-11-05T21:49:00.123" {
		t.Errorf("EventTime = %q", rec.EventTime)
	}
	if rec.EventLevel != "Info" || rec.Object != "PLC1" || rec.Event != "E100" {
		t.Errorf("field parsing error: %+v", rec)
	}
	if rec.Description != "Motor started" {
		t.Errorf("Description = %q", rec.Description)
	}
	wantHex := strings.ToUpper(hex.EncodeToString(payload))
	if rec.HexPayload != wantHex {
		t.Errorf("HEX = %q, want %q", rec.HexPayload, wantHex)
	}
}

func TestParseSpecExample(t *testing.T) {
	// separator , (1) + 23 (Event Time) + 5 (,Info) + 5 (,PLC1) + 5 (,E100) + 14 (,Motor started) = 53
	payload := []byte(",2026-11-05T21:49:00.123,Info,PLC1,E100,Motor started")
	if len(payload) != 53 {
		t.Fatalf("example Payload length should be 53, got %d", len(payload))
	}
	rec, err := Parse(payload)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if rec.EventLevel != "Info" || rec.Object != "PLC1" || rec.Event != "E100" {
		t.Errorf("parse result mismatch: %+v", rec)
	}
}

func TestParseEmptyDescription(t *testing.T) {
	payload := testPayload("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", "")
	rec, err := Parse(payload)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if rec.Description != "" {
		t.Errorf("Description = %q, want empty", rec.Description)
	}
}

func TestParseDescriptionWithCommasAndUTF8(t *testing.T) {
	desc := "a,b,c=1 中文描述 ✅"
	payload := testPayload("2026-11-05T21:49:00.123", "Warn", "PLC1", "E100", desc)
	rec, err := Parse(payload)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if rec.Description != desc {
		t.Errorf("Description = %q, want %q", rec.Description, desc)
	}
}

func TestParseDescriptionWithControlAndInvalidBytes(t *testing.T) {
	desc := []byte{'a', 0x00, 0x02, 0x03, 0x7f, 0xff, 'b', '\t', '\n', '\\'}
	payload := append(testPayload("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", ""), desc...)

	rec, err := Parse(payload)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := `a\x00\x02\x03\x7F\xFFb` + "\t\n" + `\`
	if rec.Description != want {
		t.Errorf("Description = %q, want %q", rec.Description, want)
	}
}

func TestParseValidUTF8KeptAsIs(t *testing.T) {
	// Valid UTF-8 special characters (including 2/3/4-byte sequences) are kept as is.
	desc := "中文 ñ é ✅"
	payload := testPayload("2026-11-05T21:49:00.123", "Info", "PLC1", "E100", desc)
	rec, err := Parse(payload)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if rec.Description != desc {
		t.Errorf("Description = %q, want %q", rec.Description, desc)
	}
}

func TestParseEmptyBusinessFields(t *testing.T) {
	cases := []struct {
		name     string
		payload  []byte
		wantHint string
	}{
		{"EventTime", testPayload("", "Info", "PLC1", "E100", "d"), "Event Time"},
		{"EventLevel", testPayload("2026-11-05T21:49:00.123", "", "PLC1", "E100", "d"), "Event Level"},
		{"Object", testPayload("2026-11-05T21:49:00.123", "Info", "", "E100", "d"), "Object"},
		{"Event", testPayload("2026-11-05T21:49:00.123", "Info", "PLC1", "", "d"), "Event"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse(c.payload)
			if !errors.Is(err, ErrEmptyField) {
				t.Fatalf("err = %v, want ErrEmptyField", err)
			}
			if !strings.Contains(err.Error(), c.wantHint) {
				t.Errorf("err = %v, does not contain field name %q", err, c.wantHint)
			}
		})
	}
}

func TestParseNotEnoughCommas(t *testing.T) {
	// The separator comma exists, but there are fewer than 4 field commas.
	for _, payload := range [][]byte{[]byte(","), []byte(",a,b,c"), []byte(",a,b,c,d")} {
		if _, err := Parse(payload); !errors.Is(err, ErrNotEnoughCommas) {
			t.Errorf("Parse(%q) err = %v, want ErrNotEnoughCommas", payload, err)
		}
	}
}

func TestParseMissingSeparator(t *testing.T) {
	// Missing the separator comma between Length and Event Time (including legacy-format frames).
	for _, payload := range [][]byte{
		nil,
		[]byte("abc"),
		[]byte("2026-11-05T21:49:00.123,Info,PLC1,E100,d"),
	} {
		if _, err := Parse(payload); !errors.Is(err, ErrMalformedLayout) {
			t.Errorf("Parse(%q) err = %v, want ErrMalformedLayout", payload, err)
		}
	}
}

func TestHexUpper(t *testing.T) {
	got := HexUpper([]byte{0x00, 0x1f, 0xab, 0xff})
	if got != "001FABFF" {
		t.Errorf("HexUpper = %q", got)
	}
}

func TestEncodeText(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want string
	}{
		{"ascii", []byte("hello"), "hello"},
		{"utf8", []byte("中文"), "中文"},
		{"tab kept", []byte("a\tb"), "a\tb"},
		{"nul", []byte{'a', 0x00, 'b'}, `a\x00b`},
		{"del", []byte{0x7f}, `\x7F`},
		{"invalid", []byte{0xff, 'a'}, `\xFFa`},
		{"backslash kept", []byte(`a\b`), `a\b`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := EncodeText(c.in); got != c.want {
				t.Errorf("EncodeText(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}
