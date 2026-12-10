package ui

import (
	"fmt"
	"strconv"
	"strings"

	myui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
	"github.com/oneo-me/onevra/source/icons/lucide"
)

// sqlFilterRule is one rule row in the filter condition dialog.
// Join is the connector between it and the previous row (ignored for the first row).
type sqlFilterRule struct {
	ID     int
	Join   string
	Column string
	Op     string
	Value  string
}

// sqlFilterState is the session state of the Filter dialog.
type sqlFilterState struct {
	open   bool
	rules  []*sqlFilterRule
	nextID int
	err    string
}

// sqlFilterProblem describes the reason rule serialization failed.
type sqlFilterProblem int

const (
	sqlFilterOK sqlFilterProblem = iota
	sqlFilterIncomplete
	sqlFilterBetween
)

// openSQLFilter opens the filter dialog: it tries to parse the current WHERE into rules, falling back to an empty rule on failure.
func (a *App) openSQLFilter() {
	s := &a.sql
	f := &s.filter
	f.err = ""
	f.rules = nil
	f.nextID = 0
	if rules, ok := parseWhereToRules(s.where, s.columns); ok {
		for _, r := range rules {
			r.ID = f.nextID
			f.nextID++
			f.rules = append(f.rules, r)
		}
	}
	if len(f.rules) == 0 {
		f.rules = append(f.rules, a.sqlFilterNewRule())
	}
	f.open = true
}

// sqlFilterNewRule creates a default rule (the default column is the current table's first column).
func (a *App) sqlFilterNewRule() *sqlFilterRule {
	f := &a.sql.filter
	r := &sqlFilterRule{ID: f.nextID, Join: "AND", Op: "="}
	f.nextID++
	if len(a.sql.columns) > 0 {
		r.Column = a.sql.columns[0].Name
	}
	return r
}

// applySQLFilter serializes the rules into WHERE and re-queries immediately.
func (a *App) applySQLFilter() {
	s := &a.sql
	f := &s.filter
	expr, bad, problem := buildWhereFromRules(f.rules)
	switch problem {
	case sqlFilterIncomplete:
		f.err = fmt.Sprintf(a.t(Msg_FilterIncomplete), bad+1)
		return
	case sqlFilterBetween:
		f.err = fmt.Sprintf(a.t(Msg_FilterBetween), bad+1)
		return
	}
	f.err = ""
	f.open = false
	s.where = expr
	a.regenerateSQL()
	s.page = 1
	a.runSQL(true)
}

// sqlFilterPopover pops up the advanced condition panel below the WHERE input (consistent with the sort panel;
// no longer floating in the center of the window as a dialog): title row, rule rows, and bottom action buttons.
func (a *App) sqlFilterPopover(c *myui.Context, anchor myui.Element) {
	s := &a.sql
	f := &s.filter
	if !f.open {
		return
	}
	t := c.Theme()
	colOptions := sqlColumnNames(s.columns)
	deleteAt := -1

	panel := myui.PopoverBase(c, anchor, &f.open, func(panel myui.Element) {
		panel.MinWidth(600).MaxWidth(740).Padding(10).
			Background(t.Surface).Border(1, t.Border).Radius(t.Radius+2).
			Shadow(0, 8, 24, 0, myui.RGBA(0, 0, 0, 0.18))
		myui.Column(c).Gap(t.Space(2)).Children(func() {
			myui.Row(c).FillWidth().AlignItems(myui.Center).Children(func() {
				myui.Text(c, a.t(Label_Dialog_Filter)).FontSize(14).Bold()
				myui.Spacer(c).Grow(1)
				if actionButton(c, a.t(Label_Button_ClearFilter)).Clicked() {
					// After clearing, applying simply removes WHERE; add rules again via "Add Rule" when needed.
					f.rules = nil
					f.err = ""
				}
			})

			myui.Scroll(c).FillWidth().MaxHeight(320).Children(func() {
				myui.Column(c).Gap(t.Space(1.5)).Children(func() {
					for i, r := range f.rules {
						a.sqlFilterRuleRow(c, i, r, colOptions, &deleteAt)
					}
				})
			})

			if f.err != "" {
				myui.Text(c, f.err).FontSize(12).TextColor(t.Danger).
					Role(myui.RoleAlert)
			}

			myui.Divider(c)
			myui.Row(c).FillWidth().Gap(t.Space(1.5)).AlignItems(myui.Center).Children(func() {
				add := actionButton(c, "")
				add.Children(func() {
					components.Icon(c, lucide.Plus)
					myui.Text(c, a.t(Label_Button_AddRule))
				})
				if add.Clicked() {
					f.err = ""
					f.rules = append(f.rules, a.sqlFilterNewRule())
				}
				if actionButton(c, a.t(Label_Button_ResetFilter)).Clicked() {
					a.openSQLFilter()
				}
				myui.Spacer(c).Grow(1)
				if actionButton(c, a.t(Label_Button_Cancel)).Clicked() {
					f.open = false
					f.err = ""
				}
				if myui.PrimaryButton(c, a.t(Label_Button_ApplyFilter)).
					Border(1, t.AccentPressed).Clicked() {
					a.applySQLFilter()
				}
			})
		})
	})
	panel.AttachedOrigin().Transition(motionPop)
	if panel.Dismissed() {
		f.err = ""
	}

	if deleteAt >= 0 && deleteAt < len(f.rules) {
		f.rules = append(f.rules[:deleteAt], f.rules[deleteAt+1:]...)
		if len(f.rules) == 0 {
			f.rules = append(f.rules, a.sqlFilterNewRule())
		}
	}
}

// sqlFilterRuleRow draws one rule row: AND/OR, field, operator, value, delete.
func (a *App) sqlFilterRuleRow(c *myui.Context, i int, r *sqlFilterRule, cols []string, deleteAt *int) {
	t := c.Theme()
	myui.Row(c).Key(r.ID).FillWidth().AlignItems(myui.Center).Gap(8).Children(func() {
		if i == 0 {
			myui.Box(c).Width(78)
		} else {
			myui.Select(c, &r.Join, []string{"AND", "OR"}).Width(78)
		}
		myui.Select(c, &r.Column, cols).Width(160).Label(a.t(Label_Field_FilterColumn))
		myui.Select(c, &r.Op, sqlWhereOperators).Width(150).Label(a.t(Label_Field_FilterOperator))
		if needsSQLFilterValue(r.Op) {
			myui.TextInput(c, &r.Value).Grow(1).Label(a.t(Label_Field_FilterValue)).
				Placeholder(sqlFilterValueHint(r.Op))
		} else {
			myui.Spacer(c).Grow(1)
		}
		remove := actionButton(c, "").Label(a.t(Label_Button_RemoveRule)).
			Tooltip(a.t(Label_Button_RemoveRule)).TextColor(t.TextMuted)
		remove.Children(func() { components.Icon(c, lucide.X) })
		if remove.Clicked() {
			*deleteAt = i
		}
	})
}

func needsSQLFilterValue(op string) bool {
	up := strings.ToUpper(strings.TrimSpace(op))
	return up != "IS NULL" && up != "IS NOT NULL"
}

// sqlFilterValueHint returns the value placeholder hint for an operator (a SQL literal, not translated).
func sqlFilterValueHint(op string) string {
	switch strings.ToUpper(strings.TrimSpace(op)) {
	case "LIKE", "NOT LIKE":
		return "%text%"
	case "IN":
		return "('a','b')"
	case "BETWEEN":
		return "1 AND 5"
	default:
		return "value"
	}
}

// buildWhereFromRules serializes the rules into a WHERE expression; on failure it returns the index of the offending row (0-based).
func buildWhereFromRules(rules []*sqlFilterRule) (string, int, sqlFilterProblem) {
	var parts []string
	for i, r := range rules {
		if r == nil {
			continue
		}
		col := strings.Trim(strings.TrimSpace(r.Column), `"`)
		op := strings.ToUpper(strings.TrimSpace(r.Op))
		val := strings.TrimSpace(r.Value)
		if col == "" && op == "" && val == "" {
			continue
		}
		if col == "" || !sqlFilterIdent(col) || !isSQLFilterOperator(op) {
			return "", i, sqlFilterIncomplete
		}
		if needsSQLFilterValue(op) && val == "" {
			return "", i, sqlFilterIncomplete
		}

		var expr string
		switch op {
		case "IS NULL", "IS NOT NULL":
			expr = col + " " + op
		case "IN":
			if !strings.HasPrefix(val, "(") {
				val = "(" + sqlFilterList(val) + ")"
			}
			expr = col + " IN " + val
		case "BETWEEN":
			if !sqlHasBetweenAnd(val) {
				return "", i, sqlFilterBetween
			}
			expr = col + " BETWEEN " + val
		default:
			expr = col + " " + op + " " + sqlFilterLiteral(val)
		}
		if len(parts) > 0 {
			join := "AND"
			if strings.EqualFold(strings.TrimSpace(r.Join), "OR") {
				join = "OR"
			}
			parts = append(parts, join)
		}
		parts = append(parts, expr)
	}
	return strings.Join(parts, " "), -1, sqlFilterOK
}

// parseWhereToRules tries to parse a WHERE expression into rules; returns false on failure.
func parseWhereToRules(expr string, cols []TableColumn) ([]*sqlFilterRule, bool) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, true
	}
	chunks, joins := splitWhereGroups(expr)
	if len(chunks) == 0 {
		return nil, false
	}
	rules := make([]*sqlFilterRule, 0, len(chunks))
	for i, chunk := range chunks {
		tokens := sqlTokenize(chunk)
		if len(tokens) < 2 {
			return nil, false
		}
		col := sqlColumnByName(cols, tokens[0])
		if col == "" {
			return nil, false
		}
		op, n := sqlMatchOperator(tokens[1:])
		if n == 0 {
			return nil, false
		}
		join := "AND"
		if i > 0 && i-1 < len(joins) {
			join = joins[i-1]
		}
		rules = append(rules, &sqlFilterRule{
			Column: col,
			Op:     op,
			Value:  strings.Join(tokens[1+n:], " "),
			Join:   join,
		})
	}
	return rules, true
}

// splitWhereGroups splits the expression at the top level (outside quotes and parentheses) by AND/OR.
// The returned joins[i] connects chunks[i] and chunks[i+1].
func splitWhereGroups(expr string) ([]string, []string) {
	var chunks, joins []string
	depth := 0
	var quote byte
	start := 0
	for i := 0; i < len(expr); {
		ch := expr[i]
		if quote != 0 {
			if ch == quote {
				if quote == '\'' && i+1 < len(expr) && expr[i+1] == '\'' {
					i += 2
					continue
				}
				quote = 0
			}
			i++
			continue
		}
		switch ch {
		case '\'', '"':
			quote = ch
			i++
			continue
		case '(':
			depth++
			i++
			continue
		case ')':
			if depth > 0 {
				depth--
			}
			i++
			continue
		}
		if depth == 0 {
			for _, kw := range []string{"AND", "OR"} {
				end := i + len(kw)
				if end > len(expr) || !strings.EqualFold(expr[i:end], kw) {
					continue
				}
				beforeOK := i == 0 || isSQLSpace(expr[i-1]) || expr[i-1] == '('
				afterOK := end == len(expr) || isSQLSpace(expr[end]) || expr[end] == '('
				if beforeOK && afterOK {
					chunks = append(chunks, strings.TrimSpace(expr[start:i]))
					joins = append(joins, strings.ToUpper(kw))
					i = end
					start = i
					goto next
				}
			}
		}
		i++
	next:
	}
	chunks = append(chunks, strings.TrimSpace(expr[start:]))
	return chunks, joins
}

// sqlFilterLiteral converts a user-entered value into a SQL literal: values already quoted, numeric, NULL, or parenthesized are used as-is.
func sqlFilterLiteral(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "''"
	}
	if sqlIsLiteral(v) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}

// sqlFilterList converts the comma-separated values of IN into a list of SQL literals.
func sqlFilterList(v string) string {
	items := strings.Split(v, ",")
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		out = append(out, sqlFilterLiteral(item))
	}
	return strings.Join(out, ",")
}

func sqlIsLiteral(v string) bool {
	if isSQLQuoted(v) || strings.EqualFold(v, "NULL") ||
		strings.EqualFold(v, "TRUE") || strings.EqualFold(v, "FALSE") {
		return true
	}
	if strings.HasPrefix(v, "(") && strings.HasSuffix(v, ")") {
		return true
	}
	if _, err := strconv.ParseFloat(v, 64); err == nil {
		return true
	}
	return false
}

func sqlHasBetweenAnd(v string) bool {
	return strings.Contains(" "+strings.ToUpper(v)+" ", " AND ")
}

func isSQLFilterOperator(op string) bool {
	for _, o := range sqlWhereOperators {
		if o == op {
			return true
		}
	}
	return false
}

func sqlFilterIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch == '_':
		case i > 0 && (ch >= '0' && ch <= '9' || ch == '.'):
		default:
			return false
		}
	}
	return true
}
