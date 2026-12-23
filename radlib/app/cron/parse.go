package cron

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// DefaultMaxLength is the longest spec Parse accepts when
// ParseOptions.MaxLength is zero, in bytes.
const DefaultMaxLength = 1024

// Errors returned by Parse.
var (
	// ErrTooLarge means the spec is longer than ParseOptions.MaxLength.
	ErrTooLarge = errors.New("cron: spec too long")
)

// ParseError reports a spec that is not valid.
type ParseError struct {
	Spec  string // the spec as given
	Field string // the field at fault ("minute", "day of week", ...), or "" for the whole spec
	Msg   string // what is wrong
}

func (e *ParseError) Error() string {
	if e.Field == "" {
		return fmt.Sprintf("cron: %q: %s", e.Spec, e.Msg)
	}
	return fmt.Sprintf("cron: %q: %s field: %s", e.Spec, e.Field, e.Msg)
}

// ParseOptions control Parse. The zero value, or nil, means all defaults.
type ParseOptions struct {
	// Location is the time zone the spec's wall-clock fields are read
	// in. Nil means time.Local. "@every" schedules do not use it.
	Location *time.Location

	// MaxLength is the longest spec accepted, in bytes. Zero or negative
	// means DefaultMaxLength.
	MaxLength int
}

type field struct {
	name     string
	min, max int
	names    []string // names[i] is the name of value min+i, if any
}

var (
	fSecond = field{name: "second", min: 0, max: 59}
	fMinute = field{name: "minute", min: 0, max: 59}
	fHour   = field{name: "hour", min: 0, max: 23}
	fDom    = field{name: "day of month", min: 1, max: 31}
	fMonth  = field{name: "month", min: 1, max: 12, names: []string{
		"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}}
	// Day of week accepts 0-7 with both 0 and 7 meaning Sunday; a bare
	// "*" (with or without a step) covers 0-6.
	fDow = field{name: "day of week", min: 0, max: 7, names: []string{
		"sun", "mon", "tue", "wed", "thu", "fri", "sat"}}
)

var macros = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

// Parse reads a cron spec:
//
//   - five fields, "minute hour day-of-month month day-of-week", as in
//     crontab(5);
//   - six fields, the same with a leading "second" field;
//   - a macro: @yearly (or @annually), @monthly, @weekly, @daily (or
//     @midnight) or @hourly;
//   - "@every <duration>", with a duration in time.ParseDuration's
//     syntax that is a whole number of seconds, at least one second.
//
// A field is "*", or a comma-separated list of values ("5"), ranges
// ("1-5") and steps ("*/15", "1-30/2", "10/5", which means "10-max/5").
// Months accept JAN-DEC and days of the week SUN-SAT, in any case;
// days of the week are 0-7 with both 0 and 7 meaning Sunday. "?" is
// accepted as "*" in the day fields. Ranges do not wrap ("FRI-MON" is
// an error).
//
// Parse returns a *ParseError for a spec that is not valid, including
// one that can never match ("0 0 30 2 *"), and an error wrapping
// ErrTooLarge for one longer than ParseOptions.MaxLength.
func Parse(spec string, opt *ParseOptions) (*Schedule, error) {
	var o ParseOptions
	if opt != nil {
		o = *opt
	}
	if o.Location == nil {
		o.Location = time.Local
	}
	maxLen := o.MaxLength
	if maxLen <= 0 {
		maxLen = DefaultMaxLength
	}
	if len(spec) > maxLen {
		return nil, fmt.Errorf("%w: %d bytes, limit %d", ErrTooLarge, len(spec), maxLen)
	}
	perr := func(f, msg string) error { return &ParseError{Spec: spec, Field: f, Msg: msg} }

	fields := strings.Fields(spec)
	if len(fields) == 0 {
		return nil, perr("", "empty spec")
	}
	s := &Schedule{spec: strings.Join(fields, " "), loc: o.Location}

	if strings.HasPrefix(fields[0], "@") {
		name := strings.ToLower(fields[0])
		if name == "@every" {
			if len(fields) != 2 {
				return nil, perr("", "@every takes one duration")
			}
			d, err := time.ParseDuration(fields[1])
			if err != nil {
				return nil, perr("", "bad duration "+fmt.Sprintf("%q", fields[1]))
			}
			if d < time.Second || d%time.Second != 0 {
				return nil, perr("", "@every needs a whole number of seconds, at least 1s")
			}
			s.every = d
			return s, nil
		}
		m, ok := macros[name]
		if !ok || len(fields) != 1 {
			return nil, perr("", "unknown macro "+fmt.Sprintf("%q", fields[0]))
		}
		fields = strings.Fields(m)
	}

	switch len(fields) {
	case 5:
		fields = append([]string{"0"}, fields...)
	case 6:
	default:
		return nil, perr("", fmt.Sprintf("want 5 or 6 fields, got %d", len(fields)))
	}

	var err error
	var star [6]bool
	specs := []field{fSecond, fMinute, fHour, fDom, fMonth, fDow}
	masks := make([]uint64, 6)
	for i, f := range specs {
		masks[i], star[i], err = parseField(fields[i], f, i >= 3 && i != 4)
		if err != nil {
			return nil, perr(f.name, err.Error())
		}
	}
	s.second, s.minute, s.hour, s.dom, s.month = masks[0], masks[1], masks[2], masks[3], masks[4]
	s.dow = masks[5]
	if s.dow&(1<<7) != 0 {
		s.dow = s.dow&^(1<<7) | 1
	}
	s.domStar, s.dowStar = star[3], star[5]
	s.fixed = !star[0] && !star[1] && !star[2]

	// The Gregorian calendar repeats every 400 years, so a spec with no
	// match in that span never matches.
	if _, ok := s.nextCivil(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2400, 1, 1, 0, 0, 0, 0, time.UTC)); !ok {
		return nil, perr("", "never matches")
	}
	return s, nil
}

// MustParse is like Parse with nil Options (time.Local) but panics if
// the spec is not valid. It is meant for specs written in the program.
func MustParse(spec string) *Schedule {
	s, err := Parse(spec, nil)
	if err != nil {
		panic(err)
	}
	return s
}

// parseField parses one field into a bit mask. star reports whether the
// field starts with "*" (or "?" where allowed), which matters for the
// day-of-month/day-of-week rule and for daylight saving time.
func parseField(s string, f field, question bool) (mask uint64, star bool, err error) {
	if s == "" {
		return 0, false, errors.New("empty")
	}
	star = s[0] == '*' || (question && s[0] == '?')
	for _, item := range strings.Split(s, ",") {
		m, err := parseItem(item, f, question)
		if err != nil {
			return 0, false, err
		}
		mask |= m
	}
	return mask, star, nil
}

func parseItem(item string, f field, question bool) (uint64, error) {
	if item == "" {
		return 0, errors.New("empty list item")
	}
	rng, stepStr, hasStep := strings.Cut(item, "/")
	lo, hi := f.min, f.max
	step := 1
	if hasStep {
		n, err := parseNum(stepStr)
		if err != nil || n < 1 {
			return 0, fmt.Errorf("bad step %q", stepStr)
		}
		step = n
	}
	switch {
	case rng == "*" || (question && rng == "?"):
		if f.name == fDow.name {
			hi = 6
		}
		if rng == "?" && hasStep {
			return 0, errors.New("\"?\" takes no step")
		}
	default:
		a, b, isRange := strings.Cut(rng, "-")
		var err error
		if lo, err = parseValue(a, f); err != nil {
			return 0, err
		}
		switch {
		case isRange:
			if hi, err = parseValue(b, f); err != nil {
				return 0, err
			}
			if hi < lo {
				return 0, fmt.Errorf("range %q runs backwards", rng)
			}
		case hasStep:
			// "N/S" means "N-max/S".
		default:
			hi = lo
		}
	}
	var m uint64
	for v := lo; v <= hi; v += step {
		m |= 1 << v
	}
	return m, nil
}

func parseValue(s string, f field) (int, error) {
	if s == "" {
		return 0, errors.New("missing value")
	}
	if c := s[0]; c >= '0' && c <= '9' {
		n, err := parseNum(s)
		if err != nil || n < f.min || n > f.max {
			return 0, fmt.Errorf("value %q out of range %d-%d", s, f.min, f.max)
		}
		return n, nil
	}
	ls := strings.ToLower(s)
	for i, name := range f.names {
		if ls == name {
			return f.min + i, nil
		}
	}
	return 0, fmt.Errorf("bad value %q", s)
}

// parseNum parses a short unsigned decimal number.
func parseNum(s string) (int, error) {
	if s == "" || len(s) > 4 {
		return 0, errors.New("bad number")
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, errors.New("bad number")
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}
