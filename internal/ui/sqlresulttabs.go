package ui

import (
	"fmt"
	"strings"
	"time"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"
)

// sqlResultTab is one query result page in the SQL Explorer result area. The query workspace
// (Basic fields or the Advanced editor) is shared and does not change when switching tabs; a tab
// keeps its own result, paging snapshot, table view state and async run state.
type sqlResultTab struct {
	id         int
	name       string
	customName bool

	// file/table/baseStmt snapshot the query that produced this tab, so paging and refresh can
	// re-run it without touching the shared editor. fromBasic marks tabs whose SQL belongs to the
	// Basic query bar, where table context actions that rewrite SQL are allowed.
	file      string
	table     string
	baseStmt  string
	fromBasic bool

	result    QueryResult
	hasResult bool
	err       string
	page      int
	total     int64
	running   bool
	runSeq    uint64

	// Table view state belongs to the tab.
	rows                myui.ListState
	resultSelection     myui.Selection[int]
	frozenCols          int
	colSelAnchor        string
	pendingColumnSelect *sqlColumnSelect
	columnOrder         []string
	headerMenus         map[string]*bool
	colWidths           []float32
	rowNumberWidth      float32
	lastWidths          map[string]float32
	widthCols           string
}

// activeSQLResultTabName returns the next unique default name for a result tab based on base:
// "<base> 1", "<base> 2", ..., skipping names already used by another tab.
func (a *App) nextSQLTabName(base string, excludeID int) string {
	s := &a.sql
	if base == "" {
		base = a.t(Label_SQLTab_Default)
	}
	used := make(map[string]bool, len(s.tabs))
	for _, tab := range s.tabs {
		if tab != nil && tab.id != excludeID {
			used[tab.name] = true
		}
	}
	for n := 1; ; n++ {
		name := fmt.Sprintf("%s %d", base, n)
		if !used[name] {
			return name
		}
	}
}

// allocateSQLResultTab creates a result tab with a stable ID and a unique default name without
// attaching it to the Advanced tab list.
func (a *App) allocateSQLResultTab(base string) *sqlResultTab {
	s := &a.sql
	s.nextTabID++
	return &sqlResultTab{
		id:          s.nextTabID,
		name:        a.nextSQLTabName(base, 0),
		page:        1,
		headerMenus: make(map[string]*bool),
	}
}

// newSQLResultTab appends a new Advanced result tab with a unique default name and returns it.
func (a *App) newSQLResultTab(base string) *sqlResultTab {
	tab := a.allocateSQLResultTab(base)
	a.sql.tabs = append(a.sql.tabs, tab)
	return tab
}

// ensureBasicResult returns the Basic mode's persistent single result, creating it on demand.
func (a *App) ensureBasicResult() *sqlResultTab {
	s := &a.sql
	if s.basicResult == nil {
		s.basicResult = a.allocateSQLResultTab(defaultSQLTable)
	}
	return s.basicResult
}

// activeAdvancedSQLTab returns the active Advanced result tab, or nil when no result tab exists.
// Advanced mode allows zero tabs (the table card then shows a blank area); no tab is created
// implicitly until an Advanced query runs.
func (a *App) activeAdvancedSQLTab() *sqlResultTab {
	s := &a.sql
	if len(s.tabs) == 0 {
		return nil
	}
	if s.activeTab < 0 {
		s.activeTab = 0
	}
	if s.activeTab >= len(s.tabs) {
		s.activeTab = len(s.tabs) - 1
	}
	return s.tabs[s.activeTab]
}

// activeSQLTab returns the result tab shown in the current mode: the single Basic result in
// Basic mode, or the active Advanced tab (possibly nil) in Advanced mode.
func (a *App) activeSQLTab() *sqlResultTab {
	if a.sql.queryMode == sqlModeBasic {
		return a.ensureBasicResult()
	}
	return a.activeAdvancedSQLTab()
}

// sqlTabByID resolves a result tab by its stable ID across the Basic result and Advanced tabs;
// nil means an Advanced tab was closed.
func (a *App) sqlTabByID(id int) *sqlResultTab {
	s := &a.sql
	if s.basicResult != nil && s.basicResult.id == id {
		return s.basicResult
	}
	for _, tab := range s.tabs {
		if tab != nil && tab.id == id {
			return tab
		}
	}
	return nil
}

// sqlTabIndexByID returns the tab's index in the slice, or -1.
func (a *App) sqlTabIndexByID(id int) int {
	for i, tab := range a.sql.tabs {
		if tab != nil && tab.id == id {
			return i
		}
	}
	return -1
}

// updateSQLTabDefaultName refreshes a tab's default title from its query table while the user has
// not renamed it. The table is also stored for export filenames.
func (a *App) updateSQLTabDefaultName(tab *sqlResultTab, table string) {
	if tab == nil {
		return
	}
	tab.table = table
	if tab.customName {
		return
	}
	base := table
	if base == "" {
		base = a.t(Label_SQLTab_Default)
	}
	tab.name = a.nextSQLTabName(base, tab.id)
}

// removeSQLTab closes a result tab and re-anchors the active one. Advanced allows zero tabs;
// closing the last tab leaves the table card blank.
func (a *App) removeSQLTab(id int) {
	s := &a.sql
	idx := a.sqlTabIndexByID(id)
	if idx < 0 {
		return
	}
	wasActive := idx == s.activeTab
	activeID := 0
	if !wasActive && s.activeTab >= 0 && s.activeTab < len(s.tabs) {
		activeID = s.tabs[s.activeTab].id
	}
	s.tabs = append(s.tabs[:idx], s.tabs[idx+1:]...)
	if s.tabRenameID == id {
		s.tabRenameID = 0
		s.tabRenameBuf = ""
		s.tabRenameFocused = false
	}
	if len(s.tabs) == 0 {
		s.activeTab = 0
		return
	}
	if wasActive {
		if idx >= len(s.tabs) {
			idx = len(s.tabs) - 1
		}
		s.activeTab = idx
	} else if i := a.sqlTabIndexByID(activeID); i >= 0 {
		s.activeTab = i
	} else {
		if s.activeTab >= len(s.tabs) {
			s.activeTab = len(s.tabs) - 1
		}
	}
	if s.activeTab < 0 {
		s.activeTab = 0
	}
}

// processPendingSQLTabClose applies a close request after the tab strip has finished building.
func (a *App) processPendingSQLTabClose() {
	if a.sql.pendingCloseTabID == 0 {
		return
	}
	id := a.sql.pendingCloseTabID
	a.sql.pendingCloseTabID = 0
	a.removeSQLTab(id)
}

// commitSQLTabRename applies the inline rename buffer; an empty name keeps the old one.
func (a *App) commitSQLTabRename(tab *sqlResultTab) {
	if name := strings.TrimSpace(a.sql.tabRenameBuf); tab != nil && name != "" {
		tab.name = name
		tab.customName = true
	}
	a.sql.tabRenameID = 0
	a.sql.tabRenameBuf = ""
	a.sql.tabRenameFocused = false
}

// sqlResultTabBar renders the result tab strip inside the result header: soft accent pills
// with a close button on every tab (including the last one; zero tabs is allowed) and
// double-click inline rename.
func (a *App) sqlResultTabBar(c *myui.Context) {
	s := &a.sql
	t := c.Theme()
	myui.ScrollHorizontal(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
		myui.Row(c).AlignItems(myui.Center).Shrink(0).
			Gap(t.Space(0.5)).Children(func() {
			for i := range s.tabs {
				tab := s.tabs[i]
				if s.tabRenameID == tab.id {
					ti := myui.TextInput(c, &s.tabRenameBuf).Width(t.Rem(12)).Grow(0).AutoFocus()
					focused := ti.Focused()
					if ti.Submitted() || (!focused && s.tabRenameFocused) {
						a.commitSQLTabRename(tab)
					}
					s.tabRenameFocused = focused
					okBtn := styleActionButton(c, myui.ButtonBase(c).Padding(t.Space(1), t.Space(2)))
					if okBtn.Clicked() {
						a.commitSQLTabRename(tab)
					}
					okBtn.Children(func() { myui.Text(c, "✓").SingleLine() })
					continue
				}
				active := i == s.activeTab
				pill := myui.Row(c).AlignItems(myui.Center).Radius(t.Radius).
					MaxWidth(t.Rem(17)).Shrink(0).Transition(motionColor)
				switch {
				case active:
					pill.Background(t.Accent.Alpha(0.14))
				case pill.Hovered():
					pill.Background(t.SurfaceHover)
				}
				pill.Children(func() {
					btn := myui.ButtonBase(c).Gap(t.Space(0.5)).Shrink(1).MinWidth(0).
						Padding(t.Space(1), t.Space(1), t.Space(1), t.Space(1.5)).
						Radius(t.Radius).Transition(motionColor)
					if btn.Clicked() {
						s.activeTab = i
						// Restart the auto-refresh interval from the switch so an older tab is not
						// refreshed immediately on activation.
						a.sql.lastRun = time.Now()
					}
					if btn.DoubleClicked() {
						s.tabRenameID = tab.id
						s.tabRenameBuf = tab.name
						s.tabRenameFocused = false
					}
					btn.Tooltip(a.t(Hint_RenameTab)).Children(func() {
						txt := myui.Text(c, tab.name).FontSize(t.FontSize - 1).SingleLine().Shrink(1).MinWidth(0)
						if active {
							txt.Bold().TextColor(t.Accent)
						} else {
							txt.TextColor(t.TextMuted)
						}
					})
					closeLabel := a.t(Label_Button_CloseTab) + " " + tab.name
					x := myui.ButtonBase(c).Padding(t.Space(0.75), t.Space(1)).
						Radius(max(t.Radius-2, 4)).Label(closeLabel).
						Tooltip(a.t(Label_Button_CloseTab)).Transition(motionColor)
					if x.Hovered() {
						x.Background(t.SurfacePressed)
					}
					if x.Clicked() {
						s.pendingCloseTabID = tab.id
					}
					x.Children(func() {
						color := t.TextMuted
						if active {
							color = t.Accent
						}
						myui.Icon(c, lucide.X()).Size(12, 12).TextColor(color)
					})
				})
			}
		})
	})
}
