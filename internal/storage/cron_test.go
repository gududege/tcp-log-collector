package storage

import (
	"testing"
	"time"
)

func mustParseCron(t *testing.T, expr string) *CronSchedule {
	t.Helper()
	s, err := ParseCron(expr)
	if err != nil {
		t.Fatalf("ParseCron(%q): %v", expr, err)
	}
	return s
}

func TestCronMonthlyFirstDay(t *testing.T) {
	s := mustParseCron(t, "0 0 1 * *")
	loc := time.Local
	after := time.Date(2026, 11, 5, 21, 49, 0, 0, loc)
	next := s.Next(after)
	want := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	if !next.Equal(want) {
		t.Errorf("Next = %v, want %v", next, want)
	}
}

func TestCronEvery15Minutes(t *testing.T) {
	s := mustParseCron(t, "*/15 * * * *")
	after := time.Date(2026, 11, 5, 10, 7, 30, 0, time.Local)
	next := s.Next(after)
	want := time.Date(2026, 11, 5, 10, 15, 0, 0, time.Local)
	if !next.Equal(want) {
		t.Errorf("Next = %v, want %v", next, want)
	}
}

func TestCronCrossYearAndLeapDay(t *testing.T) {
	s := mustParseCron(t, "30 2 29 2 *") // leap day, Feb 29 at 02:30
	after := time.Date(2027, 3, 1, 0, 0, 0, 0, time.Local)
	next := s.Next(after)
	want := time.Date(2028, 2, 29, 2, 30, 0, 0, time.Local)
	if !next.Equal(want) {
		t.Errorf("Next = %v, want %v", next, want)
	}
}

func TestCronRangeAndList(t *testing.T) {
	s := mustParseCron(t, "0 9-17 * * mon-fri")
	// 2026-11-07 is a Saturday, so it should jump to Monday 09:00.
	after := time.Date(2026, 11, 7, 12, 0, 0, 0, time.Local)
	next := s.Next(after)
	want := time.Date(2026, 11, 9, 9, 0, 0, 0, time.Local)
	if !next.Equal(want) {
		t.Errorf("Next = %v, want %v", next, want)
	}
}

func TestCronDOMAndDOWOrSemantics(t *testing.T) {
	// Day-of-month and weekday are ORed when both are restricted: the 1st or Monday.
	s := mustParseCron(t, "0 0 1 * mon")
	after := time.Date(2026, 11, 5, 0, 0, 0, 0, time.Local) // Thursday
	next := s.Next(after)
	want := time.Date(2026, 11, 9, 0, 0, 0, 0, time.Local) // Monday 2026-11-09
	if !next.Equal(want) {
		t.Errorf("Next = %v, want %v", next, want)
	}
}

func TestCronInvalid(t *testing.T) {
	bad := []string{
		"",
		"* * * *",
		"0 0 1 * * *",
		"60 * * * *",
		"* 24 * * *",
		"* * 0 * *",
		"* * * 13 *",
		"* * * * 8",
		"*/0 * * * *",
		"0 0 ? * *",
		"a b c d e",
		"5-1 * * * *",
	}
	for _, expr := range bad {
		if _, err := ParseCron(expr); err == nil {
			t.Errorf("ParseCron(%q) should return an error", expr)
		}
	}
}

func TestCronSundayAlias(t *testing.T) {
	s := mustParseCron(t, "0 0 * * 7")
	after := time.Date(2026, 11, 5, 0, 0, 0, 0, time.Local) // Thursday
	next := s.Next(after)
	if next.Weekday() != time.Sunday {
		t.Errorf("Next = %v (%v), want Sunday", next, next.Weekday())
	}
}
