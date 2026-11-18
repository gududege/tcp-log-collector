package ui

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestExportCSV(t *testing.T) {
	cols := []QueryColumn{{Name: "id"}, {Name: "object"}, {Name: "description"}}
	rows := [][]string{
		{"1", "PLC,1", "he said \"hi\""},
		{"2", "PLC2", "line1\nline2"},
	}
	data := encodeSQLCSV(cols, rows)
	if !bytes.HasPrefix(data, []byte("\xEF\xBB\xBF")) {
		t.Fatalf("CSV is missing the UTF-8 BOM")
	}
	reader := csv.NewReader(strings.NewReader(string(data[3:])))
	records, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	want := [][]string{
		{"id", "object", "description"},
		{"1", "PLC,1", `he said "hi"`},
		{"2", "PLC2", "line1\nline2"},
	}
	if len(records) != len(want) {
		t.Fatalf("CSV row count = %d, want %d", len(records), len(want))
	}
	for i := range want {
		if strings.Join(records[i], "|") != strings.Join(want[i], "|") {
			t.Errorf("row %d = %q, want %q", i, records[i], want[i])
		}
	}
}

func TestExportJSON(t *testing.T) {
	cols := []QueryColumn{{Name: "id"}, {Name: "object"}, {Name: "object"}, {Name: ""}}
	rows := [][]string{{"1", "PLC1", "PLC2", "x"}}
	data := encodeSQLJSON(cols, rows)

	var out []map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, data)
	}
	if len(out) != 1 {
		t.Fatalf("JSON row count = %d", len(out))
	}
	for _, key := range []string{"id", "object", "object_2", "column_4"} {
		if _, ok := out[0][key]; !ok {
			t.Errorf("missing key %q: %v", key, out[0])
		}
	}
	if out[0]["object_2"] != "PLC2" {
		t.Errorf("object_2 = %v", out[0]["object_2"])
	}

	if got := string(encodeSQLJSON(cols, nil)); got != "[]\n" {
		t.Errorf("empty result JSON = %q", got)
	}
}

func TestExportMarkdown(t *testing.T) {
	cols := []QueryColumn{{Name: "object"}, {Name: "desc"}}
	rows := [][]string{{"PLC|1", "a\nb"}}
	got := encodeSQLMarkdown(cols, rows)
	if !strings.Contains(got, `PLC\|1`) {
		t.Errorf("pipe was not escaped: %q", got)
	}
	if !strings.Contains(got, "a<br>b") {
		t.Errorf("newline was not converted to <br>: %q", got)
	}
	if !strings.HasPrefix(got, "| object | desc |") || !strings.Contains(got, "| --- | --- |") {
		t.Errorf("unexpected header/separator row: %q", got)
	}
}

// Backslashes must be escaped before pipes; otherwise `a\|` becomes a literal backslash plus a column separator.
func TestExportMarkdownBackslash(t *testing.T) {
	if got, want := markdownCell(`a\|b`), `a\\\|b`; got != want {
		t.Errorf("markdownCell = %q, want %q", got, want)
	}
	if got, want := markdownCell(`path\`), `path\\`; got != want {
		t.Errorf("markdownCell = %q, want %q", got, want)
	}
}

// isXLSXNumber only accepts valid decimal numbers: Go-specific forms like 1_000
// and 0x1p-2, and 1e999 which overflows a double, must be written as text, otherwise Excel considers the file corrupt.
func TestIsXLSXNumber(t *testing.T) {
	numeric := []string{"42", "1.5", "-3", "0", "0.5", "1.5e3", "-2E-7", ".5"}
	for _, s := range numeric {
		if !isXLSXNumber(s) {
			t.Errorf("isXLSXNumber(%q) = false, want true", s)
		}
	}
	textual := []string{"", " 42", "1_000", "0x1p-2", "1e999", "NaN", "Inf", "007", "1,000", "1.5.5", "+0"}
	for _, s := range textual {
		if isXLSXNumber(s) {
			t.Errorf("isXLSXNumber(%q) = true, want false", s)
		}
	}
}

func TestExportXLSX(t *testing.T) {
	cols := []QueryColumn{{Name: "id"}, {Name: "object"}, {Name: "description"}}
	rows := [][]string{
		{"42", "PLC&1", "a\x01b"},
		{"007", "PLC<2>", "ok"},
	}
	data, err := encodeSQLXLSX(cols, rows)
	if err != nil {
		t.Fatalf("encodeSQLXLSX: %v", err)
	}

	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml",
		"xl/_rels/workbook.xml.rels", "xl/worksheets/sheet1.xml"} {
		if readXLSXPart(t, data, name) == "" {
			t.Errorf("missing xlsx part %s", name)
		}
	}
	sheet := readXLSXPart(t, data, "xl/worksheets/sheet1.xml")
	for _, want := range []string{
		`<v>42</v>`,            // pure numbers are written as numeric
		`>PLC&amp;1<`,          // XML escaping
		`>007<`,                // leading zeros stay text
		`>ab<`,                 // control characters are dropped
		`xml:space="preserve"`, // text cell
	} {
		if !strings.Contains(sheet, want) {
			t.Errorf("sheet1.xml is missing %q", want)
		}
	}
	if strings.Contains(sheet, "\x01") {
		t.Errorf("control characters were not sanitized")
	}
}

func readXLSXPart(t *testing.T, data []byte, name string) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open xlsx zip: %v", err)
	}
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		defer func() { _ = rc.Close() }()
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return string(b)
	}
	return ""
}

func TestSQLExportFilename(t *testing.T) {
	now := time.Date(2026, 11, 8, 15, 30, 0, 0, time.Local)
	if got, want := sqlExportFilename("logs:a/b", sqlExportCSV, now), "logs_a_b_20261108_153000.csv"; got != want {
		t.Errorf("filename = %q, want %q", got, want)
	}
	if got, want := sqlExportFilename("   ", sqlExportMarkdown, now), "query_20261108_153000.md"; got != want {
		t.Errorf("empty table name = %q, want %q", got, want)
	}
	if got, want := sqlExportFilename("logs_a", sqlExportXLSX, now), "logs_a_20261108_153000.xlsx"; got != want {
		t.Errorf("xlsx filename = %q, want %q", got, want)
	}
}

func TestXLSXColumnName(t *testing.T) {
	cases := map[int]string{0: "A", 25: "Z", 26: "AA", 51: "AZ", 52: "BA", 701: "ZZ", 702: "AAA"}
	for in, want := range cases {
		if got := xlsxColumnName(in); got != want {
			t.Errorf("xlsxColumnName(%d) = %q, want %q", in, got, want)
		}
	}
}
