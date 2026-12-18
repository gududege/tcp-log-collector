package ui

import (
	"strings"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
	"github.com/oneo-me/onevra/source/icons/lucide"
)

// This file handles the button behavior of the "icon + description + input" composite boxes on the query bar:
//   - the funnel button left of WHERE opens the "advanced condition" rule builder dialog directly;
//   - the sort-direction button left of ORDER BY pops up the "sort" panel (multiple rows: field + direction, add/remove).

// sqlSortRule is one row in the sort panel: the sort column and direction.
type sqlSortRule struct {
	Col string
	Dir string
}

// sqlSortPickerState is the session state of the ORDER BY sort panel (only one can be open at a time).
type sqlSortPickerState struct {
	open  bool
	rules []*sqlSortRule
	// saved records the ORDER BY text when the panel was opened; "Reset" restores it.
	saved string
}

// sqlFieldPickerOptions are the construction parameters for the query bar composite box.
type sqlFieldPickerOptions struct {
	Key         string
	Label       string
	Caption     string
	Placeholder string
	Value       *string
	Width       float32
	// Grow and MinWidth size the composite box inside the condition row; MinWidth keeps
	// the input usable when the window is at its minimum width.
	Grow     float32
	MinWidth float32
	// When Picker is non-empty, a button is drawn on the left; the value is "where" (open advanced condition) or "order" (open sort panel).
	Picker string
	// Icon is the button's icon.
	Icon func() *myui.SVG
}

// sqlQueryFieldFrame builds the shared composite box used by the query bar controls (Fields / WHERE / ORDER BY):
// a 36px inset box with a leading accent icon tile, a small caption and the control itself.
// buildContent draws the control inside the box; when icon is nil the box has no leading tile.
func (a *App) sqlQueryFieldFrame(c *myui.Context, key string, icon func() *myui.SVG, iconLabel, caption string, buildContent func() myui.Element) (myui.Element, myui.Element, myui.Element) {
	t := c.Theme()
	field := myui.Row(c).Key(key).AlignItems(myui.Center).Gap(t.Space(1)).Height(sqlControlHeight).
		Padding(0, t.Space(1.25)).Radius(t.Radius).Background(t.Background).Border(1, t.Border).
		Transition(motionColor)
	var iconBtn, content myui.Element
	field.Children(func() {
		if icon != nil {
			iconBtn = sqlFieldPickerButton(c, icon, iconLabel)
		}
		if caption != "" {
			sqlCardCaption(c, caption)
		}
		content = buildContent()
	})
	return field, iconBtn, content
}

// sqlQueryField builds the composite input box on the query bar, returning the outer box (completion overlay anchor),
// the input, and the left button (an invalid element when not configured).
func (a *App) sqlQueryField(c *myui.Context, opts sqlFieldPickerOptions) (myui.Element, myui.Element, myui.Element) {
	s := &a.sql
	t := c.Theme()
	label := a.t(Label_Button_AdvancedFilter)
	if opts.Picker == "order" {
		label = a.t(Label_Section_SortPicker)
	}
	var iconFn func() *myui.SVG
	if opts.Picker != "" && opts.Icon != nil {
		iconFn = opts.Icon
	}
	caption := opts.Caption
	if caption == "" {
		caption = opts.Label
	}
	field, icon, input := a.sqlQueryFieldFrame(c, opts.Key, iconFn, label, caption, func() myui.Element {
		return myui.TextInputBase(c, opts.Value).FontSize(12).Grow(1).Shrink(1).MinWidth(0).
			Placeholder(opts.Placeholder).Label(opts.Label)
	})
	if opts.Width > 0 {
		field.Width(opts.Width).Shrink(0)
	}
	if opts.Grow > 0 {
		field.Grow(opts.Grow).Shrink(1).MinWidth(opts.MinWidth)
	}
	if iconFn != nil && icon.Clicked() {
		switch opts.Picker {
		case "order":
			if s.sortPicker.open {
				s.sortPicker.open = false
			} else {
				a.openSQLSortPicker(*opts.Value)
			}
		default:
			a.openSQLFilter()
		}
	}
	// Highlight the border when the input is focused or the sort panel is open, consistent with the dbx query bar.
	if input.Focused() || (opts.Picker == "order" && s.sortPicker.open) || (opts.Picker != "order" && opts.Picker != "" && s.filter.open) {
		field.Border(1, t.Accent)
	}
	if field.Clicked() {
		input.Focus()
	}
	return field, input, icon
}

// sqlFieldPickerButton draws the leading icon tile of a query bar control.
func sqlFieldPickerButton(c *myui.Context, icon func() *myui.SVG, label string) myui.Element {
	t := c.Theme()
	btn := myui.Row(c).Size(24, 24).AlignItems(myui.Center).Justify(myui.Center).
		Radius(max(t.Radius-2, 4)).Background(t.Accent.Alpha(0.12)).
		KeepFocus().Cursor(myui.CursorPointer).Label(label).Tooltip(label).
		Transition(motionColor)
	btn.Children(func() {
		components.Icon(c, icon)
	})
	switch {
	case btn.Pressed():
		btn.Background(t.Accent.Alpha(0.28))
	case btn.Hovered():
		btn.Background(t.Accent.Alpha(0.20))
	}
	return btn
}

// openSQLSortPicker initializes the sort panel from the current ORDER BY text and opens it.
func (a *App) openSQLSortPicker(value string) {
	st := &a.sql.sortPicker
	st.open = true
	st.saved = value
	st.rules = parseSQLSorts(value)
	if len(st.rules) == 0 {
		st.rules = append(st.rules, a.sqlSortNewRule())
	}
}

// sqlSortNewRule creates a default sort rule (first column + descending).
func (a *App) sqlSortNewRule() *sqlSortRule {
	r := &sqlSortRule{Dir: "DESC"}
	if cols := a.sql.columns; len(cols) > 0 {
		r.Col = cols[0].Name
	}
	return r
}

// sqlSortPicker pops up the sort panel below the button left of ORDER BY:
// a "Sort + Clear sort" title row, several "field + direction" rows, and "Add field / Reset / Cancel / Apply" at the bottom.
func (a *App) sqlSortPicker(c *myui.Context, anchor myui.Element, value *string) {
	st := &a.sql.sortPicker
	if !st.open {
		return
	}
	t := c.Theme()
	cols := sqlColumnNames(a.sql.columns)
	deleteAt := -1
	panel := myui.PopoverBase(c, anchor, &st.open, func(panel myui.Element) {
		panel.MinWidth(400).MaxWidth(520).Padding(10).
			Background(t.Surface).Border(1, t.Border).Radius(t.Radius+2).
			Shadow(0, 8, 24, 0, myui.RGBA(0, 0, 0, 0.18))
		myui.Column(c).Gap(8).Children(func() {
			myui.Row(c).FillWidth().AlignItems(myui.Center).Children(func() {
				myui.Text(c, a.t(Label_Section_SortPicker)).FontSize(14).Bold()
				myui.Spacer(c).Grow(1)
				clear := actionButton(c, "").Label(a.t(Label_Button_ClearSort)).
					TextColor(t.TextMuted)
				clear.Children(func() {
					components.Icon(c, lucide.Trash)
					myui.Text(c, a.t(Label_Button_ClearSort))
				})
				if clear.Clicked() {
					st.rules = nil
				}
			})

			if len(cols) == 0 {
				mutedText(c, a.t(Hint_SQLPickerNoFields)).FontSize(11)
				return
			}

			myui.Scroll(c).FillWidth().MaxHeight(220).Children(func() {
				myui.Column(c).Gap(6).Children(func() {
					for i, r := range st.rules {
						a.sqlSortRuleRow(c, i, r, cols, &deleteAt)
					}
				})
			})
			myui.Divider(c)
			myui.Row(c).FillWidth().Gap(8).AlignItems(myui.Center).Children(func() {
				add := actionButton(c, "")
				add.Children(func() {
					components.Icon(c, lucide.Plus)
					myui.Text(c, a.t(Label_Button_AddSortField))
				})
				if add.Clicked() {
					st.rules = append(st.rules, a.sqlSortNewRule())
				}
				if actionButton(c, a.t(Label_Button_ResetSort)).Clicked() {
					st.rules = parseSQLSorts(st.saved)
				}
				myui.Spacer(c).Grow(1)
				if actionButton(c, a.t(Label_Button_Cancel)).Clicked() {
					st.open = false
				}
				if myui.PrimaryButton(c, a.t(Label_Button_ApplySort)).
					Border(1, t.AccentPressed).Clicked() {
					*value = buildOrderByFromSorts(st.rules)
					st.open = false
					a.sqlFilterChanged()
				}
			})
		})
	})
	panel.AttachedOrigin().Transition(motionPop)
	if panel.Dismissed() {
		st.open = false
	}
	if deleteAt >= 0 && deleteAt < len(st.rules) {
		st.rules = append(st.rules[:deleteAt], st.rules[deleteAt+1:]...)
	}
}

// sqlSortRuleRow draws one sort rule row: field + direction + delete.
func (a *App) sqlSortRuleRow(c *myui.Context, i int, r *sqlSortRule, cols []string, deleteAt *int) {
	t := c.Theme()
	myui.Row(c).Key(i).FillWidth().AlignItems(myui.Center).Gap(8).Children(func() {
		myui.Select(c, &r.Col, cols).Width(200).Label(a.t(Label_Field_SortColumn))
		myui.Select(c, &r.Dir, []string{"ASC", "DESC"}).Width(90).
			Label(a.t(Label_Field_SortDirection))
		remove := actionButton(c, "").Label(a.t(Label_Button_RemoveRule)).
			Tooltip(a.t(Label_Button_RemoveRule)).TextColor(t.TextMuted)
		remove.Children(func() { components.Icon(c, lucide.X) })
		if remove.Clicked() {
			*deleteAt = i
		}
	})
}

// parseSQLSorts parses the ORDER BY text into a list of sort rules (split at top-level commas,
// with direction defaulting to descending). It uses quote-aware lexical splitting and column extraction,
// so quoted identifiers containing spaces (e.g. `"event time"`) are no longer broken apart.
func parseSQLSorts(v string) []*sqlSortRule {
	var out []*sqlSortRule
	for _, part := range sqlSplitTopCommas(v) {
		tokens := sqlScanTokens(strings.TrimSpace(part))
		if len(tokens) == 0 {
			continue
		}
		col := tokens[0].Text
		if tokens[0].Quoted {
			col = sqlUnquote(col)
		}
		dir := "DESC"
		for _, tk := range tokens[1:] {
			switch strings.ToUpper(tk.Text) {
			case "ASC":
				dir = "ASC"
			case "DESC":
				dir = "DESC"
			}
		}
		out = append(out, &sqlSortRule{Col: col, Dir: dir})
	}
	return out
}

// sqlSplitTopCommas splits the text at commas not inside quotes (commas inside quotes are kept).
func sqlSplitTopCommas(v string) []string {
	var parts []string
	start := 0
	for _, tk := range sqlScanTokens(v) {
		if tk.Text == "," && !tk.Quoted {
			parts = append(parts, v[start:tk.Start])
			start = tk.End
		}
	}
	return append(parts, v[start:])
}

// sqlUnquote restores the inner text of a quoted token (doubled quotes inside the token collapse to a single quote).
func sqlUnquote(tok string) string {
	if len(tok) >= 2 && (tok[0] == '"' || tok[0] == '\'') && tok[len(tok)-1] == tok[0] {
		inner := tok[1 : len(tok)-1]
		if tok[0] == '"' {
			return strings.ReplaceAll(inner, `""`, `"`)
		}
		return strings.ReplaceAll(inner, "''", "'")
	}
	return tok
}

// sqlSortColumnExpr serializes a sort column name into an identifier in ORDER BY: a single plain
// token (unquoted and identical to the original text) is output as-is; in all other cases (spaces,
// commas, quotes, etc.) double quotes are added (inner " escaped as ""), ensuring column names with
// spaces produce valid SQL.
func sqlSortColumnExpr(col string) string {
	tokens := sqlScanTokens(col)
	if len(tokens) == 1 && !tokens[0].Quoted && tokens[0].Text == col {
		return col
	}
	return `"` + strings.ReplaceAll(col, `"`, `""`) + `"`
}

// buildOrderByFromSorts serializes sort rules into an ORDER BY expression, skipping empty rows with no selected field.
func buildOrderByFromSorts(rules []*sqlSortRule) string {
	parts := make([]string, 0, len(rules))
	for _, r := range rules {
		if r == nil || strings.TrimSpace(r.Col) == "" {
			continue
		}
		dir := strings.ToUpper(strings.TrimSpace(r.Dir))
		if dir != "ASC" {
			dir = "DESC"
		}
		parts = append(parts, sqlSortColumnExpr(r.Col)+" "+dir)
	}
	return strings.Join(parts, ", ")
}
