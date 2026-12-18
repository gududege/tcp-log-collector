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

	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/protocols/protocol_a"
)

// Defaults for the SQL query page. The query workspace itself is persisted in config.json via
// sql_session; only transient UI state and query results stay session-only.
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

// SQL query modes on the SQL Explorer page: Basic builds a query through the query bar; Advanced
// edits arbitrary multi-statement SQL in the inline editor.
const (
	sqlModeBasic = iota
	sqlModeAdvanced
)

// sqlSplitDefault is the default percentage of the split given to the query area above the results.
const sqlSplitDefault float32 = 36

// sqlStatementEditorState is the modal SQL editor opened by clicking the Basic status-bar SQL.
type sqlStatementEditorState struct {
	open  bool
	draft string
}

type sqlExplorerState struct {
	loaded bool

	queryMode int

	// basicResult is the Basic mode's single result. It is independent of the Advanced result
	// tabs: Basic has no tabs and its queries never overwrite an Advanced tab (see sqlresulttabs.go).
	basicResult *sqlResultTab

	// Result tabs live below the query area in Advanced mode. The query workspace (Advanced
	// editor) stays fixed when switching tabs; each tab carries its own result, paging and table
	// view state.
	tabs              []*sqlResultTab
	activeTab         int
	nextTabID         int
	tabRenameID       int
	tabRenameBuf      string
	tabRenameFocused  bool
	pendingCloseTabID int
	splitPercent      float32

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
	metaErr     string

	where   string
	orderBy string

	// limit is the input text, limitApplied is the most recently validated value (rows per page).
	limit        string
	limitApplied int
	limitErr     string

	// autoRefreshSel is the selected value of the auto-refresh dropdown (0s/2s/.../custom),
	// autoRefreshCustom is the seconds input when "custom" is selected, and autoRefreshEvery is the effective interval.
	autoRefreshSel    string
	autoRefreshCustom string
	autoRefreshEvery  time.Duration

	// stmt is the complete SQL in the editor (including the LIMIT/OFFSET paging tail); baseStmt is
	// the body handed to the backend for paged execution (with the paging tail removed). Both stay in sync with the query bar in real time.
	stmt     string
	baseStmt string

	// headerWidths caches header measurements and widthKey identifies the font metrics they were
	// taken with; both are pure font caches shared by result tabs. Each tab stores its own widths.
	headerWidths map[string]float32
	widthKey     string
	// parseWarn indicates the editor statement cannot be fully mapped back to the query bar (custom SQL written by the user).
	parseWarn bool
	// filterResetPage records whether to return to the first page when the debounced query fires.
	filterResetPage bool

	complete   sqlCompletionState
	sortPicker sqlSortPickerState
	filter     sqlFilterState
	queries    sqlQueriesState
	stmtEditor sqlStatementEditorState

	// Advanced multi-statement editor state.
	advanceDraft       string
	advanceCaret       int
	advanceLines       myui.TextLines
	advanceScroll      myui.ScrollState
	advanceErr         string
	advanceInitialized bool

	// SQL workspace persistence (config.json sql_session). Results and tabs are never part
	// of the snapshot.
	sessionObserved  config.SQLSession
	sessionSaved     config.SQLSession
	sessionSaving    bool
	sessionDirty     bool
	sessionChangeSeq int
	sessionSaveAt    time.Time

	filterDue time.Time
	lastRun   time.Time
	jumpPage  string
}

// sqlExplorerView builds the SQL Explorer page: a fixed header card (file/table/mode), then either
// the fixed Basic flow (no splitter, no result tabs) or the Advanced draggable split with its tabbed
// result card, plus dialogs outside the cards.
func (a *App) sqlExplorerView(c *myui.Context) {
	a.initSQLExplorer()
	a.refreshSQLMetadata()

	t := c.Theme()
	myui.Column(c).Fill().Grow(1).Gap(t.Space(1.5)).Children(func() {
		a.sqlHeaderCard(c)

		if a.sql.queryMode == sqlModeAdvanced {
			// Only Advanced mode has a resizable split and result tabs. SplitGap keeps the editor
			// card and the tab/table card visually separated like the other page cards; the
			// bottom status card is a separate fixed card below the split.
			myui.SplitVerticalPercent(c, &a.sql.splitPercent, func() {
				a.sqlAdvancedCard(c)
			}, func() {
				a.sqlTableCard(c, true)
			}).Fill().Grow(1).SplitGap(t.Space(1.5)).
				SplitReset(sqlSplitDefault).SplitLimits(myui.SplitLimits{FirstMin: 120, SecondMin: 120})
			a.sqlStatusCard(c)
		} else {
			// Basic mode is a fixed vertical flow: no splitter and no result tabs.
			a.sqlBasicCard(c)
			a.sqlTableCard(c, false)
			a.sqlStatusCard(c)
		}

		c.After(sqlHeartbeat)
		a.maybeAutoRefreshSQL()
		a.maybeSaveSQLSession()
	})

	a.processPendingSQLTabClose()
	a.sqlSaveQueryDialog(c)
	a.sqlDeleteQueryDialog(c)
	a.sqlStatementEditorDialog(c)
}

// sqlHeaderCard renders the workspace bar: database file and table selectors on
// the left, saved-query actions and the Basic/Advanced mode switch on the right.
func (a *App) sqlHeaderCard(c *myui.Context) {
	s := &a.sql
	t := c.Theme()
	if s.fileSel == "" {
		s.fileSel = a.t(followOption)
	}
	fileOptions := append([]string{a.t(followOption)}, dbFileNames(a.dash.files)...)
	tableOptions := s.tables
	if len(tableOptions) == 0 {
		tableOptions = []string{defaultSQLTable}
	}
	myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1.25)).
		Padding(t.Space(1.5), t.Space(2.5)).
		Background(t.Surface).Border(1, t.Border).Radius(t.Radius).Children(func() {
		a.sqlHeaderSelectField(c, lucide.Database(), a.t(Label_Field_DBFile), a.t(Label_Caption_SQLDatabase), &s.fileSel, fileOptions, a.sqlFileChanged)
		a.sqlHeaderSelectField(c, lucide.Table2(), a.t(Label_Field_SQLTable), a.t(Label_Caption_SQLTable), &s.tableSel, tableOptions, a.sqlTableChanged)
		myui.Spacer(c)
		myui.Row(c).AlignItems(myui.Center).Gap(t.Space(1.25)).Shrink(0).Children(func() {
			a.sqlLoadButton(c)
			save := sqlTextButton(c, a.t(Label_Button_SaveQuery), lucide.Save(), false).
				Height(sqlControlHeight).
				Disabled(strings.TrimSpace(a.sqlSaveableSQL()) == "" || s.queries.saving)
			if save.Clicked() {
				a.openSaveQueryDialog()
			}
			mode := segmentedWithHeight(c, &s.queryMode, sqlControlHeight,
				a.t(Label_Option_Basic), a.t(Label_Option_Advanced)).
				Tooltip(a.t(Label_Field_QueryMode))
			if mode.Changed() {
				a.sqlModeChanged()
			}
		})
	})
}

// sqlHeaderSelectField is one inline composite select field of the workspace bar,
// sharing the icon tile, inset surface, caption and sizing language of the Basic
// condition fields. label is the accessible name; caption is the visible hint.
func (a *App) sqlHeaderSelectField(c *myui.Context, icon *myui.SVG, label, caption string, selected *string, options []string, changed func()) {
	t := c.Theme()
	sel := myui.SelectBase(c, selected)
	trigger := sel.Trigger.Label(label).
		Grow(1).Shrink(1).MinWidth(t.Rem(9)).MaxWidth(t.Rem(22)).
		Height(sqlControlHeight).AlignItems(myui.Center).Gap(t.Space(1)).
		Padding(0, t.Space(1.25)).Radius(t.Radius).
		Background(t.Background).Border(1, t.Border).Transition(motionColor)
	trigger.Children(func() {
		sqlIconTile(c, icon, 24, 13)
		sqlCardCaption(c, caption)
		myui.Text(c, *selected).FontSize(12).TextColor(t.Text).
			Grow(1).Shrink(1).MinWidth(0).SingleLine()
		myui.Icon(c, lucide.ChevronDown()).Size(13, 13).TextColor(t.TextMuted).Shrink(0)
	})
	sel.Popup(func(panel myui.Element) {
		panel.Padding(t.Space(1)).Background(t.Surface).Border(1, t.Border).
			Radius(t.Radius+2).Shadow(0, 8, 24, 0, myui.RGBA(0, 0, 0, 0.18))
		myui.Scroll(c).FillWidth().MaxHeight(t.Rem(18)).Children(func() {
			myui.Column(c).Gap(t.Space(0.5)).Children(func() {
				for _, opt := range options {
					item := sel.Item(opt).Padding(t.Space(1.5), t.Space(2)).Radius(t.Radius)
					switch {
					case item.Highlighted():
						item.Background(t.Accent).TextColor(t.AccentText)
					case opt == *selected:
						item.Background(t.Background)
					}
					item.Children(func() {
						myui.Text(c, opt).FontSize(t.FontSize - 1).SingleLine()
					})
				}
			})
		})
	})
	if sel.Open() || trigger.Hovered() {
		trigger.Border(1, t.Accent)
	}
	if trigger.Changed() {
		changed()
	}
}

// applySQLMode switches the query mode and resets transient editing state. Entering Advanced
// pre-fills the editor once from the Basic statement when no draft has been initialized yet;
// result tabs are only created by explicit Advanced queries (zero tabs is a valid state).
func (a *App) applySQLMode(mode int) {
	s := &a.sql
	s.queryMode = mode
	s.filterDue = time.Time{}
	s.advanceErr = ""
	s.fieldsOpen = false
	s.tabRenameID = 0
	s.tabRenameBuf = ""
	s.tabRenameFocused = false
	s.pendingCloseTabID = 0
	s.lastRun = time.Now()
	s.stmtEditor.open = false
	s.stmtEditor.draft = ""
	a.sqlCompletionDismiss()
	if mode != sqlModeAdvanced {
		return
	}
	if !s.advanceInitialized && strings.TrimSpace(s.advanceDraft) == "" {
		s.advanceDraft = formatSQLStatement(s.stmt)
		s.advanceCaret = len([]rune(s.advanceDraft))
	}
	s.advanceInitialized = true
	if len(s.tabs) > 0 {
		if s.activeTab < 0 {
			s.activeTab = 0
		}
		if s.activeTab >= len(s.tabs) {
			s.activeTab = len(s.tabs) - 1
		}
	} else {
		s.activeTab = 0
	}
}

// sqlModeChanged handles switching between Basic and Advanced query modes.
func (a *App) sqlModeChanged() {
	a.applySQLMode(a.sql.queryMode)
}

// sqlBasicCard renders the Basic query builder: one row of Fields / WHERE / ORDER BY
// condition fields with the primary Query action at the right, and an inline notice
// strip below when a hint or error applies.
func (a *App) sqlBasicCard(c *myui.Context) {
	t := c.Theme()
	myui.Column(c).FillWidth().Padding(t.Space(1.5), t.Space(2.5)).Gap(t.Space(1.25)).
		Background(t.Surface).Border(1, t.Border).Radius(t.Radius).Children(func() {
		myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1.25)).Children(func() {
			a.sqlQueryGrid(c)
			a.sqlBasicToolbar(c)
		})
		a.sqlStatusLine(c)
	})
}

// sqlTableCard renders the result card: a header with the result title, Advanced result
// tabs and the query summary, then the table or its empty state.
func (a *App) sqlTableCard(c *myui.Context, showTabs bool) {
	t := c.Theme()
	myui.Column(c).Fill().Grow(1).Padding(t.Space(1.5), t.Space(2.5)).Gap(t.Space(1)).
		Background(t.Surface).Border(1, t.Border).Radius(t.Radius).Children(func() {
		a.sqlResultHeader(c, showTabs)
		a.sqlResultPane(c)
	})
}

// sqlResultHeader renders the result card's title row: title, Advanced result tabs,
// and the active result's summary (status dot/spinner and timing/row/page info).
func (a *App) sqlResultHeader(c *myui.Context, showTabs bool) {
	t := c.Theme()
	myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1.25)).Shrink(0).
		PaddingBottom(t.Space(1)).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		sqlIconTile(c, lucide.Table2(), 24, 13)
		myui.Text(c, a.t(Label_Section_SQLResults)).FontSize(t.FontSize).FontWeight(600).SingleLine()
		if showTabs && len(a.sql.tabs) > 0 {
			myui.Box(c).Width(1).Height(t.Space(4)).Background(t.Border).Shrink(0)
			a.sqlResultTabBar(c)
		}
		if !(showTabs && len(a.sql.tabs) > 0) {
			myui.Spacer(c)
		}
		a.sqlResultMeta(c)
	})
}

// sqlQueryGrid renders the Basic mode's three condition fields as one flexible row.
func (a *App) sqlQueryGrid(c *myui.Context) {
	var fieldsAnchor myui.Element
	myui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(myui.Center).
		Gap(c.Theme().Space(1.25)).Children(func() {
		fieldsAnchor = a.sqlFieldsCell(c)
		a.sqlWhereCell(c)
		a.sqlOrderCell(c)
	})
	a.sqlFieldsPicker(c, fieldsAnchor)
}

// sqlWhereCell renders the WHERE condition field.
func (a *App) sqlWhereCell(c *myui.Context) {
	s := &a.sql
	var whereField, whereInput myui.Element
	whereKey := fmt.Sprintf("sql-where-%d", s.complete.whereEpoch)
	whereField, whereInput, _ = a.sqlQueryField(c, sqlFieldPickerOptions{
		Key: whereKey, Label: a.t(Label_Field_SQLWhere), Caption: a.t(Label_Field_SQLWhere),
		Placeholder: a.t(Hint_SQLWherePlaceholder),
		Value:       &s.where, Picker: "where", Icon: lucide.ListFilter,
		Grow: 18, MinWidth: c.Theme().Rem(10),
	})
	a.sqlCompletionField(c, "where", whereField, whereInput, &s.where)
	a.sqlFilterPopover(c, whereField)
	if whereInput.Submitted() {
		a.runSQL(true)
	}
}

// sqlOrderCell renders the ORDER BY condition field.
func (a *App) sqlOrderCell(c *myui.Context) {
	s := &a.sql
	var orderField, orderInput myui.Element
	orderKey := fmt.Sprintf("sql-order-%d", s.complete.orderEpoch)
	orderField, orderInput, _ = a.sqlQueryField(c, sqlFieldPickerOptions{
		Key: orderKey, Label: a.t(Label_Field_SQLOrderBy), Caption: a.t(Label_Field_SQLOrderBy),
		Placeholder: defaultSQLOrderBy,
		Value:       &s.orderBy, Picker: "order", Icon: lucide.ArrowUpDown,
		Grow: 8, MinWidth: c.Theme().Rem(9),
	})
	orderField.MaxWidth(c.Theme().Rem(24))
	a.sqlCompletionField(c, "order", orderField, orderInput, &s.orderBy)
	a.sqlSortPicker(c, orderField, &s.orderBy)
	if orderInput.Submitted() {
		a.runSQL(true)
	}
}

// sqlStatusLine shows the statement parse hint and query errors (inside the query card, occupying space only when there is content).
// Query status and results live in the result card header; the SQL statement lives in the bottom status card, see sqlStatusCard.
func (a *App) sqlStatusLine(c *myui.Context) {
	s := &a.sql
	tab := a.activeSQLTab()
	errText := s.limitErr
	if errText == "" {
		errText = s.metaErr
	}
	if errText == "" && tab != nil {
		errText = tab.err
	}
	if s.parseWarn {
		sqlNotice(c, a.t(Hint_SQLParseFailed), false)
	}
	if errText != "" {
		sqlNotice(c, errText, true)
	}
}

// sqlBasicToolbar renders the Basic query action at the end of the condition row:
// one accent Query primary button (condition changes already debounce a query).
func (a *App) sqlBasicToolbar(c *myui.Context) {
	tab := a.ensureBasicResult()
	running := tab != nil && tab.running
	query := sqlTextButton(c, a.t(Label_Button_SQLQuery), lucide.Play(), true).
		Height(sqlControlHeight).Disabled(running).Busy(running)
	if query.Clicked() {
		a.runSQL(true)
	}
	if c.Shortcut(myui.Ctrl, myui.KeyEnter) && !running {
		a.runSQL(true)
	}
}

// openSQLStatementEditor opens the modal SQL editor with the statement formatted one clause per line.
func (a *App) openSQLStatementEditor() {
	e := &a.sql.stmtEditor
	e.draft = formatSQLStatement(a.sql.stmt)
	e.open = true
	a.sqlCompletionDismiss()
}

// sqlDraftForExecution trims surrounding whitespace and trailing statement separators for the query
// backend, while the Advanced editor keeps the user's draft text as written.
func sqlDraftForExecution(draft string) string {
	stmt := strings.TrimSpace(draft)
	for strings.HasSuffix(stmt, ";") {
		stmt = strings.TrimSpace(strings.TrimSuffix(stmt, ";"))
	}
	return stmt
}

// querySQLDraftInNewTab promotes the edited Basic statement into Advanced mode: it inserts the
// statement into the Advanced editor, creates a new Advanced result tab and executes it there.
// The Basic query builder (fields/WHERE/ORDER BY), its statement and its result stay untouched, so
// edits in the modal never feed back into the Basic controls.
func (a *App) querySQLDraftInNewTab() {
	s := &a.sql
	e := &s.stmtEditor
	draft := strings.TrimSpace(e.draft)
	stmt := sqlDraftForExecution(draft)
	if stmt == "" {
		return
	}
	existing := s.advanceDraft
	if strings.TrimSpace(existing) == "" {
		s.advanceDraft = draft
	} else {
		// Append at the end without altering any existing content, keeping one blank line
		// between the old draft and the appended statement.
		sep := "\n\n"
		switch {
		case strings.HasSuffix(existing, "\n\n"):
			sep = ""
		case strings.HasSuffix(existing, "\n"):
			sep = "\n"
		}
		s.advanceDraft = existing + sep + draft
	}
	s.advanceInitialized = true
	s.advanceCaret = len([]rune(s.advanceDraft))
	a.applySQLMode(sqlModeAdvanced)

	table := sqlStatementTable(stmt)
	base := table
	if base == "" {
		base = a.t(Label_SQLTab_Default)
	}
	tab := a.newSQLResultTab(base)
	s.activeTab = a.sqlTabIndexByID(tab.id)
	tab.fromBasic = false
	tab.table = table
	if table != "" {
		a.updateSQLTabDefaultName(tab, table)
	}
	tab.page = 1
	a.startSQLRun(tab, a.effectiveSQLFile(), stmt, 1, a.sqlPageSize())
}

// sqlStatementEditorDialog draws the modal SQL editor opened from the Basic status bar. Its
// confirm action is Query in new tab: edits are not synced back into the Basic query bar.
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
				Label(a.t(Label_Field_SQLStatement)).AutoFocus().
				TextRanges(sqlHighlightRanges(e.draft, a.sql.columns, t)...)
			if area.Focused() {
				area.Border(1, t.Accent)
			}
			a.sqlCompletionField(c, "draft", area, area, &e.draft)
			myui.Row(c).FillWidth().Gap(t.Space(2)).AlignItems(myui.Center).Children(func() {
				myui.Spacer(c).Grow(1)
				if myui.Button(c, a.t(Label_Button_Cancel)).Clicked() {
					e.open = false
					e.draft = ""
					a.sqlCompletionDismiss()
				}
				query := myui.PrimaryButton(c, a.t(Label_Button_SQLQueryNewTab)).
					Border(1, t.AccentPressed).
					Disabled(strings.TrimSpace(e.draft) == "")
				if query.Clicked() {
					a.querySQLDraftInNewTab()
				}
			})
		})
	})
}

// sqlAdvancedCard renders the Advanced workspace: a slim editor toolbar with the
// SQL editor title, shortcut hint and query actions, above an inset editor well with
// a line-number gutter and the shared smart completion. The editor yields to the
// available height; any local or execution error shows in a notice strip below it.
func (a *App) sqlAdvancedCard(c *myui.Context) {
	s := &a.sql
	t := c.Theme()
	spans := splitSQLStatements(s.advanceDraft)
	hasStatements := len(spans) > 0

	myui.Column(c).Fill().Grow(1).Clip().
		Background(t.Surface).Border(1, t.Border).Radius(t.Radius).Children(func() {
		myui.Column(c).Fill().Grow(1).Padding(t.Space(1.5), t.Space(2.5)).Gap(t.Space(1.25)).Clip().Children(func() {
			myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1.25)).Shrink(0).Children(func() {
				sqlIconTile(c, lucide.CodeXml(), 24, 13)
				myui.Text(c, a.t(Label_Section_SQLEditor)).FontSize(t.FontSize).FontWeight(600).SingleLine()
				sqlKeycap(c, "Ctrl+Enter", a.t(Hint_SQLEditorShortcut))
				myui.Spacer(c)
				if b := sqlTextButton(c, a.t(Label_Button_SQLQueryAll), lucide.Layers(), false).
					Height(sqlControlHeight).Disabled(!hasStatements); b.Clicked() {
					s.advanceErr = ""
					a.runAdvancedSQLAll()
				}
				if b := sqlTextButton(c, a.t(Label_Button_SQLQueryNewTab), lucide.Plus(), false).
					Height(sqlControlHeight).Disabled(!hasStatements); b.Clicked() {
					s.advanceErr = ""
					a.runAdvancedSQL(true)
				}
				if b := sqlTextButton(c, a.t(Label_Button_SQLQuery), lucide.Play(), true).
					Height(sqlControlHeight).Disabled(!hasStatements); b.Clicked() {
					s.advanceErr = ""
					a.runAdvancedSQL(false)
				}
			})

			padY := t.Space(1.25)
			padX := t.Space(1.5)
			lineCount := strings.Count(s.advanceDraft, "\n") + 1
			digits := len(strconv.Itoa(max(lineCount, 1)))
			gutterW := t.Space(1.5) + float32(digits)*7 + t.Space(1)
			if gutterW < t.Space(5.5) {
				gutterW = t.Space(5.5)
			}

			well := myui.Row(c).FillWidth().Grow(1).MinHeight(0).Clip().
				Background(t.Background).Border(1, t.Border).Radius(t.Radius)
			well.Children(func() {
				myui.Box(c).Width(gutterW).FillHeight().Draw(func(p *myui.Painter, r myui.Rect) {
					p.Clip(r, 0, func() {
						top := r.Y + padY - s.advanceScroll.Y
						count := s.advanceLines.Count()
						first := 0
						if s.advanceScroll.Y > 0 {
							first = s.advanceLines.At(s.advanceScroll.Y)
						}
						for i := first; i < count; i++ {
							y := top + s.advanceLines.Top(i)
							if y > r.Y+r.H {
								break
							}
							if y+t.Space(4) < r.Y {
								continue
							}
							p.Text(r.X+r.W-float32(digits)*7-t.Space(0.5), y, strconv.Itoa(i+1), 12, t.TextMuted)
						}
					})
				})

				area := myui.TextArea(c, &s.advanceDraft).Font("monospace").FontSize(12).NoWrap().
					Padding(padY, padX).MinHeight(0).FillHeight().Grow(1).
					Background(myui.Transparent).Border(0, myui.Transparent).FocusRing(false).
					Placeholder("SELECT * FROM ...").
					Label(a.t(Label_Section_SQLEditor)).AutoFocus().
					TrackLines(&s.advanceLines).TrackScroll(&s.advanceScroll).
					TextRanges(sqlHighlightRanges(s.advanceDraft, s.columns, t)...)
				if area.Focused() {
					well.Border(1, t.Accent)
				}
				a.sqlCompletionField(c, "advance", area, area, &s.advanceDraft)
				if _, end := area.TextSelection(); end >= 0 {
					s.advanceCaret = end
				}
				if n := len([]rune(s.advanceDraft)); s.advanceCaret > n {
					s.advanceCaret = n
				}
				if s.advanceCaret < 0 {
					s.advanceCaret = 0
				}
			})

			if c.Shortcut(myui.Ctrl, myui.KeyEnter) && hasStatements {
				a.runAdvancedSQL(false)
			}
			a.sqlAdvancedStatusLine(c)
		})
	})
}

// sqlAdvancedStatusLine shows Advanced-mode local/execution errors inside the query card.
func (a *App) sqlAdvancedStatusLine(c *myui.Context) {
	s := &a.sql
	tab := a.activeSQLTab()
	errText := s.advanceErr
	if errText == "" {
		errText = s.metaErr
	}
	if errText == "" {
		errText = s.limitErr
	}
	if errText == "" && tab != nil {
		errText = tab.err
	}
	if errText == "" {
		return
	}
	sqlNotice(c, errText, true)
}

// sqlAutoRefreshField renders the auto-refresh dropdown: off by default (0s), with preset intervals or
// custom seconds available (a seconds input appears next to it when "custom" is selected).
// A clock icon + tooltip replaces a visible text label so the toolbar stays compact.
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

// sqlResultMeta renders the active result's summary: a status dot (or spinner while
// running) followed by elapsed time, column count, row count and page position.
func (a *App) sqlResultMeta(c *myui.Context) {
	tab := a.activeSQLTab()
	t := c.Theme()
	status := a.t(Hint_SQLNotRun)
	running := false
	hasResult := false
	if tab != nil {
		running = tab.running
		hasResult = tab.hasResult
		total := tab.total
		if !hasResult {
			total = 0
		}
		switch {
		case running:
			status = a.t(Label_SQLRunning)
		case hasResult:
			pages := a.sqlTotalPagesFor(tab)
			status = fmt.Sprintf(a.t(Fmt_SQLPageInfo),
				tab.result.Elapsed.Milliseconds(), len(tab.result.Columns), len(tab.result.Rows),
				total, tab.page, pages)
		}
	}
	myui.Row(c).AlignItems(myui.Center).Gap(t.Space(1)).Shrink(0).Children(func() {
		if running {
			myui.Spinner(c).Label(a.t(Label_SQLRunning))
		} else {
			dotColor := t.TextMuted.Alpha(0.45)
			if hasResult {
				dotColor = t.Success
			}
			myui.Box(c).Size(6, 6).Radius(3).Background(dotColor).Shrink(0)
		}
		a.dataText(mutedText(c, status).FontSize(t.FontSize - 2).SingleLine()).
			Shrink(1).MinWidth(0)
	})
}

// sqlResultPane renders the active result tab's table or empty state. Column types are shown in
// the header instead of a separate line below the table. Advanced mode with zero result tabs
// shows the empty state in the result card.
func (a *App) sqlResultPane(c *myui.Context) {
	tab := a.activeSQLTab()
	if tab == nil {
		sqlEmptyState(c, lucide.Table2(), a.t(Hint_SQLNotRun), a.t(Hint_SQLRunToSeeResults))
		return
	}
	t := c.Theme()
	myui.Column(c).Fill().Grow(1).Gap(t.Space(1)).Children(func() {
		switch {
		case !tab.hasResult:
			sqlEmptyState(c, lucide.Table2(), a.t(Hint_SQLNotRun), a.t(Hint_SQLExplorer))
		case len(tab.result.Rows) == 0:
			sqlEmptyState(c, lucide.Table2(), a.t(Hint_SQLNoRows), "")
		default:
			// Widths come from the headers, so a column never truncates its title and the default
			// width is exactly that; the row-number column follows the page's widest number.
			a.refreshSQLColumnWidths(c)
			cols := a.sqlResultColumns()
			tab.rows.Selection = &tab.resultSelection
			tab.rows.CellSelect = true
			// Wide results build only the columns in view; every result column has a width.
			tab.rows.VirtualColumns = true
			// Compact rows: mygo drops the native vertical cell padding when RowHeight is set.
			tab.rows.RowHeight = a.sqlResultRowHeight(c)
			tab.rows.CellsStyle = a.sqlCellsStyle(t)
			tabID := tab.id
			tab.rows.HeaderCell = func(cell myui.Element, col int) { a.sqlHeaderCell(c, cell, col) }
			tab.rows.HeaderMenu = func(m *myui.Menu, col int) { a.sqlHeaderMenu(c, m, col) }
			tab.rows.CellMenu = func(m *myui.Menu, row, col int) { a.sqlCellMenu(c, m, row, col) }
			tab.rows.Label = func(row int) string {
				t := a.sqlTabByID(tabID)
				if t == nil || row < 0 || row >= len(t.result.Rows) {
					return ""
				}
				return strings.Join(t.result.Rows[row], "  ")
			}
			table := myui.Table(c, &tab.rows, cols, len(tab.result.Rows), func(row, col int) {
				t := a.sqlTabByID(tabID)
				if t == nil || row < 0 || row >= len(t.result.Rows) || col < 0 || col >= len(cols) {
					return
				}
				if col == 0 {
					a.sqlRowNumberCellFor(tabID, c, row)
					return
				}
				cells := t.result.Rows[row]
				i := col - 1
				if i >= len(cells) {
					return
				}
				// Alignment is unified to left by the column definitions; numeric only decides whether to use tabular digit glyphs.
				numeric := i < len(t.result.Columns) && isNumericColumnType(t.result.Columns[i].Type)
				cell := a.sqlDataCell(c, cells[i], numeric)
				if t.rows.CellSelected(row, col) {
					// The selection is a translucent Selection rather than a solid Accent, preserving body text contrast.
					cell.TextColor(c.Theme().Text)
				}
			}).Fill().Grow(1).Busy(tab.running)
			table.Label(a.t(Label_Section_SQLResults))
			// The Table has to be built before SelectColumns can resolve the columns, so a header
			// click records the request and applies it here, in the same frame.
			a.applyPendingColumnSelect()
			// A dragged column changes the shown order: write it back into the SELECT list. The
			// table reports a column drag only once the pointer lets go, so no query runs mid-drag.
			if table.Changed() {
				if tab.fromBasic {
					a.syncSQLColumnOrder()
				}
				// A double-click on a divider fits its column; with every cell chosen, the fit
				// applies to every column, as Excel's does for the whole sheet.
				a.maybeAutofitSQLColumns(c)
			}
			a.snapshotSQLWidths()
		}
	})
}

// sqlResultColumns builds the result columns: the leading "#" column numbers the rows, the header
// draws the type and menu button, and columns up to frozenCols stay pinned while the rest scrolls
// sideways. No local sorting is attached: ordering is the query's ORDER BY, applied by the backend.
func (a *App) sqlResultColumns() []myui.TableColumn {
	tab := a.activeSQLTab()
	cols := make([]myui.TableColumn, 0, len(tab.result.Columns)+1)
	// The row-number column is a spreadsheet's row header: a click or drag on its cells chooses
	// whole rows, a click on its header every row and every column. Fixed keeps it first, and its
	// width follows the widest number of the page (Fixed ignores a user's width).
	numWidth := sqlRowNumberWidth
	if tab.rowNumberWidth > 0 {
		numWidth = tab.rowNumberWidth
	}
	cols = append(cols, myui.TableColumn{
		Title: sqlRowNumberTitle, ID: sqlRowNumberID,
		Width: numWidth, MinWidth: numWidth, Align: myui.Start,
		RowHeader: true, Fixed: true, Frozen: true,
	})
	for i, col := range tab.result.Columns {
		// The measured header width is both the default and the minimum: the whole title (icon,
		// name, type, menu button) always fits, and a resize cannot squeeze it further.
		w := sqlColumnWidth
		if i < len(tab.colWidths) && tab.colWidths[i] > 0 {
			w = tab.colWidths[i]
		}
		cols = append(cols, myui.TableColumn{
			// The header is drawn whole by sqlHeaderCell (icon, name, type, menu), so the table's
			// own title stays empty; the ID is the column name for layout and selection.
			ID:    col.Name,
			Width: w, MinWidth: w, Align: myui.Start,
			// Only a leading run of Frozen columns is pinned; the "#" column leads, and every
			// column has a width, which the native table requires.
			Frozen: i < tab.frozenCols,
		})
	}
	return cols
}

// applyPendingColumnSelect applies a column selection requested by a header click. It runs after the
// Table is built, because SelectColumns resolves columns against the built table.
func (a *App) applyPendingColumnSelect() {
	tab := a.activeSQLTab()
	req := tab.pendingColumnSelect
	if req == nil {
		return
	}
	tab.pendingColumnSelect = nil
	tab.rows.SelectColumns(req.from, req.to)
}

// syncSQLColumnOrder writes a column order the user dragged back into the SELECT list, so the
// displayed order and the query stay one thing. It must run after the Table is built.
func (a *App) syncSQLColumnOrder() {
	tab := a.activeSQLTab()
	order := tab.rows.Columns.Order
	if len(order) == 0 || slices.Equal(order, tab.columnOrder) {
		return
	}
	tab.columnOrder = slices.Clone(order)
	names := make([]string, 0, len(order))
	for _, id := range order {
		if id == sqlRowNumberID || !hasSQLResultColumn(tab.result.Columns, id) {
			continue
		}
		names = append(names, id)
	}
	if len(names) == 0 || len(names) != len(tab.result.Columns) {
		return
	}
	current := make([]string, len(tab.result.Columns))
	for i, col := range tab.result.Columns {
		current[i] = col.Name
	}
	if slices.Equal(names, current) {
		return
	}
	s := &a.sql
	s.selectAll = false
	s.selectedFields = make(map[string]bool, len(names))
	for _, name := range names {
		s.selectedFields[name] = true
	}
	s.fieldOrder = names
	a.regenerateSQL()
	a.runSQL(true)
}

// resetSQLTableState forgets the active result tab's view state: freezing, the recorded column order
// and an open header menu. The stored column order and widths go too, since another table's columns
// are different ones.
func (a *App) resetSQLTableState() {
	tab := a.activeSQLTab()
	tab.frozenCols = 0
	tab.columnOrder = nil
	tab.colSelAnchor = ""
	tab.pendingColumnSelect = nil
	tab.headerMenus = make(map[string]*bool)
	tab.colWidths = nil
	a.sql.headerWidths = nil
	a.sql.widthKey = ""
	tab.rowNumberWidth = 0
	tab.lastWidths = nil
	tab.widthCols = ""
	tab.rows.Columns = myui.TableLayout{}
}

// clearSQLResultSelection discards the active result tab's cell selection on the old result,
// preventing row numbers from landing on new data.
func (a *App) clearSQLResultSelection() {
	tab := a.activeSQLTab()
	tab.resultSelection.Clear()
	tab.rows.Cells = myui.ColumnRange{}
}

// clearSQLResultSelectionFor discards one tab's cell selection.
func (a *App) clearSQLResultSelectionFor(tab *sqlResultTab) {
	if tab == nil {
		return
	}
	tab.resultSelection.Clear()
	tab.rows.Cells = myui.ColumnRange{}
}

// initSQLExplorer initializes the page session state (runs only once).
func (a *App) initSQLExplorer() {
	s := &a.sql
	if s.loaded {
		return
	}
	s.loaded = true
	s.queryMode = sqlModeBasic
	if s.splitPercent <= 0 {
		s.splitPercent = sqlSplitDefault
	}
	s.fileSel = a.t(followOption)
	s.tableSel = defaultSQLTable
	s.tables = []string{defaultSQLTable}
	s.orderBy = defaultSQLOrderBy
	s.limit = strconv.Itoa(defaultSQLLimit)
	s.limitApplied = defaultSQLLimit
	s.autoRefreshSel = sqlAutoRefreshOff
	s.autoRefreshCustom = sqlAutoRefreshCustom
	s.autoRefreshEvery = 0
	s.filterDue = time.Time{}
	a.resetSQLSelectedFields()
	if !a.applySQLSession(a.ctrl.SQLSession()) {
		s.queryMode = sqlModeBasic
	}
	tab := a.ensureBasicResult()
	tab.page = 1
	a.updateSQLTabDefaultName(tab, s.tableSel)
	a.regenerateSQL()
	s.sessionObserved = a.sqlSessionSnapshot()
	s.sessionSaved = s.sessionObserved
	s.sessionDirty = false
	s.sessionChangeSeq = 0
	s.sessionSaveAt = time.Time{}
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
				s.metaErr = terr.Error()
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
					if s.queryMode == sqlModeBasic {
						a.resetSQLSelectedFields()
						tab := a.ensureBasicResult()
						tab.page = 1
						a.updateSQLTabDefaultName(tab, s.tableSel)
						a.regenerateSQL()
						a.scheduleSQLRun(true)
					}
				}
			}
			if cerr != nil {
				s.metaOK = false
				s.metaRetry = time.Now().Add(sqlMetaRetry)
				if !corrected {
					// After a table switch this error belongs to the previous table, so ignore it; the next frame reloads with the new table.
					s.metaErr = cerr.Error()
				}
				return
			}
			s.metaOK = true
			s.metaErr = ""
			s.metaTable = table
			s.columns = cols
			if s.queryMode == sqlModeBasic {
				a.syncSQLSelectedFields(cols)
			}
		})
	}()
}

// sqlFileChanged handles database file switching: in Basic mode it reloads tables/column info and
// resets to the first page and re-queries; in Advanced mode it only refreshes metadata for completion,
// leaving the Basic WHERE/fields/SQL untouched.
func (a *App) sqlFileChanged() {
	s := &a.sql
	s.metaKey = ""
	s.metaTable = ""
	s.metaOK = false
	s.metaRetry = time.Time{}
	s.metaErr = ""
	s.columns = nil
	if s.queryMode == sqlModeAdvanced {
		a.refreshSQLMetadata()
		return
	}
	s.filter.rules = nil
	s.filter.err = ""
	// The new file has a different schema, so the old WHERE likely references nonexistent columns; consistent with
	// clearing the filter rules, clear the condition text as well.
	s.where = ""
	tab := a.activeSQLTab()
	tab.page = 1
	tab.err = ""
	a.resetSQLTableState()
	a.resetSQLSelectedFields()
	a.clearSQLResultSelection()
	a.refreshSQLMetadata()
	a.regenerateSQL()
	a.runSQL(true)
}

// sqlTableChanged handles table switching: in Basic mode it reloads column info, resets to the first
// page and re-queries; in Advanced mode it only refreshes metadata for completion, leaving the Basic
// WHERE/fields/SQL untouched.
func (a *App) sqlTableChanged() {
	s := &a.sql
	s.metaKey = ""
	s.metaTable = ""
	s.metaOK = false
	s.metaRetry = time.Time{}
	s.metaErr = ""
	s.columns = nil
	if s.queryMode == sqlModeAdvanced {
		a.refreshSQLMetadata()
		return
	}
	s.filter.rules = nil
	s.filter.err = ""
	// The new table has a different column structure, so the old WHERE likely references nonexistent columns; consistent with
	// clearing the filter rules, clear the condition text as well.
	s.where = ""
	tab := a.activeSQLTab()
	tab.page = 1
	tab.err = ""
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
	if tab := a.activeSQLTab(); tab != nil {
		tab.page = 1
	}
	s.parseWarn = false
	a.regenerateSQL()
	a.scheduleSQLRun(true)
}

// sqlLimitChanged handles a LIMIT input change in the pager: Basic tabs rewrite the Basic statement
// tail and debounce a re-query; Advanced tabs re-run their own stored statement with the new page size.
func (a *App) sqlLimitChanged() {
	tab := a.activeSQLTab()
	if tab == nil {
		return
	}
	if tab.fromBasic {
		a.rewritePagedTail()
		a.scheduleSQLRun(true)
		return
	}
	tab.page = 1
	a.clearSQLResultSelectionFor(tab)
	if tab.baseStmt != "" {
		a.startSQLRun(tab, tab.file, tab.baseStmt, 1, a.sqlPageSize())
	}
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
	basic := a.ensureBasicResult()
	if parts.Limit > 0 && parts.Offset >= 0 && parts.Offset%parts.Limit == 0 {
		basic.page = parts.Offset/parts.Limit + 1
	} else if parts.Limit > 0 {
		basic.page = 1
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

// rewritePagedTail replaces only the LIMIT/OFFSET tail at the end of the Basic statement, leaving the body unchanged.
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
	s.stmt = buildPagedSQL(base, a.sqlPageSize(), a.ensureBasicResult().page)
}

// regenerateSQL rebuilds the Basic SQL text from the current table, conditions, LIMIT, and the
// active tab's page number. baseStmt has no paging suffix and is used to have the backend query by
// page/pageSize; stmt is the complete statement displayed in the editor (including LIMIT/OFFSET).
func (a *App) regenerateSQL() {
	s := &a.sql
	base := buildSQLQuery(s.tableSel, a.sqlSelectExpression(), s.where, s.orderBy)
	s.baseStmt = base
	s.stmt = buildPagedSQL(base, a.sqlPageSize(), a.ensureBasicResult().page)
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
	tab := a.activeSQLTab()
	if n != s.limitApplied {
		s.limitApplied = n
		if tab != nil {
			tab.page = 1
		}
	}
	if tab == nil {
		// Advanced with zero result tabs: store the page size for the next query.
		return
	}
	if !tab.fromBasic {
		if tab.baseStmt != "" {
			a.rerunSQLTab(tab)
		}
		return
	}
	a.runSQL(true)
}

// effectiveSQLFile resolves the database file used for new queries.
func (a *App) effectiveSQLFile() string {
	file := a.effectiveFile(a.sql.fileSel)
	if file == "" {
		file = a.dash.status.DBFile
	}
	return file
}

// startSQLRun launches one paged query into a result tab. Each run bumps the tab's sequence number
// so stale async results (after a newer run or closing the tab) are discarded.
func (a *App) startSQLRun(tab *sqlResultTab, file, stmt string, page, pageSize int) {
	if tab == nil {
		return
	}
	s := &a.sql
	tab.runSeq++
	seq := tab.runSeq
	tabID := tab.id
	tab.running = true
	tab.err = ""
	tab.file = file
	tab.baseStmt = stmt
	tab.page = page
	s.lastRun = time.Now()
	set := a.ctrl.Settings()
	timeout := time.Duration(set.SQLTimeoutSeconds) * time.Second
	go func() {
		res, err := a.ctrl.RunSQLPage(context.Background(), file, stmt, page, pageSize, timeout)
		a.runUI(func() {
			cur := a.sqlTabByID(tabID)
			if cur == nil || cur.runSeq != seq {
				return
			}
			cur.running = false
			if err != nil {
				cur.err = err.Error()
				return
			}
			cur.result = res
			cur.hasResult = true
			cur.total = res.Total
			cur.err = ""
			// The row numbers of the new result are unrelated to the old selection; clear it first, then let Table rebind.
			a.clearSQLResultSelectionFor(cur)
			if res.Page > 0 {
				cur.page = res.Page
			}
			// The backend may narrow the page size according to the Settings maximum rows: sync the input only when the user has not changed the selection.
			if res.PageSize > 0 && res.PageSize < pageSize && s.limitApplied == pageSize {
				s.limitApplied = res.PageSize
				s.limit = strconv.Itoa(res.PageSize)
				if cur.fromBasic && a.ensureBasicResult() == cur {
					a.rewritePagedTail()
				}
			}
			// When a hand-edited OFFSET is out of range (or the page size was narrowed), clamp the page number
			// back to the valid range, avoiding a garbled "page N/M" display; also rewrite the Basic editor's
			// paging tail when this tab belongs to the Basic query bar.
			if pages := a.sqlTotalPagesFor(cur); cur.page > pages {
				cur.page = pages
				if cur.fromBasic && a.ensureBasicResult() == cur {
					a.rewritePagedTail()
				}
			}
		})
	}()
}

// rerunSQLTab re-runs a tab's stored query snapshot at its current page.
func (a *App) rerunSQLTab(tab *sqlResultTab) {
	if tab == nil {
		return
	}
	if tab.baseStmt == "" {
		a.runSQL(tab.page <= 1)
		return
	}
	if tab.running {
		if tab.fromBasic {
			s := &a.sql
			s.filterDue = time.Now().Add(sqlHeartbeat)
			s.filterResetPage = false
		}
		return
	}
	file := tab.file
	if file == "" {
		file = a.effectiveSQLFile()
	}
	a.startSQLRun(tab, file, tab.baseStmt, tab.page, a.sqlPageSize())
}

// runSQL executes the Basic query in the background into the Basic result; when resetPage is
// true it returns to the first page.
func (a *App) runSQL(resetPage bool) {
	s := &a.sql
	tab := a.ensureBasicResult()
	if tab == nil {
		return
	}
	if resetPage {
		tab.page = 1
	}
	if tab.running {
		// A query is already running: record this intent and execute it after that one finishes, so table switches/page changes are not silently dropped.
		s.filterDue = time.Now().Add(sqlHeartbeat)
		s.filterResetPage = false
		return
	}
	if tab.page < 1 {
		tab.page = 1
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
		tab.err = a.t(Msg_SQLEmpty)
		return
	}
	// After an explicit execution (including Enter/refresh/paging), do not send another debounced query.
	s.filterDue = time.Time{}
	tab.fromBasic = true
	tab.table = s.tableSel
	a.updateSQLTabDefaultName(tab, s.tableSel)
	s.lastRun = time.Now()
	a.startSQLRun(tab, a.effectiveSQLFile(), stmt, tab.page, s.limitApplied)
}

// runAdvancedSQL executes the Advanced statement at the caret into the active tab, or into a new tab.
func (a *App) runAdvancedSQL(newTab bool) {
	s := &a.sql
	span, ok := sqlStatementAtCaret(s.advanceDraft, s.advanceCaret)
	if !ok || strings.TrimSpace(span.Text) == "" {
		s.advanceErr = a.t(Msg_SQLEmpty)
		return
	}
	stmt := strings.TrimSpace(span.Text)
	s.advanceErr = ""
	file := a.effectiveSQLFile()
	table := sqlStatementTable(stmt)
	if newTab {
		a.newAdvancedSQLTab(table, stmt, file)
		return
	}
	tab := a.activeAdvancedSQLTab()
	if tab == nil {
		// Query without an active tab creates one (zero tabs is a valid state).
		a.newAdvancedSQLTab(table, stmt, file)
		return
	}
	tab.fromBasic = false
	a.updateSQLTabDefaultName(tab, table)
	tab.page = 1
	a.startSQLRun(tab, file, stmt, 1, a.sqlPageSize())
}

// newAdvancedSQLTab creates, activates and runs a new Advanced result tab for stmt.
func (a *App) newAdvancedSQLTab(table, stmt, file string) *sqlResultTab {
	s := &a.sql
	base := table
	if base == "" {
		base = a.t(Label_SQLTab_Default)
	}
	tab := a.newSQLResultTab(base)
	s.activeTab = a.sqlTabIndexByID(tab.id)
	tab.fromBasic = false
	tab.table = table
	if table != "" {
		a.updateSQLTabDefaultName(tab, table)
	}
	tab.page = 1
	a.startSQLRun(tab, file, stmt, 1, a.sqlPageSize())
	return tab
}

// runAdvancedSQLAll splits the Advanced editor into statements and runs each into its own new result tab.
func (a *App) runAdvancedSQLAll() {
	s := &a.sql
	spans := splitSQLStatements(s.advanceDraft)
	if len(spans) == 0 {
		s.advanceErr = a.t(Msg_SQLEmpty)
		return
	}
	s.advanceErr = ""
	file := a.effectiveSQLFile()
	var last *sqlResultTab
	for _, span := range spans {
		stmt := strings.TrimSpace(span.Text)
		if stmt == "" {
			continue
		}
		table := sqlStatementTable(stmt)
		base := table
		if base == "" {
			base = a.t(Label_SQLTab_Default)
		}
		tab := a.newSQLResultTab(base)
		tab.fromBasic = false
		tab.table = table
		if table != "" {
			a.updateSQLTabDefaultName(tab, table)
		}
		tab.page = 1
		last = tab
		a.startSQLRun(tab, file, stmt, 1, a.sqlPageSize())
	}
	if last != nil {
		if idx := a.sqlTabIndexByID(last.id); idx >= 0 {
			s.activeTab = idx
		}
	}
}

// maybeAutoRefreshSQL periodically re-queries the first page of the active query; after Basic
// condition changes it debounces a re-query first. Advanced refreshes the active tab's first page.
func (a *App) maybeAutoRefreshSQL() {
	s := &a.sql
	if s.queryMode == sqlModeBasic {
		tab := a.ensureBasicResult()
		// Do not clear the pending debounced query while a query is running, otherwise this condition change would be lost.
		if tab.running {
			return
		}
		if !s.filterDue.IsZero() && !time.Now().Before(s.filterDue) {
			s.filterDue = time.Time{}
			a.runSQL(s.filterResetPage)
			return
		}
		// Do not auto-refresh while the user is on a deeper page, avoiding the data shifting wholesale while being read.
		if s.autoRefreshEvery <= 0 || !tab.hasResult || tab.page > 1 {
			return
		}
		if time.Since(s.lastRun) < s.autoRefreshEvery {
			return
		}
		a.runSQL(true)
		return
	}
	tab := a.activeAdvancedSQLTab()
	if tab == nil || tab.running || s.autoRefreshEvery <= 0 || !tab.hasResult || tab.page > 1 {
		return
	}
	if time.Since(s.lastRun) < s.autoRefreshEvery {
		return
	}
	a.rerunSQLTab(tab)
}

// sqlStatusStatement returns the read-only SQL shown in the table status bar and whether it
// belongs to Basic mode. Basic uses the generated statement; Advanced uses the active result
// tab's executed statement snapshot, never the unsaved editor draft.
func (a *App) sqlStatusStatement() (string, bool) {
	s := &a.sql
	if s.queryMode == sqlModeBasic {
		return strings.TrimSpace(s.stmt), true
	}
	tab := a.activeAdvancedSQLTab()
	if tab == nil {
		return "", false
	}
	return strings.TrimSpace(tab.baseStmt), false
}

// singleLineSQL flattens line breaks for the one-line status display without altering the copied
// and tooltip text.
func singleLineSQL(stmt string) string {
	r := strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ")
	return strings.TrimSpace(r.Replace(stmt))
}

// copySQLStatusStatement copies the status SQL to the clipboard without opening a dialog or
// covering the bottom status card with a toast.
func (a *App) copySQLStatusStatement(c *myui.Context, stmt string) {
	if strings.TrimSpace(stmt) == "" {
		return
	}
	c.WriteClipboard(stmt)
}

// sqlStatusCard renders the bottom query bar. The result summary now lives in the
// result card header; the status card carries the readonly SQL statement (+ copy),
// auto-refresh, the paging cluster and the export action. Clicking the statement
// opens the modal editor in Basic and copies it in Advanced.
func (a *App) sqlStatusCard(c *myui.Context) {
	t := c.Theme()
	myui.Row(c).FillWidth().Shrink(0).AlignItems(myui.Center).Gap(t.Space(1.25)).
		Padding(t.Space(1.5), t.Space(2)).
		Background(t.Surface).Border(1, t.Border).Radius(t.Radius).Children(func() {
		a.sqlStatusStatementCell(c)
		a.sqlAutoRefreshField(c)
		sqlVerticalRule(c, t.Space(5))
		a.sqlPageSelector(c)
		sqlVerticalRule(c, t.Space(5))
		a.sqlExportButton(c)
	})
}

// sqlStatusStatementCell renders the single-line readonly SQL statement chip and its copy button.
func (a *App) sqlStatusStatementCell(c *myui.Context) {
	t := c.Theme()
	stmt, basic := a.sqlStatusStatement()
	display := singleLineSQL(stmt)
	chip := myui.Row(c).Grow(1).Shrink(1).MinWidth(0).Height(34).AlignItems(myui.Center).
		Gap(t.Space(0.75)).PaddingRight(t.Space(0.5)).PaddingLeft(t.Space(1.25)).
		Radius(t.Radius).Background(t.Background).Border(1, t.Border).Transition(motionColor)
	if stmt == "" {
		chip.Children(func() {
			myui.Icon(c, lucide.CodeXml()).Size(13, 13).TextColor(t.TextMuted).Shrink(0)
			mutedText(c, a.t(Label_Field_SQLStatement)).FontSize(t.FontSize - 2).
				SingleLine().Grow(1).Shrink(1).MinWidth(0)
			sqlIconButton(c, lucide.Copy(), a.t(Label_Button_CopySQL), true)
		})
		return
	}
	chip.Children(func() {
		myui.Icon(c, lucide.CodeXml()).Size(13, 13).TextColor(t.Accent).Shrink(0)
		sqlBtn := myui.ButtonBase(c).Label(a.t(Label_Field_SQLStatement)).
			Grow(1).Shrink(1).MinWidth(0).AlignItems(myui.Center).Justify(myui.Start).
			Padding(t.Space(0.5), t.Space(1)).Radius(t.Radius).Transition(motionColor)
		if sqlBtn.Hovered() {
			sqlBtn.Background(t.SurfaceHover)
		}
		if sqlBtn.Clicked() {
			if basic {
				a.openSQLStatementEditor()
			} else {
				a.copySQLStatusStatement(c, stmt)
			}
		}
		sqlBtn.Tooltip(stmt).Children(func() {
			a.dataText(myui.Text(c, display).SingleLine().TextColor(t.Text).
				FontSize(t.FontSize - 2))
		})
		if sqlIconButton(c, lucide.Copy(), a.t(Label_Button_CopySQL), false) {
			a.copySQLStatusStatement(c, stmt)
		}
		// In Basic mode the statement belongs to the query bar, so editing opens the
		// modal editor; make that affordance explicit beside copy.
		if basic {
			if sqlIconButton(c, lucide.Pencil(), a.t(Label_Button_EditSQL), false) {
				a.openSQLStatementEditor()
			}
		}
	})
}

// sqlPageSelector renders the paging cluster (LIMIT, first/prev/page/next/last and
// jump-to-page) as one inset control group in the bottom status card. It is disabled
// when Advanced has no active tab.
func (a *App) sqlPageSelector(c *myui.Context) {
	s := &a.sql
	tab := a.activeSQLTab()
	t := c.Theme()
	enabled := tab != nil
	pages := a.sqlTotalPagesFor(tab)
	page := 1
	if tab != nil {
		page = tab.page
		if page < 1 {
			page = 1
		}
	}
	pageLabel := "0 / 0"
	if enabled {
		pageLabel = fmt.Sprintf("%d / %d", page, pages)
	}
	myui.Row(c).AlignItems(myui.Center).Gap(t.Space(0.5)).Shrink(0).Height(34).
		PaddingX(t.Space(1)).Radius(t.Radius).Background(t.Background).Border(1, t.Border).
		Children(func() {
			a.sqlPagerLimitField(c)
			myui.Box(c).Width(1).Height(t.Space(4)).Background(t.Border).Shrink(0)
			if sqlIconButton(c, lucide.ChevronsLeft(), a.t(Label_Button_FirstPage), !enabled || page <= 1) {
				a.gotoSQLPage(1)
			}
			if sqlIconButton(c, lucide.ChevronLeft(), a.t(Label_Button_PrevPage), !enabled || page <= 1) {
				a.gotoSQLPage(page - 1)
			}
			a.dataText(myui.Text(c, pageLabel).FontSize(t.FontSize - 2).FontWeight(600).
				TextColor(t.Text).TextAlign(myui.Center).Width(t.Rem(3.2)).SingleLine())
			if sqlIconButton(c, lucide.ChevronRight(), a.t(Label_Button_NextPage), !enabled || page >= pages) {
				a.gotoSQLPage(page + 1)
			}
			if sqlIconButton(c, lucide.ChevronsRight(), a.t(Label_Button_LastPage), !enabled || page >= pages) {
				a.gotoSQLPage(pages)
			}
			myui.Box(c).Width(1).Height(t.Space(4)).Background(t.Border).Shrink(0)
			jump := myui.TextInput(c, &s.jumpPage).Width(t.Rem(2.8)).Placeholder("#").
				Label(a.t(Label_Button_JumpToPage)).Disabled(!enabled)
			if jump.Submitted() && enabled {
				a.jumpSQLPage(pages)
			}
		})
}

// sqlPagerLimitField renders the LIMIT input (rows per page) on the left of the pager,
// adjacent to the page buttons so the per-page count can be adjusted directly while paging.
func (a *App) sqlPagerLimitField(c *myui.Context) {
	s := &a.sql
	tab := a.activeSQLTab()
	t := c.Theme()
	myui.Row(c).Gap(t.Space(0.75)).AlignItems(myui.Center).Shrink(0).Children(func() {
		mutedText(c, a.t(Label_Field_SQLLimit)).FontSize(t.FontSize - 3).SingleLine()
		input := myui.TextInput(c, &s.limit).Width(t.Rem(3.6)).
			Placeholder("100").Label(a.t(Label_Field_SQLLimit)).Disabled(tab == nil)
		if input.Changed() && tab != nil {
			if n, err := sqlParseLimit(s.limit); err == nil {
				s.limitErr = ""
				if n != s.limitApplied {
					s.limitApplied = n
					if tab != nil {
						tab.page = 1
					}
				}
				a.sqlLimitChanged()
			} else {
				s.limitErr = fmt.Sprintf(a.t(Msg_LimitInvalid), maxSQLPageSize)
			}
		}
		if input.Submitted() && tab != nil {
			a.applySQLLimit()
		}
	})
}

// gotoSQLPage switches the active result tab to the specified page and re-runs its stored query,
// also deferring the auto-refresh timer.
func (a *App) gotoSQLPage(page int) {
	tab := a.activeSQLTab()
	if tab == nil {
		return
	}
	if page < 1 {
		page = 1
	}
	tab.page = page
	a.sql.lastRun = time.Now()
	a.clearSQLResultSelectionFor(tab)
	if tab.fromBasic {
		a.rewritePagedTail()
	}
	a.rerunSQLTab(tab)
}

// jumpSQLPage validates and jumps to the entered page number.
func (a *App) jumpSQLPage(pages int) {
	s := &a.sql
	tab := a.activeSQLTab()
	if tab == nil {
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(s.jumpPage))
	if err != nil || n < 1 || n > pages {
		tab.err = fmt.Sprintf(a.t(Msg_InvalidPage), pages)
		return
	}
	tab.err = ""
	s.jumpPage = ""
	if n == tab.page {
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

// sqlTotalPagesFor returns a tab's total page count (1 when there is no data).
func (a *App) sqlTotalPagesFor(tab *sqlResultTab) int {
	if tab == nil {
		return 1
	}
	total := tab.total
	if total <= 0 {
		return 1
	}
	ps := int64(a.sqlPageSize())
	return int((total + ps - 1) / ps)
}

// sqlIconButton draws a compact flat icon button with an accessible name; when
// disabled it does not respond to clicks. Used by the paging cluster and copy action.
func sqlIconButton(c *myui.Context, icon *myui.SVG, label string, disabled bool) bool {
	t := c.Theme()
	btn := myui.Button(c, "").Label(label).Tooltip(label).Disabled(disabled).
		Size(26, 26).Padding(0).Radius(t.Radius).
		Background(myui.Transparent).Border(0, myui.Transparent).Transition(motionColor)
	if !disabled && btn.Hovered() {
		btn.Background(t.SurfaceHover)
	}
	btn.Children(func() { myui.Icon(c, icon).Size(14, 14).TextColor(t.TextMuted) })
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
