package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
	"github.com/oneo-me/onevra/source/icons/lucide"
)

// This file handles SQL Explorer's SELECT field multi-select:
// the dropdown lists field names and types ordered by "primary key first, then alphabetical",
// defaults to select-all (SELECT *), and supports checking individual columns plus select-all/clear.

// sqlFieldOptions returns the display order for the field dropdown: primary keys first, the rest alphabetical by name.
func sqlFieldOptions(cols []TableColumn) []TableColumn {
	out := append([]TableColumn(nil), cols...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].PK != out[j].PK {
			return out[i].PK
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// sqlFieldOptionNames returns field names in display order.
func sqlFieldOptionNames(cols []TableColumn) []string {
	opts := sqlFieldOptions(cols)
	out := make([]string, 0, len(opts))
	for _, c := range opts {
		out = append(out, c.Name)
	}
	return out
}

// sqlFieldOrder lists the fields in the order the picker and the SELECT list show
// them: the order the user dragged them into, then any column the current metadata
// has and that order does not (a table that gained one), in the default order.
// With no order yet — or no metadata — it is the default: primary key first, then
// by name.
func (a *App) sqlFieldOrder() []TableColumn {
	s := &a.sql
	defaults := sqlFieldOptions(s.columns)
	if len(s.fieldOrder) == 0 || len(defaults) == 0 {
		return defaults
	}
	byName := make(map[string]TableColumn, len(defaults))
	for _, c := range defaults {
		byName[c.Name] = c
	}
	out := make([]TableColumn, 0, len(defaults))
	seen := make(map[string]bool, len(defaults))
	for _, name := range s.fieldOrder {
		if c, ok := byName[name]; ok && !seen[name] {
			out = append(out, c)
			seen[name] = true
		}
	}
	for _, c := range defaults {
		if !seen[c.Name] {
			out = append(out, c)
		}
	}
	return out
}

// syncSQLFieldOrder drops from the order the columns the table no longer has and
// puts columns it gained last, keeping the user's relative order for the rest.
func (a *App) syncSQLFieldOrder(cols []TableColumn) {
	s := &a.sql
	if len(s.fieldOrder) == 0 {
		return
	}
	known := make(map[string]bool, len(cols))
	for _, c := range cols {
		known[c.Name] = true
	}
	next := make([]string, 0, len(cols))
	seen := make(map[string]bool, len(cols))
	for _, name := range s.fieldOrder {
		if known[name] && !seen[name] {
			next = append(next, name)
			seen[name] = true
		}
	}
	for _, c := range sqlFieldOptions(cols) {
		if !seen[c.Name] {
			next = append(next, c.Name)
			seen[c.Name] = true
		}
	}
	s.fieldOrder = next
}

// mergeSQLFieldOrder puts the columns a typed statement lists first, in its order,
// then the other fields in the order they had, so the picker shows what was typed
// and a later rebuild of the statement keeps that order.
func mergeSQLFieldOrder(typed []string, current []TableColumn) []string {
	out := make([]string, 0, len(current)+len(typed))
	seen := make(map[string]bool, len(current)+len(typed))
	for _, name := range typed {
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, c := range current {
		if !seen[c.Name] {
			out = append(out, c.Name)
			seen[c.Name] = true
		}
	}
	return out
}

// sqlSelectIsAll reports whether SELECT * is currently used: explicit select-all or no selected fields both count as select-all.
func (a *App) sqlSelectIsAll() bool {
	s := &a.sql
	return s.selectAll || len(s.selectedFields) == 0
}

// sqlSelectedFieldNames returns the currently selected field names, in the order
// of sqlFieldOrder (the order the user dragged them into).
func (a *App) sqlSelectedFieldNames() []string {
	s := &a.sql
	if a.sqlSelectIsAll() {
		return nil
	}
	opts := a.sqlFieldOrder()
	if len(opts) == 0 {
		// Table metadata has not been loaded yet (e.g. the user just typed a column list in the editor): fall back to sorting by name.
		names := make([]string, 0, len(s.selectedFields))
		for name := range s.selectedFields {
			names = append(names, name)
		}
		sort.Slice(names, func(i, j int) bool {
			return strings.ToLower(names[i]) < strings.ToLower(names[j])
		})
		return names
	}
	out := make([]string, 0, len(opts))
	for _, c := range opts {
		if s.selectedFields[c.Name] {
			out = append(out, c.Name)
		}
	}
	return out
}

// sqlSelectExpression returns the column expression for the SELECT clause: * when all are selected, otherwise a quoted column list.
func (a *App) sqlSelectExpression() string {
	names := a.sqlSelectedFieldNames()
	if len(names) == 0 {
		return "*"
	}
	quoted := make([]string, 0, len(names))
	for _, name := range names {
		quoted = append(quoted, quoteSQLIdent(name))
	}
	return strings.Join(quoted, ", ")
}

// sqlFieldsDisplay returns the display text for the field selection box.
func (a *App) sqlFieldsDisplay() string {
	if a.sqlSelectIsAll() {
		return "*"
	}
	names := a.sqlSelectedFieldNames()
	if len(names) == 0 {
		return "*"
	}
	if len(names) > 3 {
		return strings.Join(names[:3], ", ") + fmt.Sprintf(" +%d", len(names)-3)
	}
	return strings.Join(names, ", ")
}

// resetSQLSelectedFields restores field selection to the default select-all and the default field order (when switching files/tables).
func (a *App) resetSQLSelectedFields() {
	s := &a.sql
	s.selectAll = true
	s.selectedFields = nil
	s.fieldOrder = nil
	s.fieldsOpen = false
	s.fieldsList = myui.ListState{}
}

// syncSQLSelectedFields removes columns that no longer exist after table metadata loads; unifies to * when all are selected.
func (a *App) syncSQLSelectedFields(cols []TableColumn) {
	s := &a.sql
	a.syncSQLFieldOrder(cols)
	if s.selectAll || len(s.selectedFields) == 0 {
		s.selectAll = true
		s.selectedFields = nil
		return
	}
	valid := make(map[string]bool, len(s.selectedFields))
	for _, c := range cols {
		if s.selectedFields[c.Name] {
			valid[c.Name] = true
		}
	}
	if len(valid) == 0 || len(valid) == len(cols) {
		s.selectAll = true
		s.selectedFields = nil
		return
	}
	s.selectedFields = valid
}

// setSQLSelectAll toggles the select-all state and immediately rebuilds the statement.
func (a *App) setSQLSelectAll(all bool) {
	s := &a.sql
	s.selectAll = all
	s.selectedFields = nil
	a.sqlFilterChanged()
}

// toggleSQLField checks/unchecks one field; unchecking the last field returns to select-all to avoid an empty column list.
func (a *App) toggleSQLField(name string, checked bool) {
	s := &a.sql
	if s.selectAll {
		s.selectAll = false
		s.selectedFields = make(map[string]bool, len(s.columns))
		for _, c := range s.columns {
			s.selectedFields[c.Name] = true
		}
	}
	if s.selectedFields == nil {
		s.selectedFields = make(map[string]bool)
	}
	if checked {
		s.selectedFields[name] = true
	} else {
		delete(s.selectedFields, name)
	}
	if len(s.columns) > 0 && len(s.selectedFields) == len(s.columns) {
		s.selectAll = true
		s.selectedFields = nil
	}
	if len(s.selectedFields) == 0 {
		s.selectAll = true
		s.selectedFields = nil
	}
	a.sqlFilterChanged()
}

// moveSQLFields puts the fields dragged at rows before row to (the number of
// fields for the end), as ListState.Reorder reports it, and rebuilds the SQL from
// the new order.
//
// Dragging while SELECT * is on holds every field explicitly, as unchecking one
// does: * takes the table's own order, so the dragged order could not show. The
// order stays in state either way, for the next explicit selection.
func (a *App) moveSQLFields(rows []int, to int) {
	s := &a.sql
	opts := a.sqlFieldOrder()
	if len(opts) == 0 {
		return
	}
	order := make([]string, 0, len(opts))
	for _, c := range opts {
		order = append(order, c.Name)
	}
	next, moved := moveFieldOrder(order, rows, to)
	if !moved {
		return
	}
	s.fieldOrder = next
	if a.sqlSelectIsAll() {
		s.selectAll = false
		s.selectedFields = make(map[string]bool, len(s.columns))
		for _, c := range s.columns {
			s.selectedFields[c.Name] = true
		}
	}
	a.sqlFilterChanged()
}

// moveFieldOrder moves the items at rows before the item at to, len(order) for the
// end, and reports the new order; moved is false when the order stays the same.
func moveFieldOrder(order []string, rows []int, to int) ([]string, bool) {
	if len(order) == 0 || len(rows) == 0 {
		return order, false
	}
	inRows := func(i int) bool {
		for _, r := range rows {
			if r == i {
				return true
			}
		}
		return false
	}
	picked := make([]string, 0, len(rows))
	for _, r := range rows {
		if r >= 0 && r < len(order) {
			picked = append(picked, order[r])
		}
	}
	if len(picked) == 0 {
		return order, false
	}
	rest := make([]string, 0, len(order))
	at := -1
	for i, name := range order {
		if i == to {
			at = len(rest)
		}
		if !inRows(i) {
			rest = append(rest, name)
		}
	}
	if at < 0 || at > len(rest) {
		at = len(rest)
	}
	next := slices.Insert(rest, at, picked...)
	if slices.Equal(next, order) {
		return order, false
	}
	return next, true
}

// sqlFieldsCell renders the SELECT field multi-select box in the Basic condition row,
// using the same composite frame as WHERE / ORDER BY.
func (a *App) sqlFieldsCell(c *myui.Context) myui.Element {
	s := &a.sql
	t := c.Theme()
	display := a.sqlFieldsDisplay()
	var field, btn myui.Element
	field, btn, _ = a.sqlQueryFieldFrame(c, "sql-select-fields", lucide.List, a.t(Label_Field_SQLSelect), a.t(Label_Caption_SQLFields), func() myui.Element {
		return myui.Text(c, display).FontSize(12).FontWeight(600).Grow(1).Shrink(1).SingleLine().
			TruncateMiddle().TextColor(t.Text).ContentTransition(motionText)
	})
	field.Grow(11).Shrink(1).MinWidth(t.Rem(9))
	field.KeepFocus().Cursor(myui.CursorPointer).
		Label(a.t(Label_Field_SQLSelect)).Tooltip(display)
	if btn.Clicked() {
		s.fieldsOpen = !s.fieldsOpen
	} else if field.Clicked() {
		s.fieldsOpen = !s.fieldsOpen
	}
	if s.fieldsOpen || field.Hovered() {
		field.Border(1, t.Accent)
	}
	field.Children(func() {
		myui.Icon(c, lucide.ChevronDown()).Size(13, 13).TextColor(t.TextMuted).Shrink(0)
	})
	return field
}

// sqlFieldsPicker pops up the multi-select list below the field selection box: the
// rows drag to reorder the fields, which is the order of the SELECT list as well.
func (a *App) sqlFieldsPicker(c *myui.Context, anchor myui.Element) {
	s := &a.sql
	if !s.fieldsOpen {
		return
	}
	t := c.Theme()
	order := a.sqlFieldOrder()

	panel := myui.PopoverBase(c, anchor, &s.fieldsOpen, func(panel myui.Element) {
		panel.MinWidth(400).MaxWidth(520).Padding(10).
			Background(t.Surface).Border(1, t.Border).Radius(t.Radius+2).
			Shadow(0, 8, 24, 0, myui.RGBA(0, 0, 0, 0.18))
		myui.Column(c).Gap(8).Children(func() {
			myui.Row(c).FillWidth().AlignItems(myui.Center).Children(func() {
				myui.Text(c, a.t(Label_Field_SQLSelect)).FontSize(14).Bold()
				myui.Spacer(c).Grow(1)
				// Provide the "Select All" shortcut only when a subset of fields is explicitly selected;
				// with the default select-all, the list itself already contains all fields.
				if !a.sqlSelectIsAll() {
					if actionButton(c, a.t(Label_Option_AllFields)).TextColor(t.TextMuted).Clicked() {
						a.setSQLSelectAll(true)
					}
				}
			})

			if len(order) == 0 {
				mutedText(c, a.t(Hint_SQLPickerNoFields)).FontSize(11)
				return
			}
			// The rows are dragged to reorder them, and that order is the SELECT
			// list: say so once, above the list.
			mutedText(c, a.t(Hint_SQLFieldsReorder)).FontSize(11)

			// Rows have a fixed height, so the panel fits them exactly rather than
			// taking the whole maximum for a few fields.
			rowH := t.FontSize*1.3 + t.Space(1)
			h := float32(len(order)) * rowH
			if h > t.Rem(18) {
				h = t.Rem(18)
			}
			// Dragging a row moveSQLFields it, which reorders the SELECT list too.
			s.fieldsList.Key = func(i int) any { return order[i].Name }
			s.fieldsList.Reorder = func(rows []int, to int) { a.moveSQLFields(rows, to) }
			myui.List(c, &s.fieldsList, len(order), func(i int) {
				col := order[i]
				checked := a.sqlSelectIsAll() || s.selectedFields[col.Name]
				// The checkbox carries no text and the whole row is clickable; the field name fills the left side,
				// the type is right-aligned, and flexible spacing separates them naturally.
				label := col.Name
				if col.Type != "" {
					label = fmt.Sprintf("%s  (%s)", col.Name, col.Type)
				}
				cb := components.Checkbox(c, &checked, "").
					FillWidth().Height(rowH).AlignItems(myui.Center).Gap(t.Space(1)).
					Padding(0, t.Space(1.5)).Radius(t.Radius).Label(label).
					Transition(motionColor)
				if cb.Hovered() {
					cb.Background(t.SurfaceHover)
				}
				cb.Children(func() {
					myui.Text(c, col.Name).Grow(1).Shrink(1).SingleLine().
						TruncateMiddle().TextColor(t.Text)
					if col.Type != "" {
						myui.Text(c, col.Type).Shrink(0).SingleLine().
							TextColor(t.TextMuted)
					}
				})
				if cb.Changed() {
					a.toggleSQLField(col.Name, checked)
				}
			}).FillWidth().Height(h)

			myui.Divider(c)
			myui.Row(c).FillWidth().Gap(8).AlignItems(myui.Center).Children(func() {
				myui.Spacer(c).Grow(1)
				if actionButton(c, a.t(Label_Button_Done)).Clicked() {
					s.fieldsOpen = false
				}
			})
		})
	})
	panel.AttachedOrigin().Transition(motionPop)
	if panel.Dismissed() {
		s.fieldsOpen = false
	}
}

// quoteSQLIdent quotes a SQLite identifier (internal names come from table metadata, but double quotes are still escaped).
func quoteSQLIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
