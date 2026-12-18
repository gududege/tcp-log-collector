package ui

import (
	"fmt"
	"strings"
	"time"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/icons/lucide"

	"tcp-log-collector/internal/config"
	"tcp-log-collector/internal/rawlog"
)

const (
	// rawLogPollInterval is the minimum interval at which the UI pulls incremental raw packets.
	rawLogPollInterval = 200 * time.Millisecond
	// selectionFlashDuration is the duration of the one-shot border highlight on the selected row.
	selectionFlashDuration = 300 * time.Millisecond
)

// rawTextMetricsKey holds the display parameters used for row width measurement;
// a change to any of them requires recomputing row widths.
type rawTextMetricsKey struct {
	Font           string
	FontSize       float32
	Weight         int
	Density        string
	TabularNumbers bool
}

// rawLogRow is one record in the list (header/hex are generated once when the row is added).
// KindMessage rows have no data, render no chevron, and do not participate in collapsing.
type rawLogRow struct {
	seq        uint64
	receivedAt time.Time
	source     string
	kind       rawlog.EntryKind
	data       []byte
	header     string
	// message is the body shown in the table view; DAT does not repeat the DAT/MSG prefix from the type column.
	message string
	// hex is the "[HEX]" line for DAT (empty for MSG), used for expansion and right-click copy.
	hex string
	// width is the measured width of the row's single-line content, used for horizontal scrolling in the list.
	width float32
}

// logViewerState is the state of the Log Viewer page. All fields are read and written only on the UI thread.
type logViewerState struct {
	loaded bool

	// source is the fuzzy source filter input; changing it rebuilds the visible index.
	source string

	paused   bool
	writeLog bool

	rows    []rawLogRow
	visible []int

	lastSeq  uint64
	lastPoll time.Time

	list  myui.ListState
	table myui.ListState

	// selected is the currently selected row (index into visible); -1 means no selection.
	selected int
	// selAt is the time the current row was selected by the user, used for the 300ms one-shot border highlight.
	selAt time.Time
	// chosen is the multi-select set (by Seq), used for right-click copy after left-drag/Ctrl/Shift selection.
	chosen myui.Selection[uint64]
	// expanded records which DAT records have their [HEX] expanded.
	expanded map[uint64]bool

	// totalEntries/totalBytes are cumulative statistics since the last Clear: the total number
	// of messages and the number of DAT bytes. Statistics keep accumulating after old rows are
	// evicted by the row limit (unaffected by max_rows); only Clear resets them to zero. A seq
	// gap that resets the list does not clear the accumulators either.
	totalEntries uint64
	totalBytes   uint64
	// visibleMaxWidth is the maximum single-line width among currently visible rows (used for RowWidth/horizontal scrolling);
	// only rows already rendered in the list view (width>0) are counted; row widths are measured at render time.
	visibleMaxWidth float32
	// widthKey is the font metrics from the last row width measurement; when the appearance changes,
	// cached widths are cleared based on it and re-measured by rendering with the new metrics.
	widthKey rawTextMetricsKey
	// listPercent is the list's percentage of the page's available height (session-only, not persisted).
	listPercent float32
}

// logViewerView renders the "raw TCP packets + connection events" list: no protocol parsing and no database access.
func (a *App) logViewerView(c *myui.Context) {
	s := &a.logs
	// Row widths and list text width depend on the appearance font, so ensure the appearance state
	// has been loaded from config on the first frame.
	a.initAppearance()
	if s.listPercent <= 0 {
		// Detail occupies 15% by default (half of the previous 30%).
		s.listPercent = 85
	}

	// Changes to font family/weight/density/tabular numbers alter text width: clear cached row widths
	// and let rendering re-measure with the new metrics.
	key := a.rawMetricsKey(c)
	if s.widthKey != key {
		s.widthKey = key
		a.resetRawWidths()
	}

	if !s.loaded {
		s.loaded = true
		s.selected = -1
		s.writeLog = a.ctrl.WriteToLogOn()
		s.list.FollowEnd = true
		s.table.FollowEnd = true
		a.pullRawLogs()
	}

	// The row limit in Settings may be lowered while the user is on another page: trim
	// synchronously when returning to this page or on every poll, so the list and memory
	// never stay at the old limit.
	if a.trimRawRows(a.rawLogRowLimit()) {
		a.refreshRawVisible()
	}

	if now := c.Now(); s.lastPoll.IsZero() || now.Sub(s.lastPoll) >= rawLogPollInterval {
		s.lastPoll = now
		a.pullRawLogs()
	}

	// Synchronize pause/follow and selection state every frame; each view keeps its own scroll position.
	a.bindRawListState(&s.list, false)
	a.bindRawListState(&s.table, true)
	// The table sits directly on the page Background: zebra rows use Surface (swapped with the
	// list view's row background/zebra colors, giving the same contrast).
	s.table.CellsStyle = a.tableCellsStyle(c.Theme(), c.Theme().Surface)
	s.table.CellMenu = func(m *myui.Menu, row, col int) {
		_ = col
		if m.Item(a.t(Label_Button_Copy)).Chosen() {
			c.WriteClipboard(a.copyRawText(row))
		}
	}

	t := c.Theme()
	myui.Column(c).Fill().Grow(1).Gap(t.Space(1.5)).Children(func() {
		// The top toolbar card has three sections: on the left "source filter + pause live
		// refresh", a blank spacer in the middle, and on the right "write to log + clear +
		// statistics". Controls do not wrap: when the window narrows, the statistics pill is
		// truncated first, then the source input shrinks, and the buttons stay visible.
		myui.Row(c).FillWidth().Gap(t.Space(1.5)).AlignItems(myui.Center).
			Padding(t.Space(1.5), t.Space(2.5)).
			Background(t.Surface).Border(1, t.Border).Radius(t.Radius).Children(func() {
			if myui.SearchField(c, &s.source).
				Placeholder(a.t(Label_Field_SourceFuzzy)).
				Label(a.t(Label_Column_Source)).
				Height(workspaceControlHeight).
				Width(t.Rem(22)).Shrink(0).Changed() {
				a.refreshRawVisible()
			}

			pauseLabel := a.t(Label_Button_PauseRefresh)
			pauseIcon := lucide.Pause()
			if s.paused {
				pauseLabel = a.t(Label_Button_ResumeRefresh)
				pauseIcon = lucide.Play()
			}
			if secondaryButton(c, pauseLabel, pauseIcon).Shrink(0).Clicked() {
				s.paused = !s.paused
				if !s.paused {
					s.list.ScrollToEnd()
				}
			}

			myui.Spacer(c).Grow(1)

			writeLabel := a.t(Label_Field_WriteToLog)
			check := myui.Checkbox(c, &s.writeLog, writeLabel).Label(writeLabel)
			if check.Changed() {
				if err := a.ctrl.SetWriteToLog(s.writeLog); err != nil {
					s.writeLog = !s.writeLog
					c.Toast(fmt.Sprintf(a.t(Msg_WriteToLogFailed), err))
				}
			}

			if secondaryButton(c, a.t(Label_Button_Clear), lucide.Trash()).Shrink(0).Clicked() {
				a.clearRawLog()
			}

			// Statistics are cumulative: total messages and DAT bytes since Clear,
			// continuing to accumulate after old rows are evicted by the row limit.
			status := fmt.Sprintf(a.t(Fmt_RawLogStats),
				formatCount(int64(s.totalEntries)), formatCount(int64(s.totalBytes)))
			if s.paused {
				status += a.t(Suffix_Paused)
			}
			pill := myui.Row(c).AlignItems(myui.Center).Shrink(1).MinWidth(0).
				Padding(t.Space(0.5), t.Space(1.25)).Radius(t.Radius).
				Background(t.Background).Border(1, t.Border)
			pill.Children(func() {
				a.dataText(myui.Text(c, status).FontSize(t.FontSize - 2).
					TextColor(t.TextMuted).SingleLine().TruncateMiddle().
					Tooltip(status)).Shrink(1).MinWidth(0)
			})
		})

		// List and detail use a draggable split; the ratio is kept only in session state.
		// Detail defaults to 15% of the page height (list 85%).
		myui.SplitVerticalPercent(c, &s.listPercent, func() {
			switch {
			case len(s.rows) == 0:
				emptyState(c, lucide.ScrollText(), a.t(Hint_RawLogEmpty), "", nil)
			case len(s.visible) == 0:
				emptyState(c, lucide.Search(), a.t(Hint_NoMatchingLogs),
					a.t(Label_Button_ClearFilter), func() {
						s.source = ""
						a.refreshRawVisible()
					})
			default:
				if a.currentUIPreferences().TableView {
					table := myui.Table(c, &s.table, a.rawTableColumns(c), len(s.visible),
						func(row, col int) { a.renderRawTableCell(c, row, col) }).
						Grow(1).Label(a.t(Label_Page_LogViewer))
					if table.Changed() {
						s.selAt = c.Now()
					}
				} else {
					list := myui.List(c, &s.list, len(s.visible), func(row int) {
						a.renderRawRow(c, row)
					}).Grow(1).RowWidth(s.visibleMaxWidth).Scrollbars(true).
						Label(a.t(Label_Page_LogViewer))
					// Only a user interaction that changes the selection triggers the one-shot highlight;
					// automatically following the last row for new data does not count.
					if list.Changed() {
						s.selAt = c.Now()
					}
				}
			}
		}, func() {
			a.rawLogDetail(c)
		}).Fill().Grow(1).SplitReset(85)
	})

	// Page tick: drives incremental pulling and refresh of the paused state.
	c.After(rawLogPollInterval)
}

// bindRawListState binds the row identity, selected row, and multi-select state shared by both log views.
func (a *App) bindRawListState(state *myui.ListState, table bool) {
	s := &a.logs
	state.FollowEnd = !s.paused
	// Glide to the end between polls instead of jumping. The short curve settles
	// before the next poll, so a busy log does not keep repainting.
	state.FollowAnimation = &motionFollow
	state.Key = func(row int) any {
		if row < 0 || row >= len(s.visible) {
			return row
		}
		return s.rows[s.visible[row]].seq
	}
	state.Selected = &s.selected
	state.Selection = &s.chosen
	state.DragSelect = true
	// The row chosen here is the copy target; keep it in the accent when focus
	// moves to the filter or the detail pane (0.11 otherwise paints it gray).
	state.KeepAccent = true
	if table {
		// mygo draws CellsStyle zebra rows only when the table selects cells (CellSelect + Selection);
		// once enabled, selection behavior matches SQL Explorer, and
		// the zebra row setting can then take effect in the table view.
		state.CellSelect = true
	}
}

// rawLogDetail renders the detail area below: a small header with the row's
// time/source/kind, then the selectable header line and [HEX] for DAT.
func (a *App) rawLogDetail(c *myui.Context) {
	s := &a.logs
	t := c.Theme()
	myui.Column(c).Fill().Padding(t.Space(1.5), t.Space(2.25)).Gap(t.Space(1)).
		Background(t.Surface).Border(1, t.Border).Radius(t.Radius).Children(func() {
		idx := s.selected
		if idx < 0 || idx >= len(s.visible) {
			idx = len(s.visible) - 1
		}
		if idx < 0 {
			mutedText(c, a.t(Hint_RawLogEmpty)).FontSize(t.FontSize - 1)
			return
		}
		r := &s.rows[s.visible[idx]]
		kind := "DAT"
		if r.kind == rawlog.KindMessage {
			kind = "MSG"
		}
		myui.Row(c).FillWidth().AlignItems(myui.Center).Gap(t.Space(1.25)).Shrink(0).Children(func() {
			iconTile(c, lucide.Terminal(), 24, 13)
			captionText(c, a.t(Label_Caption_LogHeader))
			myui.Spacer(c)
			mutedText(c, r.source).FontSize(t.FontSize - 2).Shrink(1).MinWidth(0).
				SingleLine().TruncateMiddle().Tooltip(r.source)
			a.dataText(mutedText(c, rawlog.FormatTime(r.receivedAt)).FontSize(t.FontSize - 2).SingleLine())
			tagChip(c, kind)
		})
		myui.Scroll(c).FillWidth().Grow(1).Scrollbars(true).Children(func() {
			// Selectable is placed on the shared container so ASCII and [HEX] can be selected continuously across lines.
			headerSize, hexSize := rawTextSizes(c)
			myui.Column(c).FillWidth().Key(r.seq).Selectable().Transition(motionSwap).Children(func() {
				a.dataText(myui.Text(c, r.header).FontSize(headerSize).FillWidth())
				if r.kind == rawlog.KindData && r.hex != "" {
					a.dataText(myui.Text(c, r.hex).FontSize(hexSize).
						TextColor(t.TextMuted).FillWidth())
				}
			})
		})
	})
}

// rawTableColumns returns the raw log table columns; MyGO Table natively supports dragging column headers to reorder
// and dragging header edges to resize, with the layout stored in s.table.Columns.
func (a *App) rawTableColumns(c *myui.Context) []myui.TableColumn {
	t := c.Theme()
	// No column is Frozen here: MyGo 0.11.1 panics (table.go tableGeometry
	// returns no column starts once one column shares the room left, yet still
	// pins the leading Frozen run) as soon as a Frozen column sits beside the
	// flexible Message below. Pinning buys nothing here anyway: with Message
	// taking the room left, the fixed columns fit even at the minimum window
	// width, so the table does not scroll sideways.
	return []myui.TableColumn{
		{Title: a.t(Label_Column_ReceivedTime), ID: "time", Width: t.Rem(11), MinWidth: t.Rem(9)},
		{Title: a.t(Label_Column_Source), ID: "source", Width: t.Rem(16), MinWidth: t.Rem(9)},
		{Title: a.t(Label_Field_Type), ID: "kind", Width: t.Rem(5), MinWidth: t.Rem(4)},
		{Title: a.t(Label_Column_Size), ID: "size", Width: t.Rem(7.5), MinWidth: t.Rem(6), Align: myui.End},
		// Message has no width: it takes the room the fixed columns leave, so a wide
		// window widens the message instead of leaving the table short. Narrow windows
		// shrink it to MinWidth; once the user drags its edge MyGO keeps that width
		// and it no longer shares the room left.
		{Title: a.t(Label_Column_Message), ID: "message", MinWidth: t.Rem(12)},
	}
}

// renderRawTableCell renders a table view cell; col is the original column definition index;
// when the user drags column headers to change the display order, MyGO maps it to the corresponding column automatically.
func (a *App) renderRawTableCell(c *myui.Context, row, col int) {
	s := &a.logs
	if row < 0 || row >= len(s.visible) {
		return
	}
	r := &s.rows[s.visible[row]]
	var text string
	numeric := false
	switch col {
	case 0:
		text = rawlog.FormatTime(r.receivedAt)
		numeric = true
	case 1:
		text = r.source
	case 2:
		text = "DAT"
		if r.kind == rawlog.KindMessage {
			text = "MSG"
		}
	case 3:
		if r.kind == rawlog.KindData {
			text = formatCount(int64(len(r.data)))
			numeric = true
		} else {
			text = "-"
		}
	case 4:
		text = r.message
	}
	a.dataCell(c, text, numeric)
}

// renderRawRow renders one record: both ASCII and HEX are single-line (horizontal scrolling);
// clicking the chevron at the start of the row expands/collapses [HEX]; row clicks are handled by List for selection/drag multi-select.
//
// List calls Selected(true) on the selected row, changing its background to Accent and its text to
// AccentText. The outer row therefore only handles hit-testing and layout; the inner card redraws the
// theme surface, border, and text colors, avoiding a white-on-white selected row in light themes.
func (a *App) renderRawRow(c *myui.Context, row int) {
	s := &a.logs
	if row < 0 || row >= len(s.visible) {
		return
	}
	r := &s.rows[s.visible[row]]
	// Row widths are measured at render time and cached on the row: list virtualization renders only
	// visible rows, and rows never rendered (width=0) do not participate in the max-width statistics,
	// avoiding measuring a unique string for every new message.
	r.width = a.rawRowWidth(c, r.header, r.hex)
	if r.width > s.visibleMaxWidth {
		s.visibleMaxWidth = r.width
	}
	isData := r.kind == rawlog.KindData
	open := isData && s.expanded[r.seq]
	t := c.Theme()

	outer := myui.Column(c).FillWidth()
	chosen := s.chosen.Has(r.seq)
	current := row == s.selected
	colors := a.rawRowColors(t)
	bg := colors.normal
	switch {
	case chosen:
		bg = colors.selected
	case outer.Hovered():
		bg = colors.hover
	case a.currentUIPreferences().ZebraRows && row%2 == 1:
		bg = colors.stripe
	}
	borderWidth, borderColor := float32(1), t.Border
	if chosen {
		borderWidth, borderColor = 1.5, selectionBorderColor(t)
	}
	flashing := false
	if current && !s.selAt.IsZero() {
		if elapsed := c.Now().Sub(s.selAt); elapsed < selectionFlashDuration {
			flashing = true
			k := float32(elapsed) / float32(selectionFlashDuration)
			borderWidth = 3 - 1.5*k
			borderColor = selectionFlashColor(t).Mix(borderColor, k)
			// Keep frames refreshing during the highlight; stop automatically after 300ms.
			c.After(16 * time.Millisecond)
		}
	}

	outer.Children(func() {
		headerSize, hexSize := rawTextSizes(c)
		card := myui.Column(c).FillWidth().Gap(t.Space(0.5)).
			Padding(t.Space(1.5), t.Space(2)).Radius(t.Radius).
			Background(bg).Border(borderWidth, borderColor)
		// Hover and selection colors fade. The selection flash already animates
		// its border itself, so it keeps the instantaneous color.
		if !flashing {
			card.Transition(motionColor)
		}
		card.ContextMenu(func(m *myui.Menu) {
			if m.Item(a.t(Label_Button_Copy)).Chosen() {
				c.WriteClipboard(a.copyRawText(row))
			}
		})
		card.Children(func() {
			myui.Row(c).Gap(t.Space(1.5)).AlignItems(myui.Center).Children(func() {
				if isData {
					icon := lucide.ChevronRight()
					actionLabel := a.t(Label_Action_ExpandHex)
					if open {
						icon = lucide.ChevronDown()
						actionLabel = a.t(Label_Action_CollapseHex)
					}
					chevron := myui.Button(c, "").Label(actionLabel).Tooltip(actionLabel).
						Size(18, 18).Padding(0).Expanded(open)
					styleActionButton(c, chevron)
					if chevron.Clicked() {
						if s.expanded == nil {
							s.expanded = make(map[uint64]bool)
						}
						if open {
							delete(s.expanded, r.seq)
						} else {
							s.expanded[r.seq] = true
						}
					}
					chevron.Children(func() {
						myui.Icon(c, icon).Size(12, 12).TextColor(t.TextMuted).
							ContentTransition(motionText)
					})
				}
				a.dataText(myui.Text(c, r.header).FontSize(headerSize).
					TextColor(t.Text).NoWrap().Grow(1))
			})
			if open {
				a.dataText(myui.Text(c, r.hex).FontSize(hexSize).
					TextColor(t.TextMuted).NoWrap().FillWidth())
			}
		})
	})
}

// copyRawText returns the content for right-click copy: the header, plus a [HEX] line for DAT;
// if the row is part of a multi-selection, concatenates all selected rows in list order.
func (a *App) copyRawText(row int) string {
	s := &a.logs
	if row < 0 || row >= len(s.visible) {
		return ""
	}
	current := s.rows[s.visible[row]]
	multi := s.chosen.Len() > 0 && s.chosen.Has(current.seq)

	var b strings.Builder
	add := func(r *rawLogRow) {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(r.header)
		if r.kind == rawlog.KindData && r.hex != "" {
			b.WriteByte('\n')
			b.WriteString(r.hex)
		}
	}
	if multi {
		for _, idx := range s.visible {
			if s.chosen.Has(s.rows[idx].seq) {
				add(&s.rows[idx])
			}
		}
		return b.String()
	}
	add(&current)
	return b.String()
}

// clearRawLog clears the current display area (list, selection, expansion, and statistics) and releases the Hub's
// in-memory ring buffer; log files are unaffected. lastSeq is updated to the maximum sequence at clear time,
// and new data continues to append afterwards.
func (a *App) clearRawLog() {
	s := &a.logs
	s.rows = nil
	s.visible = nil
	s.expanded = nil
	s.chosen.Clear()
	s.selected = -1
	s.visibleMaxWidth = 0
	// Cumulative statistics are reset to zero only on Clear.
	s.totalEntries = 0
	s.totalBytes = 0
	s.lastSeq = a.ctrl.ClearRawLog()
	// Reset scroll offset and selection state; the next frame rebinds Key/Selected/Selection.
	s.list = myui.ListState{FollowEnd: true}
	// Also reset the table view's scroll/selection state; the user's custom column order and
	// widths (ListState.Columns) are preserved so the layout is not lost after clearing.
	s.table = myui.ListState{FollowEnd: true, Columns: s.table.Columns}
}

// pullRawLogs incrementally pulls DAT/MSG records; if the ring buffer no longer covers the local data, the whole table is reset.
// Row widths are not measured during the pull (to avoid feeding every unique string into the text layout cache);
// they are measured later when the list view renders the row.
func (a *App) pullRawLogs() {
	s := &a.logs
	entries := a.ctrl.RawLogSince(s.lastSeq)
	if len(entries) == 0 {
		return
	}
	if s.lastSeq != 0 && entries[0].Seq != s.lastSeq+1 {
		s.rows = nil
		s.visible = nil
		s.expanded = nil
		s.chosen.Clear()
		s.selected = -1
		s.visibleMaxWidth = 0
	}
	for _, e := range entries {
		entry := rawlog.Entry{
			Seq: e.Seq, Time: e.Time, Source: e.Source,
			Kind: e.Kind, Data: e.Data, Text: e.Text,
		}
		row := rawLogRow{
			seq:        e.Seq,
			receivedAt: e.Time,
			source:     e.Source,
			kind:       e.Kind,
			data:       e.Data,
			header:     entry.Header(),
		}
		row.message = e.Text
		if e.Kind == rawlog.KindData {
			row.message = rawlog.ASCII(e.Data)
		}
		if e.Kind == rawlog.KindData {
			row.hex = entry.HexLine()
		}
		s.rows = append(s.rows, row)
		// Cumulative statistics are not affected by the row limit: every record that has entered
		// the display area is counted, and stays counted after old rows are evicted until Clear resets them.
		s.totalEntries++
		if e.Kind == rawlog.KindData {
			s.totalBytes += uint64(len(e.Data))
		}
	}
	s.lastSeq = entries[len(entries)-1].Seq

	a.trimRawRows(a.rawLogRowLimit())
	a.refreshRawVisible()
	// FollowEnd (see bindRawListState) keeps the end in view as rows arrive, and
	// FollowAnimation glides there. Scrolling up stops following, as MyGo's lists
	// do, rather than yanking the view back on every poll; Pause freezes the data.
}

// rawLogRowLimit returns the maximum number of rows allowed by the current settings
// (Settings → Collection & Storage → Log viewer rows).
func (a *App) rawLogRowLimit() int {
	n := a.ctrl.Settings().LogViewerRows
	if n <= 0 {
		n = config.DefaultLogViewerMaxRows
	}
	return n
}

// trimRawRows trims the in-memory list to at most limit rows and reports whether trimming occurred.
// It allocates a new slice rather than shifting in place: the tail of the old backing array would
// still reference the evicted rows, so garbage collection could not free their header/hex/Data.
func (a *App) trimRawRows(limit int) bool {
	s := &a.logs
	if limit <= 0 || len(s.rows) <= limit {
		return false
	}
	trimmed := make([]rawLogRow, limit)
	copy(trimmed, s.rows[len(s.rows)-limit:])
	s.rows = trimmed
	// Keep expansion/selection state only for entries still in memory, preventing the map from growing with historical sequence numbers.
	if len(s.expanded) > 0 || s.chosen.Len() > 0 {
		keep := make(map[uint64]struct{}, len(s.rows))
		for i := range s.rows {
			keep[s.rows[i].seq] = struct{}{}
		}
		for seq := range s.expanded {
			if _, ok := keep[seq]; !ok {
				delete(s.expanded, seq)
			}
		}
		for seq := range s.chosen.All() {
			if _, ok := keep[seq]; !ok {
				s.chosen.Remove(seq)
			}
		}
	}
	return true
}

// rawMetricsKey returns the current display parameters that affect row width.
func (a *App) rawMetricsKey(c *myui.Context) rawTextMetricsKey {
	p := a.currentUIPreferences()
	t := c.Theme()
	return rawTextMetricsKey{
		Font:           t.Font,
		FontSize:       t.FontSize,
		Weight:         p.FontWeight,
		Density:        p.Density,
		TabularNumbers: p.TabularNumbers,
	}
}

// rawTextSizes returns the effective font sizes for the header and HEX text (kept consistent with the rendering helpers).
func rawTextSizes(c *myui.Context) (header, hex float32) {
	t := c.Theme()
	header = t.FontSize - 1
	if header < 10 {
		header = 10
	}
	hex = header - 1
	if hex < 9 {
		hex = 9
	}
	return header, hex
}

// rawRowWidth measures the width of one single-line text (using the current font family, size, and weight),
// plus chevron and padding allowances, to provide the horizontal scroll range for List.RowWidth.
// It is called only when the list view renders that row: the measurement parameters match the Text
// elements in the frame, so mygo's text layout cache can be reused directly and no new cache entries
// are added per new message.
func (a *App) rawRowWidth(c *myui.Context, header, hex string) float32 {
	p := a.currentUIPreferences()
	t := c.Theme()
	span := func(text string, size float32) myui.Span {
		s := myui.Span{Text: text, Size: size}
		if p.FontWeight > 0 {
			s.Weight = p.FontWeight
		}
		if t.Font != "" {
			s.Font = t.Font
		}
		if p.TabularNumbers {
			s.Features = "tnum"
		}
		return s
	}
	headerSize, hexSize := rawTextSizes(c)
	w, _ := c.MeasureText(0, span(header, headerSize))
	if hex != "" {
		if hw, _ := c.MeasureText(0, span(hex, hexSize)); hw > w {
			w = hw
		}
	}
	// chevron + left/right padding and gap allowance within the row (scaled with density).
	return w + t.Space(12)
}

// resetRawWidths clears cached row widths after font metrics change: widths are re-measured by the
// list when it renders each row with the new metrics, avoiding a full re-measure that would feed every
// unique string into the text layout cache again.
func (a *App) resetRawWidths() {
	s := &a.logs
	for i := range s.rows {
		s.rows[i].width = 0
	}
	s.visibleMaxWidth = 0
}

// refreshRawVisible rebuilds the render index by fuzzy source filter (case-insensitive),
// recomputes the max row width from measured widths, and positions the selection on the latest row.
func (a *App) refreshRawVisible() {
	s := &a.logs
	needle := strings.ToLower(strings.TrimSpace(s.source))
	s.visible = s.visible[:0]
	s.visibleMaxWidth = 0
	add := func(i int) {
		s.visible = append(s.visible, i)
		// Count only rows already rendered (width>0); widths of unrendered rows are measured at render time.
		if w := s.rows[i].width; w > s.visibleMaxWidth {
			s.visibleMaxWidth = w
		}
	}
	if needle == "" {
		for i := range s.rows {
			add(i)
		}
	} else {
		for i := range s.rows {
			if strings.Contains(strings.ToLower(s.rows[i].source), needle) {
				add(i)
			}
		}
	}
	if len(s.visible) == 0 {
		s.selected = -1
		return
	}
	// Confirmed behavior: after new data or a filter refresh, always select the last row.
	// This is programmatic following and does not trigger the one-shot highlight.
	s.selected = len(s.visible) - 1
	s.selAt = time.Time{}
}

// colorLuminance returns the relative luminance (0–1) of an sRGB color, used to judge border/background contrast.
func colorLuminance(c myui.Color) float32 {
	r := float32(c.R) / 255
	g := float32(c.G) / 255
	b := float32(c.B) / 255
	return 0.2126*r + 0.7152*g + 0.0722*b
}

// selectionBorderColor returns the static border color for the selected row: the theme accent is preferred;
// if the accent is too close in luminance to the row background (custom light/dark themes), fall back to the text color.
func selectionBorderColor(t *myui.Theme) myui.Color {
	accent := t.Accent
	d := colorLuminance(accent) - colorLuminance(t.Surface)
	if d < 0 {
		d = -d
	}
	if d < 0.25 {
		return t.Text
	}
	return accent
}

// selectionFlashColor returns the highlight color at the moment of selection: mixed toward AccentText,
// making it brighter in light themes and deeper in dark themes, so the flash is clearly visible in both.
func selectionFlashColor(t *myui.Theme) myui.Color {
	return selectionBorderColor(t).Mix(t.AccentText, 0.3)
}
