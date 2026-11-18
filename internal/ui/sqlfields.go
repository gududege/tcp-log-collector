package ui

import (
	"fmt"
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

// sqlSelectIsAll reports whether SELECT * is currently used: explicit select-all or no selected fields both count as select-all.
func (a *App) sqlSelectIsAll() bool {
	s := &a.sql
	return s.selectAll || len(s.selectedFields) == 0
}

// sqlSelectedFieldNames returns the currently selected field names (in dropdown display order).
func (a *App) sqlSelectedFieldNames() []string {
	s := &a.sql
	if a.sqlSelectIsAll() {
		return nil
	}
	names := sqlFieldOptionNames(s.columns)
	if len(names) == 0 {
		// Table metadata has not been loaded yet (e.g. the user just typed a column list in the editor): fall back to sorting by name.
		names = make([]string, 0, len(s.selectedFields))
		for name := range s.selectedFields {
			names = append(names, name)
		}
		sort.Slice(names, func(i, j int) bool {
			return strings.ToLower(names[i]) < strings.ToLower(names[j])
		})
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		if s.selectedFields[name] {
			out = append(out, name)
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

// resetSQLSelectedFields restores field selection to the default select-all (when switching files/tables).
func (a *App) resetSQLSelectedFields() {
	s := &a.sql
	s.selectAll = true
	s.selectedFields = nil
	s.fieldsOpen = false
}

// syncSQLSelectedFields removes columns that no longer exist after table metadata loads; unifies to * when all are selected.
func (a *App) syncSQLSelectedFields(cols []TableColumn) {
	s := &a.sql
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

// sqlFieldsCell renders the first row's third column: the SELECT field multi-select box.
func (a *App) sqlFieldsCell(c *myui.Context, labelWidth float32) myui.Element {
	s := &a.sql
	t := c.Theme()
	display := a.sqlFieldsDisplay()
	var field myui.Element
	optionInline(c, labelWidth, a.t(Label_Field_SQLSelect), func() myui.Element {
		field = myui.Row(c).Key("sql-select-fields").FillWidth().Height(34).
			AlignItems(myui.Center).Gap(t.Space(1.5)).Padding(0, t.Space(1.5)).
			Radius(t.Radius).Background(t.Surface).Border(1, t.Border).
			KeepFocus().Cursor(myui.CursorPointer).
			Label(a.t(Label_Field_SQLSelect)).Tooltip(display)
		field.Children(func() {
			myui.Text(c, display).Grow(1).Shrink(1).SingleLine().
				TruncateMiddle().TextColor(t.Text)
			myui.Icon(c, lucide.ChevronDown()).Size(14, 14).TextColor(t.TextMuted)
		})
		if s.fieldsOpen {
			field.Border(1, t.Accent)
		} else if field.Hovered() {
			field.Border(1, t.Accent)
		}
		if field.Clicked() {
			s.fieldsOpen = !s.fieldsOpen
		}
		return field
	})
	return field
}

// sqlFieldsPicker pops up the multi-select list below the field selection box.
func (a *App) sqlFieldsPicker(c *myui.Context, anchor myui.Element) {
	s := &a.sql
	if !s.fieldsOpen {
		return
	}
	t := c.Theme()
	cols := sqlFieldOptions(s.columns)

	panel := myui.PopoverBase(c, anchor, &s.fieldsOpen, func(panel myui.Element) {
		panel.MinWidth(t.Rem(18)).MaxWidth(t.Rem(26)).Padding(t.Space(1.5)).
			Background(t.Surface).Border(1, t.Border).Radius(t.Radius+2).
			Shadow(0, 8, 24, 0, myui.RGBA(0, 0, 0, 0.18))
		myui.Column(c).Gap(t.Space(0.5)).Children(func() {
			// Provide the "Select All" shortcut only when a subset of fields is explicitly selected;
			// with the default select-all, the list itself already contains all fields.
			if !a.sqlSelectIsAll() {
				if compactActionButton(c, a.t(Label_Option_AllFields)).Clicked() {
					a.setSQLSelectAll(true)
				}
				myui.Divider(c)
			}

			if len(cols) == 0 {
				mutedText(c, a.t(Hint_SQLPickerNoFields)).FontSize(t.FontSize-1).
					Padding(t.Space(1), t.Space(1.5))
				return
			}
			myui.Scroll(c).FillWidth().MaxHeight(t.Rem(18)).Children(func() {
				myui.Column(c).Gap(1).Children(func() {
					for _, col := range cols {
						checked := a.sqlSelectIsAll() || s.selectedFields[col.Name]
						// The checkbox carries no text and the whole row is clickable; the field name fills the left side,
						// the type is right-aligned, and flexible spacing separates them naturally.
						label := col.Name
						if col.Type != "" {
							label = fmt.Sprintf("%s  (%s)", col.Name, col.Type)
						}
						// Key must be set before constructing a stateful control (see the mygo Context.Key documentation).
						c.Key("sql-field-" + col.Name)
						cb := components.Checkbox(c, &checked, "").
							FillWidth().AlignItems(myui.Center).Gap(t.Space(1)).
							Padding(t.Space(0.5), t.Space(1.5)).Radius(t.Radius).Label(label)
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
					}
				})
			})
		})
	})
	if panel.Dismissed() {
		s.fieldsOpen = false
	}
}

// quoteSQLIdent quotes a SQLite identifier (internal names come from table metadata, but double quotes are still escaped).
func quoteSQLIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
