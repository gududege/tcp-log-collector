package ui

import (
	"strconv"
	"strings"

	myui "github.com/egoist/mygo/ui"
)

// sqlCompletionInputSnapshot records one completion input's text and caret from the previous frame:
// key callbacks use them to infer the caret position after a key press. Each input kind keeps its
// own snapshot, so the modal draft and the Advanced editor never overwrite each other.
type sqlCompletionInputSnapshot struct {
	text  string
	caret int
}

// sqlCompletionState is the session state of the completion overlay shared by the query bar inputs and the SQL editor.
// WHERE / ORDER BY inputs complete by the "unfinished token at the end of the text"; the SQL editor
// inputs (page single-line and modal draft) suggest "fields + keywords + operators" at the caret.
type sqlCompletionState struct {
	open  bool
	index int
	field string
	shown string
	// nav means the user actively selected a candidate with Up/Down: only then does Enter accept the
	// completion; otherwise Enter is still used to execute the query directly.
	nav bool
	// whereEpoch/orderEpoch increment each time a completion is accepted and serve as the input key:
	// the input is rebuilt once so the new editor places the caret at the end of the text (mygo's
	// SetText only clamps the caret, it does not move it to the end).
	whereEpoch int
	orderEpoch int
	// refocus records the input that needs to be refocused on the next frame ("where" / "order").
	refocus string
	// prev stores each input kind's text and caret from the previous frame.
	prev map[string]sqlCompletionInputSnapshot
	// pendingCaret/pendingCaretSet/pendingCaretKind temporarily store the editor's caret position
	// and target input after completion, to be written on the next build frame.
	pendingCaret     int
	pendingCaretSet  bool
	pendingCaretKind string
	// skipOpenKind/skipOpenText suppress reopening the overlay on the Changed pass caused by our own
	// completion replacement, while the text still equals what we inserted.
	skipOpenKind string
	skipOpenText string
}

// sqlSuggestion is the result of one completion: the syntax stage, the unfinished word to replace, and the candidates.
type sqlSuggestion struct {
	Stage   sqlCompletionStage
	Partial string
	Cands   []string
	// Replace is the starting offset (runes) of the content before the caret to be replaced; used only by the SQL editor.
	Replace int
	// ReplaceEnd is the ending offset (runes) of the word to replace; statement editors extend it past
	// the caret so accepting completion inside a word replaces the whole word. Zero when unused.
	ReplaceEnd int
}

// sqlIsStatementKind reports whether a completion target is a full SQL statement editor: the page's
// legacy single-line statement input ("stmt"), the modal draft editor ("draft"), or the Advanced multi-line editor ("advance").
func sqlIsStatementKind(kind string) bool {
	return kind == "stmt" || kind == "draft" || kind == "advance"
}

// sqlCompletionAccepted resets the overlay and rebuilds the input after accepting a candidate, so the caret lands at the end.
func (a *App) sqlCompletionAccepted(kind string) {
	st := &a.sql.complete
	st.open = false
	st.shown = ""
	st.nav = false
	st.refocus = kind
	if kind == "order" {
		st.orderEpoch++
	} else if kind == "where" {
		st.whereEpoch++
	}
	a.sqlFilterChanged()
}

// sqlCompletionDismiss closes the completion overlay and forgets pending caret/skip state, used when
// the modal editor opens or closes so no stale popup state leaks to or from the page input.
func (a *App) sqlCompletionDismiss() {
	st := &a.sql.complete
	st.open = false
	st.index = 0
	st.field = ""
	st.shown = ""
	st.nav = false
	st.refocus = ""
	st.pendingCaretSet = false
	st.pendingCaretKind = ""
	st.skipOpenKind = ""
	st.skipOpenText = ""
	delete(st.prev, "draft")
	delete(st.prev, "stmt")
	delete(st.prev, "advance")
}

// sqlCompletionStage is the syntax stage currently expected by the completion state machine.
type sqlCompletionStage int

const (
	sqlStageField sqlCompletionStage = iota
	sqlStageOperator
	sqlStageValue
	sqlStageConnector
	sqlStageBetweenAnd
	sqlStageDirection
	sqlStageAfterDirection
	// The SQL statement box always suggests "fields + keywords".
	sqlStageFieldsKeywords
)

// sqlMaxSuggestions limits the number of candidates in the completion overlay.
const sqlMaxSuggestions = 12

// sqlWhereOperators are the operator completions for WHERE expressions (in the order given by the user).
var sqlWhereOperators = []string{
	">", "<", "=", ">=", "<=",
	"LIKE", "NOT LIKE", "IN", "BETWEEN", "IS NULL", "IS NOT NULL",
}

// sqlOrderWords are the direction completions for ORDER BY.
var sqlOrderWords = []string{"ASC", "DESC"}

// sqlCompletionContextInfo describes the syntactic position at the end of the expression.
type sqlCompletionContextInfo struct {
	Stage   sqlCompletionStage
	Partial string
	Column  string
	Op      string
}

// sqlTokenize splits the expression into token texts: single-quoted strings, double-quoted identifiers,
// parentheses, commas, and comparison operators are each their own token, and the rest are separated by
// whitespace (';' as a statement separator is skipped). The lexical rules are identical to sqlScanTokens;
// here only positions and quote flags are discarded, for use by the completion context and WHERE condition backfill.
func sqlTokenize(expr string) []string {
	toks := sqlScanTokens(expr)
	out := make([]string, len(toks))
	for i, t := range toks {
		out[i] = t.Text
	}
	return out
}

func sqlTokenBreak(ch byte) bool {
	switch ch {
	case ' ', '\t', '\r', '\n', '(', ')', ',', '=', '<', '>', '!', '\'', '"':
		return true
	}
	return false
}

// sqlCompletionContext analyzes the expression and returns the next syntax stage and the unfinished token at the end.
func sqlCompletionContext(kind, expr string, cols []TableColumn) sqlCompletionContextInfo {
	tokens := sqlTokenize(expr)
	partial := ""
	if len(tokens) > 0 {
		last := tokens[len(tokens)-1]
		ended := len(expr) > 0 && isSQLSpace(expr[len(expr)-1])
		if !ended && !sqlTokenComplete(kind, last, cols) {
			partial = last
			tokens = tokens[:len(tokens)-1]
		}
	}
	ctx := sqlCompletionContextInfo{Partial: partial}
	if kind == "order" {
		sqlOrderState(&ctx, tokens, cols)
	} else {
		sqlWhereState(&ctx, tokens, cols)
	}
	return ctx
}

// sqlTokenComplete reports whether the token is already a complete syntax element.
func sqlTokenComplete(kind, tok string, cols []TableColumn) bool {
	if tok == "" || tok == "," || tok == "(" || tok == ")" {
		return true
	}
	if isSQLQuoted(tok) || isSQLOperatorToken(tok) || isSQLNumber(tok) {
		return true
	}
	switch strings.ToUpper(tok) {
	case "AND", "OR", "NULL", "TRUE", "FALSE", "ASC", "DESC":
		return true
	}
	return sqlColumnByName(cols, tok) != ""
}

// sqlWhereState derives the WHERE position from "field -> operator -> value -> connector -> field".
func sqlWhereState(ctx *sqlCompletionContextInfo, tokens []string, cols []TableColumn) {
	stage := sqlStageField
	col, op := "", ""
	between := 0 // 1: the first BETWEEN value has been taken; 2: BETWEEN's AND has been consumed
	for i := 0; i < len(tokens); {
		tok := tokens[i]
		switch stage {
		case sqlStageField:
			if c := sqlColumnByName(cols, tok); c != "" {
				col, op = c, ""
				stage = sqlStageOperator
			}
			i++
		case sqlStageOperator:
			matched, n := sqlMatchOperator(tokens[i:])
			if n == 0 {
				i++
				continue
			}
			op = matched
			i += n
			if op == "IS NULL" || op == "IS NOT NULL" {
				stage = sqlStageConnector
			} else {
				stage = sqlStageValue
				if op == "BETWEEN" {
					between = 1
				}
			}
		case sqlStageValue:
			i += sqlConsumeValue(tokens[i:])
			switch between {
			case 1:
				between = 2
				stage = sqlStageBetweenAnd
			case 2:
				between = 0
				stage = sqlStageConnector
			default:
				stage = sqlStageConnector
			}
		case sqlStageBetweenAnd:
			if strings.EqualFold(tok, "AND") {
				stage = sqlStageValue
			}
			i++
		case sqlStageConnector:
			if strings.EqualFold(tok, "AND") || strings.EqualFold(tok, "OR") {
				stage = sqlStageField
				col, op = "", ""
			}
			i++
		}
	}
	ctx.Stage, ctx.Column, ctx.Op = stage, col, op
}

// sqlOrderState derives the ORDER BY position from "field -> ASC/DESC -> comma -> field".
func sqlOrderState(ctx *sqlCompletionContextInfo, tokens []string, cols []TableColumn) {
	stage := sqlStageField
	col := ""
	for i := 0; i < len(tokens); {
		switch stage {
		case sqlStageField:
			if c := sqlColumnByName(cols, tokens[i]); c != "" {
				col = c
				stage = sqlStageDirection
			}
			i++
		case sqlStageDirection:
			switch strings.ToUpper(tokens[i]) {
			case "ASC", "DESC":
				stage = sqlStageAfterDirection
			}
			i++
		case sqlStageAfterDirection:
			if tokens[i] == "," {
				stage = sqlStageField
				col = ""
			}
			i++
		}
	}
	ctx.Stage, ctx.Column = stage, col
}

// sqlMatchOperator matches one operator at the start of the token sequence (multi-word operators take priority).
func sqlMatchOperator(tokens []string) (string, int) {
	for _, op := range []string{
		"IS NOT NULL", "IS NULL", "NOT LIKE", "LIKE", "IN", "BETWEEN",
		">=", "<=", "<>", "!=", ">", "<", "=",
	} {
		words := strings.Fields(op)
		if len(words) > len(tokens) {
			continue
		}
		ok := true
		for i, w := range words {
			if !strings.EqualFold(tokens[i], w) {
				ok = false
				break
			}
		}
		if ok {
			return op, len(words)
		}
	}
	return "", 0
}

// sqlConsumeValue consumes one value unit (a whole parenthesized list or a single token).
func sqlConsumeValue(tokens []string) int {
	if len(tokens) == 0 || tokens[0] != "(" {
		return 1
	}
	depth := 0
	for i, tok := range tokens {
		switch tok {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(tokens)
}

// sqlExpressionSuggestion generates the completion result for a WHERE / ORDER BY expression.
func sqlExpressionSuggestion(kind, expr string, cols []TableColumn) sqlSuggestion {
	ctx := sqlCompletionContext(kind, expr, cols)
	var options []string
	if kind == "order" {
		switch ctx.Stage {
		case sqlStageField, sqlStageAfterDirection:
			options = sqlColumnNames(cols)
		case sqlStageDirection:
			options = sqlOrderWords
		}
	} else {
		switch ctx.Stage {
		case sqlStageField:
			options = sqlColumnNames(cols)
		case sqlStageOperator:
			options = sqlWhereOperators
		case sqlStageValue:
			options = sqlValueExamples(sqlColumnInfo(cols, ctx.Column), ctx.Op)
		case sqlStageConnector:
			options = []string{"AND", "OR"}
		case sqlStageBetweenAnd:
			options = []string{"AND"}
		}
	}
	return sqlSuggestion{Stage: ctx.Stage, Partial: ctx.Partial, Cands: sqlFilterCandidates(options, ctx.Partial)}
}

// sqlSuggest returns the completion result for the completion target ("where" / "order" / "stmt" / "draft").
func (a *App) sqlSuggest(kind, text string, caret int) sqlSuggestion {
	s := &a.sql
	if sqlIsStatementKind(kind) {
		return sqlStatementSuggestion(text, caret, s.columns)
	}
	return sqlExpressionSuggestion(kind, text, s.columns)
}

// sqlFilterCandidates filters candidates by the trailing token: prefix matches first, then substring matches.
func sqlFilterCandidates(options []string, partial string) []string {
	return sqlFilterCandidatesN(options, partial, sqlMaxSuggestions)
}

// sqlFilterCandidatesN is the same as sqlFilterCandidates but allows specifying the candidate limit.
func sqlFilterCandidatesN(options []string, partial string, limit int) []string {
	if limit <= 0 {
		limit = sqlMaxSuggestions
	}
	if partial == "" {
		return limitStrings(uniqueStrings(options), limit)
	}
	lower := strings.ToLower(partial)
	var starts, contains []string
	seen := make(map[string]bool, len(options))
	for _, opt := range options {
		if seen[opt] {
			continue
		}
		seen[opt] = true
		l := strings.ToLower(opt)
		switch {
		case strings.HasPrefix(l, lower):
			starts = append(starts, opt)
		case strings.Contains(l, lower):
			contains = append(contains, opt)
		}
	}
	return limitStrings(append(starts, contains...), limit)
}

// uniqueStrings drops repeated entries while preserving their first position.
func uniqueStrings(items []string) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		if seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

// sqlInsertCompletion replaces the unfinished token at the end of the text with choice.
func sqlInsertCompletion(text, partial, choice string) string {
	base := text
	if partial != "" && strings.HasSuffix(base, partial) {
		base = base[:len(base)-len(partial)]
	}
	base = strings.TrimRight(base, " \t\r\n")
	var sb strings.Builder
	sb.WriteString(base)
	if base != "" && !strings.HasSuffix(base, "(") && !strings.HasSuffix(base, "'") && !strings.HasSuffix(base, `"`) {
		sb.WriteString(" ")
	}
	sb.WriteString(choice)
	if !strings.HasSuffix(choice, "(") {
		sb.WriteString(" ")
	}
	return sb.String()
}

// sqlValueExamples provides example values based on the column type and operator.
func sqlValueExamples(col TableColumn, op string) []string {
	name := strings.ToLower(col.Name)
	typ := strings.ToUpper(col.Type)
	numeric := strings.Contains(typ, "INT") || strings.Contains(typ, "REAL") ||
		strings.Contains(typ, "DOUBLE") || strings.Contains(typ, "NUM") ||
		strings.Contains(typ, "DEC")
	timeCol := strings.Contains(name, "time") || strings.Contains(name, "date")

	switch op {
	// The operator can only be IN from sqlWhereOperators (no NOT IN).
	case "IN":
		switch {
		case numeric:
			return []string{"(1,2)"}
		case timeCol:
			return []string{"('2026-11-05','2026-11-06')"}
		default:
			return []string{"('a','b')"}
		}
	case "BETWEEN":
		switch {
		case numeric:
			return []string{"1 AND 5"}
		case name == "receive_time" || name == "event_time":
			return []string{"'2026-11-05T00:00:00.000' AND '2026-11-06T00:00:00.000'"}
		case timeCol:
			return []string{"'2026-11-05' AND '2026-11-06'"}
		default:
			return []string{"'a' AND 'z'"}
		}
	case "LIKE", "NOT LIKE":
		return []string{"'%value%'", "'value%'"}
	}

	switch {
	case numeric:
		return []string{"0", "1"}
	case name == "receive_time" || name == "event_time":
		return []string{"'2026-11-05T00:00:00.000'"}
	case timeCol:
		return []string{"'2026-11-05'"}
	default:
		return []string{"''", "'value'"}
	}
}

// sqlCompletionField shows the completion overlay below the input and takes over keyboard navigation.
// WHERE / ORDER BY complete at the end of the text; statement editors ("stmt" / "draft") complete
// at the input's actual caret position.
func (a *App) sqlCompletionField(c *myui.Context, kind string, field, input myui.Element, value *string) {
	s := &a.sql
	st := &s.complete
	changed := input.Changed()
	caret := len([]rune(*value))
	if sqlIsStatementKind(kind) {
		if _, end := input.TextSelection(); end >= 0 {
			caret = end
		}
	}
	if caret < 0 {
		caret = 0
	}
	if n := len([]rune(*value)); caret > n {
		caret = n
	}
	if changed {
		st.field = kind
		st.index = 0
		st.shown = ""
		st.nav = false
		skip := st.skipOpenKind == kind && st.skipOpenText == *value
		st.skipOpenKind, st.skipOpenText = "", ""
		if skip {
			st.open = false
		} else {
			st.open = len(a.sqlSuggest(kind, *value, caret).Cands) > 0
		}
		if kind == "stmt" {
			a.sqlEditorChanged()
		} else if !sqlIsStatementKind(kind) {
			a.sqlFilterChanged()
		}
	}
	input.OnTextKey(func(k myui.TextKey) bool { return a.sqlCompletionKey(kind, k) })
	// The input is rebuilt after accepting a completion because its key changed: the new editor's caret is at the end and needs refocusing.
	if st.refocus == kind {
		input.Focus()
		st.refocus = ""
	}
	// When accepting a completion, the caret must land after the inserted word. This must come after the Changed handling:
	// TextInput leaves the caret at the old position when syncing external text, and setting the selection afterwards only then takes effect.
	if st.pendingCaretSet && st.pendingCaretKind == kind {
		st.pendingCaretSet = false
		input.Focus()
		input.SetTextSelection(st.pendingCaret, st.pendingCaret)
		caret = st.pendingCaret
	}
	if !input.Focused() && st.field == kind {
		st.open = false
	}
	if st.prev == nil {
		st.prev = make(map[string]sqlCompletionInputSnapshot)
	}
	st.prev[kind] = sqlCompletionInputSnapshot{text: *value, caret: caret}

	if !st.open || st.field != kind || !input.Focused() {
		return
	}
	sugg := a.sqlSuggest(kind, *value, caret)
	cands := sugg.Cands
	if len(cands) == 0 {
		st.open = false
		return
	}
	if st.index >= len(cands) {
		st.index = len(cands) - 1
	}
	if st.index < 0 {
		st.index = 0
	}
	stage := sugg.Stage
	t := c.Theme()

	// The overlay width follows the anchor but does not exceed 420, so a full-width editor does not stretch the candidate panel too wide.
	anchorWidth := field.Bounds().W
	if anchorWidth > 420 {
		anchorWidth = 420
	}
	panel := myui.PopoverBase(c, field, &st.open, func(panel myui.Element) {
		panel.MinWidth(anchorWidth).MaxWidth(420).Padding(6).
			Background(t.Surface).Border(1, t.Border).Radius(t.Radius+2).
			Shadow(0, 6, 20, 0, myui.RGBA(0, 0, 0, 0.18))
		myui.Scroll(c).FillWidth().MaxHeight(220).Children(func() {
			myui.Column(c).Gap(2).Children(func() {
				mutedText(c, a.t(sqlStageLabelKey(stage))).FontSize(10).Padding(2, 8)
				for i, cand := range cands {
					row := myui.Row(c).Key(cand).FillWidth().AlignItems(myui.Center).Gap(8).
						Padding(3, 8).Radius(t.Radius).KeepFocus().Cursor(myui.CursorPointer)
					switch {
					case i == st.index:
						row.Background(t.Accent)
					case row.Hovered():
						row.Background(t.SurfaceHover)
					}
					row.Children(func() {
						label := myui.Text(c, cand).FontSize(12).SingleLine()
						if i == st.index {
							label.TextColor(t.AccentText)
							myui.Spacer(c).Grow(1)
							myui.Text(c, "Tab").FontSize(10).TextColor(t.AccentText)
						}
					})
					if i == st.index && st.shown != cand {
						st.shown = cand
						// Glide to a candidate chosen with the keys, so the list
						// follows the selection instead of jumping.
						row.ScrollIntoView(myui.ScrollIntoViewOptions{Animation: &motionFollow})
					}
					if row.Clicked() {
						a.sqlCompletionPick(kind, input, value, caret, sugg, cand)
					}
				}
			})
		})
	})
	if panel.Dismissed() {
		st.open = false
	}
}

// sqlCompletionPick completes the input with the candidate clicked by the mouse.
func (a *App) sqlCompletionPick(kind string, input myui.Element, value *string, caret int, sugg sqlSuggestion, cand string) {
	st := &a.sql.complete
	st.field = kind
	text := *value
	if !sqlIsStatementKind(kind) {
		// WHERE / ORDER BY can only complete at the end of the text.
		*value = sqlInsertCompletion(text, sugg.Partial, cand)
		a.sqlCompletionAccepted(kind)
		return
	}
	// The SQL editors replace by caret position: ReplaceText records one undo step and places the caret after the insertion.
	start := sugg.Replace
	end := sugg.ReplaceEnd
	if end < start {
		end = start
	}
	if end < caret {
		end = caret
	}
	if n := len([]rune(text)); end > n {
		end = n
	}
	if start > end {
		start = end
	}
	fragment := sqlCompletionFragment([]rune(text), start, end, cand)
	input.ReplaceText(start, end, fragment)
	st.open, st.shown, st.nav = false, "", false
	st.skipOpenKind, st.skipOpenText = kind, *value
	if kind == "stmt" {
		a.sqlEditorChanged()
	}
}

// sqlCompletionKey handles completion shortcuts within the input.
func (a *App) sqlCompletionKey(kind string, k myui.TextKey) bool {
	if k.Mods != 0 {
		return false
	}
	s := &a.sql
	st := &s.complete
	text := k.Text()
	caret := sqlKeyCaret(st, kind, text)
	sugg := a.sqlSuggest(kind, text, caret)
	cands := sugg.Cands

	switch k.Key {
	case myui.KeyEscape:
		if st.open {
			st.open = false
			return true
		}
	case myui.KeyDown:
		st.field = kind
		if !st.open {
			st.open = len(cands) > 0
			st.index = 0
		} else if st.index < len(cands)-1 {
			st.index++
		}
		if st.open {
			st.nav = true
		}
		return st.open
	case myui.KeyUp:
		st.field = kind
		if !st.open {
			st.open = len(cands) > 0
			st.index = len(cands) - 1
		} else if st.index > 0 {
			st.index--
		}
		if st.open {
			st.nav = true
		}
		return st.open
	case myui.KeyTab, myui.KeyEnter:
		if !st.open || st.field != kind || len(cands) == 0 {
			return false
		}
		// Enter only accepts a candidate when the user has actively selected one with Up/Down, or when completing
		// an unfinished token; otherwise Enter continues to execute the query (single-line) or break the line (dialog).
		if k.Key == myui.KeyEnter && !st.nav && sugg.Partial == "" {
			return false
		}
		idx := st.index
		if idx < 0 || idx >= len(cands) {
			idx = 0
		}
		cand := cands[idx]
		if !sqlIsStatementKind(kind) {
			k.SetText(sqlInsertCompletion(text, sugg.Partial, cand))
			a.sqlCompletionAccepted(kind)
			return true
		}
		// Replaces the unfinished word before the caret in the editor. Elements cannot be dereferenced
		// outside the build process, so the caret position is set on the next build frame (see sqlCompletionField).
		start, end := sugg.Replace, sugg.ReplaceEnd
		if end < start {
			end = start
		}
		if end < caret {
			end = caret
		}
		newText, newCaret := sqlInsertAtCursor(text, start, end, cand)
		k.SetText(newText)
		st.pendingCaret, st.pendingCaretSet, st.pendingCaretKind = newCaret, true, kind
		st.open, st.shown, st.nav = false, "", false
		st.skipOpenKind, st.skipOpenText = kind, newText
		if kind == "stmt" {
			a.sqlEditorChanged()
		}
		return true
	}
	return false
}

// sqlKeyCaret infers the caret position after a key press: based on the kind's text and caret recorded in the previous frame,
// plus the length difference caused by this key press (valid for both insertion and deletion at the caret).
func sqlKeyCaret(st *sqlCompletionState, kind, text string) int {
	n := len([]rune(text))
	prev, ok := st.prev[kind]
	if !ok {
		return n
	}
	caret := prev.caret + n - len([]rune(prev.text))
	if caret < 0 {
		caret = 0
	}
	if caret > n {
		caret = n
	}
	return caret
}

// sqlStageLabelKey returns the i18n key of the stage description shown at the top of the completion overlay.
func sqlStageLabelKey(stage sqlCompletionStage) string {
	switch stage {
	case sqlStageOperator:
		return Label_SQLStage_Operator
	case sqlStageValue:
		return Label_SQLStage_Value
	case sqlStageConnector, sqlStageBetweenAnd:
		return Label_SQLStage_Connector
	case sqlStageDirection:
		return Label_SQLStage_Direction
	case sqlStageFieldsKeywords:
		return Label_SQLStage_FieldsKeywords
	default:
		return Label_SQLStage_Field
	}
}

// sqlColumnNames returns the table's column names.
func sqlColumnNames(cols []TableColumn) []string {
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		out = append(out, c.Name)
	}
	return out
}

// sqlColumnInfo returns column info (only the column name is set when it does not exist).
func sqlColumnInfo(cols []TableColumn, name string) TableColumn {
	for _, c := range cols {
		if strings.EqualFold(c.Name, name) {
			return c
		}
	}
	return TableColumn{Name: name}
}

// sqlColumnByName looks up a table column by name (case-insensitive, quotes stripped).
func sqlColumnByName(cols []TableColumn, tok string) string {
	name := strings.Trim(tok, `"'`)
	if name == "" {
		return ""
	}
	for _, c := range cols {
		if strings.EqualFold(c.Name, name) {
			return c.Name
		}
	}
	return ""
}

func isSQLSpace(ch byte) bool {
	return ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n'
}

func isSQLQuoted(tok string) bool {
	if len(tok) < 2 {
		return false
	}
	q := tok[0]
	if q != '\'' && q != '"' {
		return false
	}
	return tok[len(tok)-1] == q
}

func isSQLOperatorToken(tok string) bool {
	switch tok {
	case "=", ">", "<", ">=", "<=", "<>", "!=":
		return true
	}
	return false
}

func isSQLNumber(tok string) bool {
	if tok == "" {
		return false
	}
	if _, err := strconv.ParseFloat(tok, 64); err == nil {
		return true
	}
	return false
}
