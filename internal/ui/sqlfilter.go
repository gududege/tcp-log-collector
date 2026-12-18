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
	if tab := a.activeSQLTab(); tab != nil {
		tab.page = 1
	}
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

// whereRuleParser parses a WHERE expression into flat rules. It works on the position-preserving
// tokens from sqlScanTokens so values keep their original text.
type whereRuleParser struct {
	src    string
	tokens []sqlToken
	pos    int
	cols   []TableColumn
}

// whereNodeKind is a node of the parsed AND/OR tree used to check whether parentheses can be flattened.
type whereNodeKind uint8

const (
	whereNodeRule whereNodeKind = iota
	whereNodeAnd
	whereNodeOr
)

type whereNode struct {
	kind     whereNodeKind
	rule     *sqlFilterRule
	children []*whereNode
}

// parseWhereToRules parses a WHERE expression into flat rules. Parentheses are removed only when doing so
// keeps the AND/OR meaning unchanged; expressions whose grouping cannot be represented as a flat rule list
// (for example (a OR b) AND c) return false so the filter dialog falls back instead of misparsing them.
func parseWhereToRules(expr string, cols []TableColumn) ([]*sqlFilterRule, bool) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, true
	}
	p := &whereRuleParser{src: expr, tokens: sqlScanTokens(expr), cols: cols}
	node, ok := p.parseOr()
	if !ok || node == nil || p.pos != len(p.tokens) {
		return nil, false
	}
	rules, ok := flattenWhereNode(node)
	if !ok || len(rules) == 0 {
		return nil, false
	}
	return rules, true
}

// parseOr parses an OR-separated sequence (lowest precedence).
func (p *whereRuleParser) parseOr() (*whereNode, bool) {
	left, ok := p.parseAnd()
	if !ok {
		return nil, false
	}
	children := []*whereNode{left}
	for p.isWhereConnector("OR") {
		p.pos++
		right, ok := p.parseAnd()
		if !ok {
			return nil, false
		}
		children = append(children, right)
	}
	if len(children) == 1 {
		return left, true
	}
	return &whereNode{kind: whereNodeOr, children: children}, true
}

// parseAnd parses an AND-separated sequence (higher precedence than OR).
func (p *whereRuleParser) parseAnd() (*whereNode, bool) {
	left, ok := p.parsePrimary()
	if !ok {
		return nil, false
	}
	children := []*whereNode{left}
	for p.isWhereConnector("AND") {
		p.pos++
		right, ok := p.parsePrimary()
		if !ok {
			return nil, false
		}
		children = append(children, right)
	}
	if len(children) == 1 {
		return left, true
	}
	return &whereNode{kind: whereNodeAnd, children: children}, true
}

// parsePrimary parses a parenthesized group or a single condition.
func (p *whereRuleParser) parsePrimary() (*whereNode, bool) {
	if p.pos >= len(p.tokens) {
		return nil, false
	}
	if p.tokens[p.pos].Text == "(" {
		p.pos++
		inner, ok := p.parseOr()
		if !ok || p.pos >= len(p.tokens) || p.tokens[p.pos].Text != ")" {
			return nil, false
		}
		p.pos++
		return inner, true
	}
	rule, ok := p.parseRule()
	if !ok {
		return nil, false
	}
	return &whereNode{kind: whereNodeRule, rule: rule}, true
}

// isWhereConnector reports whether the next token is the given AND/OR connector.
func (p *whereRuleParser) isWhereConnector(word string) bool {
	if p.pos >= len(p.tokens) {
		return false
	}
	tok := p.tokens[p.pos]
	return !tok.Quoted && strings.EqualFold(tok.Text, word)
}

// flattenWhereNode flattens the AND/OR tree into ordered rules. An OR group directly inside an AND
// cannot be flattened because removing its parentheses would change operator precedence.
func flattenWhereNode(n *whereNode) ([]*sqlFilterRule, bool) {
	if n == nil {
		return nil, false
	}
	switch n.kind {
	case whereNodeRule:
		if n.rule == nil {
			return nil, false
		}
		n.rule.Join = ""
		return []*sqlFilterRule{n.rule}, true
	case whereNodeAnd, whereNodeOr:
		join := "AND"
		if n.kind == whereNodeOr {
			join = "OR"
		}
		var out []*sqlFilterRule
		for _, ch := range n.children {
			if ch == nil {
				return nil, false
			}
			if n.kind == whereNodeAnd && ch.kind == whereNodeOr {
				return nil, false
			}
			rules, ok := flattenWhereNode(ch)
			if !ok || len(rules) == 0 {
				return nil, false
			}
			if len(out) == 0 {
				rules[0].Join = ""
			} else {
				rules[0].Join = join
			}
			out = append(out, rules...)
		}
		return out, true
	}
	return nil, false
}

// parseRule parses one simple condition: column, operator, and (unless IS NULL / IS NOT NULL) value.
func (p *whereRuleParser) parseRule() (*sqlFilterRule, bool) {
	if p.pos >= len(p.tokens) {
		return nil, false
	}
	tok := p.tokens[p.pos]
	if tok.Text == "(" || tok.Text == ")" || tok.Text == "," {
		return nil, false
	}
	if tok.Quoted && !strings.HasPrefix(tok.Text, `"`) {
		return nil, false
	}
	col := sqlColumnByName(p.cols, tok.Text)
	if col == "" {
		return nil, false
	}
	p.pos++
	if p.pos >= len(p.tokens) {
		return nil, false
	}
	rest := make([]string, 0, len(p.tokens)-p.pos)
	for _, t := range p.tokens[p.pos:] {
		rest = append(rest, t.Text)
	}
	op, n := sqlMatchOperator(rest)
	if n == 0 {
		return nil, false
	}
	p.pos += n
	rule := &sqlFilterRule{Column: col, Op: op}
	if !needsSQLFilterValue(op) {
		return rule, true
	}
	if op == "BETWEEN" {
		start, _, ok := p.parseValueSpan()
		if !ok {
			return nil, false
		}
		if p.pos >= len(p.tokens) || p.tokens[p.pos].Quoted || !strings.EqualFold(p.tokens[p.pos].Text, "AND") {
			return nil, false
		}
		p.pos++
		_, end, ok := p.parseValueSpan()
		if !ok {
			return nil, false
		}
		rule.Value = strings.TrimSpace(p.src[start:end])
		return rule, true
	}
	start, end, ok := p.parseValueSpan()
	if !ok {
		return nil, false
	}
	rule.Value = strings.TrimSpace(p.src[start:end])
	return rule, true
}

// parseValueSpan consumes one condition value (a single token, a parenthesized list, or a call expression)
// and returns its byte span in the source; it stops before a top-level AND/OR or the closing ')' of a group.
func (p *whereRuleParser) parseValueSpan() (start, end int, ok bool) {
	if p.pos >= len(p.tokens) {
		return 0, 0, false
	}
	first := p.tokens[p.pos]
	if first.Text == ")" || first.Text == "," {
		return 0, 0, false
	}
	if !first.Quoted && (strings.EqualFold(first.Text, "AND") || strings.EqualFold(first.Text, "OR")) {
		return 0, 0, false
	}
	start = first.Start
	end = first.End
	depth := 0
	consumed := 0
	for p.pos < len(p.tokens) {
		tok := p.tokens[p.pos]
		if depth == 0 && consumed > 0 {
			if tok.Text == ")" {
				break
			}
			if !tok.Quoted && (strings.EqualFold(tok.Text, "AND") || strings.EqualFold(tok.Text, "OR")) {
				break
			}
		}
		switch tok.Text {
		case "(":
			depth++
		case ")":
			if depth == 0 {
				return 0, 0, false
			}
			depth--
		}
		p.pos++
		consumed++
		end = tok.End
		if tok.Text == ")" && depth == 0 {
			break
		}
	}
	if consumed == 0 || depth != 0 {
		return 0, 0, false
	}
	return start, end, true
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
