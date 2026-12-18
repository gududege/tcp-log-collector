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

// Saved query kinds: Basic queries come from the Basic query builder, Advanced
// queries from the Advanced editor. Names are unique per kind.
const (
	SavedQueryKindBasic    = "basic"
	SavedQueryKindAdvanced = "advanced"
)

// SavedQuery is a single saved query.
type SavedQuery struct {
	Name string `json:"name"`
	SQL  string `json:"sql"`
	Kind string `json:"kind"`
}

// NormalizeSavedQueryKind maps a saved query kind to its canonical value. Empty
// kinds (legacy configs, historically only Basic mode could save) and unknown
// values fall back to basic; ok reports whether the input was valid or empty.
func NormalizeSavedQueryKind(kind string) (normalized string, ok bool) {
	switch k := strings.ToLower(strings.TrimSpace(kind)); k {
	case "", SavedQueryKindBasic:
		return SavedQueryKindBasic, true
	case SavedQueryKindAdvanced:
		return SavedQueryKindAdvanced, true
	default:
		return SavedQueryKindBasic, false
	}
}

// ValidateSavedQuery trims surrounding whitespace and validates a saved query.
func ValidateSavedQuery(kind, name, stmt string) (SavedQuery, error) {
	normalizedKind, _ := NormalizeSavedQueryKind(kind)
	q := SavedQuery{Name: strings.TrimSpace(name), SQL: strings.TrimSpace(stmt), Kind: normalizedKind}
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

// FindSavedQuery looks up a saved query by kind and name (case-insensitive).
func (a *App) FindSavedQuery(kind, name string) (SavedQuery, bool) {
	normalizedKind, _ := NormalizeSavedQueryKind(kind)
	name = strings.TrimSpace(name)
	for _, q := range a.SavedQueries {
		if q.Kind == normalizedKind && strings.EqualFold(q.Name, name) {
			return q, true
		}
	}
	return SavedQuery{}, false
}

// AddSavedQuery validates and appends a query; a duplicate name of the same kind
// returns ErrQueryExists (the existing query is not overwritten). Names may be
// reused by the other kind. After appending, the list is sorted by kind and
// name (case-insensitive) to match the dropdown order on the query page.
func (a *App) AddSavedQuery(kind, name, stmt string) error {
	q, err := ValidateSavedQuery(kind, name, stmt)
	if err != nil {
		return err
	}
	if _, ok := a.FindSavedQuery(q.Kind, q.Name); ok {
		return ErrQueryExists
	}
	a.SavedQueries = append(a.SavedQueries, q)
	sortSavedQueries(a.SavedQueries)
	return nil
}

// RemoveSavedQuery deletes the saved query with the given kind and name
// (case-insensitive); returns ErrQueryNotFound when no such query exists.
func (a *App) RemoveSavedQuery(kind, name string) error {
	normalizedKind, _ := NormalizeSavedQueryKind(kind)
	name = strings.TrimSpace(name)
	for i, q := range a.SavedQueries {
		if q.Kind == normalizedKind && strings.EqualFold(q.Name, name) {
			a.SavedQueries = append(a.SavedQueries[:i], a.SavedQueries[i+1:]...)
			return nil
		}
	}
	return ErrQueryNotFound
}

// SavedQueryList returns a copy of the queries sorted by kind and name (for the
// UI to read without sharing the underlying slice).
func (a *App) SavedQueryList() []SavedQuery {
	out := make([]SavedQuery, len(a.SavedQueries))
	copy(out, a.SavedQueries)
	return out
}

// sortSavedQueries orders Basic before Advanced, then by name case-insensitively.
func sortSavedQueries(list []SavedQuery) {
	rank := func(kind string) int {
		normalized, _ := NormalizeSavedQueryKind(kind)
		if normalized == SavedQueryKindAdvanced {
			return 1
		}
		return 0
	}
	sort.SliceStable(list, func(i, j int) bool {
		ri, rj := rank(list[i].Kind), rank(list[j].Kind)
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
}

// NormalizeSavedQueries normalizes the query list: fills legacy/empty kinds as
// basic, repairs invalid kinds with a warning, trims surrounding whitespace,
// drops invalid entries, de-duplicates by (kind, case-insensitive name) keeping
// the first occurrence, and sorts by kind then name. It returns the normalized
// list, warnings and whether anything changed.
func NormalizeSavedQueries(list []SavedQuery) ([]SavedQuery, []string, bool) {
	var warnings []string
	out := make([]SavedQuery, 0, len(list))
	seen := make(map[string]bool, len(list))
	changed := false

	for _, item := range list {
		kind, validKind := NormalizeSavedQueryKind(item.Kind)
		if !validKind && strings.TrimSpace(item.Kind) != "" {
			warnings = append(warnings, fmt.Sprintf("saved query %q has invalid kind %q, fell back to %s", item.Name, item.Kind, SavedQueryKindBasic))
			changed = true
		}
		q, err := ValidateSavedQuery(kind, item.Name, item.SQL)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("saved query %q is invalid (%v), ignored", item.Name, err))
			changed = true
			continue
		}
		key := q.Kind + "\x00" + strings.ToLower(q.Name)
		if seen[key] {
			warnings = append(warnings, fmt.Sprintf("saved query %q has a duplicate name in %s, later entry ignored", q.Name, q.Kind))
			changed = true
			continue
		}
		seen[key] = true
		if q != item {
			changed = true
		}
		out = append(out, q)
	}

	sortSavedQueries(out)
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
