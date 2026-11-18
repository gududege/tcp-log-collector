package storage

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CronSchedule is a parsed standard 5-field cron expression (minute hour day month weekday).
// It supports only *, fixed values, a-b ranges, /n steps and comma lists; unsupported syntax returns an error.
type CronSchedule struct {
	expr    string
	minute  [60]bool
	hour    [24]bool
	dom     [32]bool // 1..31
	month   [13]bool // 1..12
	dow     [7]bool  // 0..6, Sunday is 0
	domStar bool
	dowStar bool
}

var monthNames = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

var dowNames = map[string]int{
	"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6,
}

// ParseCron parses a 5-field cron expression (local timezone semantics; Next takes the timezone from its argument).
func ParseCron(expr string) (*CronSchedule, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron: expected 5 fields (minute hour day month weekday), got %d", len(fields))
	}
	s := &CronSchedule{expr: strings.Join(fields, " ")}
	var err error

	minute, err := parseCronField(fields[0], 0, 59, nil)
	if err != nil {
		return nil, fmt.Errorf("cron: minute field: %w", err)
	}
	copy(s.minute[:], minute)

	hour, err := parseCronField(fields[1], 0, 23, nil)
	if err != nil {
		return nil, fmt.Errorf("cron: hour field: %w", err)
	}
	copy(s.hour[:], hour)

	dom, err := parseCronField(fields[2], 1, 31, nil)
	if err != nil {
		return nil, fmt.Errorf("cron: day-of-month field: %w", err)
	}
	copy(s.dom[1:], dom)
	s.domStar = fields[2] == "*"

	month, err := parseCronField(fields[3], 1, 12, monthNames)
	if err != nil {
		return nil, fmt.Errorf("cron: month field: %w", err)
	}
	copy(s.month[1:], month)

	dow, err := parseCronField(fields[4], 0, 7, dowNames)
	if err != nil {
		return nil, fmt.Errorf("cron: weekday field: %w", err)
	}
	// 7 also means Sunday.
	if dow[7] {
		dow[0] = true
	}
	copy(s.dow[:], dow[:7])
	s.dowStar = fields[4] == "*"

	return s, nil
}

// String returns the normalized expression.
func (s *CronSchedule) String() string {
	if s == nil {
		return ""
	}
	return s.expr
}

// parseCronField parses a single field and returns a relative bitmap of 0..(max-min).
func parseCronField(spec string, min, max int, names map[string]int) ([]bool, error) {
	out := make([]bool, max-min+1)
	if spec == "" {
		return nil, fmt.Errorf("empty field")
	}
	for _, part := range strings.Split(spec, ",") {
		if part == "" {
			return nil, fmt.Errorf("empty list item")
		}
		if err := parseCronPart(part, min, max, names, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func parseCronPart(part string, min, max int, names map[string]int, out []bool) error {
	step := 1
	if i := strings.Index(part, "/"); i >= 0 {
		stepStr := part[i+1:]
		v, err := strconv.Atoi(stepStr)
		if err != nil || v <= 0 {
			return fmt.Errorf("invalid step %q", part)
		}
		step = v
		part = part[:i]
	}
	lo, hi := min, max
	switch {
	case part == "*":
		// full range
	case strings.Contains(part, "-"):
		pieces := strings.SplitN(part, "-", 2)
		var err error
		lo, err = parseCronValue(pieces[0], names)
		if err != nil {
			return err
		}
		hi, err = parseCronValue(pieces[1], names)
		if err != nil {
			return err
		}
		if lo > hi {
			return fmt.Errorf("range start is greater than end %q", part)
		}
	default:
		v, err := parseCronValue(part, names)
		if err != nil {
			return err
		}
		lo, hi = v, v
	}
	if lo < min || hi > max {
		return fmt.Errorf("value out of range %d-%d: %q", min, max, part)
	}
	for v := lo; v <= hi; v += step {
		out[v-min] = true
	}
	return nil
}

func parseCronValue(s string, names map[string]int) (int, error) {
	if names != nil {
		if v, ok := names[strings.ToLower(s)]; ok {
			return v, nil
		}
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("invalid value %q", s)
	}
	return v, nil
}

// Next returns the next trigger time after the given time (strictly greater, minute precision).
// It returns the zero value if none is found (more than 5 years out).
func (s *CronSchedule) Next(after time.Time) time.Time {
	if s == nil {
		return time.Time{}
	}
	loc := after.Location()
	t := after.Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(5, 0, 0)

	for t.Before(limit) {
		if !s.month[int(t.Month())] {
			t = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc).AddDate(0, 1, 0)
			continue
		}
		if !s.dayMatches(t) {
			t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1)
			continue
		}
		if !s.hour[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, loc).Add(time.Hour)
			continue
		}
		if !s.minute[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		return t
	}
	return time.Time{}
}

// dayMatches implements standard cron semantics: when both day-of-month and weekday are restricted, their union is used.
func (s *CronSchedule) dayMatches(t time.Time) bool {
	domOK := s.dom[t.Day()]
	dowOK := s.dow[int(t.Weekday())]
	switch {
	case s.domStar && s.dowStar:
		return true
	case s.domStar:
		return dowOK
	case s.dowStar:
		return domOK
	default:
		return domOK || dowOK
	}
}
