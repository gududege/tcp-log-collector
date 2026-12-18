package ui

import (
	"strings"
	"testing"

	myui "github.com/egoist/mygo/ui"

	"tcp-log-collector/internal/config"
)

func TestSQLBasicStatusBarIsReadonlyAndCopyable(t *testing.T) {
	app, tt, _, _ := newSQLAdvancedFixture(t)
	tt.Frame()

	if _, ok := tt.AccessByRole(myui.RoleTextField, "SQL 语句"); ok {
		t.Fatalf("Basic should not show an editable SQL statement input")
	}
	if _, ok := tt.AccessByRole(myui.RoleSplitter, ""); ok {
		t.Fatalf("Basic should not expose a drag splitter")
	}
	if tt.HasText("关闭 Tab") {
		t.Fatalf("Basic should not show result tabs")
	}
	status, ok := tt.AccessByRole(myui.RoleButton, "SQL 语句")
	if !ok || status.Bounds.W <= 0 {
		t.Fatalf("status bar SQL is missing: %+v", status)
	}
	// The copy icon copies the Basic statement without opening the modal.
	if err := tt.Click("复制 SQL"); err != nil {
		t.Fatalf("Click copy SQL: %v", err)
	}
	tt.Frame()
	if app.sql.stmtEditor.open {
		t.Errorf("copying SQL opened the modal editor")
	}
	if got := tt.Clipboard(); got != app.sql.stmt {
		t.Errorf("clipboard = %q, want Basic statement %q", got, app.sql.stmt)
	}

	// Clicking the statement text or its Edit button opens the modal editor.
	if _, ok := tt.AccessByRole(myui.RoleButton, "编辑 SQL"); !ok {
		t.Errorf("Basic status bar is missing the Edit SQL button")
	}
	if err := tt.Click("SQL 语句"); err != nil {
		t.Fatalf("Click status SQL: %v", err)
	}
	tt.Frame()
	if !app.sql.stmtEditor.open {
		t.Fatalf("clicking status SQL did not open the modal editor")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("Cancel modal: %v", err)
	}
	tt.Frame()
	if err := tt.Click("编辑 SQL"); err != nil {
		t.Fatalf("Click Edit SQL: %v", err)
	}
	tt.Frame()
	if !app.sql.stmtEditor.open {
		t.Fatalf("clicking Edit SQL did not open the modal editor")
	}
}

func TestSQLAdvancedStatusBarShowsAndCopiesActiveTab(t *testing.T) {
	app, tt, sched, f := newSQLAdvancedFixture(t)
	stmtA := `SELECT id FROM "logs_a"`
	stmtB := `SELECT id FROM "logs_b"`
	f.sqlResults = map[string]QueryResult{
		stmtA: {Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}}, Rows: [][]string{{"A"}}},
		stmtB: {Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}}, Rows: [][]string{{"B"}}},
	}
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	if got, basic := app.sqlStatusStatement(); basic || got != "" {
		t.Fatalf("zero tabs should have no status statement: %q basic=%v", got, basic)
	}

	app.sql.advanceDraft = stmtA
	tt.Frame()
	if err := tt.Click("在新页面中查询"); err != nil {
		t.Fatalf("Click query in new tab: %v", err)
	}
	pump(t, tt, sched, "advanced tab result", func() bool {
		return len(app.sql.tabs) == 1 && !app.activeSQLTab().running
	})

	// The status bar shows the executed statement of the active tab, not the live editor draft.
	app.sql.advanceDraft = stmtB
	tt.Frame()
	if got, basic := app.sqlStatusStatement(); basic || got != stmtA {
		t.Fatalf("status statement = %q basic=%v, want tab statement %q", got, basic, stmtA)
	}
	if err := tt.Click("SQL 语句"); err != nil {
		t.Fatalf("Click Advanced status SQL: %v", err)
	}
	tt.Frame()
	if app.sql.stmtEditor.open {
		t.Fatalf("clicking Advanced status SQL opened a modal")
	}
	if got := tt.Clipboard(); got != stmtA {
		t.Errorf("clipboard = %q, want %q", got, stmtA)
	}
	if app.sql.advanceDraft != stmtB {
		t.Errorf("status click changed the editor draft: %q", app.sql.advanceDraft)
	}
	if len(app.sql.tabs) != 1 {
		t.Errorf("status click changed tab count: %d", len(app.sql.tabs))
	}

	// A second tab in a new tab, then switching back, updates the status statement.
	if err := tt.Click("在新页面中查询"); err != nil {
		t.Fatalf("Click second query in new tab: %v", err)
	}
	pump(t, tt, sched, "second advanced tab", func() bool {
		return len(app.sql.tabs) == 2 && !app.activeSQLTab().running && app.activeSQLTab().baseStmt == stmtB
	})
	if got, _ := app.sqlStatusStatement(); got != stmtB {
		t.Fatalf("status after second tab = %q, want %q", got, stmtB)
	}
	if err := tt.Click("logs_a 1"); err != nil {
		t.Fatalf("Click first Advanced tab: %v", err)
	}
	tt.Frame()
	if got, basic := app.sqlStatusStatement(); basic || got != stmtA {
		t.Fatalf("status statement after tab switch = %q basic=%v, want %q", got, basic, stmtA)
	}
	if err := tt.Click("SQL 语句"); err != nil {
		t.Fatalf("Click status SQL after tab switch: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != stmtA {
		t.Errorf("clipboard after tab switch = %q, want %q", got, stmtA)
	}
}

func TestSQLQueryInNewTabFromBasicPreservesAdvanced(t *testing.T) {
	app, tt, sched, f := newSQLAdvancedFixture(t)
	stmtA := `SELECT id FROM "logs_a"`
	stmtB := `SELECT id FROM "logs_b"`
	f.sqlResults = map[string]QueryResult{
		stmtA: {Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}}, Rows: [][]string{{"A"}}},
		stmtB: {Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}}, Rows: [][]string{{"B"}}},
	}
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	app.sql.advanceDraft = stmtA
	tt.Frame()
	if err := tt.Click("在新页面中查询"); err != nil {
		t.Fatalf("Click query in new tab: %v", err)
	}
	pump(t, tt, sched, "first advanced tab", func() bool {
		return len(app.sql.tabs) == 1 && !app.activeSQLTab().running
	})
	firstAdvID := app.sql.tabs[0].id

	if err := tt.Click("基础"); err != nil {
		t.Fatalf("Click Basic: %v", err)
	}
	tt.Frame()
	basic := app.ensureBasicResult()
	basicStmt, basicWhere, basicOrder := app.sql.stmt, app.sql.where, app.sql.orderBy
	basicRows := basic.result.Rows

	if err := tt.Click("SQL 语句"); err != nil {
		t.Fatalf("Click status SQL: %v", err)
	}
	tt.Frame()
	app.sql.stmtEditor.draft = stmtB
	tt.Frame()
	if app.sql.stmt != basicStmt || app.sql.where != basicWhere || app.sql.orderBy != basicOrder {
		t.Fatalf("modal edit leaked into Basic controls: stmt=%q where=%q order=%q", app.sql.stmt, app.sql.where, app.sql.orderBy)
	}
	if err := tt.Click("在新页面中查询"); err != nil {
		t.Fatalf("Click Query in new tab: %v", err)
	}
	pump(t, tt, sched, "second advanced tab", func() bool {
		return app.sql.queryMode == sqlModeAdvanced && len(app.sql.tabs) == 2 &&
			app.activeSQLTab().baseStmt == stmtB && !app.activeSQLTab().running
	})

	if app.sql.advanceDraft != stmtA+"\n\n"+stmtB {
		t.Errorf("Advanced draft after append = %q, want %q", app.sql.advanceDraft, stmtA+"\n\n"+stmtB)
	}
	if app.sql.stmt != basicStmt || app.sql.where != basicWhere || app.sql.orderBy != basicOrder {
		t.Errorf("Basic query bar changed after Query in new tab: stmt=%q where=%q order=%q", app.sql.stmt, app.sql.where, app.sql.orderBy)
	}
	if len(basic.result.Rows) != len(basicRows) || len(basicRows) == 0 || basic.result.Rows[0][0] != "1" {
		t.Errorf("Basic result changed: %v", basic.result.Rows)
	}
	if app.sql.tabs[0].id != firstAdvID || app.sql.tabs[0].baseStmt != stmtA {
		t.Errorf("existing Advanced tabs were not preserved: %+v", app.sql.tabs)
	}
}

func TestSQLBasicQueryDoesNotOverwriteAdvancedTabs(t *testing.T) {
	app, tt, sched, f := newSQLAdvancedFixture(t)
	stmtA := `SELECT id FROM "logs_a"`
	f.sqlResults = map[string]QueryResult{
		stmtA: {Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}}, Rows: [][]string{{"A"}}},
	}
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	app.sql.advanceDraft = stmtA
	tt.Frame()
	if err := tt.Click("在新页面中查询"); err != nil {
		t.Fatalf("Click query in new tab: %v", err)
	}
	pump(t, tt, sched, "advanced tab result", func() bool {
		return len(app.sql.tabs) == 1 && !app.activeSQLTab().running
	})
	advID, advBase := app.sql.tabs[0].id, app.sql.tabs[0].baseStmt

	if err := tt.Click("基础"); err != nil {
		t.Fatalf("Click Basic: %v", err)
	}
	tt.Frame()
	app.sql.where = "id > 5"
	app.regenerateSQL()
	app.runSQL(true)
	pump(t, tt, sched, "basic rerun", func() bool { return !app.ensureBasicResult().running })

	if len(app.sql.tabs) != 1 {
		t.Fatalf("Basic query changed Advanced tab count: %d", len(app.sql.tabs))
	}
	if app.sql.tabs[0].id != advID || app.sql.tabs[0].baseStmt != advBase {
		t.Errorf("Basic query modified Advanced tab: id=%d base=%q", app.sql.tabs[0].id, app.sql.tabs[0].baseStmt)
	}
	if rows := app.sql.tabs[0].result.Rows; len(rows) != 1 || rows[0][0] != "A" {
		t.Errorf("Advanced tab result overwritten by Basic query: %v", rows)
	}
	if !strings.Contains(app.ensureBasicResult().baseStmt, "WHERE id > 5") {
		t.Errorf("Basic result statement was not updated: %q", app.ensureBasicResult().baseStmt)
	}
}

func TestSQLAdvancedLayoutNoOverlapAndCardGap(t *testing.T) {
	app, tt, sched, _ := newSQLAdvancedFixture(t)
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	app.sql.advanceDraft = `SELECT id FROM "logs_a"`
	tt.Frame()
	if err := tt.Click("在新页面中查询"); err != nil {
		t.Fatalf("Click query in new tab: %v", err)
	}
	pump(t, tt, sched, "advanced tab", func() bool { return len(app.sql.tabs) == 1 && !app.activeSQLTab().running })
	tt.Frame()
	tt.Frame()

	editor, ok := tt.AccessByRole(myui.RoleTextField, "SQL 编辑器")
	if !ok || editor.Bounds.W <= 0 || editor.Bounds.H <= 0 {
		t.Fatalf("Advanced editor not found: %+v", editor)
	}
	queryBtn, ok := tt.AccessByRole(myui.RoleButton, "查询")
	if !ok {
		t.Fatalf("Query button not found")
	}
	tabBtn, ok := tt.AccessByRole(myui.RoleButton, "logs_a 1")
	if !ok {
		t.Fatalf("result tab not found")
	}
	splitter, ok := tt.AccessByRole(myui.RoleSplitter, "")
	if !ok {
		t.Fatalf("splitter not found")
	}
	tableBox, ok := tt.AccessByRole(myui.RoleTable, "查询结果")
	if !ok {
		t.Fatalf("Advanced result table not found")
	}
	statusSQL, ok := tt.AccessByRole(myui.RoleButton, "SQL 语句")
	if !ok {
		t.Fatalf("Advanced status SQL button not found")
	}
	if statusSQL.Bounds.Y < tableBox.Bounds.Y+tableBox.Bounds.H+10 {
		t.Errorf("Advanced table and status card are not separated: table bottom=%.1f status top=%.1f",
			tableBox.Bounds.Y+tableBox.Bounds.H, statusSQL.Bounds.Y)
	}

	// The query actions live in the editor card header, above the editor well.
	if queryBtn.Bounds.Y+queryBtn.Bounds.H > editor.Bounds.Y {
		t.Errorf("editor toolbar overlaps the editor: button bottom %.2f > editor top %.2f",
			queryBtn.Bounds.Y+queryBtn.Bounds.H, editor.Bounds.Y)
	}
	editorBottom := editor.Bounds.Y + editor.Bounds.H
	if splitter.Bounds.Y <= editorBottom {
		t.Errorf("no gap between editor and splitter: editor bottom %.2f, splitter top %.2f",
			editorBottom, splitter.Bounds.Y)
	}
	splitterBottom := splitter.Bounds.Y + splitter.Bounds.H
	if tabBtn.Bounds.Y <= splitterBottom {
		t.Errorf("no gap between splitter and result card: splitter bottom %.2f, tab top %.2f",
			splitterBottom, tabBtn.Bounds.Y)
	}

	// A shorter split area must keep the editor, toolbar and result controls inside the card.
	tt.SetSize(1280, 520)
	tt.Frame()
	tt.Frame()
	editor, ok = tt.AccessByRole(myui.RoleTextField, "SQL 编辑器")
	if !ok {
		t.Fatalf("Advanced editor missing after resize")
	}
	queryBtn, ok = tt.AccessByRole(myui.RoleButton, "查询")
	if !ok {
		t.Fatalf("Query button missing after resize")
	}
	if editor.Bounds.H <= 0 {
		t.Errorf("editor has no height after resize: %+v", editor.Bounds)
	}
	if queryBtn.Bounds.Y+queryBtn.Bounds.H > editor.Bounds.Y {
		t.Errorf("resized toolbar overlaps the editor: button bottom %.2f > editor top %.2f",
			queryBtn.Bounds.Y+queryBtn.Bounds.H, editor.Bounds.Y)
	}
}

func TestSQLBasicSingleRowAndStatusCardLayout(t *testing.T) {
	app, tt, _, _ := newSQLAdvancedFixture(t)
	tt.SetSize(1100, 640)
	tt.Frame()
	tt.Frame()

	// Saved-query actions and the mode switch live in the workspace header.
	load, ok := tt.AccessByRole(myui.RoleButton, "加载")
	if !ok {
		t.Fatalf("load button not found")
	}
	save, ok := tt.AccessByRole(myui.RoleButton, "保存查询")
	if !ok {
		t.Fatalf("save button not found")
	}

	// The Basic condition fields and the Refresh / Query actions share one row at the minimum width.
	fieldsLabel, ok := tt.Find("FIELDS")
	if !ok {
		t.Fatalf("fields label not found")
	}
	fields, ok := tt.Access("字段")
	if !ok {
		t.Fatalf("fields field not found")
	}
	whereLabel, ok := tt.Find("WHERE")
	if !ok {
		t.Fatalf("WHERE label not found")
	}
	orderLabel, ok := tt.Find("ORDER BY")
	if !ok {
		t.Fatalf("ORDER BY label not found")
	}
	whereInput, ok := tt.AccessByRole(myui.RoleTextField, "WHERE")
	if !ok {
		t.Fatalf("WHERE input not found")
	}
	orderInput, ok := tt.AccessByRole(myui.RoleTextField, "ORDER BY")
	if !ok {
		t.Fatalf("ORDER BY input not found")
	}
	query, ok := tt.AccessByRole(myui.RoleButton, "查询")
	if !ok {
		t.Fatalf("query button not found")
	}
	if _, ok := tt.AccessByRole(myui.RoleButton, "刷新"); ok {
		t.Errorf("Basic mode should only expose the primary Query action, not a duplicate Refresh button")
	}
	rowCenter := func(b myui.Rect) float32 { return b.Y + b.H/2 }
	queryY := rowCenter(fields.Bounds)
	for name, b := range map[string]myui.Rect{
		"WHERE": whereInput.Bounds, "ORDER BY": orderInput.Bounds, "查询": query.Bounds,
	} {
		if d := rowCenter(b) - queryY; d > 4 || d < -4 {
			t.Errorf("%s should share the query row: offset %.1f", name, d)
		}
	}
	if !(fields.Bounds.X < whereInput.Bounds.X && whereInput.Bounds.X < orderInput.Bounds.X &&
		orderInput.Bounds.X < query.Bounds.X) {
		t.Errorf("query row order mismatch: fields=%.0f where=%.0f order=%.0f query=%.0f",
			fields.Bounds.X, whereInput.Bounds.X, orderInput.Bounds.X, query.Bounds.X)
	}
	if !(fieldsLabel.X < whereLabel.X && whereLabel.X < orderLabel.X) {
		t.Errorf("condition captions should go fields/WHERE/ORDER BY: %.1f %.1f %.1f",
			fieldsLabel.X, whereLabel.X, orderLabel.X)
	}
	if whereInput.Bounds.W < 50 || orderInput.Bounds.W < 50 {
		t.Errorf("query inputs were squeezed at minimum width: WHERE=%.1f ORDER BY=%.1f",
			whereInput.Bounds.W, orderInput.Bounds.W)
	}
	if orderInput.Bounds.X+orderInput.Bounds.W > query.Bounds.X {
		t.Errorf("ORDER BY input overlaps the action button: input right=%.1f query=%.1f",
			orderInput.Bounds.X+orderInput.Bounds.W, query.Bounds.X)
	}
	if query.Bounds.X+query.Bounds.W > 1100 {
		t.Errorf("action buttons overflow the window: right=%.1f", query.Bounds.X+query.Bounds.W)
	}
	if load.Bounds.Y+load.Bounds.H >= fields.Bounds.Y {
		t.Errorf("saved-query actions should sit in the header above the condition row: load bottom=%.1f fields top=%.1f",
			load.Bounds.Y+load.Bounds.H, fields.Bounds.Y)
	}
	if save.Bounds.X+save.Bounds.W > 1100 {
		t.Errorf("header actions overflow the window: right=%.1f", save.Bounds.X+save.Bounds.W)
	}

	// The result summary sits in the result card header, above the table.
	table, ok := tt.AccessByRole(myui.RoleTable, "查询结果")
	if !ok {
		t.Fatalf("result table not found")
	}
	summaryInHeader := false
	for _, a := range tt.AccessAll() {
		if strings.Contains(a.Name, "行") && a.Bounds.Y < table.Bounds.Y &&
			a.Bounds.X > fields.Bounds.X && a.Bounds.W > 0 {
			summaryInHeader = true
			break
		}
	}
	if !summaryInHeader {
		t.Errorf("query summary not found in the result header above the table")
	}

	// The table and the bottom status are separate cards with a visible vertical gap.
	sqlBtn, ok := tt.AccessByRole(myui.RoleButton, "SQL 语句")
	if !ok {
		t.Fatalf("status SQL button not found")
	}
	if sqlBtn.Bounds.Y < table.Bounds.Y+table.Bounds.H+10 {
		t.Errorf("table and status card are not separated: table bottom=%.1f status top=%.1f",
			table.Bounds.Y+table.Bounds.H, sqlBtn.Bounds.Y)
	}

	// Status controls share one row in the required order:
	// SQL statement -> auto-refresh -> page selector -> export.
	copyBtn, ok := tt.AccessByRole(myui.RoleButton, "复制 SQL")
	if !ok {
		t.Fatalf("copy SQL button not found")
	}
	ar, ok := tt.Access("自动刷新")
	if !ok {
		t.Fatalf("auto-refresh control not found")
	}
	limitInput, ok := tt.AccessByRole(myui.RoleTextField, "LIMIT")
	if !ok {
		t.Fatalf("LIMIT input not found")
	}
	first, ok := tt.AccessByRole(myui.RoleButton, "首页")
	if !ok {
		t.Fatalf("first page button not found")
	}
	last, ok := tt.AccessByRole(myui.RoleButton, "末页")
	if !ok {
		t.Fatalf("last page button not found")
	}
	exportBtn, ok := tt.Access("导出")
	if !ok {
		t.Fatalf("export button not found")
	}
	statusY := rowCenter(sqlBtn.Bounds)
	for name, b := range map[string]myui.Rect{
		"复制 SQL": copyBtn.Bounds, "自动刷新": ar.Bounds, "LIMIT": limitInput.Bounds,
		"首页": first.Bounds, "末页": last.Bounds, "导出": exportBtn.Bounds,
	} {
		if d := rowCenter(b) - statusY; d > 5 || d < -5 {
			t.Errorf("%s should share the status row: offset %.1f", name, d)
		}
	}
	if !(sqlBtn.Bounds.X < copyBtn.Bounds.X && copyBtn.Bounds.X+copyBtn.Bounds.W <= ar.Bounds.X &&
		ar.Bounds.X+ar.Bounds.W <= limitInput.Bounds.X && limitInput.Bounds.X < first.Bounds.X &&
		first.Bounds.X < last.Bounds.X && last.Bounds.X+last.Bounds.W <= exportBtn.Bounds.X) {
		t.Errorf("status row order mismatch: sql=%.0f copy=%.0f auto=%.0f limit=%.0f first=%.0f last=%.0f export=%.0f",
			sqlBtn.Bounds.X, copyBtn.Bounds.X, ar.Bounds.X, limitInput.Bounds.X, first.Bounds.X, last.Bounds.X, exportBtn.Bounds.X)
	}
	if sqlBtn.Bounds.W < 50 {
		t.Errorf("status SQL statement was squeezed too far: width=%.1f", sqlBtn.Bounds.W)
	}
	if exportBtn.Bounds.X+exportBtn.Bounds.W > 1100 {
		t.Errorf("status controls overflow the window: right=%.1f", exportBtn.Bounds.X+exportBtn.Bounds.W)
	}
	if app.sql.queryMode != sqlModeBasic {
		t.Errorf("test should stay in Basic mode")
	}
}

func TestSQLBasicQueryButtonRunsBasicQuery(t *testing.T) {
	app, tt, sched, f := newSQLAdvancedFixture(t)
	f.mu.Lock()
	calls := len(f.sqlCalls)
	f.mu.Unlock()
	if err := tt.Click("查询"); err != nil {
		t.Fatalf("Click Query: %v", err)
	}
	pump(t, tt, sched, "basic query button", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.sqlCalls) > calls && !app.ensureBasicResult().running
	})
}

func TestSQLAdvancedSaveUsesWholeDraftAndLoadWaitsForQuery(t *testing.T) {
	app, tt, sched, f := newSQLAdvancedFixture(t)
	stmtA := `SELECT id FROM "logs_a"`
	stmtB := `SELECT id FROM "logs_b"`
	f.sqlResults = map[string]QueryResult{
		stmtA: {Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}}, Rows: [][]string{{"A"}}},
		stmtB: {Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}}, Rows: [][]string{{"B"}}},
	}
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()

	// Save query snapshots the entire Advanced editor draft, not only the statement at the caret.
	draft := stmtA + "\n\n" + stmtB
	app.sql.advanceDraft = draft
	app.sql.advanceCaret = len([]rune(draft))
	tt.Frame()
	if err := tt.Click("保存查询"); err != nil {
		t.Fatalf("Click Save query in Advanced: %v", err)
	}
	tt.Frame()
	if !app.sql.queries.saveOpen {
		t.Fatalf("save dialog did not open in Advanced mode")
	}
	if got := app.sql.queries.saveSQL; got != draft {
		t.Errorf("saved SQL = %q, want the whole draft %q", got, draft)
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("Cancel save dialog: %v", err)
	}
	tt.Frame()

	// Loading a saved query in Advanced replaces the draft but does not run it automatically.
	f.mu.Lock()
	f.savedQueries = []SavedQuery{{Name: "Warnings", SQL: stmtA, Kind: "advanced"}}
	f.mu.Unlock()
	if err := tt.Click("加载"); err != nil {
		t.Fatalf("Click Load in Advanced: %v", err)
	}
	pump(t, tt, sched, "saved query list", func() bool { return tt.HasText("Warnings") })
	if err := tt.Click("Warnings"); err != nil {
		t.Fatalf("Click saved query: %v", err)
	}
	pump(t, tt, sched, "advanced draft replaced", func() bool {
		return app.sql.advanceDraft == stmtA
	})
	if len(app.sql.tabs) != 0 {
		t.Fatalf("loading an Advanced query must not auto-run: tabs=%d", len(app.sql.tabs))
	}
	if app.sql.advanceDraft != stmtA {
		t.Errorf("Advanced draft after load = %q, want %q", app.sql.advanceDraft, stmtA)
	}

	// The user's explicit Query action runs the loaded draft into a new result tab.
	if err := tt.Click("查询"); err != nil {
		t.Fatalf("Click Query after load: %v", err)
	}
	pump(t, tt, sched, "advanced query after load", func() bool {
		return len(app.sql.tabs) == 1 && !app.activeSQLTab().running && app.activeSQLTab().hasResult
	})
	if got := app.activeSQLTab().baseStmt; got != stmtA {
		t.Errorf("loaded tab statement = %q, want %q", got, stmtA)
	}
	if got := app.activeSQLTab().name; got != "logs_a 1" {
		t.Errorf("loaded tab name = %q, want logs_a 1", got)
	}
}

func TestSQLSavedQueriesSeparatedByKind(t *testing.T) {
	app, tt, sched, f := newSQLAdvancedFixture(t)
	basicSQL := `SELECT * FROM "logs_a" WHERE event_level = 'Warn'`
	advSQL := `SELECT id, COUNT(*) FROM "logs_b" GROUP BY id`
	f.mu.Lock()
	f.savedQueries = []SavedQuery{
		{Name: "Shared", SQL: basicSQL, Kind: config.SavedQueryKindBasic},
		{Name: "Only Basic", SQL: basicSQL, Kind: config.SavedQueryKindBasic},
		{Name: "Shared", SQL: advSQL, Kind: config.SavedQueryKindAdvanced},
		{Name: "Only Advanced", SQL: advSQL, Kind: config.SavedQueryKindAdvanced},
	}
	f.mu.Unlock()

	// Basic load lists only Basic saved queries.
	if err := tt.Click("加载"); err != nil {
		t.Fatalf("Click Load in Basic: %v", err)
	}
	pump(t, tt, sched, "basic saved query list", func() bool { return tt.HasText("Only Basic") })
	if !tt.HasText("Shared") {
		t.Errorf("Basic load list is missing the shared Basic query")
	}
	if tt.HasText("Only Advanced") {
		t.Errorf("Basic load list leaked an Advanced query: %v", tt.Texts())
	}
	if err := tt.Click("Shared"); err != nil {
		t.Fatalf("Click shared Basic query: %v", err)
	}
	pump(t, tt, sched, "basic shared query loaded", func() bool {
		return app.sql.queryMode == sqlModeBasic && app.sql.baseStmt == basicSQL && !app.ensureBasicResult().running
	})

	// Advanced load lists only Advanced saved queries.
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	if err := tt.Click("加载"); err != nil {
		t.Fatalf("Click Load in Advanced: %v", err)
	}
	pump(t, tt, sched, "advanced saved query list", func() bool { return tt.HasText("Only Advanced") })
	if tt.HasText("Only Basic") {
		t.Errorf("Advanced load list leaked a Basic query: %v", tt.Texts())
	}
	if err := tt.Click("Shared"); err != nil {
		t.Fatalf("Click shared Advanced query: %v", err)
	}
	pump(t, tt, sched, "advanced shared query loaded", func() bool {
		return app.sql.advanceDraft == advSQL
	})
	if len(app.sql.tabs) != 0 {
		t.Errorf("Advanced load must not auto-run: tabs=%d", len(app.sql.tabs))
	}
	if app.sql.advanceDraft != advSQL {
		t.Errorf("Advanced draft after loading shared query = %q, want %q", app.sql.advanceDraft, advSQL)
	}

	// Saving in Basic records the basic kind.
	if err := tt.Click("基础"); err != nil {
		t.Fatalf("Click Basic: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存查询"); err != nil {
		t.Fatalf("Click Save in Basic: %v", err)
	}
	tt.Frame()
	if err := tt.Click("查询名称"); err != nil {
		t.Fatalf("Click query name in Basic: %v", err)
	}
	tt.Frame()
	tt.Type("NewQ")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("Save in Basic: %v", err)
	}
	pump(t, tt, sched, "basic NewQ saved", func() bool { return !app.sql.queries.saveOpen })
	if f.lastSavedKind != config.SavedQueryKindBasic {
		t.Errorf("Basic saved kind = %q, want basic", f.lastSavedKind)
	}

	// The same name can be saved in Advanced as well.
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced again: %v", err)
	}
	tt.Frame()
	app.sql.advanceDraft = advSQL
	tt.Frame()
	if err := tt.Click("保存查询"); err != nil {
		t.Fatalf("Click Save in Advanced: %v", err)
	}
	tt.Frame()
	if err := tt.Click("查询名称"); err != nil {
		t.Fatalf("Click query name in Advanced: %v", err)
	}
	tt.Frame()
	tt.Type("NewQ")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("Save in Advanced: %v", err)
	}
	pump(t, tt, sched, "advanced NewQ saved", func() bool { return !app.sql.queries.saveOpen })
	if f.lastSavedKind != config.SavedQueryKindAdvanced {
		t.Errorf("Advanced saved kind = %q, want advanced", f.lastSavedKind)
	}
	f.mu.Lock()
	counts := map[string]int{}
	for _, q := range f.savedQueries {
		if strings.EqualFold(q.Name, "NewQ") {
			counts[q.Kind]++
		}
	}
	f.mu.Unlock()
	if counts[config.SavedQueryKindBasic] != 1 || counts[config.SavedQueryKindAdvanced] != 1 {
		t.Errorf("NewQ should exist once per kind, got %v", counts)
	}
}

func TestSQLLoadSavedQueryDispatchesByKindAcrossModes(t *testing.T) {
	app, tt, sched, f := newSQLAdvancedFixture(t)
	basicSQL := `SELECT * FROM "protocol_csv_ascii" WHERE id > 1`
	advSQL := `SELECT id FROM "logs_b"`
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()

	// A Basic-kind query loaded while in Advanced switches back to Basic.
	app.loadSavedQuery(SavedQuery{Name: "B", SQL: basicSQL, Kind: config.SavedQueryKindBasic})
	pump(t, tt, sched, "switch to basic for basic query", func() bool {
		return app.sql.queryMode == sqlModeBasic && !app.ensureBasicResult().running &&
			app.sql.tableSel == defaultSQLTable && app.sql.where == "id > 1" &&
			app.sql.baseStmt == basicSQL
	})

	// An Advanced-kind query loaded while in Basic switches to Advanced, replaces the draft,
	// and waits for an explicit Query action.
	f.mu.Lock()
	f.sqlResults = map[string]QueryResult{
		advSQL: {Columns: []QueryColumn{{Name: "id", Type: "INTEGER"}}, Rows: [][]string{{"B"}}},
	}
	f.mu.Unlock()
	app.loadSavedQuery(SavedQuery{Name: "A", SQL: advSQL, Kind: config.SavedQueryKindAdvanced})
	pump(t, tt, sched, "switch to advanced for advanced query", func() bool {
		return app.sql.queryMode == sqlModeAdvanced && app.sql.advanceDraft == advSQL
	})
	if len(app.sql.tabs) != 0 {
		t.Fatalf("Advanced load must not auto-run: tabs=%d", len(app.sql.tabs))
	}
	if app.sql.advanceDraft != advSQL {
		t.Errorf("Advanced draft after cross-mode load = %q, want %q", app.sql.advanceDraft, advSQL)
	}
	if err := tt.Click("查询"); err != nil {
		t.Fatalf("Click Query after load: %v", err)
	}
	pump(t, tt, sched, "advanced query after cross-mode load", func() bool {
		return len(app.sql.tabs) == 1 &&
			app.activeSQLTab().baseStmt == advSQL && !app.activeSQLTab().running
	})
}

func TestSQLDeleteSavedQueryScopedToKind(t *testing.T) {
	app, tt, sched, f := newSQLAdvancedFixture(t)
	f.mu.Lock()
	f.savedQueries = []SavedQuery{
		{Name: "Shared", SQL: `SELECT * FROM "logs_a"`, Kind: config.SavedQueryKindBasic},
		{Name: "Shared", SQL: `SELECT * FROM "logs_b"`, Kind: config.SavedQueryKindAdvanced},
	}
	f.mu.Unlock()
	if err := tt.Click("高级"); err != nil {
		t.Fatalf("Click Advanced: %v", err)
	}
	tt.Frame()
	if err := tt.Click("加载"); err != nil {
		t.Fatalf("Click Load in Advanced: %v", err)
	}
	pump(t, tt, sched, "advanced shared list", func() bool { return tt.HasText("Shared") })
	if err := tt.Click("删除查询"); err != nil {
		t.Fatalf("Click delete query: %v", err)
	}
	tt.Frame()
	if app.sql.queries.deleteKind != config.SavedQueryKindAdvanced {
		t.Errorf("delete kind = %q, want advanced", app.sql.queries.deleteKind)
	}
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("Confirm delete: %v", err)
	}
	pump(t, tt, sched, "advanced shared deleted", func() bool {
		return f.deletedQueryName == "Shared" && f.deletedQueryKind == config.SavedQueryKindAdvanced
	})
	f.mu.Lock()
	remaining := append([]SavedQuery(nil), f.savedQueries...)
	f.mu.Unlock()
	if len(remaining) != 1 || remaining[0].Kind != config.SavedQueryKindBasic || remaining[0].Name != "Shared" {
		t.Errorf("deleting the Advanced query should keep the Basic one: %+v", remaining)
	}
	basicInCache := false
	for _, q := range app.sql.queries.saved {
		if q.Kind == config.SavedQueryKindBasic && q.Name == "Shared" {
			basicInCache = true
		}
	}
	if !basicInCache {
		t.Errorf("cached saved queries lost the Basic entry: %+v", app.sql.queries.saved)
	}
}

func absF(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
