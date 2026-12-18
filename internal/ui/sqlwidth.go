package ui

import (
	"fmt"
	"maps"
	"strconv"
	"strings"

	myui "github.com/egoist/mygo/ui"
)

// Column widths follow their contents. A column is never narrower than its whole header — the key
// icon, the name, the type and the menu button must all show — and that measured width is also its
// default width. The "#" column follows the widest row number of the page. With every cell chosen, a
// double-click on a divider fits every column to its data, as Excel does for the whole sheet.

// sqlFitTolerance is how far a new width may sit from a column's natural fit and still count as the
// table's double-click fit rather than a manual drag.
const sqlFitTolerance float32 = 8

// sqlTextWidth measures one single-line text with a cell's or a header's font. The span matches the
// Text elements the frame builds, so mygo's text layout cache can be reused directly (see
// rawRowWidth); a size of zero inherits the theme's, and a weight of zero the base weight.
func (a *App) sqlTextWidth(c *myui.Context, text string, size float32, weight int, tnum bool) float32 {
	if text == "" || size <= 0 {
		return 0
	}
	span := myui.Span{Text: text, Size: size, Weight: weight}
	if t := c.Theme(); t.Font != "" {
		span.Font = t.Font
	}
	if tnum {
		span.Features = "tnum"
	}
	w, _ := c.MeasureText(0, span)
	return w
}

// sqlResultRowHeight is the compact height of one SQL result row: one measured line of cell text
// (honoring the configured line-height multiplier) plus a little breathing room. Setting the
// table's RowHeight makes mygo drop the native vertical cell padding and use this exact height,
// so the result grid fits more rows while the header keeps its native height.
func (a *App) sqlResultRowHeight(c *myui.Context) float32 {
	t := c.Theme()
	prefs := a.currentUIPreferences()
	span := myui.Span{Text: "Ag", Size: t.FontSize, Weight: prefs.FontWeight}
	if t.Font != "" {
		span.Font = t.Font
	}
	_, h := c.MeasureText(0, span)
	if prefs.LineHeight > 0 {
		h = t.FontSize * prefs.LineHeight
	}
	if h <= 0 {
		h = t.FontSize
	}
	return h + t.Space(1)
}

// sqlHeaderWidth is the width a column's header needs to show all of its title: the cell padding,
// the key icon, the name, the type and the menu button, with the gaps between them.
func (a *App) sqlHeaderWidth(c *myui.Context, name, typ string) float32 {
	t := c.Theme()
	gaps := 3 // icon → name, name → spacer, spacer → menu button
	if typ != "" {
		gaps = 4 // and name → type
	}
	w := 2*t.Space(2.5) + 12 + 16 + t.Space(2) + float32(gaps)*t.Space(1)
	w += a.sqlTextWidth(c, name, t.FontSize, 700, false)
	if typ != "" {
		w += a.sqlTextWidth(c, typ, t.FontSize-3, a.currentUIPreferences().FontWeight, false)
	}
	// A couple of DIPs of slack keep rounding from clipping the last glyph or the menu button.
	return w + 2
}

// sqlRowNumberColumnWidth sizes the "#" column for the widest row number of the current page, so
// the numbering never truncates while paging through a large result.
func (a *App) sqlRowNumberColumnWidth(c *myui.Context) float32 {
	s := a.activeSQLTab()
	t := c.Theme()
	digits := 1
	if last := int64(s.result.Page-1)*int64(s.result.PageSize) + int64(len(s.result.Rows)); last > 0 {
		digits = len(strconv.FormatInt(last, 10))
	}
	// The widest digits stand in for the page's numbers, keeping the width stable within a page.
	prefs := a.currentUIPreferences()
	w := a.sqlTextWidth(c, strings.Repeat("8", digits), t.FontSize, prefs.FontWeight, prefs.TabularNumbers)
	w += 2*t.Space(2.5) + t.Space(1.5)
	if header := 2*t.Space(2.5) + a.sqlTextWidth(c, sqlRowNumberTitle, t.FontSize, 600, false); header > w {
		w = header
	}
	if w < t.Space(8) {
		w = t.Space(8)
	}
	return w
}

// refreshSQLColumnWidths measures the header of every result column and the page's widest row
// number. Measurements are cached per column and font metrics, so a frame costs one lookup each.
func (a *App) refreshSQLColumnWidths(c *myui.Context) {
	s := &a.sql
	tab := a.activeSQLTab()
	t := c.Theme()
	prefs := a.currentUIPreferences()
	key := fmt.Sprintf("%s|%.2f|%.2f|%d|%v", t.Font, t.FontSize, t.Spacing, prefs.FontWeight, prefs.TabularNumbers)
	if key != s.widthKey {
		s.widthKey = key
		s.headerWidths = nil
	}
	if s.headerWidths == nil {
		s.headerWidths = make(map[string]float32, len(tab.result.Columns))
	}
	tab.colWidths = tab.colWidths[:0]
	for _, col := range tab.result.Columns {
		cacheKey := col.Name + "\x00" + col.Type
		w, ok := s.headerWidths[cacheKey]
		if !ok {
			w = a.sqlHeaderWidth(c, col.Name, col.Type)
			s.headerWidths[cacheKey] = w
		}
		if w < sqlColumnMinWidth {
			w = sqlColumnMinWidth
		}
		tab.colWidths = append(tab.colWidths, w)
	}
	tab.rowNumberWidth = a.sqlRowNumberColumnWidth(c)
}

// sqlColumnDefaultWidth is one column's measured header width, or the fallback for a table built
// without a theme.
func (a *App) sqlColumnDefaultWidth(i int) float32 {
	if tab := a.activeSQLTab(); i >= 0 && i < len(tab.colWidths) && tab.colWidths[i] > 0 {
		return tab.colWidths[i]
	}
	return sqlColumnWidth
}

// sqlColumnsKey identifies the result columns, so a width snapshot is not reused across results.
func sqlColumnsKey(cols []QueryColumn) string {
	var b strings.Builder
	for _, col := range cols {
		b.WriteString(col.Name)
		b.WriteByte(0)
	}
	return b.String()
}

// snapshotSQLWidths records the table's widths for the next frame's fit detection. Programmatic
// width changes do not report themselves, so the app compares its own snapshots.
func (a *App) snapshotSQLWidths() {
	s := a.activeSQLTab()
	snapshot := make(map[string]float32, len(s.result.Columns))
	for _, col := range s.result.Columns {
		if w, ok := s.rows.Columns.Widths[col.Name]; ok {
			snapshot[col.Name] = w
		}
	}
	s.widthCols = sqlColumnsKey(s.result.Columns)
	s.lastWidths = snapshot
}

// maybeAutofitSQLColumns extends the table's own double-click fit to every column when every cell is
// chosen. The divider is a child element whose clicks the header never sees, so the fit it applied
// is the only signal; a width unlike the column's natural fit is a manual drag and is left alone.
func (a *App) maybeAutofitSQLColumns(c *myui.Context) {
	s := a.activeSQLTab()
	if !a.sqlWholeTableSelected() || s.widthCols != sqlColumnsKey(s.result.Columns) {
		return
	}
	changed := -1
	for i, col := range s.result.Columns {
		stored, ok := s.rows.Columns.Widths[col.Name]
		if !ok || stored == s.lastWidths[col.Name] {
			continue
		}
		if changed >= 0 {
			return // several widths changed at once: not a fit
		}
		changed = i
	}
	if changed < 0 {
		return
	}
	width := s.rows.Columns.Widths[s.result.Columns[changed].Name]
	if min := a.sqlColumnDefaultWidth(changed); width < min {
		width = min // the table clamps a stored width up to MinWidth
	}
	if !sqlWidthLooksFitted(width, a.sqlFitWidth(c, changed)) {
		return
	}
	a.autofitSQLColumns(c)
}

// sqlWholeTableSelected reports whether the user chose every cell of the result page. MyGo's
// Cells.All only means "every column" (a click on a row number sets it for that row), so the rows
// have to be checked too: that is what makes a divider double-click fit the whole table.
func (a *App) sqlWholeTableSelected() bool {
	return a.activeSQLTab().rows.Cells.All && a.sqlAllRowsSelected()
}

// sqlFitWidth is the width the table gives a column when a double-click fits it: the widest of its
// header and the cells built in the frame, which the row virtualization limits to the visible rows.
func (a *App) sqlFitWidth(c *myui.Context, i int) float32 {
	s := a.activeSQLTab()
	if i < 0 || i >= len(s.result.Columns) {
		return 0
	}
	w := a.sqlColumnDefaultWidth(i)
	first, last := s.rows.Visible()
	if last < first {
		// Nothing laid out yet: fall back to every row so a fit is still recognized.
		first, last = 0, len(s.result.Rows)-1
	}
	if data := a.sqlDataWidth(c, i, first, last); data > w {
		w = data
	}
	return w
}

// sqlDataWidth is the widest value of one column over the inclusive row range, with the cell
// padding the table adds.
func (a *App) sqlDataWidth(c *myui.Context, i, first, last int) float32 {
	s := a.activeSQLTab()
	if i < 0 || i >= len(s.result.Columns) {
		return 0
	}
	t := c.Theme()
	prefs := a.currentUIPreferences()
	tnum := prefs.TabularNumbers && isNumericColumnType(s.result.Columns[i].Type)
	w := float32(0)
	for row := max(first, 0); row <= last && row < len(s.result.Rows); row++ {
		if v := a.sqlTextWidth(c, exportCell(s.result.Rows[row], i), t.FontSize, prefs.FontWeight, tnum); v > w {
			w = v
		}
	}
	return w + 2*t.Space(2.5)
}

// autofitSQLColumns widths every column to the wider of its header and its data on the whole page.
func (a *App) autofitSQLColumns(c *myui.Context) {
	s := a.activeSQLTab()
	widths := maps.Clone(s.rows.Columns.Widths)
	if widths == nil {
		widths = make(map[string]float32, len(s.result.Columns))
	}
	for i, col := range s.result.Columns {
		w := a.sqlColumnDefaultWidth(i)
		if data := a.sqlDataWidth(c, i, 0, len(s.result.Rows)-1); data > w {
			w = data
		}
		widths[col.Name] = w
	}
	// Setting Widths keeps the user's column order; a Fixed column ignores its entry.
	s.rows.Columns.Widths = widths
}

// sqlWidthLooksFitted reports whether width is the column's natural fit rather than a width a drag
// left behind.
func sqlWidthLooksFitted(width, want float32) bool {
	return want > 0 && width >= want-sqlFitTolerance && width <= want+sqlFitTolerance
}
