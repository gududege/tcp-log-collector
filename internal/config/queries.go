package config

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// Validation errors for saved queries. The UI layer uses errors.Is to choose
// the message text.
var (
	// ErrQueryExists indicates that a query with the same name already exists
	// (names are case-insensitive).
	ErrQueryExists = errors.New("query name already exists")
	// ErrQueryNameEmpty indicates that the query name is empty.
	ErrQueryNameEmpty = errors.New("query name is empty")
	// ErrQueryNameTooLong indicates that the query name is too long.
	ErrQueryNameTooLong = errors.New("query name is too long")
	// ErrQuerySQLEmpty indicates that the SQL statement is empty.
	ErrQuerySQLEmpty = errors.New("query SQL is empty")
	// ErrQueryNotFound indicates that no saved query has the requested name.
	ErrQueryNotFound = errors.New("saved query not found")
)

// MaxQueryNameLen is the maximum number of characters in a query name (counted
// in runes).
const MaxQueryNameLen = 100

// SavedQuery is a single saved query.
type SavedQuery struct {
	Name string `json:"name"`
	SQL  string `json:"sql"`
}

// ValidateSavedQuery trims surrounding whitespace and validates a saved query.
func ValidateSavedQuery(name, stmt string) (SavedQuery, error) {
	q := SavedQuery{Name: strings.TrimSpace(name), SQL: strings.TrimSpace(stmt)}
	switch {
	case q.Name == "":
		return q, ErrQueryNameEmpty
	case utf8.RuneCountInString(q.Name) > MaxQueryNameLen:
		return q, ErrQueryNameTooLong
	case q.SQL == "":
		return q, ErrQuerySQLEmpty
	}
	return q, nil
}

// FindSavedQuery looks up a saved query by name (case-insensitive).
func (a *App) FindSavedQuery(name string) (SavedQuery, bool) {
	name = strings.TrimSpace(name)
	for _, q := range a.SavedQueries {
		if strings.EqualFold(q.Name, name) {
			return q, true
		}
	}
	return SavedQuery{}, false
}

// AddSavedQuery validates and appends a query; a duplicate name returns
// ErrQueryExists (the existing query is not overwritten). After appending, the
// list is sorted by name (case-insensitive) to match the dropdown order on the
// query page.
func (a *App) AddSavedQuery(name, stmt string) error {
	q, err := ValidateSavedQuery(name, stmt)
	if err != nil {
		return err
	}
	if _, ok := a.FindSavedQuery(q.Name); ok {
		return ErrQueryExists
	}
	a.SavedQueries = append(a.SavedQueries, q)
	sort.SliceStable(a.SavedQueries, func(i, j int) bool {
		return strings.ToLower(a.SavedQueries[i].Name) < strings.ToLower(a.SavedQueries[j].Name)
	})
	return nil
}

// RemoveSavedQuery deletes the saved query with the given name (case-insensitive);
// returns ErrQueryNotFound when no such query exists.
func (a *App) RemoveSavedQuery(name string) error {
	name = strings.TrimSpace(name)
	for i, q := range a.SavedQueries {
		if strings.EqualFold(q.Name, name) {
			a.SavedQueries = append(a.SavedQueries[:i], a.SavedQueries[i+1:]...)
			return nil
		}
	}
	return ErrQueryNotFound
}

// SavedQueryList returns a copy of the queries sorted by name (for the UI to
// read without sharing the underlying slice).
func (a *App) SavedQueryList() []SavedQuery {
	out := make([]SavedQuery, len(a.SavedQueries))
	copy(out, a.SavedQueries)
	return out
}

// NormalizeSavedQueries normalizes the query list: trims surrounding
// whitespace, drops invalid entries, de-duplicates by case-insensitive name
// keeping the first occurrence, and finally sorts by name. It returns the
// normalized list, warnings and whether anything changed.
func NormalizeSavedQueries(list []SavedQuery) ([]SavedQuery, []string, bool) {
	var warnings []string
	out := make([]SavedQuery, 0, len(list))
	seen := make(map[string]bool, len(list))
	changed := false

	for _, item := range list {
		q, err := ValidateSavedQuery(item.Name, item.SQL)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("saved query %q is invalid (%v), ignored", item.Name, err))
			changed = true
			continue
		}
		key := strings.ToLower(q.Name)
		if seen[key] {
			warnings = append(warnings, fmt.Sprintf("saved query %q has a duplicate name, later entry ignored", q.Name))
			changed = true
			continue
		}
		seen[key] = true
		if q != item {
			changed = true
		}
		out = append(out, q)
	}

	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	if len(out) != len(list) {
		changed = true
	} else {
		for i := range out {
			if out[i] != list[i] {
				changed = true
				break
			}
		}
	}
	if out == nil {
		out = []SavedQuery{}
	}
	return out, warnings, changed
}
