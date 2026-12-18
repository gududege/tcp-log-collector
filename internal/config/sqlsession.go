package config

import (
	"fmt"
	"strings"
)

// SQL Explorer query mode values stored in sql_session.mode.
const (
	SQLSessionModeBasic    = "basic"
	SQLSessionModeAdvanced = "advanced"
	// MaxSQLSessionLimit mirrors the UI's rows-per-page upper bound.
	MaxSQLSessionLimit = 5000
)

// SQLSession stores the SQL Explorer workspace between runs. It contains only
// the Basic query conditions and the Advanced editor draft, never result rows,
// tabs, paging or table view state.
type SQLSession struct {
	// Mode is "basic" or "advanced"; empty means no session has been saved yet.
	Mode    string            `json:"mode,omitempty"`
	Basic   SQLSessionBasic   `json:"basic"`
	Advance SQLSessionAdvance `json:"advance"`
}

// SQLSessionBasic holds the Basic query bar conditions. File is empty when the
// user selected "follow current file"; it never stores a localized label.
type SQLSessionBasic struct {
	File       string   `json:"file,omitempty"`
	Table      string   `json:"table,omitempty"`
	SelectAll  bool     `json:"select_all,omitempty"`
	Fields     []string `json:"fields,omitempty"`
	FieldOrder []string `json:"field_order,omitempty"`
	Where      string   `json:"where,omitempty"`
	OrderBy    string   `json:"order_by,omitempty"`
	Limit      int      `json:"limit,omitempty"`
}

// SQLSessionAdvance holds the Advanced multi-statement editor draft.
type SQLSessionAdvance struct {
	Draft string `json:"draft,omitempty"`
}

// Clone returns a deep copy with independent field slices.
func (s SQLSession) Clone() SQLSession {
	c := s
	c.Basic.Fields = append([]string(nil), s.Basic.Fields...)
	c.Basic.FieldOrder = append([]string(nil), s.Basic.FieldOrder...)
	return c
}

// HasData reports whether any workspace value is set. It is used to infer a
// missing mode for hand-edited configs without treating a fresh default as a
// saved session.
func (s SQLSession) HasData() bool {
	b := s.Basic
	return b.File != "" || b.Table != "" || b.SelectAll || len(b.Fields) > 0 ||
		len(b.FieldOrder) > 0 || b.Where != "" || b.OrderBy != "" || b.Limit != 0 ||
		s.Advance.Draft != ""
}

// Normalize validates and repairs the SQL session in place. The Advanced draft
// keeps its SQL text; surrounding whitespace is trimmed on identifiers, Basic
// condition text and list entries.
func (s *SQLSession) Normalize() []string {
	var warnings []string
	mode := strings.ToLower(strings.TrimSpace(s.Mode))
	switch mode {
	case "":
		if s.HasData() {
			s.Mode = SQLSessionModeBasic
		} else {
			s.Mode = ""
		}
	case SQLSessionModeBasic, SQLSessionModeAdvanced:
		s.Mode = mode
	default:
		warnings = append(warnings, fmt.Sprintf("sql_session.mode=%q is invalid, fell back to %q", s.Mode, SQLSessionModeBasic))
		s.Mode = SQLSessionModeBasic
	}

	s.Basic.File = strings.TrimSpace(s.Basic.File)
	s.Basic.Table = strings.TrimSpace(s.Basic.Table)
	s.Basic.Where = strings.TrimSpace(s.Basic.Where)
	s.Basic.OrderBy = strings.TrimSpace(s.Basic.OrderBy)
	s.Basic.Fields = normalizeNameList(s.Basic.Fields)
	s.Basic.FieldOrder = normalizeNameList(s.Basic.FieldOrder)
	if s.Basic.SelectAll {
		s.Basic.Fields = nil
	}
	if s.Basic.Limit < 0 || s.Basic.Limit > MaxSQLSessionLimit {
		warnings = append(warnings, fmt.Sprintf("sql_session.basic.limit=%d is invalid, fell back to the default", s.Basic.Limit))
		s.Basic.Limit = 0
	}
	return warnings
}

// normalizeNameList trims entries, drops empty ones and removes duplicates while
// preserving order.
func normalizeNameList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, name := range in {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
