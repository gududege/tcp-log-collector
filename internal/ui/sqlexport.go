package ui

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"
)

// sqlExportFormat is the export format for SQL results.
type sqlExportFormat string

const (
	sqlExportCSV      sqlExportFormat = "csv"
	sqlExportXLSX     sqlExportFormat = "xlsx"
	sqlExportJSON     sqlExportFormat = "json"
	sqlExportMarkdown sqlExportFormat = "md"
)

// ext returns the file extension (without the dot).
func (f sqlExportFormat) ext() string {
	if f == sqlExportMarkdown {
		return "md"
	}
	return string(f)
}

// labelKey returns the i18n key for the menu item.
func (f sqlExportFormat) labelKey() string {
	switch f {
	case sqlExportXLSX:
		return Label_Export_XLSX
	case sqlExportJSON:
		return Label_Export_JSON
	case sqlExportMarkdown:
		return Label_Export_Markdown
	default:
		return Label_Export_CSV
	}
}

// sqlExportFormats lists the file formats every export menu offers.
var sqlExportFormats = []sqlExportFormat{sqlExportCSV, sqlExportXLSX, sqlExportJSON, sqlExportMarkdown}

// sqlExportButton draws the "Export" menu button (current page, all columns): the format menu is
// drawn by MyGo. It is disabled when there is no active result.
func (a *App) sqlExportButton(c *myui.Context) {
	tab := a.activeSQLTab()
	disabled := tab == nil || !tab.hasResult
	btn := sqlTextButton(c, a.t(Label_Button_Export), lucide.Download(), false).Disabled(disabled)
	if !disabled {
		q := &a.sql.queries
		btn.PopoverMenuButton(func(m *myui.Menu) {
			for _, f := range sqlExportFormats {
				if m.Item(a.t(f.labelKey())).Chosen() {
					a.exportSQLResult(f)
				}
			}
		}, myui.PopoverMenuButtonOptions{Open: &q.exportOpen, At: myui.AnchorBottomStart, Self: myui.AnchorTopStart})
	}
}

// sqlExportTableName returns the active result tab's table name, falling back to the Basic table selection.
func (a *App) sqlExportTableName() string {
	if tab := a.activeSQLTab(); tab != nil && tab.table != "" {
		return tab.table
	}
	return a.sql.tableSel
}

// exportSQLResult snapshots the active result tab and exports it asynchronously.
func (a *App) exportSQLResult(f sqlExportFormat) {
	tab := a.activeSQLTab()
	if tab == nil || !tab.hasResult {
		return
	}
	a.sql.queries.exportOpen = false

	cols := append([]QueryColumn(nil), tab.result.Columns...)
	rows := make([][]string, len(tab.result.Rows))
	for i, row := range tab.result.Rows {
		rows[i] = append([]string(nil), row...)
	}
	a.exportSQLSubset(f, cols, rows, a.sqlExportTableName())
}

// exportSQLSubset exports the given columns and rows asynchronously, through the save dialog. The
// column and row slices are already projected, so a column, a row or a cell block exports as is.
// Every export carries the column names as its header row.
func (a *App) exportSQLSubset(f sqlExportFormat, cols []QueryColumn, rows [][]string, table string) {
	title := a.t(Label_Dialog_Export)
	filterName := a.t(f.labelKey())

	go func() {
		data, err := encodeSQLExport(f, cols, rows)
		if err != nil {
			a.runUI(func() {
				a.setToast(fmt.Sprintf(a.t(Msg_ExportFailed), err.Error()))
			})
			return
		}
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title:       title,
			DefaultPath: sqlExportFilename(table, f, time.Now()),
			Filters:     []mygo.FileFilter{{Name: filterName, Extensions: []string{f.ext()}}},
		})
		if err != nil {
			a.runUI(func() {
				a.setToast(fmt.Sprintf(a.t(Msg_ExportFailed), err.Error()))
			})
			return
		}
		if path == "" {
			return // user cancelled
		}
		if !strings.HasSuffix(strings.ToLower(path), "."+strings.ToLower(f.ext())) {
			path += "." + f.ext()
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			a.runUI(func() {
				a.setToast(fmt.Sprintf(a.t(Msg_ExportFailed), err.Error()))
			})
			return
		}
		a.runUI(func() {
			a.setToast(fmt.Sprintf(a.t(Msg_ExportDone), path))
		})
	}()
}

// encodeSQLExport encodes a result set with its header row.
func encodeSQLExport(f sqlExportFormat, cols []QueryColumn, rows [][]string) ([]byte, error) {
	switch f {
	case sqlExportCSV:
		return encodeSQLCSV(cols, rows), nil
	case sqlExportJSON:
		return encodeSQLJSON(cols, rows), nil
	case sqlExportMarkdown:
		return []byte(encodeSQLMarkdown(cols, rows)), nil
	case sqlExportXLSX:
		return encodeSQLXLSX(cols, rows)
	default:
		return nil, fmt.Errorf("unsupported export format %q", f)
	}
}

// exportCell returns the value of column i, or an empty string if it is missing.
func exportCell(row []string, i int) string {
	if i < 0 || i >= len(row) {
		return ""
	}
	return row[i]
}

// encodeSQLCSV generates comma-separated CSV with a UTF-8 BOM (CRLF line endings, so Excel can open Chinese directly).
func encodeSQLCSV(cols []QueryColumn, rows [][]string) []byte {
	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF")
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	header := make([]string, len(cols))
	for i, c := range cols {
		header[i] = c.Name
	}
	_ = w.Write(header)
	record := make([]string, len(cols))
	for _, row := range rows {
		for i := range record {
			record[i] = exportCell(row, i)
		}
		_ = w.Write(record)
	}
	w.Flush()
	return buf.Bytes()
}

// encodeSQLJSON generates an array of objects ordered by column; duplicate/empty column names get unique keys.
func encodeSQLJSON(cols []QueryColumn, rows [][]string) []byte {
	if len(rows) == 0 {
		return []byte("[]\n")
	}
	keys := uniqueColumnKeys(cols)
	var buf bytes.Buffer
	buf.WriteString("[\n")
	for ri, row := range rows {
		if ri > 0 {
			buf.WriteString(",\n")
		}
		buf.WriteString("  {")
		for ci := range keys {
			if ci > 0 {
				buf.WriteString(", ")
			}
			k, _ := json.Marshal(keys[ci])
			v, _ := json.Marshal(exportCell(row, ci))
			buf.Write(k)
			buf.WriteString(": ")
			buf.Write(v)
		}
		buf.WriteString("}")
	}
	buf.WriteString("\n]\n")
	return buf.Bytes()
}

// uniqueColumnKeys generates unique, stable JSON keys for the result columns:
// duplicate and empty column names get an _N suffix, and the suffix itself is deduplicated against
// generated keys, avoiding two col_2 keys when the result columns contain both col and col_2.
func uniqueColumnKeys(cols []QueryColumn) []string {
	seen := make(map[string]bool, len(cols))
	out := make([]string, len(cols))
	for i, c := range cols {
		name := c.Name
		if name == "" {
			name = fmt.Sprintf("column_%d", i+1)
		}
		key := name
		for n := 2; seen[key]; n++ {
			key = fmt.Sprintf("%s_%d", name, n)
		}
		seen[key] = true
		out[i] = key
	}
	return out
}

// encodeSQLMarkdown generates a Markdown table.
func encodeSQLMarkdown(cols []QueryColumn, rows [][]string) string {
	var b strings.Builder
	b.WriteString("| ")
	for i, c := range cols {
		if i > 0 {
			b.WriteString(" | ")
		}
		b.WriteString(markdownCell(c.Name))
	}
	b.WriteString(" |\n|")
	for range cols {
		b.WriteString(" --- |")
	}
	b.WriteString("\n")
	for _, row := range rows {
		b.WriteString("| ")
		for i := range cols {
			if i > 0 {
				b.WriteString(" | ")
			}
			b.WriteString(markdownCell(exportCell(row, i)))
		}
		b.WriteString(" |\n")
	}
	return b.String()
}

// markdownCell escapes table delimiters and converts newlines to <br>.
func markdownCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\n", "<br>")
	// Escape backslashes before pipes; otherwise values like `a\|` would be restored to a literal
	// backslash, and the following pipe would become a column delimiter again.
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "|", `\|`)
	return s
}

// encodeSQLXLSX generates xlsx using minimal OOXML (all text as inlineStr, pure numbers as numeric cells).
func encodeSQLXLSX(cols []QueryColumn, rows [][]string) ([]byte, error) {
	parts := []struct {
		name string
		data string
	}{
		{"[Content_Types].xml", xlsxContentTypes},
		{"_rels/.rels", xlsxRootRels},
		{"xl/workbook.xml", xlsxWorkbook},
		{"xl/_rels/workbook.xml.rels", xlsxWorkbookRels},
		{"xl/worksheets/sheet1.xml", xlsxSheetXML(cols, rows)},
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, part := range parts {
		w, err := zw.Create(part.name)
		if err != nil {
			return nil, fmt.Errorf("create xlsx part %s: %w", part.name, err)
		}
		if _, err := io.WriteString(w, part.data); err != nil {
			return nil, fmt.Errorf("write xlsx part %s: %w", part.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("close xlsx: %w", err)
	}
	return buf.Bytes(), nil
}

const (
	xmlHeader = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

	xlsxContentTypes = xmlHeader + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>
<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
</Types>`

	xlsxRootRels = xmlHeader + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>
</Relationships>`

	xlsxWorkbook = xmlHeader + `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<sheets><sheet name="Results" sheetId="1" r:id="rId1"/></sheets>
</workbook>`

	xlsxWorkbookRels = xmlHeader + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
</Relationships>`
)

// xlsxSheetXML generates the worksheet XML, with the column names as row 1.
func xlsxSheetXML(cols []QueryColumn, rows [][]string) string {
	var b strings.Builder
	b.WriteString(xmlHeader)
	b.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)

	writeRow := func(r int, vals []string) {
		b.WriteString(`<row r="`)
		b.WriteString(strconv.Itoa(r))
		b.WriteString(`">`)
		for ci := range cols {
			ref := xlsxColumnName(ci) + strconv.Itoa(r)
			v := exportCell(vals, ci)
			b.WriteString(`<c r="` + ref + `"`)
			if isXLSXNumber(v) {
				b.WriteString(`><v>` + v + `</v></c>`)
			} else {
				b.WriteString(` t="inlineStr"><is><t xml:space="preserve">`)
				b.WriteString(xmlText(v))
				b.WriteString(`</t></is></c>`)
			}
		}
		b.WriteString(`</row>`)
	}

	header := make([]string, len(cols))
	for i, c := range cols {
		header[i] = c.Name
	}
	writeRow(1, header)
	for i, row := range rows {
		writeRow(2+i, row)
	}
	b.WriteString(`</sheetData></worksheet>`)
	return b.String()
}

// xlsxColumnName converts a 0-based column number into an Excel column name such as A, Z, or AA.
func xlsxColumnName(i int) string {
	if i < 0 {
		return "A"
	}
	var out []byte
	for i >= 0 {
		out = append([]byte{byte('A' + i%26)}, out...)
		i = i/26 - 1
	}
	return string(out)
}

// xlsxNumberRe matches strict decimal numeric literals. strconv.ParseFloat also accepts
// Go-specific forms such as 1_000 and 0x1p-2, which written as-is into <v> are not valid xsd:double,
// and Excel would mark the file as corrupt; only decimal/scientific notation is allowed here.
var xlsxNumberRe = regexp.MustCompile(`^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?$`)

// isXLSXNumber reports whether the value can safely be written as a numeric cell (avoiding text such as leading zeros being converted to numbers).
func isXLSXNumber(s string) bool {
	if s == "" || strings.TrimSpace(s) != s {
		return false
	}
	if strings.HasPrefix(s, "+") {
		return false
	}
	if len(s) > 1 && s[0] == '0' && s[1] != '.' {
		return false
	}
	if strings.HasPrefix(s, "-0") && len(s) > 2 && s[2] != '.' {
		return false
	}
	if !xlsxNumberRe.MatchString(s) {
		return false
	}
	// Values beyond the double range (e.g. 1e999) are still written as text, avoiding invalid numeric cells.
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return false
	}
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// xmlText sanitizes characters not allowed in XML 1.0 and escapes entities.
func xmlText(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&quot;")
		case r == '\'':
			b.WriteString("&apos;")
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteRune(r)
		case r < 0x20 || (r >= 0x7f && r <= 0x9f):
			// Control characters are illegal in XML 1.0; drop them.
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sqlExportFilename generates the default filename: <table>_<timestamp>.<extension>.
func sqlExportFilename(table string, f sqlExportFormat, now time.Time) string {
	base := sanitizeFileBase(table)
	if base == "" {
		base = "query"
	}
	if utf8.RuneCountInString(base) > 80 {
		base = string([]rune(base)[:80])
	}
	return fmt.Sprintf("%s_%s.%s", base, now.Format("20060102_150405"), f.ext())
}

// sanitizeFileBase replaces characters not allowed in Windows filenames.
func sanitizeFileBase(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*', '\r', '\n', '\t':
			b.WriteByte('_')
		default:
			if r < 0x20 {
				continue
			}
			b.WriteRune(r)
		}
	}
	return strings.Trim(b.String(), " .")
}
