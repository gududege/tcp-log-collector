package ui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"

	"tcp-log-collector/internal/protocols/protocol_a"
)

// Defaults for the SQL query page (valid only for this session; not written to config.json).
const (
	defaultSQLTable   = protocol_a.TableName
	defaultSQLOrderBy = "id DESC"
	defaultSQLLimit   = 100
	// sqlAutoRefreshOff is the "off" option value of the auto-refresh dropdown (0 seconds).
	sqlAutoRefreshOff = "0s"
	// sqlAutoRefreshCustom is the initial value of the custom-seconds input for auto-refresh.
	sqlAutoRefreshCustom = "10"
	sqlFilterDebounce    = 400 * time.Millisecond
	sqlHeartbeat         = 250 * time.Millisecond
	// sqlMetaRetry is the retry interval after table metadata loading fails.
	sqlMetaRetry = 2 * time.Second
)

// The result table's first column is the spreadsheet-like row number: its ID is not a column name,
// so a result column can never collide with it. Every column's width is measured from its header
// (see refreshSQLColumnWidths); the constants are the fallbacks for a table built without a theme.
const (
	sqlRowNumberID            = "__row__"
	sqlRowNumberTitle         = "#"
	sqlRowNumberWidth float32 = 60
	sqlColumnWidth    float32 = 170
	sqlColumnMinWidth float32 = 80
)

// sqlAutoRefreshPresets are the preset intervals of the auto-refresh dropdown (0s means off).
var sqlAutoRefreshPresets = []string{"0s", "2s", "5s", "10s", "30s", "60s", "300s"}

// sqlStatementEditorState is the modal SQL editor opened from the button left of the SQL statement input.
type sqlStatementEditorState struct {
	open  bool
	draft string
}

type sqlExplorerState struct {
	loaded bool

	fileSel  string
	tableSel string
	tables   []string

	// SELECT field multi-select: selectAll (or no selected fields) means `*`;
	// selectedFields stores the column names explicitly checked by the user,
	// fieldOrder is the order the fields are listed in — in the picker and in
	// the SELECT list alike — and an empty order means the default (primary key
	// first, then by name). fieldsList is the picker's draggable list.
	selectAll      bool
	selectedFields map[string]bool
	fieldOrder     []string
	fieldsOpen     bool
	fieldsList     myui.ListState

	// Table metadata is cached by "database file + table name": metaKey is the key of the most recent load (or load attempt),
	// metaTable is the table that the column info actually belongs to, and metaOK indicates that this load succeeded (column info is usable).
	// After a failed load, frames before metaRetry do not retry, avoiding a database query on every frame.
	columns     []TableColumn
	metaKey     string
	metaTable   string
	metaOK      bool
	metaRetry   time.Time
	metaLoading bool

	where   string
	orderBy string

	// limit is the input text, limitApplied is the most recently validated value (rows per page).
	limit        string
	limitApplied int
	limitErr     string

	page  int
	total int64

	// autoRefreshSel is the selected value of the auto-refresh dropdown (0s/2s/.../custom),
	// autoRefreshCustom is the seconds input when "custom" is selected, and autoRefreshEvery is the effective interval.
	autoRefreshSel    string
	autoRefreshCustom string
	autoRefreshEvery  time.Duration

	// stmt is the complete SQL in the editor (including the LIMIT/OFFSET paging tail); baseStmt is
	// the body handed to the backend for paged execution (with the paging tail removed). Both stay in sync with the query bar in real time.
	stmt     string
	baseStmt string

	// frozenCols is the number of leading data columns pinned while the rest scroll sideways;
	// the "#" row-number column is always pinned.
	frozenCols int
	// colSelAnchor is the column a Shift-click on a header extends the column selection from.
	colSelAnchor string
	// pendingColumnSelect is a column selection requested from a header click: the Table must be
	// built before SelectColumns can resolve the column positions.
	pendingColumnSelect *sqlColumnSelect
	// columnOrder is the column order last written back to the SELECT list, so a native column
	// drag is detected once instead of every frame.
	columnOrder []string
	// headerMenus holds the open flag of each column header's menu button, by column ID.
	headerMenus map[string]*bool

	// colWidths is each result column's default width, measured so its whole header fits; it is
	// also the column's minimum, so a resize can never squeeze the title. rowNumberWidth is the "#"
	// column's width for the widest row number of the current page. headerWidths caches the
	// measurements and widthKey identifies the font metrics they were taken with.
	colWidths      []float32
	headerWidths   map[string]float32
	widthKey       string
	rowNumberWidth float32
	// lastWidths snapshots the table's column widths and column set, so a double-click fit of one
	// column can be told from a manual resize and extended to every column.
	lastWidths map[string]float32
	widthCols  string
	// parseWarn indicates the editor statement cannot be fully mapped back to the query bar (custom SQL written by the user).
	parseWarn bool
	// filterResetPage records whether to return to the first page when the debounced query fires.
	filterResetPage bool

	complete   sqlCompletionState
	sortPicker sqlSortPickerState
	filter     sqlFilterState
	queries    sqlQueriesState
	stmtEditor sqlStatementEditorState

	result    QueryResult
	hasResult bool
	rows      myui.ListState
	err       string

	// resultSelection is the native Table's cell selection; cleared on new results/page change/table change/file change.
	resultSelection myui.Selection[int]

	running   bool
	lastRun   time.Time
	filterDue time.Time
	jumpPage  string
}

// sqlExplorerView builds a dbx-style read-only query workbench: a top card for "query conditions + statement"
// and a bottom card for "query results", both with outer borders and only a small gap between them.
func (a *App) sqlExplorerView(c *myui.Context) {
	a.initSQLExplorer()
	a.refreshSQLMetadata()

	t := c.Theme()
	myui.Column(c).Fill().Grow(1).Gap(t.Space(1.5)).Children(func() {
		// Top card: query condition grid and SQL statement input (including parse hints/errors).
		myui.Column(c).FillWidth().Padding(t.Space(2), t.Space(2.5)).Gap(t.Space(1.5)).
			Background(t.Surface).Border(1, t.Border).Radius(t.Radius).Children(func() {
			a.sqlQueryGrid(c)
			a.sqlStatementInput(c)
			a.sqlStatusLine(c)
		})
		// Bottom card: result table (column types are in its header) and pager (including the merged query status).
		myui.Column(c).Fill().Grow(1).Padding(t.Space(2), t.Space(2.5)).Gap(t.Space(1)).
			Background(t.Surface).Border(1, t.Border).Radius(t.Radius).Children(func() {
			a.sqlResultPane(c)
		})

		c.After(sqlHeartbeat)
		a.maybeAutoRefreshSQL()
	})

	a.sqlSaveQueryDialog(c)
	a.sqlDeleteQueryDialog(c)
	a.sqlStatementEditorDialog(c)
}

// sqlLabelWidth is the unified label column width for the first three rows of the SQL page (scaled by the theme font size).
// 6.5rem accommodates the English "Database file" / "SQL statement" while ensuring
// the three-column grid still displays fully at the minimum window width.
func sqlLabelWidth(c *myui.Context) float32 { return c.Theme().Rem(6.5) }

// sqlQueryGrid renders the first two rows: a 3-column grid; the first row is "database file / data table"
// (third column left empty), and the second row is "fields / WHERE / ORDER BY"; columns are equal width and
// controls stretch with the column width up to the grid's own measure (see below). The per-page row count
// LIMIT is in the pager below, next to the page buttons.
func (a *App) sqlQueryGrid(c *myui.Context) {
	s := &a.sql
	t := c.Theme()
	if s.fileSel == "" {
		s.fileSel = a.t(followOption)
	}
	labelWidth := sqlLabelWidth(c)

	var fieldsAnchor myui.Element
	// The query conditions are a form, not data: past this width the controls stop growing
	// instead of stretching into a row of very wide dropdowns on a wide screen. The grid already
	// fits the minimum window width, so only wider windows see the cap; the statement input and
	// the result table below still fill the page.
	myui.Grid(c).FillWidth().Columns(3).Gap(t.Space(1.5)).MaxWidth(t.Rem(72)).Children(func() {
		a.sqlFileCell(c, labelWidth)
		a.sqlTableCell(c, labelWidth)
		// Leave the first row's third column empty as a placeholder: the field selector moves to the second row's first column.
		myui.Spacer(c)
		fieldsAnchor = a.sqlFieldsCell(c, labelWidth)
		a.sqlWhereCell(c, labelWidth)
		a.sqlOrderCell(c, labelWidth)
	})
	a.sqlFieldsPicker(c, fieldsAnchor)
}

// sqlFileCell renders the first row's first column: database file selection.
func (a *App) sqlFileCell(c *myui.Context, labelWidth float32) {
	s := &a.sql
	fileOptions := append([]string{a.t(followOption)}, dbFileNames(a.dash.files)...)
	optionInline(c, labelWidth, a.t(Label_Field_DBFile), func() myui.Element {
		file := myui.Select(c, &s.fileSel, fileOptions).FillWidth().
			Label(a.t(Label_Field_DBFile))
		if file.Changed() {
			a.sqlFileChanged()
		}
		return file
	})
}

// sqlTableCell renders the first row's second column: data table selection.
func (a *App) sqlTableCell(c *myui.Context, labelWidth float32) {
	s := &a.sql
	tableOptions := s.tables
	if len(tableOptions) == 0 {
		tableOptions = []string{defaultSQLTable}
	}
	optionInline(c, labelWidth, a.t(Label_Field_SQLTable), func() myui.Element {
		table := myui.Select(c, &s.tableSel, tableOptions).FillWidth().
			Label(a.t(Label_Field_SQLTable))
		if table.Changed() {
			a.sqlTableChanged()
		}
		return table
	})
}

// sqlWhereCell renders the second row's first column: the WHERE input.
func (a *App) sqlWhereCell(c *myui.Context, labelWidth float32) {
	s := &a.sql
	var whereField, whereInput myui.Element
	whereKey := fmt.Sprintf("sql-where-%d", s.complete.whereEpoch)
	optionInline(c, labelWidth, a.t(Label_Field_SQLWhere), func() myui.Element {
		whereField, whereInput, _ = a.sqlQueryField(c, sqlFieldPickerOptions{
			Key: whereKey, Label: a.t(Label_Field_SQLWhere), Value: &s.where,
			Picker: "where", Icon: lucide.ListFilter,
		})
		return whereField
	})
	a.sqlCompletionField(c, "where", whereField, whereInput, &s.where, -1)
	a.sqlFilterPopover(c, whereField)
	if whereInput.Submitted() {
		a.runSQL(true)
	}
}

// sqlOrderCell renders the second row's second column: the ORDER BY input.
func (a *App) sqlOrderCell(c *myui.Context, labelWidth float32) {
	s := &a.sql
	var orderField, orderInput myui.Element
	orderKey := fmt.Sprintf("sql-order-%d", s.complete.orderEpoch)
	optionInline(c, labelWidth, a.t(Label_Field_SQLOrderBy), func() myui.Element {
		orderField, orderInput, _ = a.sqlQueryField(c, sqlFieldPickerOptions{
			Key: orderKey, Label: a.t(Label_Field_SQLOrderBy), Placeholder: defaultSQLOrderBy,
			Value: &s.orderBy, Picker: "order", Icon: lucide.ArrowUpDown,
		})
		return orderField
	})
	a.sqlCompletionField(c, "order", orderField, orderInput, &s.orderBy, -1)
	a.sqlSortPicker(c, orderField, &s.orderBy)
	if orderInput.Submitted() {
		a.runSQL(true)
	}
}

// sqlStatusLine shows the statement parse hint and query errors (inside the top card, occupying space only when there is content).
// Query status (elapsed time/column count/row count/page number) is merged into the left side of the pager, see sqlPager.
func (a *App) sqlStatusLine(c *myui.Context) {
	s := &a.sql
	t := c.Theme()
	errText := s.limitErr
	if errText == "" {
		errText = s.err
	}
	if !s.parseWarn && errText == "" {
		return
	}
	if s.parseWarn {
		mutedText(c, a.t(Hint_SQLParseFailed)).FontSize(t.FontSize - 2).Wrap()
	}
	if errText != "" {
		myui.Text(c, errText).FontSize(t.FontSize - 1).TextColor(t.Danger).
			Role(myui.RoleAlert).Wrap()
	}
}

// sqlStatementInput renders the third row: a field group on the left (label + single-line SQL statement input,
// stretchable, minimum Rem(14)), and a "load / save / refresh / auto-refresh" button group on the right.
// Same flex mode as the Log Viewer top toolbar: the button group is Shrink(0) and renders at its actual full
// width, never compressed; when the window narrows, the statement input shrinks first, down to its minimum width.
// No fixed-width prediction or horizontal scroll wrapping is used anymore, structurally eliminating scrollbars.
func (a *App) sqlStatementInput(c *myui.Context) {
	s := &a.sql
	t := c.Theme()
	var input, field myui.Element
	row := myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1.5))
	row.Children(func() {
		optionInline(c, sqlLabelWidth(c), a.t(Label_Field_SQLStatement), func() myui.Element {
			var editBtn myui.Element
			field, editBtn, input = a.sqlQueryFieldFrame(c, "sql-statement", lucide.SquarePen, a.t(Label_Button_EditSQL), func() myui.Element {
				return myui.TextInputBase(c, &s.stmt).FontSize(12).Grow(1).
					Placeholder("SELECT * FROM ...").
					Label(a.t(Label_Field_SQLStatement))
			})
			if editBtn.Clicked() {
				a.openSQLStatementEditor()
			} else if field.Clicked() {
				input.Focus()
			}
			if input.Focused() {
				field.Border(1, t.Accent)
			}
			return field
		}).Grow(1).Shrink(1).MinWidth(t.Rem(14))

		// The button group keeps its own width and is not compressed; when the window is too narrow, the statement input shrinks to make room.
		myui.Row(c).Gap(t.Space(1.5)).AlignItems(myui.Center).Shrink(0).Children(func() {
			a.sqlLoadButton(c)
			save := compactActionButton(c, a.t(Label_Button_SaveQuery)).
				Disabled(strings.TrimSpace(s.stmt) == "" || s.queries.saving)
			if save.Clicked() {
				a.openSaveQueryDialog()
			}
			refresh := compactActionButton(c, a.t(Label_Button_Refresh)).
				Disabled(s.running).Busy(s.running)
			if refresh.Clicked() {
				a.runSQL(true)
			}
			a.sqlAutoRefreshField(c)
		})
	})
	if c.Shortcut(myui.Ctrl, myui.KeyEnter) && !s.running {
		a.runSQL(true)
	}
	if input.Submitted() {
		a.runSQL(true)
	}
	a.sqlCompletionField(c, "stmt", field, input, &s.stmt, len([]rune(s.stmt)))
}

// openSQLStatementEditor opens the modal SQL editor with the statement formatted one clause per line.
func (a *App) openSQLStatementEditor() {
	e := &a.sql.stmtEditor
	e.draft = formatSQLStatement(a.sql.stmt)
	e.open = true
	a.sql.complete.open = false
}

// applySQLStatementEditor collapses the edited statement back to the single-line statement bar and executes it.
func (a *App) applySQLStatementEditor() {
	e := &a.sql.stmtEditor
	stmt := collapseSQLStatement(e.draft)
	if stmt == "" {
		return
	}
	a.sql.stmt = stmt
	e.open = false
	e.draft = ""
	a.sqlEditorChanged()
	a.runSQL(true)
}

// sqlStatementEditorDialog draws the modal SQL editor: a multiline monospace TextArea with Cancel / OK.
func (a *App) sqlStatementEditorDialog(c *myui.Context) {
	e := &a.sql.stmtEditor
	if !e.open {
		return
	}
	t := c.Theme()
	dialogWidth := float32(720)
	if w, _ := c.Size(); w > 120 && dialogWidth > w-80 {
		dialogWidth = w - 80
	}
	myui.Modal(c, &e.open, func() {
		myui.Column(c).Width(dialogWidth).Gap(10).Children(func() {
			myui.Text(c, a.t(Label_Dialog_EditSQL)).FontSize(14).Bold()
			area := myui.TextArea(c, &e.draft).Lines(8, 16).Font("monospace").FontSize(12).
				FillWidth().Placeholder("SELECT * FROM ...").
				Label(a.t(Label_Field_SQLStatement)).AutoFocus()
			if area.Focused() {
				area.Border(1, t.Accent)
			}
			myui.Row(c).FillWidth().Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
				myui.Spacer(c).Grow(1)
				if myui.Button(c, a.t(Label_Button_Cancel)).Clicked() {
					e.open = false
					e.draft = ""
				}
				ok := myui.PrimaryButton(c, a.t(Label_Button_OK)).
					Border(1, t.AccentPressed).
					Disabled(strings.TrimSpace(e.draft) == "")
				if ok.Clicked() {
					a.applySQLStatementEditor()
				}
			})
		})
	})
}

// sqlAutoRefreshField renders the auto-refresh dropdown: off by default (0s), with preset intervals or
// custom seconds available (a seconds input appears next to it when "custom" is selected).
// A clock icon + tooltip replaces a visible text label, leaving width for the statement input on the same row.
func (a *App) sqlAutoRefreshField(c *myui.Context) {
	s := &a.sql
	t := c.Theme()
	options := append([]string{}, sqlAutoRefreshPresets...)
	options = append(options, a.t(Label_Option_Custom))
	myui.Row(c).Gap(t.Space(1.5)).AlignItems(myui.Center).Shrink(0).Children(func() {
		myui.Icon(c, lucide.Clock()).Size(14, 14).TextColor(t.TextMuted).
			Tooltip(a.t(Label_Field_AutoRefresh))
		sel := myui.Select(c, &s.autoRefreshSel, options).
			Width(t.Rem(6)).Label(a.t(Label_Field_AutoRefresh))
		if sel.Changed() {
			a.applySQLAutoRefreshSelection()
		}
		if matchesAnyTranslation(Label_Option_Custom, s.autoRefreshSel) {
			custom := myui.TextInput(c, &s.autoRefreshCustom).Width(t.Rem(4)).
				Placeholder("s").Label(a.t(Label_Field_AutoRefreshSeconds)).
				Transition(motionFade)
			if custom.Changed() || custom.Submitted() {
				a.applySQLAutoRefreshSelection()
			}
		}
	})
}

// applySQLAutoRefreshSelection parses the dropdown/custom input into a refresh interval (0 = off).
func (a *App) applySQLAutoRefreshSelection() {
	s := &a.sql
	next := sqlAutoRefreshInterval(s.autoRefreshSel, s.autoRefreshCustom)
	if next == s.autoRefreshEvery {
		return
	}
	s.autoRefreshEvery = next
	// Restart the timer immediately after an interval change, so the next heartbeat refreshes at the new interval.
	s.lastRun = time.Time{}
}

// sqlAutoRefreshInterval parses the auto-refresh dropdown value and custom seconds.
func sqlAutoRefreshInterval(sel, custom string) time.Duration {
	if matchesAnyTranslation(Label_Option_Custom, sel) {
		n, err := strconv.Atoi(strings.TrimSpace(custom))
		if err != nil || n <= 0 {
			return 0
		}
		return time.Duration(n) * time.Second
	}
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(sel), "s"))
	if err != nil || n <= 0 {
		return 0
	}
	return time.Duration(n) * time.Second
}

// sqlResultPane renders the result table and pager. Column types are shown in the header instead of
// a separate line below the table.
func (a *App) sqlResultPane(c *myui.Context) {
	s := &a.sql
	t := c.Theme()
	myui.Column(c).Fill().Grow(1).Gap(t.Space(1)).Children(func() {
		switch {
		case !s.hasResult:
			emptyState(c, lucide.Table2(), a.t(Hint_SQLExplorer), "", nil)
		case len(s.result.Rows) == 0:
			emptyState(c, lucide.Table2(), a.t(Hint_SQLNoRows), "", nil)
		default:
			// Widths come from the headers, so a column never truncates its title and the default
			// width is exactly that; the row-number column follows the page's widest number.
			a.refreshSQLColumnWidths(c)
			cols := a.sqlResultColumns()
			s.rows.Selection = &s.resultSelection
			s.rows.CellSelect = true
			// Wide results build only the columns in view; every result column has a width.
			s.rows.VirtualColumns = true
			s.rows.CellsStyle = a.sqlCellsStyle(t)
			s.rows.HeaderCell = func(cell myui.Element, col int) { a.sqlHeaderCell(c, cell, col) }
			s.rows.HeaderMenu = func(m *myui.Menu, col int) { a.sqlHeaderMenu(c, m, col) }
			s.rows.CellMenu = func(m *myui.Menu, row, col int) { a.sqlCellMenu(c, m, row, col) }
			s.rows.Label = func(row int) string {
				if row < 0 || row >= len(s.result.Rows) {
					return ""
				}
				return strings.Join(s.result.Rows[row], "  ")
			}
			table := myui.Table(c, &s.rows, cols, len(s.result.Rows), func(row, col int) {
				if row < 0 || row >= len(s.result.Rows) || col < 0 || col >= len(cols) {
					return
				}
				if col == 0 {
					a.sqlRowNumberCell(c, row)
					return
				}
				cells := s.result.Rows[row]
				i := col - 1
				if i >= len(cells) {
					return
				}
				// Alignment is unified to left by the column definitions; numeric only decides whether to use tabular digit glyphs.
				numeric := i < len(s.result.Columns) && isNumericColumnType(s.result.Columns[i].Type)
				cell := a.sqlDataCell(c, cells[i], numeric)
				if s.rows.CellSelected(row, col) {
					// The selection is a translucent Selection rather than a solid Accent, preserving body text contrast.
					cell.TextColor(t.Text)
				}
			}).Fill().Grow(1).Busy(s.running)
			table.Label(a.t(Label_Section_SQLResults))
			// The Table has to be built before SelectColumns can resolve the columns, so a header
			// click records the request and applies it here, in the same frame.
			a.applyPendingColumnSelect()
			// A dragged column changes the shown order: write it back into the SELECT list. The
			// table reports a column drag only once the pointer lets go, so no query runs mid-drag.
			if table.Changed() {
				a.syncSQLColumnOrder()
				// A double-click on a divider fits its column; with every cell chosen, the fit
				// applies to every column, as Excel's does for the whole sheet.
				a.maybeAutofitSQLColumns(c)
			}
			a.snapshotSQLWidths()
		}
		a.sqlPager(c)
	})
}

// sqlResultColumns builds the result columns: the leading "#" column numbers the rows, the header
// draws the type and menu button, and columns up to frozenCols stay pinned while the rest scrolls
// sideways. No local sorting is attached: ordering is the query's ORDER BY, applied by the backend.
func (a *App) sqlResultColumns() []myui.TableColumn {
	s := &a.sql
	cols := make([]myui.TableColumn, 0, len(s.result.Columns)+1)
	// The row-number column is a spreadsheet's row header: a click or drag on its cells chooses
	// whole rows, a click on its header every row and every column. Fixed keeps it first, and its
	// width follows the widest number of the page (Fixed ignores a user's width).
	numWidth := sqlRowNumberWidth
	if s.rowNumberWidth > 0 {
		numWidth = s.rowNumberWidth
	}
	cols = append(cols, myui.TableColumn{
		Title: sqlRowNumberTitle, ID: sqlRowNumberID,
		Width: numWidth, MinWidth: numWidth, Align: myui.Start,
		RowHeader: true, Fixed: true, Frozen: true,
	})
	for i, col := range s.result.Columns {
		// The measured header width is both the default and the minimum: the whole title (icon,
		// name, type, menu button) always fits, and a resize cannot squeeze it further.
		w := sqlColumnWidth
		if i < len(s.colWidths) && s.colWidths[i] > 0 {
			w = s.colWidths[i]
		}
		cols = append(cols, myui.TableColumn{
			// The header is drawn whole by sqlHeaderCell (icon, name, type, menu), so the table's
			// own title stays empty; the ID is the column name for layout and selection.
			ID:    col.Name,
			Width: w, MinWidth: w, Align: myui.Start,
			// Only a leading run of Frozen columns is pinned; the "#" column leads, and every
			// column has a width, which the native table requires.
			Frozen: i < s.frozenCols,
		})
	}
	return cols
}

// applyPendingColumnSelect applies a column selection requested by a header click. It runs after the
// Table is built, because SelectColumns resolves columns against the built table.
func (a *App) applyPendingColumnSelect() {
	s := &a.sql
	req := s.pendingColumnSelect
	if req == nil {
		return
	}
	s.pendingColumnSelect = nil
	s.rows.SelectColumns(req.from, req.to)
}

// syncSQLColumnOrder writes a column order the user dragged back into the SELECT list, so the
// displayed order and the query stay one thing. It must run after the Table is built.
func (a *App) syncSQLColumnOrder() {
	s := &a.sql
	order := s.rows.Columns.Order
	if len(order) == 0 || slices.Equal(order, s.columnOrder) {
		return
	}
	s.columnOrder = slices.Clone(order)
	names := make([]string, 0, len(order))
	for _, id := range order {
		if id == sqlRowNumberID || !hasSQLResultColumn(s.result.Columns, id) {
			continue
		}
		names = append(names, id)
	}
	if len(names) == 0 || len(names) != len(s.result.Columns) {
		return
	}
	current := make([]string, len(s.result.Columns))
	for i, col := range s.result.Columns {
		current[i] = col.Name
	}
	if slices.Equal(names, current) {
		return
	}
	s.selectAll = false
	s.selectedFields = make(map[string]bool, len(names))
	for _, name := range names {
		s.selectedFields[name] = true
	}
	s.fieldOrder = names
	a.regenerateSQL()
	a.runSQL(true)
}

// resetSQLTableState forgets the result-table view state that belongs to one table: freezing, the
// recorded column order and an open header menu. The stored column order and widths go too, since
// another table's columns are different ones.
func (a *App) resetSQLTableState() {
	s := &a.sql
	s.frozenCols = 0
	s.columnOrder = nil
	s.colSelAnchor = ""
	s.pendingColumnSelect = nil
	s.headerMenus = make(map[string]*bool)
	s.colWidths = nil
	s.headerWidths = nil
	s.widthKey = ""
	s.rowNumberWidth = 0
	s.lastWidths = nil
	s.widthCols = ""
	s.rows.Columns = myui.TableLayout{}
}

// clearSQLResultSelection discards the cell selection on the old result, preventing row numbers from landing on new data.
func (a *App) clearSQLResultSelection() {
	a.sql.resultSelection.Clear()
	a.sql.rows.Cells = myui.ColumnRange{}
}

// initSQLExplorer initializes the page session state (runs only once).
func (a *App) initSQLExplorer() {
	s := &a.sql
	if s.loaded {
		return
	}
	s.loaded = true
	s.fileSel = a.t(followOption)
	s.tableSel = defaultSQLTable
	s.tables = []string{defaultSQLTable}
	s.orderBy = defaultSQLOrderBy
	s.limit = strconv.Itoa(defaultSQLLimit)
	s.limitApplied = defaultSQLLimit
	s.autoRefreshSel = sqlAutoRefreshOff
	s.autoRefreshCustom = sqlAutoRefreshCustom
	s.autoRefreshEvery = 0
	s.page = 1
	s.headerMenus = make(map[string]*bool)
	a.resetSQLSelectedFields()
	a.regenerateSQL()
	a.runSQL(true)
}

// refreshSQLMetadata loads the table list and column info by "file + table", caching the results in the state.
// After a successful load for the same key it does not request again; on failure it retries at most once per sqlMetaRetry, avoiding a database query on every frame.
func (a *App) refreshSQLMetadata() {
	s := &a.sql
	if s.metaLoading {
		return
	}
	file := a.effectiveFile(s.fileSel)
	if file == "" {
		// Follow the current file: include the current database filename in the cache key, so rotating to a new file automatically reloads the table list.
		file = a.dash.status.DBFile
	}
	table := s.tableSel
	key := file + "|" + table
	if s.metaKey == key && (s.metaOK || time.Now().Before(s.metaRetry)) {
		return
	}
	s.metaLoading = true
	go func() {
		tables, terr := a.ctrl.Tables(context.Background(), file)
		cols, cerr := a.ctrl.TableColumns(context.Background(), file, table)
		a.runUI(func() {
			s.metaLoading = false
			// The user may have switched the database file or table while the request was in flight (sqlFileChanged/sqlTableChanged
			// return early because of metaLoading and do not start a new request): recompute the expected key from the current selection,
			// and discard this result if it does not match; the cache key keeps its reset value and the next frame reloads with the new key.
			curFile := a.effectiveFile(s.fileSel)
			if curFile == "" {
				curFile = a.dash.status.DBFile
			}
			if curKey := curFile + "|" + s.tableSel; curKey != key {
				return
			}
			s.metaKey = key
			if terr != nil {
				s.metaOK = false
				s.metaRetry = time.Now().Add(sqlMetaRetry)
				s.err = terr.Error()
				return
			}
			// The current table is not in this file's table list (e.g. the database file was switched): use the first table
			// and schedule a re-query; otherwise the result area would stay on the previous (most likely failing) query.
			corrected := false
			if len(tables) > 0 {
				s.tables = tables
				if !containsString(tables, s.tableSel) {
					s.tableSel = tables[0]
					s.columns = nil
					s.metaTable = ""
					corrected = true
					a.resetSQLSelectedFields()
					a.regenerateSQL()
					a.scheduleSQLRun(true)
				}
			}
			if cerr != nil {
				s.metaOK = false
				s.metaRetry = time.Now().Add(sqlMetaRetry)
				if !corrected {
					// After a table switch this error belongs to the previous table, so ignore it; the next frame reloads with the new table.
					s.err = cerr.Error()
				}
				return
			}
			s.metaOK = true
			s.metaTable = table
			s.columns = cols
			a.syncSQLSelectedFields(cols)
		})
	}()
}

// sqlFileChanged handles database file switching: reloads tables and column info, resetting to the first page.
func (a *App) sqlFileChanged() {
	s := &a.sql
	s.metaKey = ""
	s.metaTable = ""
	s.metaOK = false
	s.metaRetry = time.Time{}
	s.columns = nil
	s.filter.rules = nil
	s.filter.err = ""
	// The new file has a different schema, so the old WHERE likely references nonexistent columns; consistent with
	// clearing the filter rules, clear the condition text as well.
	s.where = ""
	s.page = 1
	a.resetSQLTableState()
	a.resetSQLSelectedFields()
	a.clearSQLResultSelection()
	a.refreshSQLMetadata()
	a.regenerateSQL()
	a.runSQL(true)
}

// sqlTableChanged handles table switching: reloads column info and rebuilds SQL with the new table.
func (a *App) sqlTableChanged() {
	s := &a.sql
	s.metaKey = ""
	s.metaTable = ""
	s.metaOK = false
	s.metaRetry = time.Time{}
	s.columns = nil
	s.filter.rules = nil
	s.filter.err = ""
	// The new table has a different column structure, so the old WHERE likely references nonexistent columns; consistent with
	// clearing the filter rules, clear the condition text as well.
	s.where = ""
	s.page = 1
	a.resetSQLTableState()
	a.resetSQLSelectedFields()
	a.clearSQLResultSelection()
	a.refreshSQLMetadata()
	a.regenerateSQL()
	a.runSQL(true)
}

// sqlFilterChanged rebuilds the statement after query bar conditions change (the editor refreshes accordingly) and debounces a re-query.
func (a *App) sqlFilterChanged() {
	s := &a.sql
	s.page = 1
	s.parseWarn = false
	a.regenerateSQL()
	a.scheduleSQLRun(true)
}

// sqlLimitChanged returns to the first page after a LIMIT change: it only rewrites the paging tail,
// preserving any custom statement body in the editor.
func (a *App) sqlLimitChanged() {
	a.rewritePagedTail()
	a.scheduleSQLRun(true)
}

// scheduleSQLRun schedules a debounced query; reset means returning to the first page when it fires.
func (a *App) scheduleSQLRun(reset bool) {
	s := &a.sql
	s.filterDue = time.Now().Add(sqlFilterDebounce)
	s.filterResetPage = reset
}

// sqlEditorChanged parses the editor text back into the query bar: table, WHERE, ORDER BY, LIMIT,
// and page number, then debounces a re-query. Parts that cannot be parsed keep the query bar's original
// values; when the statement is clearly unfinished (no FROM, or the table name is not yet in the list),
// it only syncs without executing, avoiding errors from half a statement.
func (a *App) sqlEditorChanged() {
	s := &a.sql
	parts := parseSQLEditor(s.stmt)
	s.baseStmt = parts.Base
	if s.baseStmt == "" {
		s.baseStmt = strings.TrimSpace(s.stmt)
	}
	if parts.Table == "" {
		// Not a SELECT ... FROM shape: only update the executed statement, leaving the query bar unchanged.
		s.parseWarn = true
		return
	}
	known := len(s.tables) == 0 || containsString(s.tables, parts.Table)
	if known {
		s.tableSel = parts.Table
	}
	if parts.Select != "" {
		if all, fields, order, ok := parseSQLSelectState(parts.Select); ok {
			s.selectAll = all
			s.selectedFields = fields
			// The typed column order is the field order from now on: the picker
			// shows it, and a later rebuild of the statement keeps it.
			if len(order) > 0 {
				s.fieldOrder = mergeSQLFieldOrder(order, a.sqlFieldOrder())
			}
		}
	}
	s.where = parts.Where
	s.orderBy = parts.OrderBy
	if parts.Limit > 0 {
		if parts.Limit <= maxSQLPageSize {
			s.limit = strconv.Itoa(parts.Limit)
			s.limitApplied = parts.Limit
			s.limitErr = ""
		} else {
			s.limitErr = fmt.Sprintf(a.t(Msg_LimitInvalid), maxSQLPageSize)
		}
	}
	if parts.Limit > 0 && parts.Offset >= 0 && parts.Offset%parts.Limit == 0 {
		s.page = parts.Offset/parts.Limit + 1
	} else if parts.Limit > 0 {
		s.page = 1
	}
	if !known {
		// The table name is still being typed: only backfill the conditions, do not auto-execute.
		s.parseWarn = true
		return
	}
	s.parseWarn = !parts.OK
	// When OFFSET is not an integer multiple of the page size, it cannot be mapped to the page model
	// (page numbers only correspond to integer-multiple offsets): give a parse hint instead of silently
	// discarding the user's offset; execution still proceeds from the first page, and the editor's paging
	// tail is normalized during execution.
	if !s.parseWarn && parts.Limit > 0 && parts.Offset >= 0 && parts.Offset%parts.Limit != 0 {
		s.parseWarn = true
	}
	if parts.Table != s.metaTable {
		s.metaKey = ""
		s.metaTable = ""
		s.metaOK = false
		s.metaRetry = time.Time{}
		s.columns = nil
		a.refreshSQLMetadata()
	}
	a.scheduleSQLRun(false)
}

// rewritePagedTail replaces only the LIMIT/OFFSET tail at the end of the statement, leaving the body unchanged.
func (a *App) rewritePagedTail() {
	s := &a.sql
	base := strings.TrimSpace(s.stmt)
	if parts := parseSQLEditor(s.stmt); parts.Base != "" {
		base = parts.Base
	}
	if base == "" {
		return
	}
	s.baseStmt = base
	s.stmt = buildPagedSQL(base, a.sqlPageSize(), s.page)
}

// regenerateSQL rebuilds the SQL text from the current table, conditions, LIMIT, and page number.
// baseStmt has no paging suffix and is used to have the backend query by page/pageSize;
// stmt is the complete statement displayed in the editor (including LIMIT/OFFSET).
func (a *App) regenerateSQL() {
	s := &a.sql
	base := buildSQLQuery(s.tableSel, a.sqlSelectExpression(), s.where, s.orderBy)
	s.baseStmt = base
	s.stmt = buildPagedSQL(base, a.sqlPageSize(), s.page)
	// The rebuilt statement is always canonical, so the previous "cannot be fully parsed" hint no longer applies.
	s.parseWarn = false
}

// buildPagedSQL appends LIMIT/OFFSET after the base statement (consistent with the backend paging parameters).
// The statement stays on a single line for easy reading and editing in a single-line input.
func buildPagedSQL(base string, limit, page int) string {
	if limit <= 0 {
		limit = defaultSQLLimit
	}
	if page < 1 {
		page = 1
	}
	return fmt.Sprintf("%s LIMIT %d OFFSET %d", strings.TrimSpace(base), limit, (page-1)*limit)
}

// sqlParseLimit validates the LIMIT input (1..maxSQLPageSize).
func sqlParseLimit(v string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, err
	}
	if n < 1 || n > maxSQLPageSize {
		return 0, fmt.Errorf("limit out of range: %d", n)
	}
	return n, nil
}

// applySQLLimit applies the LIMIT input and re-queries immediately.
func (a *App) applySQLLimit() {
	s := &a.sql
	n, err := sqlParseLimit(s.limit)
	if err != nil {
		s.limitErr = fmt.Sprintf(a.t(Msg_LimitInvalid), maxSQLPageSize)
		return
	}
	s.limitErr = ""
	s.limit = strconv.Itoa(n)
	if n != s.limitApplied {
		s.limitApplied = n
		s.page = 1
	}
	a.runSQL(true)
}

// sqlRunKey identifies the complete parameters of one query. When results are written back, it is recomputed
// from the current UI state and compared; if different, the result is discarded: the user may have paged,
// switched tables, or edited the statement while the query was in flight.
type sqlRunKey struct {
	file     string
	table    string
	stmt     string
	page     int
	pageSize int
}

// sqlRunKeyNow recomputes the query key from the current UI state, for comparison with the key captured at launch.
func (a *App) sqlRunKeyNow() sqlRunKey {
	s := &a.sql
	stmt := strings.TrimSpace(s.baseStmt)
	if stmt == "" {
		stmt = strings.TrimSpace(s.stmt)
	}
	file := a.effectiveFile(s.fileSel)
	if file == "" {
		file = a.dash.status.DBFile
	}
	return sqlRunKey{file: file, table: s.tableSel, stmt: stmt, page: s.page, pageSize: s.limitApplied}
}

// runSQL executes a paged query in the background; when resetPage is true it returns to the first page.
func (a *App) runSQL(resetPage bool) {
	s := &a.sql
	if resetPage {
		s.page = 1
	}
	if s.running {
		// A query is already running: record this intent and execute it after that one finishes, so table switches/page changes are not silently dropped.
		s.filterDue = time.Now().Add(sqlHeartbeat)
		s.filterResetPage = false
		return
	}
	if s.page < 1 {
		s.page = 1
	}
	// After a page change, sync the LIMIT/OFFSET tail in the editor, leaving the statement body unchanged.
	a.rewritePagedTail()
	if n, err := sqlParseLimit(s.limit); err == nil {
		s.limitErr = ""
		s.limitApplied = n
	} else {
		s.limitErr = fmt.Sprintf(a.t(Msg_LimitInvalid), maxSQLPageSize)
		return
	}
	// Execute the base statement (without the paging tail); paging is handled by the backend parameters.
	stmt := strings.TrimSpace(s.baseStmt)
	if stmt == "" {
		stmt = strings.TrimSpace(s.stmt)
	}
	if stmt == "" {
		s.err = a.t(Msg_SQLEmpty)
		return
	}
	// After an explicit execution (including Enter/refresh/paging), do not send another debounced query.
	s.filterDue = time.Time{}
	set := a.ctrl.Settings()
	timeout := time.Duration(set.SQLTimeoutSeconds) * time.Second
	file := a.effectiveFile(s.fileSel)
	page, pageSize := s.page, s.limitApplied

	s.running = true
	s.err = ""
	s.lastRun = time.Now()
	// Capture the complete parameters of this query: when results are written back they are compared
	// with the current state, and discarded if different (the user may have paged/switched tables/edited
	// the statement while the query was in flight).
	runKey := a.sqlRunKeyNow()
	go func() {
		res, err := a.ctrl.RunSQLPage(context.Background(), file, stmt, page, pageSize, timeout)
		a.runUI(func() {
			s.running = false
			if a.sqlRunKeyNow() != runKey {
				return
			}
			if err != nil {
				s.err = err.Error()
				return
			}
			s.result = res
			s.hasResult = true
			s.total = res.Total
			// The row numbers of the new result are unrelated to the old selection; clear it first, then let Table rebind.
			a.clearSQLResultSelection()
			if res.Page > 0 {
				s.page = res.Page
			}
			// The backend may narrow the page size according to the Settings maximum rows: sync the input only when the user has not changed the selection.
			if res.PageSize > 0 && res.PageSize < pageSize && s.limitApplied == pageSize {
				s.limitApplied = res.PageSize
				s.limit = strconv.Itoa(res.PageSize)
				a.rewritePagedTail()
			}
			// When a hand-edited OFFSET is out of range (or the page size was narrowed), clamp the page number
			// back to the valid range, avoiding a garbled "page N/M" display; also rewrite the editor's paging
			// tail so the next page change/refresh executes with the corrected page number.
			if pages := a.sqlTotalPages(); s.page > pages {
				s.page = pages
				a.rewritePagedTail()
			}
		})
	}()
}

// maybeAutoRefreshSQL periodically re-queries the first page; after condition changes it debounces a re-query first.
func (a *App) maybeAutoRefreshSQL() {
	s := &a.sql
	// Do not clear the pending debounced query while a query is running, otherwise this condition change would be lost.
	if s.running {
		return
	}
	if !s.filterDue.IsZero() && !time.Now().Before(s.filterDue) {
		s.filterDue = time.Time{}
		a.runSQL(s.filterResetPage)
		return
	}
	// Do not auto-refresh while the user is on a deeper page, avoiding the data shifting wholesale while being read.
	if s.autoRefreshEvery <= 0 || !s.hasResult || s.page > 1 {
		return
	}
	if time.Since(s.lastRun) < s.autoRefreshEvery {
		return
	}
	a.runSQL(true)
}

// sqlPager draws the merged query status (left) and page jump plus four-way page buttons (right).
// Status format: {elapsed}ms, {columns} cols, {rows on this page}/{total rows} rows, page {page}/{total pages}.
func (a *App) sqlPager(c *myui.Context) {
	s := &a.sql
	t := c.Theme()
	pages := a.sqlTotalPages()
	total := s.total
	if !s.hasResult {
		total = 0
	}

	status := a.t(Hint_SQLNotRun)
	switch {
	case s.running:
		status = a.t(Label_SQLRunning)
	case s.hasResult:
		status = fmt.Sprintf(a.t(Fmt_SQLPageInfo),
			s.result.Elapsed.Milliseconds(), len(s.result.Columns), len(s.result.Rows),
			total, s.page, pages)
	}
	myui.Row(c).FillWidth().Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
		if s.running {
			myui.Spinner(c).Label(a.t(Label_SQLRunning))
		}
		a.dataText(mutedText(c, status).FontSize(t.FontSize - 2).SingleLine()).
			Shrink(1).MinWidth(0)
		myui.Spacer(c).Grow(1)

		a.sqlPagerLimitField(c)

		if sqlIconButton(c, lucide.ChevronsLeft(), a.t(Label_Button_FirstPage), s.page <= 1) {
			a.gotoSQLPage(1)
		}
		if sqlIconButton(c, lucide.ChevronLeft(), a.t(Label_Button_PrevPage), s.page <= 1) {
			a.gotoSQLPage(s.page - 1)
		}
		a.dataText(myui.Text(c, fmt.Sprintf("%d / %d", s.page, pages)).
			FontSize(t.FontSize - 1).TextColor(t.TextMuted))
		if sqlIconButton(c, lucide.ChevronRight(), a.t(Label_Button_NextPage), s.page >= pages) {
			a.gotoSQLPage(s.page + 1)
		}
		if sqlIconButton(c, lucide.ChevronsRight(), a.t(Label_Button_LastPage), s.page >= pages) {
			a.gotoSQLPage(pages)
		}

		jump := myui.TextInput(c, &s.jumpPage).Width(t.Rem(4)).Placeholder("#").
			Label(a.t(Label_Button_JumpToPage))
		if jump.Submitted() {
			a.jumpSQLPage(pages)
		}

		if s.hasResult {
			a.sqlExportButton(c)
		}
	})
}

// sqlPagerLimitField renders the LIMIT input (rows per page) on the left of the pager,
// adjacent to the page buttons so the per-page count can be adjusted directly while paging.
func (a *App) sqlPagerLimitField(c *myui.Context) {
	s := &a.sql
	t := c.Theme()
	myui.Row(c).Gap(t.Space(1)).AlignItems(myui.Center).Shrink(0).Children(func() {
		mutedText(c, a.t(Label_Field_SQLLimit)).FontSize(t.FontSize - 2).SingleLine()
		input := myui.TextInput(c, &s.limit).Width(t.Rem(4.5)).
			Placeholder("100").Label(a.t(Label_Field_SQLLimit))
		if input.Changed() {
			if n, err := sqlParseLimit(s.limit); err == nil {
				s.limitErr = ""
				if n != s.limitApplied {
					s.limitApplied = n
					s.page = 1
				}
				a.sqlLimitChanged()
			} else {
				s.limitErr = fmt.Sprintf(a.t(Msg_LimitInvalid), maxSQLPageSize)
			}
		}
		if input.Submitted() {
			a.applySQLLimit()
		}
	})
}

// gotoSQLPage switches to the specified page and re-queries, also deferring the auto-refresh timer.
func (a *App) gotoSQLPage(page int) {
	s := &a.sql
	if page < 1 {
		page = 1
	}
	s.page = page
	s.lastRun = time.Now()
	a.clearSQLResultSelection()
	a.runSQL(false)
}

// jumpSQLPage validates and jumps to the entered page number.
func (a *App) jumpSQLPage(pages int) {
	s := &a.sql
	n, err := strconv.Atoi(strings.TrimSpace(s.jumpPage))
	if err != nil || n < 1 || n > pages {
		s.err = fmt.Sprintf(a.t(Msg_InvalidPage), pages)
		return
	}
	s.err = ""
	s.jumpPage = ""
	if n == s.page {
		return
	}
	a.gotoSQLPage(n)
}

// sqlPageSize returns the current rows per page (the validated LIMIT).
func (a *App) sqlPageSize() int {
	n := a.sql.limitApplied
	if n <= 0 {
		n = defaultSQLLimit
	}
	if n > maxSQLPageSize {
		n = maxSQLPageSize
	}
	return n
}

// sqlTotalPages returns the total page count (1 when there is no data, so "page 1/1" can be displayed).
func (a *App) sqlTotalPages() int {
	total := a.sql.total
	if total <= 0 {
		return 1
	}
	ps := int64(a.sqlPageSize())
	return int((total + ps - 1) / ps)
}

// sqlIconButton draws an icon button with an accessible name; when disabled it does not respond to clicks.
func sqlIconButton(c *myui.Context, icon *myui.SVG, label string, disabled bool) bool {
	btn := myui.Button(c, "").Label(label).Tooltip(label).Disabled(disabled).
		Size(28, 28).Padding(0)
	btn.Children(func() { myui.Icon(c, icon).Size(14, 14) })
	return !disabled && btn.Clicked()
}

// buildSQLQuery generates the base query statement from the SELECT column expression, table name, WHERE, and ORDER BY:
// clauses are joined with spaces into a single line for display in the single-line input; when ORDER BY is empty
// it falls back to id DESC; no LIMIT/OFFSET is written (paging is appended by the caller and executed by the backend).
func buildSQLQuery(table, selectExpr, where, orderBy string) string {
	sel := strings.TrimSpace(selectExpr)
	if sel == "" {
		sel = "*"
	}
	var sb strings.Builder
	sb.WriteString("SELECT ")
	sb.WriteString(sel)
	sb.WriteString(` FROM "`)
	sb.WriteString(strings.ReplaceAll(table, `"`, `""`))
	sb.WriteString(`"`)
	if w := strings.TrimSpace(where); w != "" {
		sb.WriteString(" WHERE ")
		sb.WriteString(w)
	}
	// ORDER BY defaults to id DESC: page ordering stays stable even after the input is cleared.
	o := strings.TrimSpace(orderBy)
	if o == "" {
		o = defaultSQLOrderBy
	}
	sb.WriteString(" ORDER BY ")
	sb.WriteString(o)
	return sb.String()
}

// limitStrings truncates the number of completion candidates.
func limitStrings(items []string, n int) []string {
	if len(items) > n {
		return items[:n]
	}
	return items
}

// containsString reports whether the string slice contains s.
func containsString(items []string, s string) bool {
	for _, it := range items {
		if it == s {
			return true
		}
	}
	return false
}
