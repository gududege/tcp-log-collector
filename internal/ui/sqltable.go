package ui

import (
	"sort"
	"strconv"
	"strings"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"
)

// This file holds the SQL result table's spreadsheet behavior: the "#" row number column, the column
// header (key icon, name, type, menu button), the header and cell right-click menus, and the
// copy/export/filter actions they run. Everything acts on the chosen block of cells, so a single
// cell, a row, a column, a dragged rectangle and the whole page share one code path.

// sqlColumnSelect is a column selection requested from a header click; the Table has to be built
// before SelectColumns can resolve the column positions.
type sqlColumnSelect struct{ from, to string }

// sqlBlock is the chosen part of the result page: row indices into the result rows and data column
// indices into the result columns (the "#" column is never part of it).
type sqlBlock struct {
	rows []int
	cols []int
}

// sqlCopyFormat is a clipboard representation of a block.
type sqlCopyFormat string

const (
	sqlCopyTSV      sqlCopyFormat = "tsv"
	sqlCopyCSV      sqlCopyFormat = "csv"
	sqlCopyJSON     sqlCopyFormat = "json"
	sqlCopyMarkdown sqlCopyFormat = "md"
)

// sqlCopyFormats lists the clipboard formats offered by every Copy submenu.
var sqlCopyFormats = []sqlCopyFormat{sqlCopyTSV, sqlCopyCSV, sqlCopyJSON, sqlCopyMarkdown}

// sqlFilterOperators are the operators the cell's Filter submenu offers, in menu order. They are SQL
// tokens and are intentionally not translated.
var sqlFilterOperators = []string{"=", "<>", ">", ">=", "<", "<=", "LIKE", "NOT LIKE", "IS NULL", "IS NOT NULL"}

// sqlCopyFormatLabel returns the menu label of a copy format; the data formats reuse the export labels.
func sqlCopyFormatLabel(f sqlCopyFormat) string {
	switch f {
	case sqlCopyCSV:
		return Label_Export_CSV
	case sqlCopyJSON:
		return Label_Export_JSON
	case sqlCopyMarkdown:
		return Label_Export_Markdown
	default:
		return Label_Format_Text
	}
}

// sqlRowNumberCellFor renders the row-number cell for the tab captured when the table was built.
func (a *App) sqlRowNumberCellFor(tabID int, c *myui.Context, row int) {
	s := a.sqlTabByID(tabID)
	if s == nil {
		return
	}
	n := int64(row) + 1
	if s.result.Page > 1 && s.result.PageSize > 0 {
		n += int64(s.result.Page-1) * int64(s.result.PageSize)
	}
	sqlCellContent(c, func() myui.Element {
		el := myui.Text(c, strconv.FormatInt(n, 10)).SingleLine().TextColor(c.Theme().TextMuted)
		if a.currentUIPreferences().TabularNumbers {
			el = el.FontFeatures("tnum")
		}
		if s.rows.CellSelected(row, 0) {
			el.TextColor(c.Theme().Text)
		}
		return el
	})
}

// sqlDataCell is a result cell: tabular numbers for numeric columns, plus the column separator.
func (a *App) sqlDataCell(c *myui.Context, text string, numeric bool) myui.Element {
	return sqlCellContent(c, func() myui.Element { return a.dataCell(c, text, numeric) })
}

// sqlCellContent wraps a cell's text in a row that spans the cell, so the column separator can sit
// on the column boundary: a single-line text clips its own drawing at its box, while this row only
// meets the cell's clip, which reaches the boundary. It fills the cell vertically because the SQL
// result table uses a fixed RowHeight, leaving no vertical cell padding for the separator to span.
func sqlCellContent(c *myui.Context, build func() myui.Element) myui.Element {
	t := c.Theme()
	row := myui.Row(c).FillWidth().FillHeight().AlignItems(myui.Center)
	row.Children(func() {
		build().Grow(1).Shrink(1).MinWidth(0)
	})
	row.Draw(func(p *myui.Painter, r myui.Rect) {
		p.Fill(myui.Rect{
			X: r.X + r.W + t.Space(2.5) - 0.5,
			Y: r.Y,
			W: 1,
			H: r.H,
		}, t.Border, 0)
	})
	return row
}

// sqlHeaderDivider draws the header's separator on the column boundary itself, where the table's
// resize grip sits: the visible line is the edge that resizes the column.
func sqlHeaderDivider(c *myui.Context, cell myui.Element) {
	t := c.Theme()
	cell.Draw(func(p *myui.Painter, r myui.Rect) {
		p.Fill(myui.Rect{
			X: r.X + r.W - 0.5,
			Y: r.Y,
			W: 1,
			H: r.H,
		}, t.Border, 0)
	})
}

// sqlHeaderCell draws a result column's header on one line: the key icon for a primary key (a hash
// for any other column), the name, the type at the trailing end, and a button that opens the same
// menu as a right-click. The native header has a fixed height, so there is no second line.
func (a *App) sqlHeaderCell(c *myui.Context, cell myui.Element, col int) {
	s := a.activeSQLTab()
	// Every header ends with the same rule, including the "#" column's.
	sqlHeaderDivider(c, cell)
	if col <= 0 || col > len(s.result.Columns) {
		return
	}
	t := c.Theme()
	name := s.result.Columns[col-1].Name
	typ := s.result.Columns[col-1].Type
	pk := sqlColumnInfo(a.sql.columns, name).PK
	color, icon := t.TextMuted, lucide.Hash()
	if pk {
		color, icon = t.Accent, lucide.Key()
	}

	// The table draws its own title, which is empty for data columns; the whole header lives here.
	cell.Padding(0, t.Space(2.5)).Label(name)
	cell.Children(func() {
		myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1)).Children(func() {
			myui.Icon(c, icon).Size(12, 12).TextColor(color)
			myui.Text(c, name).SingleLine().Bold().TextColor(t.Text).Shrink(1).MinWidth(0)
			if typ != "" {
				// The type follows the name after one space; the menu button keeps to the end.
				typeColor := t.TextMuted
				if pk {
					typeColor = t.Accent
				}
				myui.Text(c, typ).SingleLine().FontSize(t.FontSize - 3).TextColor(typeColor).Shrink(0)
			}
			myui.Spacer(c).Grow(1)
			a.sqlHeaderMenuButton(c, col)
		})
	})

	if cell.Clicked() {
		a.selectSQLColumnFromHeader(name, cell.ClickModifiers())
	}
}

// sqlHeaderMenuButton draws the header's menu affordance: the same menu as a right-click.
func (a *App) sqlHeaderMenuButton(c *myui.Context, col int) {
	s := a.activeSQLTab()
	t := c.Theme()
	id := s.result.Columns[col-1].Name
	if s.headerMenus == nil {
		s.headerMenus = make(map[string]*bool)
	}
	open, ok := s.headerMenus[id]
	if !ok {
		open = new(bool)
		s.headerMenus[id] = open
	}
	btn := myui.Button(c, "").Label(a.t(Label_Menu_Column)).Tooltip(a.t(Label_Menu_Column)).
		Size(16, 16).Padding(0).Radius(t.Radius).Shrink(0).
		Background(myui.Transparent).Border(0, myui.Transparent).
		// Leave the end edge to the table's resize grip.
		MarginEnd(t.Space(2))
	if btn.Hovered() {
		btn.Background(t.SurfaceHover)
	}
	btn.Children(func() { myui.Icon(c, lucide.ChevronDown()).Size(12, 12).TextColor(t.TextMuted) })
	btn.PopoverMenuButton(func(m *myui.Menu) { a.sqlHeaderMenu(c, m, col) },
		myui.PopoverMenuButtonOptions{Open: open, At: myui.AnchorBottomEnd, Self: myui.AnchorTopEnd})
}

// selectSQLColumnFromHeader turns a header click into a column selection: a plain click selects the
// column, Shift extends the range from the previously clicked one.
func (a *App) selectSQLColumnFromHeader(name string, mods myui.Modifiers) {
	s := a.activeSQLTab()
	from := name
	if mods&myui.Shift != 0 && s.colSelAnchor != "" {
		from = s.colSelAnchor
	} else {
		s.colSelAnchor = name
	}
	s.pendingColumnSelect = &sqlColumnSelect{from: from, to: name}
}

// sqlHeaderMenu builds a column header's menu, shared by a right-click and the header's menu button.
func (a *App) sqlHeaderMenu(c *myui.Context, m *myui.Menu, col int) {
	s := a.activeSQLTab()
	if col < 0 || col > len(s.result.Columns) {
		return // past the last column: no menu
	}
	if col == 0 {
		// The "#" header covers the whole page.
		page := sqlBlock{rows: a.sqlPageRows(), cols: a.sqlAllColumnIndexes()}
		a.sqlCopySubmenu(c, m, a.t(Label_Button_Copy), page)
		m.Separator()
		a.sqlExportSubmenu(m, a.t(Label_Button_Export), page)
		return
	}
	name := s.result.Columns[col-1].Name
	// A right-click selects the column first, as a spreadsheet does; the selection applies on the
	// next frame, so the actions below fall back to this column when the block does not cover it.
	// Only a column selection (every row of the page) keeps the other chosen columns: after a row
	// or cell selection, mygo still reports every column as chosen, which would turn a column
	// menu copy into the whole page.
	columnsChosen := a.sqlColumnSelection()
	if !columnsChosen || !a.sqlColumnIsSelected(name) {
		s.colSelAnchor = name
		s.pendingColumnSelect = &sqlColumnSelect{from: name, to: name}
	}

	if m.Item(a.t(Label_Menu_HideColumn)).Disabled(!a.canHideSQLColumn(name)).Chosen() {
		a.hideSQLColumn(name)
	}
	if m.Item(a.t(Label_Menu_Freeze)).Chosen() {
		s.frozenCols = col
	}
	if m.Item(a.t(Label_Menu_Unfreeze)).Disabled(s.frozenCols == 0).Chosen() {
		s.frozenCols = 0
	}

	m.Separator()
	// Copy and Export act on the selected columns, or on this one when the selection is not a
	// column selection. A right-click on a column that is not selected selects it on the next
	// frame, so the clicked column is the selection then.
	selected := []int{col - 1}
	if columnsChosen {
		if block := a.sqlBlockColumns(); containsInt(block, col-1) {
			selected = block
		}
	}
	block := sqlBlock{rows: a.sqlPageRows(), cols: selected}
	a.sqlCopySubmenu(c, m, a.t(Label_Button_Copy), block)
	a.sqlExportSubmenu(m, a.t(Label_Button_Export), block)

	m.Separator()
	if m.Item(a.t(Label_Menu_SortAscending)).Disabled(a.sql.parseWarn || !s.fromBasic).Chosen() {
		a.sortSQLColumn(name, "ASC")
	}
	if m.Item(a.t(Label_Menu_SortDescending)).Disabled(a.sql.parseWarn || !s.fromBasic).Chosen() {
		a.sortSQLColumn(name, "DESC")
	}
}

// sqlCellMenu builds a result cell's menu (including a "#" row-number cell). It acts on the whole
// chosen block: the table moves the block to the clicked cell before the menu opens, so a single
// cell, a row, a column or a dragged rectangle is copied and exported as it is shown. Every copy
// and export carries the column names as its header, matching Excel.
func (a *App) sqlCellMenu(c *myui.Context, m *myui.Menu, row, col int) {
	block := a.sqlSelectedBlock(row, col)
	if len(block.rows) == 0 || len(block.cols) == 0 {
		return
	}
	a.sqlCopySubmenu(c, m, a.t(Label_Button_Copy), block)
	a.sqlExportSubmenu(m, a.t(Label_Button_Export), block)
	if col > 0 && len(block.rows) == 1 && len(block.cols) == 1 {
		m.Separator()
		sel := m.Submenu(a.t(Label_Menu_Filter), func(sub *myui.Menu) {
			for _, op := range sqlFilterOperators {
				if sub.Item(op).Chosen() {
					a.filterSQLCell(col-1, row, op)
				}
			}
		})
		sel.Disabled(a.sql.parseWarn || !a.activeSQLTab().fromBasic)
	}
}

// sqlCopySubmenu adds a clipboard submenu for a block.
func (a *App) sqlCopySubmenu(c *myui.Context, m *myui.Menu, label string, block sqlBlock) {
	m.Submenu(label, func(sub *myui.Menu) {
		for _, f := range sqlCopyFormats {
			if sub.Item(a.t(sqlCopyFormatLabel(f))).Chosen() {
				a.copySQLBlock(c, block, f)
			}
		}
	})
}

// sqlExportSubmenu adds a file-format submenu for a block.
func (a *App) sqlExportSubmenu(m *myui.Menu, label string, block sqlBlock) {
	m.Submenu(label, func(sub *myui.Menu) {
		for _, f := range sqlExportFormats {
			if sub.Item(a.t(f.labelKey())).Chosen() {
				a.exportSQLBlock(f, block)
			}
		}
	})
}

// sqlSelectedBlock returns what a cell menu acts on. The table chooses the object under the pointer
// before a right-click opens its menu, so the selection already describes it; the clicked cell is
// only the fallback for an empty selection.
func (a *App) sqlSelectedBlock(clickRow, clickCol int) sqlBlock {
	s := a.activeSQLTab()
	rows := make([]int, 0, len(s.result.Rows))
	for row := range s.resultSelection.All() {
		if row >= 0 && row < len(s.result.Rows) {
			rows = append(rows, row)
		}
	}
	sort.Ints(rows)
	if len(rows) == 0 && clickRow >= 0 && clickRow < len(s.result.Rows) {
		rows = append(rows, clickRow)
	}
	cols := a.sqlBlockColumns()
	if len(cols) == 0 && clickCol > 0 && clickCol <= len(s.result.Columns) {
		cols = []int{clickCol - 1}
	}
	return sqlBlock{rows: rows, cols: cols}
}

// sqlBlockColumns maps the table's chosen column IDs back to result column indices, in display
// order. SelectedColumns leaves out the "#" row-header column.
func (a *App) sqlBlockColumns() []int {
	s := a.activeSQLTab()
	ids := s.rows.SelectedColumns()
	if len(ids) == 0 {
		return nil
	}
	cols := make([]int, 0, len(ids))
	for _, id := range ids {
		for i, col := range s.result.Columns {
			if col.Name == id {
				cols = append(cols, i)
				break
			}
		}
	}
	return cols
}

// sqlAllRowsSelected reports whether every row of the result page is part of the selection.
func (a *App) sqlAllRowsSelected() bool {
	s := a.activeSQLTab()
	if len(s.result.Rows) == 0 {
		return false
	}
	chosen := 0
	for row := range s.resultSelection.All() {
		if row >= 0 && row < len(s.result.Rows) {
			chosen++
		}
	}
	return chosen == len(s.result.Rows)
}

// sqlColumnSelection reports whether the chosen block is a column selection: every row of the page
// and at least one data column. A row or cell selection is not one, even though mygo's
// SelectedColumns reports every column as chosen then.
func (a *App) sqlColumnSelection() bool {
	return a.sqlAllRowsSelected() && len(a.sqlBlockColumns()) > 0
}

// sqlColumnIsSelected reports whether the column is part of the chosen block.
func (a *App) sqlColumnIsSelected(name string) bool {
	tab := a.activeSQLTab()
	for _, i := range a.sqlBlockColumns() {
		if tab.result.Columns[i].Name == name {
			return true
		}
	}
	return false
}

// sqlPageRows returns every row index of the current page.
func (a *App) sqlPageRows() []int {
	rows := make([]int, len(a.activeSQLTab().result.Rows))
	for i := range rows {
		rows[i] = i
	}
	return rows
}

// sqlAllColumnIndexes returns every result column index.
func (a *App) sqlAllColumnIndexes() []int {
	cols := make([]int, len(a.activeSQLTab().result.Columns))
	for i := range cols {
		cols[i] = i
	}
	return cols
}

// sqlBlockColumnInfo projects the block's columns for the exporters and encoders.
func (a *App) sqlBlockColumnInfo(block sqlBlock) []QueryColumn {
	s := a.activeSQLTab()
	cols := make([]QueryColumn, 0, len(block.cols))
	for _, i := range block.cols {
		if i >= 0 && i < len(s.result.Columns) {
			cols = append(cols, s.result.Columns[i])
		}
	}
	return cols
}

// sqlBlockRows projects the block's rows onto its columns, so the encoders index positionally.
func (a *App) sqlBlockRows(block sqlBlock) [][]string {
	s := a.activeSQLTab()
	rows := make([][]string, 0, len(block.rows))
	for _, row := range block.rows {
		if row < 0 || row >= len(s.result.Rows) {
			continue
		}
		record := make([]string, len(block.cols))
		for j, i := range block.cols {
			record[j] = exportCell(s.result.Rows[row], i)
		}
		rows = append(rows, record)
	}
	return rows
}

// copySQLBlock writes the block to the system clipboard in the chosen format, with its header.
func (a *App) copySQLBlock(c *myui.Context, block sqlBlock, f sqlCopyFormat) {
	cols := a.sqlBlockColumnInfo(block)
	rows := a.sqlBlockRows(block)
	if len(cols) == 0 || len(rows) == 0 {
		return
	}
	c.WriteClipboard(encodeSQLClipboard(f, cols, rows))
}

// exportSQLBlock exports the block through the save dialog, with its header.
func (a *App) exportSQLBlock(f sqlExportFormat, block sqlBlock) {
	cols := a.sqlBlockColumnInfo(block)
	rows := a.sqlBlockRows(block)
	if len(cols) == 0 || len(rows) == 0 {
		return
	}
	a.exportSQLSubset(f, cols, rows, a.sqlExportTableName())
}

// encodeSQLClipboard renders a block for the clipboard, always including the column names.
func encodeSQLClipboard(f sqlCopyFormat, cols []QueryColumn, rows [][]string) string {
	switch f {
	case sqlCopyCSV:
		// The file encoder writes the BOM Excel wants in a file; a clipboard paste does not need it.
		return strings.TrimPrefix(string(encodeSQLCSV(cols, rows)), "\xEF\xBB\xBF")
	case sqlCopyJSON:
		return string(encodeSQLJSON(cols, rows))
	case sqlCopyMarkdown:
		return encodeSQLMarkdown(cols, rows)
	default:
		return encodeSQLTSV(cols, rows)
	}
}

// encodeSQLTSV writes a tab-separated block with its header row and CRLF line endings, which Excel
// pastes straight into cells. A tab or a line break inside a value becomes a space, since TSV has no
// quoting.
func encodeSQLTSV(cols []QueryColumn, rows [][]string) string {
	var b strings.Builder
	write := func(vals []string) {
		for i := range cols {
			if i > 0 {
				b.WriteByte('\t')
			}
			b.WriteString(tsvCell(exportCell(vals, i)))
		}
		b.WriteString("\r\n")
	}
	header := make([]string, len(cols))
	for i, col := range cols {
		header[i] = col.Name
	}
	write(header)
	for _, row := range rows {
		write(row)
	}
	return b.String()
}

// tsvCell flattens a value so it stays inside one tab-separated cell.
func tsvCell(s string) string {
	return strings.NewReplacer("\t", " ", "\r\n", " ", "\n", " ", "\r", " ").Replace(s)
}

// canHideSQLColumn reports whether Hide can drop the column: it must be a real table column (an
// alias or an expression cannot be edited out of the SELECT list) and the statement must still be
// the one the query bar builds. The last column stays: hiding it would empty the field selection,
// which the field picker reads as SELECT * and would bring every column back.
func (a *App) canHideSQLColumn(name string) bool {
	tab := a.activeSQLTab()
	if a.sql.parseWarn || !tab.fromBasic || len(a.sql.columns) == 0 || len(tab.result.Columns) <= 1 {
		return false
	}
	for _, col := range a.sql.columns {
		if strings.EqualFold(col.Name, name) {
			return true
		}
	}
	return false
}

// hideSQLColumn drops the column from the SELECT list, keeping the order the result shows. Hiding a
// frozen column takes it out of the frozen run, so the run still covers the same columns.
func (a *App) hideSQLColumn(name string) {
	s := a.activeSQLTab()
	for i, col := range s.result.Columns {
		if col.Name != name {
			continue
		}
		if i < s.frozenCols {
			s.frozenCols--
		}
		break
	}
	// Hiding turns "SELECT *" into an explicit column list; the result's order is the one to keep,
	// not the field picker's default order.
	order := make([]string, 0, len(s.result.Columns))
	for _, col := range s.result.Columns {
		order = append(order, col.Name)
	}
	a.sql.fieldOrder = order
	a.toggleSQLField(name, false)
}

// sortSQLColumn appends the column to ORDER BY (replacing an existing sort on it) and re-runs.
func (a *App) sortSQLColumn(name, dir string) {
	s := &a.sql
	s.orderBy = sqlOrderWithColumnSort(s.orderBy, name, dir)
	a.regenerateSQL()
	a.runSQL(true)
}

// sqlOrderWithColumnSort rewrites an ORDER BY so name sorts in dir, keeping every other term
// exactly as written: the picker cannot parse expressions such as lower(name), and re-serializing
// its interpretation of them would change (or break) the user's statement.
func sqlOrderWithColumnSort(orderBy, name, dir string) string {
	kept := make([]string, 0, len(sqlSplitTopCommas(orderBy))+1)
	for _, term := range sqlSplitTopCommas(orderBy) {
		term = strings.TrimSpace(term)
		if term == "" || strings.EqualFold(sqlSortTermColumn(term), name) {
			continue
		}
		kept = append(kept, term)
	}
	kept = append(kept, sqlSortColumnExpr(name)+" "+dir)
	return strings.Join(kept, ", ")
}

// sqlSortTermColumn returns the column an ORDER BY term starts with: its first token, unquoted.
// A term that is an expression starts with a function name, which never equals a plain column, so
// the expression is kept as it is.
func sqlSortTermColumn(term string) string {
	tokens := sqlScanTokens(term)
	if len(tokens) == 0 {
		return ""
	}
	if tokens[0].Quoted {
		return sqlUnquote(tokens[0].Text)
	}
	return tokens[0].Text
}

// filterSQLCell appends a condition on the clicked cell's value to WHERE and re-runs the query.
// LIKE matches the value anywhere in the cell, which is what a one-click filter on text means.
func (a *App) filterSQLCell(col, row int, op string) {
	s := a.activeSQLTab()
	if col < 0 || col >= len(s.result.Columns) || row < 0 || row >= len(s.result.Rows) {
		return
	}
	expr := sqlSortColumnExpr(s.result.Columns[col].Name) + " " + op
	if op != "IS NULL" && op != "IS NOT NULL" {
		value := exportCell(s.result.Rows[row], col)
		if op == "LIKE" || op == "NOT LIKE" {
			value = "%" + value + "%"
		}
		// The value comes from the data, not from the filter panel: NULL, TRUE or (ok) in a cell
		// is text, never SQL syntax.
		expr += " " + sqlTextLiteral(value)
	}
	if where := strings.TrimSpace(a.sql.where); where != "" {
		// Wrap an existing top-level OR so the appended AND applies to the whole condition;
		// conditions without a top-level OR keep the direct AND form.
		if sqlWhereHasTopLevelOr(where) {
			a.sql.where = "(" + where + ") AND " + expr
		} else {
			a.sql.where = where + " AND " + expr
		}
	} else {
		a.sql.where = expr
	}
	a.regenerateSQL()
	a.runSQL(true)
}

// sqlWhereHasTopLevelOr reports whether the WHERE expression has an OR outside parentheses.
func sqlWhereHasTopLevelOr(where string) bool {
	depth := 0
	for _, tok := range sqlScanTokens(where) {
		switch tok.Text {
		case "(":
			depth++
		case ")":
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 && !tok.Quoted && strings.EqualFold(tok.Text, "OR") {
				return true
			}
		}
	}
	return false
}

// sqlTextLiteral quotes a value as a SQL text literal.
func sqlTextLiteral(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}

// hasSQLResultColumn reports whether the result still contains the column.
func hasSQLResultColumn(cols []QueryColumn, name string) bool {
	for _, col := range cols {
		if col.Name == name {
			return true
		}
	}
	return false
}

func containsInt(items []int, v int) bool {
	for _, it := range items {
		if it == v {
			return true
		}
	}
	return false
}
