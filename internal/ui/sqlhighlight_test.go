package ui

import (
	"strings"
	"testing"
	"unicode/utf8"

	myui "github.com/egoist/mygo/ui"
)

func testSQLHighlightTheme() *myui.Theme {
	return &myui.Theme{
		Accent:  myui.RGB(189, 72, 27),
		Success: myui.RGB(5, 150, 105),
	}
}

// runeSpanOf returns the rune offsets of the nth occurrence of sub in text.
func runeSpanOf(text, sub string, n int) (int, int) {
	byteStart := 0
	for i := 0; i <= n; i++ {
		idx := strings.Index(text[byteStart:], sub)
		if idx < 0 {
			return -1, -1
		}
		byteStart += idx
		if i == n {
			break
		}
		byteStart += len(sub)
	}
	start := utf8.RuneCountInString(text[:byteStart])
	end := start + utf8.RuneCountInString(sub)
	return start, end
}

func rangeAt(ranges []myui.TextRange, start int) (myui.TextRange, bool) {
	for _, r := range ranges {
		if r.Start == start {
			return r, true
		}
	}
	return myui.TextRange{}, false
}

func assertHighlight(t *testing.T, ranges []myui.TextRange, text, sub string, n int, color myui.Color, weight int) {
	t.Helper()
	start, end := runeSpanOf(text, sub, n)
	if start < 0 {
		t.Fatalf("substring %q not found in %q", sub, text)
	}
	r, ok := rangeAt(ranges, start)
	if !ok {
		t.Fatalf("no highlight range at %q (runes %d..%d) in %q; ranges=%+v", sub, start, end, text, ranges)
	}
	if r.End != end || r.Weight != weight || r.Color.R != color.R || r.Color.G != color.G || r.Color.B != color.B || r.Color.A != color.A {
		t.Errorf("range for %q = [%d,%d) color=%+v weight=%d, want [%d,%d) color=%+v weight=%d",
			sub, r.Start, r.End, r.Color, r.Weight, start, end, color, weight)
	}
}

func TestSQLHighlightRangesKeywordsFieldsAndUserInput(t *testing.T) {
	th := testSQLHighlightTheme()
	cols := []TableColumn{
		{Name: "id", Type: "INTEGER"},
		{Name: "event_level", Type: "TEXT"},
		{Name: "object", Type: "TEXT"},
		{Name: "description", Type: "TEXT"},
	}
	text := `select OBJECT, "event_level" from t where description = 'SELECT event_level' and t.id >= 3`
	ranges := sqlHighlightRanges(text, cols, th)

	// Keywords are accent-colored and bold, case-insensitively.
	assertHighlight(t, ranges, text, "select", 0, th.Accent, sqlHighlightKeywordWeight)
	assertHighlight(t, ranges, text, "from", 0, th.Accent, sqlHighlightKeywordWeight)
	assertHighlight(t, ranges, text, "where", 0, th.Accent, sqlHighlightKeywordWeight)
	assertHighlight(t, ranges, text, "and", 0, th.Accent, sqlHighlightKeywordWeight)

	// Known table columns are success green, including quoted identifiers and qualified names.
	assertHighlight(t, ranges, text, "OBJECT", 0, th.Success, 0)
	assertHighlight(t, ranges, text, `"event_level"`, 0, th.Success, 0)
	assertHighlight(t, ranges, text, "description", 0, th.Success, 0)
	assertHighlight(t, ranges, text, "id", 0, th.Success, 0)

	// The qualifier before a column stays user input: only the id suffix is colored.
	start, _ := runeSpanOf(text, "t.id", 0)
	for _, r := range ranges {
		if r.Start <= start && start < r.End {
			t.Errorf("qualifier t should stay uncolored, got range %+v", r)
		}
	}

	// A keyword inside a string literal is user input and is not highlighted.
	strStart, strEnd := runeSpanOf(text, "'SELECT event_level'", 0)
	for _, r := range ranges {
		if r.Start < strEnd && r.End > strStart {
			t.Errorf("string literal should not be highlighted, got range %+v overlapping [%d,%d)", r, strStart, strEnd)
		}
	}
}

func TestSQLHighlightRangesUnicodeOffsetsAndComments(t *testing.T) {
	th := testSQLHighlightTheme()
	cols := []TableColumn{{Name: "object"}, {Name: "event time"}}
	text := "select '中文' as 标签, object, \"event time\" from t -- from object\nwhere object = 1"
	ranges := sqlHighlightRanges(text, cols, th)

	assertHighlight(t, ranges, text, "select", 0, th.Accent, sqlHighlightKeywordWeight)
	assertHighlight(t, ranges, text, "object", 0, th.Success, 0)
	assertHighlight(t, ranges, text, `"event time"`, 0, th.Success, 0)
	assertHighlight(t, ranges, text, "where", 0, th.Accent, sqlHighlightKeywordWeight)
	assertHighlight(t, ranges, text, "object", 2, th.Success, 0)

	// Comment tokens are skipped and never highlighted.
	commentStart := utf8.RuneCountInString(text[:strings.Index(text, "-- from object")])
	for _, r := range ranges {
		if r.End > commentStart && r.Start < commentStart+utf8.RuneCountInString("-- from object") {
			t.Errorf("comment should not be highlighted, got range %+v", r)
		}
	}
}

func TestSQLHighlightRangesWithoutMetadataAndEmpty(t *testing.T) {
	th := testSQLHighlightTheme()
	text := "SELECT unknown_col FROM some_table"
	ranges := sqlHighlightRanges(text, nil, th)
	assertHighlight(t, ranges, text, "SELECT", 0, th.Accent, sqlHighlightKeywordWeight)
	assertHighlight(t, ranges, text, "FROM", 0, th.Accent, sqlHighlightKeywordWeight)
	if len(ranges) != 2 {
		t.Errorf("ranges without column metadata = %+v, want only the two keywords", ranges)
	}
	if got := sqlHighlightRanges("  \n", nil, th); got != nil {
		t.Errorf("empty text should have no ranges, got %+v", got)
	}
	if got := sqlHighlightRanges("SELECT 1", nil, nil); got != nil {
		t.Errorf("nil theme should have no ranges, got %+v", got)
	}
}
