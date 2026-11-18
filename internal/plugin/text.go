package plugin

import (
	"strings"
	"unicode/utf8"
)

// EncodeText converts raw bytes to text (all protocols share the same rule):
// when the whole input is valid UTF-8 without control characters that require
// escaping, it is returned as is; otherwise it is processed rune by rune,
// keeping valid UTF-8 characters and converting invalid bytes and control
// characters to \xNN (uppercase).
func EncodeText(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if isPlainText(b) {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b) + 8)
	for i := 0; i < len(b); {
		c := b[i]
		if c < utf8.RuneSelf {
			if needsEscape(c) {
				writeEscapedByte(&sb, c)
			} else {
				sb.WriteByte(c)
			}
			i++
			continue
		}
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size <= 1 {
			// Invalid UTF-8 byte, escape it byte by byte.
			writeEscapedByte(&sb, c)
			i++
			continue
		}
		sb.Write(b[i : i+size])
		i += size
	}
	return sb.String()
}

// isPlainText reports whether the input can be converted as is: valid UTF-8
// with no control characters.
func isPlainText(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, c := range b {
		if needsEscape(c) {
			return false
		}
	}
	return true
}

// needsEscape reports whether 0x00-0x1F (except \t \n \r) and 0x7F need
// escaping.
func needsEscape(c byte) bool {
	if c == '\t' || c == '\n' || c == '\r' {
		return false
	}
	return c < 0x20 || c == 0x7f
}

func writeEscapedByte(sb *strings.Builder, c byte) {
	const hexDigits = "0123456789ABCDEF"
	sb.WriteByte('\\')
	sb.WriteByte('x')
	sb.WriteByte(hexDigits[c>>4])
	sb.WriteByte(hexDigits[c&0x0f])
}

// HexUpper returns an uppercase hexadecimal string with no separators.
func HexUpper(b []byte) string {
	const hexDigits = "0123456789ABCDEF"
	out := make([]byte, len(b)*2)
	for i, c := range b {
		out[i*2] = hexDigits[c>>4]
		out[i*2+1] = hexDigits[c&0x0f]
	}
	return string(out)
}
