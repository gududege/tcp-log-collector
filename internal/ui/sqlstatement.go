package ui

import (
	"strconv"
	"strings"
)

// This file handles whole statements in the SQL editor: splitting clauses, parsing mappable clauses back
// into the query bar (table / WHERE / ORDER BY / LIMIT / OFFSET), and determining statement-level
// completion candidates by caret position. Everything is pure functions for easy unit testing.

// sqlStatementKeywords are the keyword candidates for statement-level completion (in order of common usage).
var sqlStatementKeywords = []string{
	"SELECT", "DISTINCT", "FROM", "WHERE", "GROUP BY", "ORDER BY",
	"LIMIT", "OFFSET", "AND", "OR", "NOT", "LIKE", "IN", "BETWEEN",
	"IS NULL", "IS NOT NULL", "ASC", "DESC",
	"COUNT", "SUM", "MIN", "MAX", "AVG",
}

// sqlToken is a word or punctuation mark in a statement; Start/End are byte offsets.
type sqlToken struct {
	Text   string
	Start  int
	End    int
	Quoted bool
}

// sqlScanTokens scans a statement and preserves each token's position: single-quoted strings (two
// consecutive single quotes represent an escape) and double-quoted identifiers form a single token,
// while parentheses, commas, and comparison operators are each their own token; semicolons,
// whitespace and comments (-- to the end of the line, /* ... */) are skipped. Skipping comments
// matters to clause scanning: a keyword written in a comment must never be taken for a real clause.
func sqlScanTokens(stmt string) []sqlToken {
	var tokens []sqlToken
	for i := 0; i < len(stmt); {
		ch := stmt[i]
		switch {
		case isSQLSpace(ch) || ch == ';':
			i++
		case ch == '-' && i+1 < len(stmt) && stmt[i+1] == '-':
			for i < len(stmt) && stmt[i] != '\n' && stmt[i] != '\r' {
				i++
			}
		case ch == '/' && i+1 < len(stmt) && stmt[i+1] == '*':
			i += 2
			for i+1 < len(stmt) && !(stmt[i] == '*' && stmt[i+1] == '/') {
				i++
			}
			if i+1 < len(stmt) {
				i += 2
			} else {
				i = len(stmt) // an unterminated comment runs to the end, as in SQLite
			}
		case ch == '\'' || ch == '"':
			quote := ch
			j := i + 1
			for j < len(stmt) {
				if stmt[j] == quote {
					if quote == '\'' && j+1 < len(stmt) && stmt[j+1] == '\'' {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			tokens = append(tokens, sqlToken{Text: stmt[i:j], Start: i, End: j, Quoted: true})
			i = j
		case ch == '(' || ch == ')' || ch == ',':
			tokens = append(tokens, sqlToken{Text: string(ch), Start: i, End: i + 1})
			i++
		case ch == '>' || ch == '<' || ch == '=' || ch == '!':
			j := i + 1
			if j < len(stmt) && (stmt[j] == '=' || (ch == '<' && stmt[j] == '>')) {
				j++
			}
			tokens = append(tokens, sqlToken{Text: stmt[i:j], Start: i, End: j})
			i = j
		default:
			j := i
			for j < len(stmt) && !sqlTokenBreak(stmt[j]) && stmt[j] != ';' {
				j++
			}
			tokens = append(tokens, sqlToken{Text: stmt[i:j], Start: i, End: j})
			i = j
		}
	}
	return tokens
}

// sqlClauseSpan is one top-level clause in the statement. Start is the keyword start,
// BodyStart is the start of the body after the keyword, and End is the start of the next clause (or the end of the statement).
type sqlClauseSpan struct {
	Keyword   string
	Start     int
	BodyStart int
	End       int
}

// sqlClauseKeyword reports whether the token sequence starting at i forms a clause keyword,
// returning the normalized keyword and the number of tokens the keyword occupies (0 means it is not a clause).
func sqlClauseKeyword(tokens []sqlToken, i int) (string, int) {
	tok := tokens[i]
	if tok.Quoted {
		return "", 0
	}
	switch upper := strings.ToUpper(tok.Text); upper {
	case "SELECT", "FROM", "WHERE", "HAVING", "LIMIT", "OFFSET":
		return upper, 1
	case "GROUP", "ORDER":
		if i+1 < len(tokens) && !tokens[i+1].Quoted && strings.EqualFold(tokens[i+1].Text, "BY") {
			return upper + " BY", 2
		}
	}
	return "", 0
}

// sqlScanClauses finds clause keywords at the top level of the statement (outside parentheses and quotes).
func sqlScanClauses(stmt string) []sqlClauseSpan {
	tokens := sqlScanTokens(stmt)
	var spans []sqlClauseSpan
	depth := 0
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		switch tok.Text {
		case "(":
			depth++
			continue
		case ")":
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 {
			continue
		}
		keyword, n := sqlClauseKeyword(tokens, i)
		if n == 0 {
			continue
		}
		bodyStart := tokens[i+n-1].End
		for bodyStart < len(stmt) && isSQLSpace(stmt[bodyStart]) {
			bodyStart++
		}
		spans = append(spans, sqlClauseSpan{Keyword: keyword, Start: tok.Start, BodyStart: bodyStart})
		i += n - 1
	}
	for i := range spans {
		if i+1 < len(spans) {
			spans[i].End = spans[i+1].Start
		} else {
			spans[i].End = len(stmt)
		}
	}
	return spans
}

// sqlEditorParts are the parts of the SQL editor text that can be mapped to the query bar.
type sqlEditorParts struct {
	Table   string
	Select  string
	Where   string
	OrderBy string
	Limit   int // 0 means not recognized
	Offset  int // -1 means not recognized
	Base    string
	// OK indicates the statement shape is canonical: only SELECT/FROM/WHERE/ORDER BY/LIMIT/OFFSET,
	// which can be fully mapped to the query bar; otherwise the query bar is only partially synced.
	OK bool
}

// parseSQLEditor parses the editor statement into the parts usable by the query bar. Returns zero values when unrecognized.
func parseSQLEditor(stmt string) sqlEditorParts {
	parts := sqlEditorParts{Offset: -1}
	text := strings.TrimSpace(stmt)
	if text == "" {
		return parts
	}
	spans := sqlScanClauses(text)
	if len(spans) == 0 {
		return parts
	}
	parts.OK = spans[0].Keyword == "SELECT"
	for i, span := range spans {
		body := strings.TrimSpace(text[span.BodyStart:span.End])
		body = strings.TrimSpace(strings.TrimSuffix(body, ";"))
		switch span.Keyword {
		case "SELECT":
			parts.Select = body
			// `*` or a comma-separated column list can both map back to the field multi-select;
			// expressions (functions, aliases, etc.) are still considered unmappable.
			if _, ok := parseSQLSelectColumns(body); !ok {
				parts.OK = false
			}
		case "FROM":
			if i != 1 {
				parts.OK = false
			}
			table, single := sqlClauseTable(body)
			parts.Table = table
			if !single {
				parts.OK = false
			}
		case "WHERE":
			parts.Where = body
		case "ORDER BY":
			parts.OrderBy = body
		case "LIMIT":
			if off, cnt, ok := sqlLimitComma(body); ok {
				// SQLite's LIMIT offset, count form: map to the page model's Offset/Limit.
				parts.Offset, parts.Limit = off, cnt
			} else {
				parts.Limit = sqlClauseNumber(body)
			}
			if parts.Limit <= 0 {
				parts.OK = false
			}
		case "OFFSET":
			parts.Offset = sqlClauseNumber(body)
			if parts.Offset < 0 {
				parts.OK = false
			}
		default:
			parts.OK = false
		}
	}
	// The table name is a required part of the query bar; ORDER BY may be omitted (the query bar keeps its original value).
	if parts.Table == "" {
		parts.OK = false
	}
	// The base statement = the part with the trailing LIMIT/OFFSET removed, handed to the backend for paged execution.
	cut := len(text)
	for _, span := range spans {
		if span.Keyword == "LIMIT" || span.Keyword == "OFFSET" {
			if span.Start < cut {
				cut = span.Start
			}
		}
	}
	body := strings.TrimSpace(text[:cut])
	parts.Base = strings.TrimSpace(strings.TrimSuffix(body, ";"))
	return parts
}

// parseSQLSelectColumns parses the column list in the SELECT clause:
// supports `*`, comma-separated bare identifiers, and double-quoted identifiers; expressions such as functions and aliases return false.
func parseSQLSelectColumns(body string) ([]string, bool) {
	body = strings.TrimSpace(body)
	if body == "*" {
		return nil, true
	}
	tokens := sqlScanTokens(body)
	if len(tokens) == 0 || len(tokens)%2 == 0 {
		return nil, false
	}
	out := make([]string, 0, (len(tokens)+1)/2)
	for i, tok := range tokens {
		if i%2 == 1 {
			if tok.Quoted || tok.Text != "," {
				return nil, false
			}
			continue
		}
		if tok.Text == "(" || tok.Text == ")" || tok.Text == "," || tok.Text == "*" {
			return nil, false
		}
		name := tok.Text
		if tok.Quoted {
			if !strings.HasPrefix(name, `"`) {
				return nil, false
			}
			name = strings.TrimSuffix(strings.TrimPrefix(name, `"`), `"`)
			name = strings.ReplaceAll(name, `""`, `"`)
		} else if !isSQLIdent(name) {
			return nil, false
		}
		if name == "" {
			return nil, false
		}
		out = append(out, name)
	}
	return out, true
}

// parseSQLSelectState converts the SELECT clause into field multi-select state:
// all=true means `*`; otherwise fields is the explicit column set and order lists
// the columns as written, without repeats (the picker keeps that order).
func parseSQLSelectState(body string) (all bool, fields map[string]bool, order []string, ok bool) {
	names, ok := parseSQLSelectColumns(body)
	if !ok {
		return false, nil, nil, false
	}
	if strings.TrimSpace(body) == "*" {
		return true, nil, nil, true
	}
	fields = make(map[string]bool, len(names))
	order = make([]string, 0, len(names))
	for _, name := range names {
		if fields[name] {
			continue
		}
		fields[name] = true
		order = append(order, name)
	}
	return false, fields, order, true
}

// sqlClauseTable takes the table name from the FROM clause and reports whether the clause has only one table.
func sqlClauseTable(body string) (string, bool) {
	tokens := sqlScanTokens(body)
	if len(tokens) == 0 {
		return "", false
	}
	first := tokens[0]
	name := first.Text
	if first.Quoted {
		name = strings.TrimSuffix(strings.TrimPrefix(name, `"`), `"`)
		name = strings.ReplaceAll(name, `""`, `"`)
	} else if !isSQLIdent(name) {
		return "", false
	}
	if name == "" {
		return "", false
	}
	return name, len(tokens) == 1
}

// sqlClauseNumber parses the numeric value of LIMIT/OFFSET, returning -1 when it cannot be parsed.
func sqlClauseNumber(body string) int {
	tokens := sqlScanTokens(body)
	if len(tokens) == 0 || tokens[0].Quoted {
		return -1
	}
	n, err := strconv.Atoi(tokens[0].Text)
	if err != nil {
		return -1
	}
	return n
}

// sqlLimitComma parses SQLite's LIMIT offset, count form (equivalent to
// LIMIT count OFFSET offset); on failure ok=false.
func sqlLimitComma(body string) (offset, count int, ok bool) {
	tokens := sqlScanTokens(body)
	if len(tokens) != 3 || tokens[1].Text != "," || tokens[0].Quoted || tokens[2].Quoted {
		return 0, 0, false
	}
	off, errOff := strconv.Atoi(tokens[0].Text)
	cnt, errCnt := strconv.Atoi(tokens[2].Text)
	if errOff != nil || errCnt != nil || off < 0 || cnt <= 0 {
		return 0, 0, false
	}
	return off, cnt, true
}

// sqlTrailingWord returns the last word at the end of the text (breaking at whitespace, punctuation, or quotes).
func sqlTrailingWord(s string) string {
	start := len(s)
	for i := len(s) - 1; i >= 0; i-- {
		if sqlTokenBreak(s[i]) || s[i] == ';' {
			start = i + 1
			break
		}
		start = i
	}
	// If it stops in the middle of a multi-byte character, back up to the start of the next character.
	for start < len(s) && s[start]&0xC0 == 0x80 {
		start++
	}
	return s[start:]
}

// sqlStatementReplaceStart returns the starting offset (runes) to be replaced during completion:
// if the word before the caret actually exists, start from it; otherwise replace only at the caret.
func sqlStatementReplaceStart(stmt string, caret int, word string) int {
	runes := []rune(stmt)
	if caret < 0 {
		caret = 0
	}
	if caret > len(runes) {
		caret = len(runes)
	}
	if word == "" {
		return caret
	}
	start := caret - len([]rune(word))
	if start < 0 || !strings.HasSuffix(string(runes[:caret]), word) {
		return caret
	}
	return start
}

// sqlStatementMaxSuggestions is the candidate limit for the SQL statement box.
// The statement box always suggests "table fields + SQL keywords"; when there are many fields, scroll to view them.
const sqlStatementMaxSuggestions = 50

// sqlStatementSuggestion provides completion candidates for the SQL statement box.
// Candidates are always the current table's fields plus SQL keywords, no longer changing dynamically by the clause at the caret;
// they are still prefix/contains-filtered by the unfinished word before the caret, and that word is replaced upon acceptance.
func sqlStatementSuggestion(stmt string, caret int, cols []TableColumn) sqlSuggestion {
	runes := []rune(stmt)
	if caret < 0 {
		caret = 0
	}
	if caret > len(runes) {
		caret = len(runes)
	}
	word := sqlTrailingWord(string(runes[:caret]))
	options := append(sqlColumnNames(cols), sqlStatementKeywords...)
	return sqlSuggestion{
		Stage:   sqlStageFieldsKeywords,
		Partial: word,
		Cands:   sqlFilterCandidatesN(options, word, sqlStatementMaxSuggestions),
		Replace: sqlStatementReplaceStart(stmt, caret, word),
	}
}

// sqlInsertAtCursor replaces the content of [start, caret) with choice, returning the new text and new caret.
func sqlInsertAtCursor(text string, start, caret int, choice string) (string, int) {
	runes := []rune(text)
	if caret < 0 {
		caret = 0
	}
	if caret > len(runes) {
		caret = len(runes)
	}
	if start < 0 {
		start = 0
	}
	if start > caret {
		start = caret
	}
	insert := sqlCompletionFragment(runes, start, choice)
	out := string(runes[:start]) + insert + string(runes[caret:])
	return out, start + len([]rune(insert))
}

// sqlCompletionFragment returns the fragment to write when inserting a completion item: a space is appended
// after the item as needed, and a space is also added before it if it directly follows a non-whitespace character.
func sqlCompletionFragment(runes []rune, start int, choice string) string {
	insert := choice
	if !strings.HasSuffix(choice, "(") && !strings.HasSuffix(choice, "*") {
		insert += " "
	}
	prev := rune(0)
	if start > 0 && start <= len(runes) {
		prev = runes[start-1]
	}
	if prev != 0 && !sqlSpaceRune(prev) && prev != '(' {
		insert = " " + insert
	}
	return insert
}

// sqlSpaceRune reports whether the character is whitespace (consistent with sqlTokenize's whitespace definition).
func sqlSpaceRune(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r'
}

// formatSQLStatement formats a statement for the popup editor: each top-level clause keyword
// (SELECT / FROM / WHERE / GROUP BY / ORDER BY / LIMIT / OFFSET ...) starts on its own line,
// and the clause body is collapsed onto that line.
func formatSQLStatement(stmt string) string {
	text := strings.TrimSpace(stmt)
	if text == "" {
		return ""
	}
	spans := sqlScanClauses(text)
	if len(spans) == 0 {
		return collapseSQLStatement(text)
	}
	lines := make([]string, 0, len(spans))
	for _, span := range spans {
		body := collapseSQLStatement(text[span.BodyStart:span.End])
		if body == "" {
			lines = append(lines, span.Keyword)
		} else {
			lines = append(lines, span.Keyword+" "+body)
		}
	}
	return strings.Join(lines, "\n")
}

// collapseSQLStatement rebuilds a statement as one canonical line from its tokens: string literals and
// quoted identifiers keep their exact text, runs of whitespace collapse, and comments/semicolons are dropped.
func collapseSQLStatement(stmt string) string {
	tokens := sqlScanTokens(stmt)
	if len(tokens) == 0 {
		return ""
	}
	var sb strings.Builder
	for i, tok := range tokens {
		if i > 0 && sqlTokenNeedsSpace(tokens[i-1].Text, tok.Text) {
			sb.WriteByte(' ')
		}
		sb.WriteString(tok.Text)
	}
	return sb.String()
}

// sqlTokenNeedsSpace reports whether a space belongs between two rebuilt tokens.
func sqlTokenNeedsSpace(prev, cur string) bool {
	if cur == ")" || cur == "," || prev == "(" {
		return false
	}
	if cur == "(" {
		return sqlParenSpaceBefore(prev)
	}
	return true
}

// sqlParenSpaceBefore keeps a space before '(' after SQL keywords, while function calls stay tight.
func sqlParenSpaceBefore(prev string) bool {
	switch strings.ToUpper(prev) {
	case "SELECT", "FROM", "WHERE", "AND", "OR", "NOT", "IN", "EXISTS",
		"LIKE", "BETWEEN", "ON", "HAVING", "WHEN", "THEN", "ELSE", "VALUES":
		return true
	}
	return false
}

// isSQLIdent reports whether the token is an unquoted identifier (letters, digits, underscores, dots).
func isSQLIdent(tok string) bool {
	if tok == "" {
		return false
	}
	for i := 0; i < len(tok); i++ {
		ch := tok[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9':
		case ch == '_', ch == '.', ch == '$':
		default:
			return false
		}
	}
	return true
}
