// Package schedule is the office's scheduled jobs: a cron line that hires a worker with a task.
package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Spec is a parsed five-field cron line: minute, hour, day of month, month and day of week.
type Spec struct {
	minute, hour, dom, month, dow uint64
	// domAll and dowAll are true for a * there: with both restricted, a day matches either.
	domAll, dowAll bool
}

var shortcuts = map[string]string{
	"@hourly":   "0 * * * *",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@weekly":   "0 0 * * 0",
	"@monthly":  "0 0 1 * *",
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
}

// Parse reads a cron line: five fields of *, numbers, lists (1,3), ranges (1-5) and steps (*/15,
// 0-30/10), or one of @hourly, @daily, @weekly, @monthly, @yearly. Sunday is 0 or 7.
func Parse(line string) (Spec, error) {
	line = strings.TrimSpace(line)
	if s, ok := shortcuts[strings.ToLower(line)]; ok {
		line = s
	}
	f := strings.Fields(line)
	if len(f) != 5 {
		return Spec{}, fmt.Errorf("a schedule is five fields (minute hour day month weekday) or @hourly, @daily, @weekly, @monthly, @yearly")
	}
	var s Spec
	var err error
	if s.minute, err = field(f[0], 0, 59, "minute"); err != nil {
		return Spec{}, err
	}
	if s.hour, err = field(f[1], 0, 23, "hour"); err != nil {
		return Spec{}, err
	}
	if s.dom, err = field(f[2], 1, 31, "day of the month"); err != nil {
		return Spec{}, err
	}
	if s.month, err = field(f[3], 1, 12, "month"); err != nil {
		return Spec{}, err
	}
	if s.dow, err = field(f[4], 0, 7, "weekday"); err != nil {
		return Spec{}, err
	}
	if s.dow&(1<<7) != 0 {
		s.dow = s.dow&^(1<<7) | 1
	}
	s.domAll = f[2] == "*"
	s.dowAll = f[4] == "*"
	return s, nil
}

// field is one field's values as bits.
func field(text string, lo, hi int, name string) (uint64, error) {
	var bits uint64
	for _, part := range strings.Split(text, ",") {
		step := 1
		if i := strings.Index(part, "/"); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n < 1 {
				return 0, fmt.Errorf("the %s's step %q isn't a number from 1 up", name, part[i+1:])
			}
			step = n
			part = part[:i]
		}
		from, to := lo, hi
		switch {
		case part == "*":
		case strings.Contains(part, "-"):
			a, b, _ := strings.Cut(part, "-")
			x, err1 := strconv.Atoi(a)
			y, err2 := strconv.Atoi(b)
			if err1 != nil || err2 != nil || x > y {
				return 0, fmt.Errorf("the %s's range %q isn't from-to", name, part)
			}
			from, to = x, y
		default:
			n, err := strconv.Atoi(part)
			if err != nil {
				return 0, fmt.Errorf("the %s %q isn't a number", name, part)
			}
			from, to = n, n
			if step > 1 {
				to = hi
			}
		}
		if from < lo || to > hi {
			return 0, fmt.Errorf("the %s is from %d to %d", name, lo, hi)
		}
		for v := from; v <= to; v += step {
			bits |= 1 << uint(v)
		}
	}
	return bits, nil
}

func (s Spec) day(t time.Time) bool {
	d := s.dom&(1<<uint(t.Day())) != 0
	w := s.dow&(1<<uint(t.Weekday())) != 0
	if s.domAll || s.dowAll {
		return d && w
	}
	return d || w
}

// Next is the first minute after t that the line matches, in t's time zone; zero when none comes
// within five years (like the 31st of February).
func (s Spec) Next(t time.Time) time.Time {
	t = t.Truncate(time.Minute).Add(time.Minute)
	end := t.AddDate(5, 0, 0)
	for t.Before(end) {
		if s.month&(1<<uint(t.Month())) == 0 {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !s.day(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if s.hour&(1<<uint(t.Hour())) == 0 {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if s.minute&(1<<uint(t.Minute())) == 0 {
			t = t.Add(time.Minute)
			continue
		}
		return t
	}
	return time.Time{}
}
