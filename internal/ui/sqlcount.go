package ui

import "strings"

// This file builds the COUNT statement behind a paged query. ORDER BY never changes how many
// rows a statement matches, but keeping it inside the counting subquery prevents SQLite from
// flattening that subquery, so the count degenerates into a scan of the whole table (hundreds of
// megabytes for a large log file) instead of an index-only one.

// countStatement returns the statement that counts the rows of a paged query and the stripped
// statement used as its cache key. The top-level ORDER BY is removed because it cannot affect the
// count; LIMIT/OFFSET are left in place so handwritten statements keep their row-count semantics,
// and the result is still wrapped in a subquery so DISTINCT/GROUP BY statements count the same
// rows they select.
func countStatement(stmt string) (count, key string) {
	key = stripTopLevelOrderBy(stmt)
	// Wrapped in newlines so a trailing -- line comment in the statement cannot swallow the
	// closing parenthesis.
	return countFallbackStatement(key), key
}

// countFallbackStatement wraps a statement in the plain counting subquery, for when the stripped
// form is not accepted by SQLite: slower, but always the same count as the statement itself.
func countFallbackStatement(stmt string) string {
	return "SELECT COUNT(*) FROM (\n" + stmt + "\n)"
}

// stripTopLevelOrderBy removes every top-level ORDER BY clause (from its keyword to the start of
// the next clause) and leaves ORDER BY inside parentheses or quotes untouched.
func stripTopLevelOrderBy(stmt string) string {
	spans := sqlScanClauses(stmt)
	var sb strings.Builder
	cut, removed := 0, false
	for _, span := range spans {
		if span.Keyword != "ORDER BY" || span.End <= cut {
			continue
		}
		sb.WriteString(stmt[cut:span.Start])
		cut = span.End
		removed = true
	}
	if !removed {
		return stmt
	}
	sb.WriteString(stmt[cut:])
	return strings.TrimSpace(sb.String())
}
