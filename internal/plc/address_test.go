package plc

import (
	"strings"
	"testing"

	"tcp-log-collector/internal/config"
)

func TestParseS7Address(t *testing.T) {
	cases := []struct {
		addr  string
		typ   string
		want  S7Address
		setup func(*S7Address) // extra assertions, optional
		fail  string
	}{
		{addr: "I0.0", typ: config.VarTypeBool, want: S7Address{Area: areaPE, Start: 0, Bit: 0, Width: widthBit}},
		{addr: "q0.1", typ: config.VarTypeBool, want: S7Address{Area: areaPA, Start: 0, Bit: 1, Width: widthBit}},
		{addr: "M2.7", typ: config.VarTypeBool, want: S7Address{Area: areaMK, Start: 2, Bit: 7, Width: widthBit}},
		{addr: "db1.dbx0.0", typ: config.VarTypeBool, want: S7Address{Area: areaDB, DB: 1, Start: 0, Bit: 0, Width: widthBit}},
		{addr: "DB10.DBB4", typ: config.VarTypeByte, want: S7Address{Area: areaDB, DB: 10, Start: 4, Width: widthByte}},
		{addr: "IB0", typ: config.VarTypeByte, want: S7Address{Area: areaPE, Start: 0, Width: widthByte}},
		{addr: "QB255", typ: config.VarTypeByte, want: S7Address{Area: areaPA, Start: 255, Width: widthByte}},
		{addr: "MW0", typ: config.VarTypeInt, want: S7Address{Area: areaMK, Start: 0, Width: widthWord}},
		{addr: "IW2", typ: config.VarTypeWord, want: S7Address{Area: areaPE, Start: 2, Width: widthWord}},
		{addr: "DB1.DBW100", typ: config.VarTypeWord, want: S7Address{Area: areaDB, DB: 1, Start: 100, Width: widthWord}},
		{addr: "DB1.DBD0", typ: config.VarTypeReal, want: S7Address{Area: areaDB, DB: 1, Start: 0, Width: widthDWord}},
		{addr: "MD8", typ: config.VarTypeDInt, want: S7Address{Area: areaMK, Start: 8, Width: widthDWord}},
		{addr: "QD4", typ: config.VarTypeDWord, want: S7Address{Area: areaPA, Start: 4, Width: widthDWord}},
		{addr: "ID100", typ: config.VarTypeDInt, want: S7Address{Area: areaPE, Start: 100, Width: widthDWord}},
		{addr: "  mw0 ", typ: config.VarTypeInt, want: S7Address{Area: areaMK, Start: 0, Width: widthWord}},

		// Type/width mismatches.
		{addr: "IB0", typ: config.VarTypeBool, fail: "bit"},
		{addr: "I0.0", typ: config.VarTypeInt, fail: "word"},
		{addr: "MW0", typ: config.VarTypeBool, fail: "bit"},
		{addr: "DB1.DBX0.0", typ: config.VarTypeReal, fail: "double-word"},
		{addr: "DB1.DBB0", typ: config.VarTypeInt, fail: "word"},

		// Malformed.
		{addr: "", typ: config.VarTypeBool, fail: "must not be empty"},
		{addr: "I0", typ: config.VarTypeBool, fail: "needs a bit index"},
		{addr: "DB1.DBX0", typ: config.VarTypeBool, fail: "needs a bit index"},
		{addr: "I0.8", typ: config.VarTypeBool, fail: "0..7"},
		{addr: "IB0.1", typ: config.VarTypeByte, fail: "bit index"},
		{addr: "DB1.DBD-1", typ: config.VarTypeReal, fail: "unsupported address"},
		{addr: "DB0.DBD0", typ: config.VarTypeReal, fail: "DB number"},
		{addr: "X0.0", typ: config.VarTypeBool, fail: "unsupported address"},
		{addr: "MW0.1", typ: config.VarTypeInt, fail: "bit index"},
		{addr: "IW999999", typ: config.VarTypeWord, fail: "byte offset"},
	}

	for _, tc := range cases {
		got, err := ParseS7Address(tc.addr, tc.typ)
		if tc.fail != "" {
			if err == nil {
				t.Errorf("ParseS7Address(%q, %s) should fail with %q, got %+v", tc.addr, tc.typ, tc.fail, got)
			} else if !strings.Contains(err.Error(), tc.fail) {
				t.Errorf("ParseS7Address(%q, %s) error = %q, want it to contain %q", tc.addr, tc.typ, err, tc.fail)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseS7Address(%q, %s) unexpected error: %v", tc.addr, tc.typ, err)
			continue
		}
		if *got != tc.want {
			t.Errorf("ParseS7Address(%q, %s) = %+v, want %+v", tc.addr, tc.typ, *got, tc.want)
		}
		if got.Size() != got.Width.size() {
			t.Errorf("Size mismatch for %+v", got)
		}
	}
}

func TestWidthForType(t *testing.T) {
	for _, typ := range config.S7Types() {
		if _, err := widthForType(typ); err != nil {
			t.Errorf("S7 type %s should map to a width: %v", typ, err)
		}
	}
	for _, typ := range []string{config.VarTypeString, config.VarTypeInt64, config.VarTypeDouble} {
		if _, err := widthForType(typ); err == nil {
			t.Errorf("type %s should not map to an S7 width", typ)
		}
	}
}

func TestParseValueFormatValue(t *testing.T) {
	// Bool round trip including the alternate spellings.
	cases := []struct {
		typ, raw, want string
		fail           string
	}{
		{typ: config.VarTypeBool, raw: "TRUE", want: "TRUE"},
		{typ: config.VarTypeBool, raw: "false", want: "FALSE"},
		{typ: config.VarTypeBool, raw: "1", want: "TRUE"},
		{typ: config.VarTypeBool, raw: "0", want: "FALSE"},
		{typ: config.VarTypeBool, raw: "yes", want: "TRUE"},
		{typ: config.VarTypeBool, raw: "True", want: "TRUE"},
		{typ: config.VarTypeBool, raw: "NO", want: "FALSE"},
		{typ: config.VarTypeBool, raw: "on", fail: "TRUE/FALSE"},
		{typ: config.VarTypeByte, raw: "255", want: "255"},
		{typ: config.VarTypeByte, raw: "256", fail: "invalid byte"},
		{typ: config.VarTypeInt, raw: "-32768", want: "-32768"},
		{typ: config.VarTypeInt, raw: "32768", fail: "invalid int"},
		{typ: config.VarTypeWord, raw: "65535", want: "65535"},
		{typ: config.VarTypeDInt, raw: "-2147483648", want: "-2147483648"},
		{typ: config.VarTypeDInt, raw: "2147483648", fail: "invalid dint"},
		{typ: config.VarTypeReal, raw: "1.5", want: "1.5"},
		{typ: config.VarTypeReal, raw: "abc", fail: "invalid real"},
		{typ: config.VarTypeDouble, raw: "2.25", want: "2.25"},
		{typ: config.VarTypeString, raw: " hello world ", want: "hello world"},
		{typ: config.VarTypeSByte, raw: "-128", want: "-128"},
		{typ: config.VarTypeUInt64, raw: "18446744073709551615", want: "18446744073709551615"},
		{typ: config.VarTypeInt64, raw: "-9223372036854775808", want: "-9223372036854775808"},

		// PLC-style numeric input: "16#" hex and "_" digit separators.
		{typ: config.VarTypeByte, raw: "16#FF", want: "255"},
		{typ: config.VarTypeByte, raw: "16#ff", want: "255"},
		{typ: config.VarTypeByte, raw: "16#100", fail: "out of range"},
		{typ: config.VarTypeInt, raw: "16#FFFF", want: "-1"},
		{typ: config.VarTypeInt, raw: "16#7FFF", want: "32767"},
		{typ: config.VarTypeWord, raw: "16#FF_FF", want: "65535"},
		{typ: config.VarTypeSByte, raw: "16#FF", want: "-1"},
		{typ: config.VarTypeDInt, raw: "100_100", want: "100100"},
		{typ: config.VarTypeDInt, raw: "-100_100", want: "-100100"},
		{typ: config.VarTypeInt64, raw: "16#FFFF_FFFF_FFFF_FFFF", want: "-1"},
		{typ: config.VarTypeReal, raw: "1_000.5", want: "1000.5"},
		{typ: config.VarTypeDInt, raw: "100_", fail: "digit separator"},
		{typ: config.VarTypeDInt, raw: "_100", fail: "digit separator"},
		{typ: config.VarTypeDInt, raw: "1__0", fail: "digit separator"},
		{typ: config.VarTypeByte, raw: "16#FF_", fail: "digit separator"},
		{typ: config.VarTypeDInt, raw: "-16#FF", fail: "invalid"},
		{typ: config.VarTypeDInt, raw: "0x10", fail: "invalid"},
	}
	for _, tc := range cases {
		v, err := ParseValue(tc.typ, tc.raw)
		if tc.fail != "" {
			if err == nil {
				t.Errorf("ParseValue(%s, %q) should fail (%q)", tc.typ, tc.raw, tc.fail)
			} else if !strings.Contains(err.Error(), tc.fail) {
				t.Errorf("ParseValue(%s, %q) error = %q, want it to contain %q", tc.typ, tc.raw, err, tc.fail)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseValue(%s, %q): %v", tc.typ, tc.raw, err)
			continue
		}
		got, err := FormatValue(tc.typ, v)
		if err != nil {
			t.Errorf("FormatValue(%s, %v): %v", tc.typ, v, err)
			continue
		}
		if got != tc.want {
			t.Errorf("round trip (%s, %q) = %q, want %q", tc.typ, tc.raw, got, tc.want)
		}
	}

	// FormatValue rejects wrong Go types.
	if _, err := FormatValue(config.VarTypeBool, "TRUE"); err == nil {
		t.Errorf("FormatValue should reject a string for bool")
	}
	if _, err := FormatValue(config.VarTypeReal, 1.5); err == nil {
		t.Errorf("FormatValue should reject float64 for real")
	}
}
