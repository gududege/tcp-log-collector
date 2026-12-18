package ui

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	myui "github.com/egoist/mygo/ui"
)

// The SQL result table's spreadsheet behavior: the "#" row number, header selection, the header and
// cell menus, and copying the chosen block. These are headless tests: myui.Tester frames the real
// page and delivers clicks, right-clicks and menu choices.

const sqlTableTestFile = "logs_20261105_100000.db"

// newSQLTableTest opens the SQL page on a fake backend with the given result page and table columns.
func newSQLTableTest(t *testing.T, res QueryResult, columns []TableColumn) (*App, *myui.Tester, *testScheduler, *fakeController) {
	t.Helper()
	f := &fakeController{
		status:  Status{Running: true, DBFile: sqlTableTestFile, QueueCap: 10000},
		files:   []DBFile{{Name: sqlTableTestFile}},
		sqlRes:  res,
		columns: columns,
	}
	app, tt, sched := newUIForTest(t, f)
	tt.Frame()
	if err := tt.Click("SQL 查询"); err != nil {
		t.Fatalf("Click SQL Explorer: %v", err)
	}
	pump(t, tt, sched, "SQL result", func() bool {
		return app.activeSQLTab().hasResult && len(app.sql.columns) > 0
	})
	return app, tt, sched, f
}

func sqlTableTestResult() QueryResult {
	return QueryResult{
		Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}, {Name: "descr", Type: "TEXT"}},
		Rows:    [][]string{{"7", "alpha"}, {"8", "beta"}},
	}
}

func sqlTableTestColumns() []TableColumn {
	return []TableColumn{{Name: "id", Type: "INTEGER", PK: true}, {Name: "descr", Type: "TEXT"}}
}

// TestSQLTableHeaderAndRowNumbers checks the header content (name and type) and the global row
// numbers: page 2 of 2-row pages starts at 3.
func TestSQLTableHeaderAndRowNumbers(t *testing.T) {
	app, tt, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())
	if !tt.HasText("alpha") {
		t.Fatalf("result did not render: %v", tt.Texts())
	}
	if !tt.HasText("INTEGER") || !tt.HasText("TEXT") {
		t.Errorf("header does not show the column types: %v", tt.Texts())
	}
	if !tt.HasText("#") {
		t.Errorf("the row-number header is missing: %v", tt.Texts())
	}

	app.activeSQLTab().result.Page = 2
	app.activeSQLTab().result.PageSize = 2
	tt.Frame()
	if _, ok := tt.Find("3"); !ok {
		t.Errorf("page 2 does not continue the numbering at 3: %v", tt.Texts())
	}
	if _, ok := tt.Find("4"); !ok {
		t.Errorf("page 2 does not number its second row 4: %v", tt.Texts())
	}
}

// TestSQLHeaderClickSelectsColumn covers the column selection model: a click selects the column,
// Shift extends the range, and the "#" header chooses the whole page.
func TestSQLHeaderClickSelectsColumn(t *testing.T) {
	app, tt, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	clickHeader(t, tt, "descr")
	if got := app.activeSQLTab().rows.SelectedColumns(); len(got) != 1 || got[0] != "descr" {
		t.Fatalf("clicking a header selected %v, want [descr]", got)
	}

	shiftClickHeader(t, tt, "id")
	got := app.activeSQLTab().rows.SelectedColumns()
	if len(got) != 2 || got[0] != "id" || got[1] != "descr" {
		t.Fatalf("Shift-clicking a header selected %v, want [id descr]", got)
	}

	if err := tt.Click("#"); err != nil {
		t.Fatalf("Click # header: %v", err)
	}
	tt.Frame()
	if got := app.activeSQLTab().rows.SelectedColumns(); len(got) != 2 {
		t.Fatalf("clicking the # header selected %v, want every column", got)
	}
}

// TestSQLHeaderMenuHides drives the header's right-click menu: Hide drops the column from the
// SELECT list, keeping the order of the others.
func TestSQLHeaderMenuHides(t *testing.T) {
	app, tt, sched, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	rightClickHeader(t, tt, "descr")
	for _, want := range []string{"隐藏列", "冻结", "取消冻结", "复制", "导出", "升序排序", "降序排序"} {
		if !menuContains(tt, want) {
			t.Fatalf("header menu is missing %q: %v", want, tt.Menu())
		}
	}
	if err := tt.ChooseMenuItem("隐藏列"); err != nil {
		t.Fatalf("Choose Hide Column: %v", err)
	}
	pump(t, tt, sched, "hidden column query", func() bool {
		return !strings.Contains(app.sql.baseStmt, "descr")
	})
	if !strings.Contains(strings.ToUpper(app.sql.baseStmt), `"ID"`) {
		t.Errorf("hiding a column changed the others: %q", app.sql.baseStmt)
	}
}

// TestSQLCanHideLastColumn guards Hide: the last column cannot be dropped, since the field picker
// reads the then empty selection as SELECT * and would show every column again.
func TestSQLCanHideLastColumn(t *testing.T) {
	res := QueryResult{Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}}, Rows: [][]string{{"7"}}}
	app, _, _, _ := newSQLTableTest(t, res, []TableColumn{{Name: "id", Type: "INTEGER", PK: true}})
	if app.canHideSQLColumn("id") {
		t.Fatalf("canHideSQLColumn(id) = true with a single result column")
	}
}

// TestSQLHeaderMenuHideKeepsOrder keeps the shown column order when Hide turns SELECT * into an
// explicit list: the result's order wins over the field picker's default order.
func TestSQLHeaderMenuHideKeepsOrder(t *testing.T) {
	res := QueryResult{
		Columns: []QueryColumn{{Name: "descr", Type: "TEXT"}, {Name: "event", Type: "TEXT"}, {Name: "id", Type: "INTEGER"}},
		Rows:    [][]string{{"alpha", "E1", "7"}},
	}
	columns := []TableColumn{
		{Name: "id", Type: "INTEGER", PK: true},
		{Name: "descr", Type: "TEXT"},
		{Name: "event", Type: "TEXT"},
	}
	app, tt, sched, _ := newSQLTableTest(t, res, columns)

	rightClickHeader(t, tt, "event")
	if err := tt.ChooseMenuItem("隐藏列"); err != nil {
		t.Fatalf("Choose Hide Column: %v", err)
	}
	pump(t, tt, sched, "hide keeps the shown order", func() bool {
		return strings.Contains(app.sql.baseStmt, `"descr", "id"`)
	})
}

// TestSQLHeaderMenuCopiesSelectedColumns covers the column menu's Copy: the selected columns, every
// row of the page, in the order shown, with the column names as the header.
func TestSQLHeaderMenuCopiesSelectedColumns(t *testing.T) {
	_, tt, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	clickHeader(t, tt, "descr")
	shiftClickHeader(t, tt, "id")
	rightClickHeader(t, tt, "descr")
	if err := tt.ChooseMenuItem("复制", "文本（TSV）"); err != nil {
		t.Fatalf("Choose Copy: %v", err)
	}
	tt.Frame()
	want := "id\tdescr\r\n7\talpha\r\n8\tbeta\r\n"
	if got := tt.Clipboard(); got != want {
		t.Errorf("clipboard = %q, want the selected columns of the page with header %q", got, want)
	}
}

// TestSQLHeaderMenuCopiesClickedColumnAfterRowSelection keeps the column menu acting on the clicked
// column: a row selection marks every column as chosen to mygo, but it is not a column selection.
func TestSQLHeaderMenuCopiesClickedColumnAfterRowSelection(t *testing.T) {
	_, tt, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	rowNo, ok := tt.Find("1")
	if !ok {
		t.Fatalf("row number 1 not found: %v", tt.Texts())
	}
	tt.ClickAt(rowNo.X+rowNo.W/2, rowNo.Y+rowNo.H/2)
	tt.Frame()

	rightClickHeader(t, tt, "descr")
	if err := tt.ChooseMenuItem("复制", "文本（TSV）"); err != nil {
		t.Fatalf("Choose Copy: %v", err)
	}
	tt.Frame()
	want := "descr\r\nalpha\r\nbeta\r\n"
	if got := tt.Clipboard(); got != want {
		t.Errorf("clipboard = %q, want only the clicked column of the page %q", got, want)
	}
}

// TestSQLHeaderMenuSorts checks that sorting is served by the backend: the menu writes the ORDER BY
// term and re-runs the query instead of sorting only the page.
func TestSQLHeaderMenuSorts(t *testing.T) {
	app, tt, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	rightClickHeader(t, tt, "descr")
	if err := tt.ChooseMenuItem("升序排序"); err != nil {
		t.Fatalf("Choose Sort By Ascending: %v", err)
	}
	if !strings.Contains(app.sql.orderBy, "descr ASC") {
		t.Fatalf("ORDER BY = %q, want a descr ASC term", app.sql.orderBy)
	}

	rightClickHeader(t, tt, "descr")
	if err := tt.ChooseMenuItem("降序排序"); err != nil {
		t.Fatalf("Choose Sort By Descending: %v", err)
	}
	if !strings.Contains(app.sql.orderBy, "descr DESC") || strings.Contains(app.sql.orderBy, "descr ASC") {
		t.Fatalf("ORDER BY = %q, want the direction replaced by descr DESC", app.sql.orderBy)
	}
}

// TestSQLHeaderMenuFreezes covers Freeze/Unfreeze: freezing pins a leading run of columns.
func TestSQLHeaderMenuFreezes(t *testing.T) {
	app, tt, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	rightClickHeader(t, tt, "descr")
	if err := tt.ChooseMenuItem("冻结"); err != nil {
		t.Fatalf("Choose Freeze: %v", err)
	}
	tt.Frame()
	if app.activeSQLTab().frozenCols != 2 {
		t.Fatalf("frozenCols = %d, want 2 (both data columns)", app.activeSQLTab().frozenCols)
	}
	cols := app.sqlResultColumns()
	for i, col := range cols {
		if !col.Frozen {
			t.Errorf("column %d (%q) is not frozen after Freeze", i, col.ID)
		}
	}

	rightClickHeader(t, tt, "descr")
	if err := tt.ChooseMenuItem("取消冻结"); err != nil {
		t.Fatalf("Choose Unfreeze: %v", err)
	}
	tt.Frame()
	if app.activeSQLTab().frozenCols != 0 {
		t.Fatalf("frozenCols = %d after Unfreeze, want 0", app.activeSQLTab().frozenCols)
	}
}

// TestSQLCellMenuCopiesBlock covers the cell right-click menu: Copy puts the column name and the
// cell on the clipboard, and the separate "with header" entries are gone.
func TestSQLCellMenuCopiesBlock(t *testing.T) {
	_, tt, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	tt.RightClick("alpha")
	tt.Frame()
	if menuContains(tt, "复制（含表头）") || menuContains(tt, "导出（含表头）") {
		t.Fatalf("cell menu still offers with-header entries: %v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("复制", "文本（TSV）"); err != nil {
		t.Fatalf("Choose Copy: %v", err)
	}
	tt.Frame()
	if got, want := tt.Clipboard(), "descr\r\nalpha\r\n"; got != want {
		t.Errorf("clipboard = %q, want %q", got, want)
	}
}

// TestSQLCellMenuCopiesDraggedBlock covers the spreadsheet box selection: dragging over cells and
// right-clicking inside the block copies exactly those cells.
func TestSQLCellMenuCopiesDraggedBlock(t *testing.T) {
	_, tt, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	start, ok := tt.Find("7")
	if !ok {
		t.Fatalf("cell 7 not found: %v", tt.Texts())
	}
	end, ok := tt.Find("beta")
	if !ok {
		t.Fatalf("cell beta not found: %v", tt.Texts())
	}
	tt.Press(start.X+start.W/2, start.Y+start.H/2)
	tt.Move(end.X+end.W/2, end.Y+end.H/2)
	tt.Frame()
	tt.Release(end.X+end.W/2, end.Y+end.H/2)
	tt.Frame()

	// Right-click inside the block: it stays chosen.
	tt.RightClick("alpha")
	tt.Frame()
	if err := tt.ChooseMenuItem("复制", "文本（TSV）"); err != nil {
		t.Fatalf("Choose Copy: %v", err)
	}
	tt.Frame()
	want := "id\tdescr\r\n7\talpha\r\n8\tbeta\r\n"
	if got := tt.Clipboard(); got != want {
		t.Errorf("clipboard = %q, want the dragged block with header %q", got, want)
	}
}

// TestSQLRowNumberMenuCopiesRow covers the "#" cell menu: one row, every data column.
func TestSQLRowNumberMenuCopiesRow(t *testing.T) {
	_, tt, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	tt.RightClick("1")
	tt.Frame()
	if err := tt.ChooseMenuItem("复制", "文本（TSV）"); err != nil {
		t.Fatalf("Choose Copy: %v", err)
	}
	tt.Frame()
	if got, want := tt.Clipboard(), "id\tdescr\r\n7\talpha\r\n"; got != want {
		t.Errorf("clipboard = %q, want %q", got, want)
	}
}

// TestSQLCellMenuFilters appends the cell value condition to WHERE.
func TestSQLCellMenuFilters(t *testing.T) {
	app, tt, sched, f := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	tt.RightClick("alpha")
	tt.Frame()
	if err := tt.ChooseMenuItem("筛选", "LIKE"); err != nil {
		t.Fatalf("Choose Filter: %v", err)
	}
	if got := app.sql.where; got != "descr LIKE '%alpha%'" {
		t.Fatalf("WHERE = %q, want the cell condition", got)
	}
	pump(t, tt, sched, "filtered query", func() bool {
		return strings.Contains(f.lastSQLStmt, "WHERE descr LIKE '%alpha%'")
	})
}

// TestSQLResultRowsUseCompactHeight guards the tighter result grid: rows use an explicit compact
// RowHeight instead of the native minimum (which carries vertical cell padding), and rows still render.
func TestSQLResultRowsUseCompactHeight(t *testing.T) {
	app, tt, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	var nativeRow float32
	view := myui.NewTester(func(c *myui.Context) { nativeRow = c.Theme().Space(8) }, 200, 100)
	view.Frame()

	if app.activeSQLTab().rows.RowHeight <= 0 {
		t.Fatalf("RowHeight = %v, want a positive compact row height", app.activeSQLTab().rows.RowHeight)
	}
	if app.activeSQLTab().rows.RowHeight >= nativeRow {
		t.Errorf("RowHeight = %v, want less than the native row minimum %v", app.activeSQLTab().rows.RowHeight, nativeRow)
	}
	if !tt.HasText("alpha") || !tt.HasText("beta") {
		t.Errorf("result rows did not render with the compact height: %v", tt.Texts())
	}
}

// TestSQLCellsStyleLeavesRowsUnpainted guards the single-column selection look: choosing a column
// marks every row as chosen, so the row color must stay transparent for only the column to show.
func TestSQLCellsStyleLeavesRowsUnpainted(t *testing.T) {
	app, _, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	var style myui.CellsStyle
	view := myui.NewTester(func(c *myui.Context) { style = app.sqlCellsStyle(c.Theme()) }, 200, 100)
	view.Frame()

	if style.Row != myui.Transparent {
		t.Errorf("CellsStyle.Row = %v, want Transparent so a chosen column does not tint every row", style.Row)
	}
	if style.Cell == myui.Transparent {
		t.Errorf("CellsStyle.Cell is transparent; the chosen block would not show")
	}
	if style.Stripe == myui.Transparent {
		t.Errorf("CellsStyle.Stripe is transparent; zebra rows would not show")
	}
}

// TestEncodeSQLTSV keeps the clipboard format Excel-friendly: a header row, CRLF rows, tab columns,
// no value ever spanning two cells.
func TestEncodeSQLTSV(t *testing.T) {
	cols := []QueryColumn{{Name: "a"}, {Name: "b"}}
	rows := [][]string{{"1", "x\ty"}, {"2", "line\nbreak"}}
	want := "a\tb\r\n1\tx y\r\n2\tline break\r\n"
	if got := encodeSQLTSV(cols, rows); got != want {
		t.Fatalf("TSV = %q, want %q", got, want)
	}
}

// rightClickHeader opens a column header's context menu at the header text, clear of the resize
// grip and the menu button.
func rightClickHeader(t *testing.T, tt *myui.Tester, name string) {
	t.Helper()
	r, ok := tt.Find(name)
	if !ok {
		t.Fatalf("header %q not found: %v", name, tt.Texts())
	}
	tt.RightClickAt(r.X+r.W/3, r.Y+r.H/2)
	tt.Frame()
}

// TestSQLHeaderMenuButtonOpensMenu covers the header's menu affordance: it opens the same menu as a
// right-click, and clicking it does not move the column.
func TestSQLHeaderMenuButtonOpensMenu(t *testing.T) {
	app, tt, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())
	before := append([]string(nil), app.activeSQLTab().rows.Columns.Order...)

	if err := tt.Click("列菜单"); err != nil {
		t.Fatalf("Click column menu button: %v", err)
	}
	tt.Frame()
	if !menuContains(tt, "隐藏列") {
		t.Fatalf("the header menu button did not open the menu: %v", tt.Menu())
	}
	tt.CloseMenu()
	tt.Frame()
	if got := app.activeSQLTab().rows.Columns.Order; !slices.Equal(got, before) {
		t.Errorf("opening the header menu moved the columns: %v -> %v", before, got)
	}
}

// TestSQLRowNumberHeaderCopiesPage covers the "#" header menu: the whole page, every data column.
func TestSQLRowNumberHeaderCopiesPage(t *testing.T) {
	_, tt, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	if err := tt.RightClick("#"); err != nil {
		t.Fatalf("RightClick # header: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("复制", "文本（TSV）"); err != nil {
		t.Fatalf("Choose Copy: %v", err)
	}
	tt.Frame()
	want := "id\tdescr\r\n7\talpha\r\n8\tbeta\r\n"
	if got := tt.Clipboard(); got != want {
		t.Errorf("clipboard = %q, want the whole page with header %q", got, want)
	}
}

// TestSQLColumnDragWritesSelectOrder keeps the dragged column order and the query one thing: moving
// a header writes the new order into the SELECT list and re-runs.
func TestSQLColumnDragWritesSelectOrder(t *testing.T) {
	app, tt, sched, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	r, ok := tt.Find("descr")
	if !ok {
		t.Fatalf("header descr not found: %v", tt.Texts())
	}
	tt.Press(r.X+r.W/3, r.Y+r.H/2)
	tt.Move(r.X-80, r.Y+r.H/2)
	tt.Frame()
	tt.Release(r.X-80, r.Y+r.H/2)
	tt.Frame()

	pump(t, tt, sched, "dragged SELECT order", func() bool {
		return strings.HasPrefix(app.sql.baseStmt, `SELECT "descr", "id"`)
	})
}

// TestSQLDividerDoubleClickFitsAllColumns covers Excel's autofit: with the whole table chosen, a
// double click on any column divider fits every column to its data on the page.
func TestSQLDividerDoubleClickFitsAllColumns(t *testing.T) {
	res := QueryResult{
		Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}, {Name: "descr", Type: "TEXT"}},
		Rows:    [][]string{{"7", "a much longer value than any header"}},
	}
	app, tt, _, _ := newSQLTableTest(t, res, sqlTableTestColumns())

	if err := tt.Click("#"); err != nil {
		t.Fatalf("Click # header: %v", err)
	}
	tt.Frame()

	idRect, ok := tt.Find("id")
	if !ok {
		t.Fatalf("id header not found: %v", tt.Texts())
	}
	descrRect, ok := tt.Find("descr")
	if !ok {
		t.Fatalf("descr header not found: %v", tt.Texts())
	}
	// The divider is the boundary between the two header cells, in the table's resize grip.
	x, y := descrRect.X-2, idRect.Y+idRect.H/2
	before, _ := app.activeSQLTab().rows.Columns.Widths["descr"]

	tt.ClickAt(x, y)
	tt.ClickAt(x, y) // two presses at once: the table sees a double click
	for range 4 {
		tt.Frame()
	}

	after, ok := app.activeSQLTab().rows.Columns.Widths["descr"]
	if !ok {
		t.Fatalf("autofit wrote no width for descr")
	}
	if after < before+50 {
		t.Fatalf("descr width = %v, want it fitted to its long value (was %v)", after, before)
	}
	if min := app.sqlResultColumns()[2].Width; after < min {
		t.Errorf("descr width %v is below its header width %v", after, min)
	}
}

// TestSQLDividerDoubleClickNeedsWholeTable guards the autofit gate: choosing one row also marks
// every column chosen (that is what Cells.All means), so the divider double-click must still fit
// only that column then.
func TestSQLDividerDoubleClickNeedsWholeTable(t *testing.T) {
	res := QueryResult{
		Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}, {Name: "descr", Type: "TEXT"}},
		Rows:    [][]string{{"7", "a much longer value than any header"}, {"8", "short"}},
	}
	app, tt, _, _ := newSQLTableTest(t, res, sqlTableTestColumns())

	// Choose the first row from its "#" cell, not the whole table from the header.
	rowNo, ok := tt.Find("1")
	if !ok {
		t.Fatalf("row number 1 not found: %v", tt.Texts())
	}
	tt.ClickAt(rowNo.X+rowNo.W/2, rowNo.Y+rowNo.H/2)
	tt.Frame()

	idRect, ok := tt.Find("id")
	if !ok {
		t.Fatalf("id header not found: %v", tt.Texts())
	}
	descrRect, ok := tt.Find("descr")
	if !ok {
		t.Fatalf("descr header not found: %v", tt.Texts())
	}
	x, y := descrRect.X-2, idRect.Y+idRect.H/2
	tt.ClickAt(x, y)
	tt.ClickAt(x, y)
	for range 4 {
		tt.Frame()
	}

	// The grip at the boundary belongs to "id": its own fit may write that one width, but the
	// autofit must not reach the other columns.
	if _, ok := app.activeSQLTab().rows.Columns.Widths["id"]; !ok {
		t.Fatalf("the divider double-click did not fit its own column")
	}
	if w, ok := app.activeSQLTab().rows.Columns.Widths["descr"]; ok {
		t.Fatalf("descr width = %v after selecting one row; the divider fit must not fit the whole table", w)
	}
}

// TestSQLOrderWithColumnSortKeepsExpressions guards the header sort's rewrite: only the term of
// the clicked column changes, so an ORDER BY expression survives as written.
func TestSQLOrderWithColumnSortKeepsExpressions(t *testing.T) {
	cases := []struct{ orderBy, name, dir, want string }{
		{"lower(name) DESC", "id", "ASC", "lower(name) DESC, id ASC"},
		{"descr DESC, id ASC", "descr", "ASC", "id ASC, descr ASC"},
		{"", "id", "DESC", "id DESC"},
	}
	for _, tc := range cases {
		if got := sqlOrderWithColumnSort(tc.orderBy, tc.name, tc.dir); got != tc.want {
			t.Errorf("sqlOrderWithColumnSort(%q, %q, %q) = %q, want %q", tc.orderBy, tc.name, tc.dir, got, tc.want)
		}
	}
}

// TestSQLCellFilterQuotesDataValues guards the cell filter: a cell value is data even when it looks
// like SQL (NULL, (ok)), keeps its spaces, and an existing top-level OR is wrapped before AND is appended.
func TestSQLCellFilterQuotesDataValues(t *testing.T) {
	res := QueryResult{
		Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}, {Name: "descr", Type: "TEXT"}},
		Rows:    [][]string{{"7", "NULL"}, {"8", "(ok)"}, {"9", " spaced "}},
	}
	app, tt, sched, _ := newSQLTableTest(t, res, sqlTableTestColumns())

	app.sql.where = "descr = 'a' OR descr = 'b'"
	app.filterSQLCell(1, 0, "=")
	if got, want := app.sql.where, "(descr = 'a' OR descr = 'b') AND descr = 'NULL'"; got != want {
		t.Errorf("WHERE with top-level OR = %q, want %q", got, want)
	}

	app.sql.where = "id > 1 AND descr = 'a'"
	app.filterSQLCell(1, 0, "=")
	if got, want := app.sql.where, "id > 1 AND descr = 'a' AND descr = 'NULL'"; got != want {
		t.Errorf("WHERE without top-level OR = %q, want %q", got, want)
	}

	app.sql.where = "id = 1 OR (descr = 'a' OR descr = 'b')"
	app.filterSQLCell(1, 0, "=")
	if got, want := app.sql.where, "(id = 1 OR (descr = 'a' OR descr = 'b')) AND descr = 'NULL'"; got != want {
		t.Errorf("WHERE with nested OR = %q, want %q", got, want)
	}

	app.sql.where = "descr = 'x OR y'"
	app.filterSQLCell(1, 0, "=")
	if got, want := app.sql.where, "descr = 'x OR y' AND descr = 'NULL'"; got != want {
		t.Errorf("WHERE with OR in a string = %q, want %q", got, want)
	}

	app.sql.where = ""
	app.filterSQLCell(1, 1, "=")
	if got, want := app.sql.where, "descr = '(ok)'"; got != want {
		t.Errorf("WHERE = %q, want %q", got, want)
	}

	app.sql.where = ""
	app.filterSQLCell(1, 2, "=")
	if got, want := app.sql.where, "descr = ' spaced '"; got != want {
		t.Errorf("WHERE = %q, want %q (the value's spaces kept)", got, want)
	}

	app.sql.where = ""
	app.filterSQLCell(1, 0, "LIKE")
	if got, want := app.sql.where, "descr LIKE '%NULL%'"; got != want {
		t.Errorf("WHERE = %q, want %q", got, want)
	}

	pump(t, tt, sched, "filtered queries", func() bool {
		return !app.activeSQLTab().running && app.sql.filterDue.IsZero()
	})
}

// TestSQLWidthLooksFitted guards the fit detection's tolerance.
func TestSQLWidthLooksFitted(t *testing.T) {
	cases := []struct {
		width, want float32
		wantFit     bool
	}{
		{120, 120, true},
		{125, 120, true},
		{113, 120, true},
		{140, 120, false},
		{96, 120, false},
		{120, 0, false},
	}
	for _, tc := range cases {
		if got := sqlWidthLooksFitted(tc.width, tc.want); got != tc.wantFit {
			t.Errorf("sqlWidthLooksFitted(%v, %v) = %v, want %v", tc.width, tc.want, got, tc.wantFit)
		}
	}
}

// TestSQLColumnWidthsFitHeaders guards "the whole title always shows": every data column starts at
// its measured header width (icon, name, type, menu button and gaps included), and that width is
// its minimum too.
func TestSQLColumnWidthsFitHeaders(t *testing.T) {
	app, _, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())

	// Measure the titles inside a build pass: the context measures text only while the frame builds.
	var need []float32
	view := myui.NewTester(func(c *myui.Context) {
		need = need[:0]
		for _, col := range app.activeSQLTab().result.Columns {
			need = append(need, app.sqlHeaderWidth(c, col.Name, col.Type))
		}
	}, 100, 100)
	view.Frame()

	for i, col := range app.sqlResultColumns()[1:] {
		if col.Width != col.MinWidth {
			t.Errorf("column %q width = %v, min = %v; want the header width as both", col.ID, col.Width, col.MinWidth)
		}
		if i < len(need) && col.Width < need[i] {
			t.Errorf("column %q width = %v, narrower than its whole header's %v DIPs", col.ID, col.Width, need[i])
		}
	}
}

// TestSQLRowNumberWidthFollowsDigits guards the "#" column's width: it grows with the widest row
// number of the page and still shows it.
func TestSQLRowNumberWidthFollowsDigits(t *testing.T) {
	app, tt, _, _ := newSQLTableTest(t, sqlTableTestResult(), sqlTableTestColumns())
	oneDigit := app.sqlResultColumns()[0].Width

	rows := make([][]string, 12)
	for i := range rows {
		rows[i] = []string{strconv.Itoa(i + 1), "x"}
	}
	app.activeSQLTab().result.Rows, app.activeSQLTab().result.Page, app.activeSQLTab().result.PageSize = rows, 1, 12
	tt.Frame()
	twoDigits := app.sqlResultColumns()[0].Width
	if twoDigits <= oneDigit {
		t.Fatalf("row-number width = %v for 12 rows, want more than %v", twoDigits, oneDigit)
	}
	if _, ok := tt.Find("12"); !ok {
		t.Errorf("the last row number of the page does not show: %v", tt.Texts())
	}

	rows = make([][]string, 120)
	for i := range rows {
		rows[i] = []string{strconv.Itoa(i + 1), "x"}
	}
	app.activeSQLTab().result.Rows, app.activeSQLTab().result.Page, app.activeSQLTab().result.PageSize = rows, 1, 120
	tt.Frame()
	threeDigits := app.sqlResultColumns()[0].Width
	if threeDigits <= twoDigits {
		t.Fatalf("row-number width = %v for 120 rows, want more than %v", threeDigits, twoDigits)
	}
}

// clickHeader clicks a column header's center, clear of the resize grip and the menu button.
func clickHeader(t *testing.T, tt *myui.Tester, name string) {
	t.Helper()
	r, ok := tt.Find(name)
	if !ok {
		t.Fatalf("header %q not found: %v", name, tt.Texts())
	}
	tt.ClickAt(r.X+r.W/3, r.Y+r.H/2)
	tt.Frame()
}

// shiftClickHeader extends the column selection to another header.
func shiftClickHeader(t *testing.T, tt *myui.Tester, name string) {
	t.Helper()
	r, ok := tt.Find(name)
	if !ok {
		t.Fatalf("header %q not found: %v", name, tt.Texts())
	}
	tt.ClickAtWith(myui.Shift, r.X+r.W/3, r.Y+r.H/2)
	tt.Frame()
}

// menuContains reports whether the open menu offers an item.
func menuContains(tt *myui.Tester, want string) bool {
	for _, item := range tt.Menu() {
		if item == want {
			return true
		}
	}
	return false
}
