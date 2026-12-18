package ui

import (
	"strings"
	"unicode/utf8"

	myui "github.com/egoist/mygo/ui"
)

// SQL syntax highlighting for both SQL editors. mygo's TextRange styles text
// without touching the text layout's word wrapping or editing behavior: keyword
// ranges use the theme accent and a bold weight, known table columns use the
// theme success color, and everything else keeps the editor's normal text color
// as the user input color.

// sqlHighlightKeywordWeight is the weight applied to SQL keyword ranges.
const sqlHighlightKeywordWeight = 700

// sqlHighlightKeywords is the case-insensitive keyword set: the completion
// keyword list plus common clause, join, DDL and literal keywords.
var sqlHighlightKeywords = func() map[string]bool {
	set := make(map[string]bool)
	add := func(words ...string) {
		for _, word := range words {
			for _, tok := range strings.Fields(word) {
				set[strings.ToUpper(tok)] = true
			}
		}
	}
	add(sqlStatementKeywords...)
	add("GROUP", "BY", "HAVING", "AS", "ON", "JOIN", "LEFT", "RIGHT", "INNER",
		"OUTER", "FULL", "CROSS", "UNION", "ALL", "EXISTS", "CASE", "WHEN",
		"THEN", "ELSE", "END", "CAST", "COLLATE", "GLOB", "REGEXP", "TRUE",
		"FALSE", "WITH", "RECURSIVE", "VALUES", "INSERT", "INTO", "UPDATE",
		"SET", "DELETE", "CREATE", "TABLE", "VIEW", "INDEX", "DROP", "ALTER",
		"OVER", "PARTITION", "NULLS", "FIRST", "LAST")
	return set
}()

// sqlHighlightRanges computes syntax color ranges for text. Token offsets from
// sqlScanTokens are byte offsets; TextRange offsets are rune offsets.
func sqlHighlightRanges(text string, cols []TableColumn, t *myui.Theme) []myui.TextRange {
	if t == nil || strings.TrimSpace(text) == "" {
		return nil
	}
	tokens := sqlScanTokens(text)
	if len(tokens) == 0 {
		return nil
	}
	offsets := sqlByteToRuneOffsets(text)
	ranges := make([]myui.TextRange, 0, len(tokens))
	for _, tok := range tokens {
		raw := tok.Text
		color := myui.Transparent
		weight := 0
		startByte, endByte := tok.Start, tok.End

		if tok.Quoted {
			// Double-quoted identifiers may name a table column; single-quoted
			// strings are user values and keep the input color.
			if strings.HasPrefix(raw, `"`) {
				if sqlColumnByName(cols, raw) != "" {
					color = t.Success
				}
			}
		} else {
			switch {
			case sqlHighlightKeywords[strings.ToUpper(raw)]:
				color = t.Accent
				weight = sqlHighlightKeywordWeight
			default:
				if name, suffixStart := sqlHighlightColumn(cols, raw); name != "" {
					color = t.Success
					if suffixStart > 0 {
						// Color only the column suffix of a qualified name
						// such as t.object; the qualifier stays user input.
						startByte += suffixStart
					}
				}
			}
		}
		if color.A == 0 && weight == 0 {
			continue
		}
		start, end := offsets[startByte], offsets[endByte]
		if end <= start {
			continue
		}
		if n := len(ranges); n > 0 && ranges[n-1].End == start &&
			sameSQLHighlightStyle(ranges[n-1], color, weight) {
			ranges[n-1].End = end
			continue
		}
		ranges = append(ranges, myui.TextRange{Start: start, End: end, Color: color, Weight: weight})
	}
	return ranges
}

// sqlHighlightColumn reports whether raw names a known table column, returning
// the canonical column name and the byte offset of the column inside a
// qualified name (table.column), or 0 for an unqualified match.
func sqlHighlightColumn(cols []TableColumn, raw string) (name string, suffixStart int) {
	if len(cols) == 0 {
		return "", 0
	}
	if name := sqlColumnByName(cols, raw); name != "" {
		return name, 0
	}
	if i := strings.LastIndexByte(raw, '.'); i >= 0 && i+1 < len(raw) {
		if name := sqlColumnByName(cols, raw[i+1:]); name != "" {
			return name, i + 1
		}
	}
	return "", 0
}

// sqlByteToRuneOffsets maps each byte boundary of text to its rune offset.
func sqlByteToRuneOffsets(text string) []int {
	offsets := make([]int, len(text)+1)
	r := 0
	for i := 0; i < len(text); {
		offsets[i] = r
		_, w := utf8.DecodeRuneInString(text[i:])
		if w <= 0 {
			w = 1
		}
		r++
		i += w
	}
	offsets[len(text)] = r
	return offsets
}

// sameSQLHighlightStyle reports whether a range already carries the style.
func sameSQLHighlightStyle(r myui.TextRange, color myui.Color, weight int) bool {
	return r.Weight == weight && r.Color.R == color.R && r.Color.G == color.G &&
		r.Color.B == color.B && r.Color.A == color.A
}
