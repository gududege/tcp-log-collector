// Package plc implements the PLC variable read/write backends of the
// Variables page: S7 (via gos7) and OPC UA (via gopcua), plus a manager that
// tracks live connections, per-variable pollers and the latest values.
package plc

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"tcp-log-collector/internal/config"
)

// States of a managed PLC connection (reported to the UI).
const (
	StateStopped    = "stopped"
	StateConnecting = "connecting"
	StateConnected  = "connected"
	StateError      = "error"
)

// Node classes of an OPC UA browse result.
const (
	NodeClassObject   = "object"
	NodeClassVariable = "variable"
	NodeClassOther    = "other"
)

// VarValue is the latest value of one variable (or the error of the last
// read/write). A zero At means it has never been read.
type VarValue struct {
	Value any
	Err   string
	At    time.Time
}

// Status is the runtime snapshot of one connection the UI polls. Paused
// lists the variables whose auto poll is paused by the read-button toggle.
type Status struct {
	ID     string
	State  string
	Err    string
	Vars   map[string]VarValue
	Paused map[string]bool
}

// BrowseNode is one node of the OPC UA browse tree.
type BrowseNode struct {
	NodeID      string
	DisplayName string
	NodeClass   string
	// DataType is the UI data type name for Variable nodes (empty otherwise).
	DataType string
	// Selectable marks nodes that can be used as a variable address
	// (Variable nodes with a supported basic data type).
	Selectable bool
}

// Connection is the protocol-level client interface S7 and OPC UA implement.
// Read/Write may run concurrently (S7 serializes on its own mutex, OPC UA on
// gopcua's per-request multiplexing); Close may overlap an in-flight call,
// which then fails with a transport error. Close is called once per object.
type Connection interface {
	Read(def config.VarDef) (any, error)
	Write(def config.VarDef, raw string) error
	Close() error
}

// ParseValue parses the raw text typed in the UI into the typed value of the
// data type. Bool accepts TRUE/FALSE/YES/NO (any case) and 1/0. Numbers take
// decimal input by default, "16#" prefixed hex (16#FF_FF), with "_" allowed
// between digits (100_100); hex wraps into the signed range of the width
// (16#FFFF reads as -1 for int).
func ParseValue(typ, raw string) (any, error) {
	raw = strings.TrimSpace(raw)
	switch typ {
	case config.VarTypeBool:
		switch strings.ToLower(raw) {
		case "true", "yes", "1":
			return true, nil
		case "false", "no", "0":
			return false, nil
		}
		return nil, fmt.Errorf("invalid bool %q: use TRUE/FALSE, YES/NO or 1/0", raw)
	case config.VarTypeByte, config.VarTypeUSInt:
		return parseNumber(raw, 8, false, typ)
	case config.VarTypeWord, config.VarTypeUInt, config.VarTypeUInt16:
		return parseNumber(raw, 16, false, typ)
	case config.VarTypeDWord, config.VarTypeUDInt, config.VarTypeUInt32:
		return parseNumber(raw, 32, false, typ)
	case config.VarTypeUInt64:
		return parseNumber(raw, 64, false, typ)
	case config.VarTypeSByte:
		return parseNumber(raw, 8, true, typ)
	case config.VarTypeInt, config.VarTypeInt16:
		return parseNumber(raw, 16, true, typ)
	case config.VarTypeDInt, config.VarTypeInt32:
		return parseNumber(raw, 32, true, typ)
	case config.VarTypeInt64:
		return parseNumber(raw, 64, true, typ)
	case config.VarTypeReal:
		digits, _, neg, ok := numericInput(raw, false, true)
		if !ok {
			return nil, fmt.Errorf("invalid %s value %q", typ, raw)
		}
		f, err := strconv.ParseFloat(signPrefix(digits, neg), 32)
		if err != nil {
			return nil, fmt.Errorf("invalid %s value %q", typ, raw)
		}
		return float32(f), nil
	case config.VarTypeDouble:
		digits, _, neg, ok := numericInput(raw, false, true)
		if !ok {
			return nil, fmt.Errorf("invalid %s value %q", typ, raw)
		}
		f, err := strconv.ParseFloat(signPrefix(digits, neg), 64)
		if err != nil {
			return nil, fmt.Errorf("invalid %s value %q", typ, raw)
		}
		return f, nil
	case config.VarTypeString:
		return raw, nil
	}
	return nil, fmt.Errorf("unsupported data type %q", typ)
}

// ValidValueInput reports whether raw is a valid write input for typ (the
// rules ParseValue applies); an empty input is left to the caller to reject.
func ValidValueInput(typ, raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	_, err := ParseValue(typ, raw)
	return err
}

// parseNumber parses an integer literal of the given bit width: decimal by
// default, "16#" prefixed hex, "_" between digits. Signed types accept a
// leading "-" in decimal and wrap out-of-range hex into the negative range.
func parseNumber(raw string, bits int, signed bool, typ string) (any, error) {
	digits, base, neg, ok := numericInput(raw, true, false)
	if !ok {
		return nil, fmt.Errorf("invalid %s value %q: use decimal or 16#hex, \"_\" as digit separator", typ, raw)
	}
	if base == 16 {
		if neg {
			return nil, fmt.Errorf("invalid %s value %q: hex has no sign", typ, raw)
		}
		return hexValue(typ, digits, bits, signed)
	}
	if signed {
		return parseInt(signPrefix(digits, neg), intValueMin(bits), intValueMax(bits), typ)
	}
	if neg {
		return nil, fmt.Errorf("invalid %s value %q (unsigned, 0..%d)", typ, raw, uint64(1)<<uint(bits)-1)
	}
	return parseUint(digits, bits, typ)
}

// hexValue interprets a hex literal at the width of the type: values above
// the signed maximum wrap into the negative range (16#FFFF = -1 for int),
// as PLC input panels do.
func hexValue(typ, digits string, bits int, signed bool) (any, error) {
	u, err := strconv.ParseUint(digits, 16, 64)
	if err != nil || bits < 64 && u > uint64(1)<<uint(bits)-1 {
		return nil, fmt.Errorf("invalid %s value %q: out of range for %d bits", typ, digits, bits)
	}
	if !signed {
		switch bits {
		case 8:
			return uint8(u), nil
		case 16:
			return uint16(u), nil
		case 32:
			return uint32(u), nil
		}
		return u, nil
	}
	// Signed: reinterpret the bit pattern of the width.
	switch bits {
	case 8:
		return int8(uint8(u)), nil
	case 16:
		return int16(uint16(u)), nil
	case 32:
		return int32(uint32(u)), nil
	}
	return int64(u), nil
}

// intValueMin/intValueMax return the range of a signed integer width.
func intValueMin(bits int) int64 {
	if bits >= 64 {
		return -1 << 63
	}
	return -1 << (bits - 1)
}

func intValueMax(bits int) int64 {
	if bits >= 64 {
		return 1<<63 - 1
	}
	return 1<<(bits-1) - 1
}

func signPrefix(digits string, neg bool) string {
	if neg {
		return "-" + digits
	}
	return digits
}

// numericInput validates PLC-style numeric input and returns the cleaned
// literal for strconv: "16#" switches to hex (hexOK), "_" separates digits
// and must sit between two digits, a leading "-" signs decimal input, "."
// is allowed when dotOK. base is 16 for hex input, 10 otherwise.
func numericInput(raw string, hexOK, dotOK bool) (digits string, base int, neg bool, ok bool) {
	base = 10
	s := raw
	if hexOK && strings.HasPrefix(strings.ToLower(s), "16#") {
		s = s[3:]
		base = 16
	}
	if base == 10 && strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	if s == "" {
		return "", base, neg, false
	}
	var b strings.Builder
	seenDot := false
	prevDigit := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case numDigit(c, base == 16):
			b.WriteByte(c)
			prevDigit = true
		case c == '_':
			if !prevDigit || i+1 >= len(s) || !numDigit(s[i+1], base == 16) {
				return "", base, neg, false
			}
			// Drop the separator; prevDigit stays true so runs like "1__2"
			// fail on the digit check.
		case c == '.' && dotOK && base == 10 && !seenDot:
			b.WriteByte(c)
			seenDot = true
			prevDigit = false
		default:
			return "", base, neg, false
		}
	}
	return b.String(), base, neg, true
}

// numDigit reports whether c is a decimal (or hex) digit.
func numDigit(c byte, hex bool) bool {
	switch {
	case c >= '0' && c <= '9':
		return true
	case hex && (c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'):
		return true
	}
	return false
}

func parseUint(raw string, bits int, typ string) (any, error) {
	n, err := strconv.ParseUint(raw, 10, bits)
	if err != nil {
		return nil, fmt.Errorf("invalid %s value %q (unsigned, 0..%d)", typ, raw, uint64(1)<<uint(bits)-1)
	}
	switch bits {
	case 8:
		return uint8(n), nil
	case 16:
		return uint16(n), nil
	case 32:
		return uint32(n), nil
	}
	return n, nil
}

func parseInt(raw string, min, max int64, typ string) (any, error) {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < min || n > max {
		return nil, fmt.Errorf("invalid %s value %q (%d..%d)", typ, raw, min, max)
	}
	switch {
	case min == -128 && max == 127:
		return int8(n), nil
	case min == -32768 && max == 32767:
		return int16(n), nil
	case min == -2147483648 && max == 2147483647:
		return int32(n), nil
	}
	return n, nil
}

// FormatValue renders a read value for the UI: bool as TRUE/FALSE, numbers in
// decimal, strings as-is. A value of an unexpected Go type is an error.
func FormatValue(typ string, v any) (string, error) {
	switch typ {
	case config.VarTypeBool:
		b, ok := v.(bool)
		if !ok {
			return "", fmt.Errorf("type mismatch: want bool, got %T", v)
		}
		if b {
			return "TRUE", nil
		}
		return "FALSE", nil
	case config.VarTypeReal:
		f, ok := v.(float32)
		if !ok {
			return "", fmt.Errorf("type mismatch: want float32, got %T", v)
		}
		return strconv.FormatFloat(float64(f), 'g', -1, 32), nil
	case config.VarTypeDouble:
		f, ok := v.(float64)
		if !ok {
			return "", fmt.Errorf("type mismatch: want float64, got %T", v)
		}
		return strconv.FormatFloat(f, 'g', -1, 64), nil
	case config.VarTypeString:
		s, ok := v.(string)
		if !ok {
			return "", fmt.Errorf("type mismatch: want string, got %T", v)
		}
		return s, nil
	}
	// Integer families: accept the concrete width Go types.
	switch n := v.(type) {
	case uint8:
		return strconv.FormatUint(uint64(n), 10), nil
	case uint16:
		return strconv.FormatUint(uint64(n), 10), nil
	case uint32:
		return strconv.FormatUint(uint64(n), 10), nil
	case uint64:
		return strconv.FormatUint(n, 10), nil
	case int8:
		return strconv.FormatInt(int64(n), 10), nil
	case int16:
		return strconv.FormatInt(int64(n), 10), nil
	case int32:
		return strconv.FormatInt(int64(n), 10), nil
	case int64:
		return strconv.FormatInt(n, 10), nil
	}
	return "", fmt.Errorf("type mismatch: unsupported value type %T", v)
}
