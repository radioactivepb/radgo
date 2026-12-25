package ics

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Time is a DATE or DATE-TIME value: a time.Time and how to read it.
// The zero Time holds no value.
//
// With encoding/json it is an object of its three fields. As for any
// time.Time, the JSON form keeps the offset from UTC but not the name of
// a TZID's zone; to keep that, store the Property that TimeProperty
// makes.
type Time struct {
	// Time is in UTC for a DATE-TIME with a Z suffix and in the zone the
	// resolver returned for a TZID. A DATE is midnight UTC and a
	// floating time is its wall clock reading in UTC, as read by this
	// package; in a value the caller builds, only the reading Time shows
	// in its own zone matters for those two.
	Time time.Time
	// Date is true for a DATE value (VALUE=DATE, an all-day date). Only
	// the year, month and day of Time are meaningful.
	Date bool
	// Floating is true for a DATE-TIME with neither Z nor TZID: a wall
	// clock time that means the same reading in any zone.
	Floating bool
}

// IsZero reports whether t holds no value: Time is the zero time.Time.
// An optional Time field tagged `json:",omitzero"` is left out then
// (Go 1.24).
func (t Time) IsZero() bool { return t.Time.IsZero() }

// ParseDate parses a DATE value such as 20261214 and returns midnight
// UTC of that day.
func ParseDate(s string) (time.Time, error) {
	if len(s) != 8 || !digits(s) {
		return time.Time{}, errors.New("ics: bad DATE " + quote(s))
	}
	t, err := time.Parse("20060102", s)
	if err != nil {
		return time.Time{}, errors.New("ics: bad DATE " + quote(s))
	}
	return t, nil
}

// ParseDateTime parses a DATE-TIME value such as 20261214T120000
// (floating) or 20261214T120000Z (UTC). A floating value is read in
// loc; a nil loc means UTC. The result is in loc for a floating value
// and in UTC for one with Z. A wall time that loc's clocks skip (a
// daylight saving gap) is read with the offset from before the gap, so
// it moves forward, and one that occurs twice is the first
// (RFC 5545 3.3.5).
func ParseDateTime(s string, loc *time.Location) (time.Time, error) {
	if loc == nil {
		loc = time.UTC
	}
	utc := strings.HasSuffix(s, "Z")
	body := strings.TrimSuffix(s, "Z")
	if len(body) != 15 || body[8] != 'T' || !digits(body[:8]) || !digits(body[9:]) {
		return time.Time{}, errors.New("ics: bad DATE-TIME " + quote(s))
	}
	if utc {
		loc = time.UTC
	}
	// RFC 5545 3.3.5 allows second 60 (a leap second); Go does not, so it
	// reads as second 59 and the result is one second later, the way
	// time.Date normalises it.
	leap := body[13:] == "60"
	if leap {
		body = body[:13] + "59"
	}
	t, err := time.Parse("20060102T150405", body)
	if err != nil {
		return time.Time{}, errors.New("ics: bad DATE-TIME " + quote(s))
	}
	if loc != time.UTC {
		t = time.Unix(wallToInstant(t.Unix(), loc), 0).In(loc)
	}
	if leap {
		t = t.Add(time.Second)
	}
	return t, nil
}

func digits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func quote(s string) string { return strconv.Quote(truncate(s)) }

// Time reads the property as a DATE or DATE-TIME value. It is a DATE if
// VALUE=DATE is set (or, with no VALUE, if the value has eight digits).
// A DATE-TIME with Z is UTC; one with a TZID parameter is read in the
// zone resolve returns for that name, as ParseDateTime reads it; any
// other is floating. A nil
// resolve uses time.LoadLocation, which needs the system's zone
// database; pass ZoneResolver(cal) to use the calendar's VTIMEZONE
// components too, or a function of your own (for Windows zone names).
// For a list value (EXDATE) use Times.
func (p *Property) Time(resolve func(tzid string) (*time.Location, error)) (Time, error) {
	if p == nil {
		return Time{}, ErrNoProperty
	}
	return parseTime(p, p.Value, resolve)
}

// Times is like Time for a comma-separated list of values, such as
// EXDATE or RDATE (without periods).
func (p *Property) Times(resolve func(tzid string) (*time.Location, error)) ([]Time, error) {
	if p == nil {
		return nil, ErrNoProperty
	}
	var out []Time
	for _, v := range strings.Split(p.Value, ",") {
		t, err := parseTime(p, strings.TrimSpace(v), resolve)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func parseTime(p *Property, v string, resolve func(string) (*time.Location, error)) (Time, error) {
	val := strings.ToUpper(p.Params.Get("VALUE"))
	if val == "DATE" || (val == "" && len(v) == 8) {
		t, err := ParseDate(v)
		return Time{Time: t, Date: true}, err
	}
	if val != "" && val != "DATE-TIME" {
		return Time{}, errors.New("ics: " + p.Name + " has VALUE=" + quote(val) + ", not a DATE or DATE-TIME")
	}
	if strings.HasSuffix(v, "Z") {
		t, err := ParseDateTime(v, nil)
		return Time{Time: t}, err
	}
	tzid := p.Params.Get("TZID")
	if tzid == "" {
		t, err := ParseDateTime(v, time.UTC)
		return Time{Time: t, Floating: true}, err
	}
	if resolve == nil {
		resolve = func(name string) (*time.Location, error) { return time.LoadLocation(strings.TrimPrefix(name, "/")) }
	}
	loc, err := resolve(tzid)
	if err != nil {
		return Time{}, fmt.Errorf("ics: TZID %s: %w", quote(tzid), err)
	}
	if loc == nil {
		return Time{}, errors.New("ics: TZID " + quote(tzid) + ": no location")
	}
	t, err := ParseDateTime(v, loc)
	return Time{Time: t}, err
}

// FormatDate formats t's year, month and day as a DATE value.
func FormatDate(t time.Time) string { return t.Format("20060102") }

// FormatDateTime formats t as a DATE-TIME value: converted to UTC with a
// Z suffix.
func FormatDateTime(t time.Time) string { return t.UTC().Format("20060102T150405Z") }

// TimeProperty returns a property called name holding t. A Date is
// written with VALUE=DATE; a Floating time as its wall clock reading;
// a time in UTC with a Z; any other with a TZID parameter set to the
// location's name and the wall clock reading in it. A time in time.Local
// (such as one from time.Now) or in a zone without a name is written in
// UTC with a Z, since "Local" and "" name no zone a reader can find; so
// is the second of a wall time that occurs twice, which a TZID cannot
// say. The TZID is only meaningful to readers that know the zone: add a matching
// VTIMEZONE to the calendar, or write UTC.
func TimeProperty(name string, t Time) *Property {
	p := &Property{Name: strings.ToUpper(name)}
	loc := t.Time.Location()
	switch {
	case t.Date:
		p.Params = Params{"VALUE": {"DATE"}}
		p.Value = FormatDate(t.Time)
	case t.Floating:
		p.Value = t.Time.Format("20060102T150405")
	case loc == time.UTC || loc == time.Local || loc.String() == "" || loc.String() == "Local" ||
		wallToInstant(wallOf(t), loc) != t.Time.Unix():
		p.Value = FormatDateTime(t.Time)
	default:
		p.Params = Params{"TZID": {loc.String()}}
		p.Value = t.Time.Format("20060102T150405")
	}
	return p
}

// ParseDuration parses a DURATION value such as PT15M, P1DT2H or -P1W.
// A week is 7 days and a day 24 hours (nominal durations; daylight
// saving time is not considered). Fractions are not allowed.
func ParseDuration(s string) (time.Duration, error) {
	bad := errors.New("ics: bad DURATION " + quote(s))
	orig := s
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	if s == "" || s[0] != 'P' {
		return 0, bad
	}
	s = s[1:]
	var total uint64
	inTime := false
	seen := false
	last := -1 // order of the last unit, so units must descend
	for s != "" {
		if s[0] == 'T' {
			if inTime {
				return 0, bad
			}
			inTime = true
			s = s[1:]
			if s == "" {
				return 0, bad
			}
			continue
		}
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == 0 || i == len(s) || i > 18 {
			return 0, bad
		}
		n, _ := strconv.ParseUint(s[:i], 10, 64)
		var unit time.Duration
		order := 0
		switch u := s[i]; {
		case u == 'W' && !inTime:
			unit, order = 7*24*time.Hour, 0
		case u == 'D' && !inTime:
			unit, order = 24*time.Hour, 1
		case u == 'H' && inTime:
			unit, order = time.Hour, 2
		case u == 'M' && inTime:
			unit, order = time.Minute, 3
		case u == 'S' && inTime:
			unit, order = time.Second, 4
		default:
			return 0, bad
		}
		if order <= last {
			return 0, bad
		}
		// RFC 5545 dur-week stands alone: no days or time part with it.
		if order == 0 && s[i+1:] != "" {
			return 0, bad
		}
		last = order
		if n > uint64(math.MaxInt64)/uint64(unit) {
			return 0, errors.New("ics: DURATION " + quote(orig) + " out of range")
		}
		add := n * uint64(unit)
		if total > uint64(math.MaxInt64)-add {
			return 0, errors.New("ics: DURATION " + quote(orig) + " out of range")
		}
		total += add
		seen = true
		s = s[i+1:]
	}
	if !seen {
		return 0, bad
	}
	if neg {
		return -time.Duration(total), nil
	}
	return time.Duration(total), nil
}

// FormatDuration formats d as a DURATION value, in whole seconds
// (truncated toward zero): PT0S, PT15M, P1DT2H, P2W, -PT30S.
func FormatDuration(d time.Duration) string {
	if d <= -time.Second {
		// Negate as unsigned: -math.MinInt64 overflows int64. A negative
		// duration under a second is zero seconds, not "-PT0S".
		return "-" + formatDuration(uint64(-(d+1))+1)
	}
	if d < 0 {
		return "PT0S"
	}
	return formatDuration(uint64(d))
}

func formatDuration(ns uint64) string {
	secs := int64(ns / uint64(time.Second))
	if secs == 0 {
		return "PT0S"
	}
	const day = 24 * 3600
	if secs%(7*day) == 0 {
		return "P" + strconv.FormatInt(secs/(7*day), 10) + "W"
	}
	var b strings.Builder
	b.WriteByte('P')
	if days := secs / day; days > 0 {
		b.WriteString(strconv.FormatInt(days, 10) + "D")
	}
	secs %= day
	if secs > 0 {
		b.WriteByte('T')
		if h := secs / 3600; h > 0 {
			b.WriteString(strconv.FormatInt(h, 10) + "H")
		}
		if m := secs % 3600 / 60; m > 0 {
			b.WriteString(strconv.FormatInt(m, 10) + "M")
		}
		if s := secs % 60; s > 0 {
			b.WriteString(strconv.FormatInt(s, 10) + "S")
		}
	}
	return b.String()
}

// Duration reads the property as a DURATION value.
func (p *Property) Duration() (time.Duration, error) {
	if p == nil {
		return 0, ErrNoProperty
	}
	return ParseDuration(strings.TrimSpace(p.Value))
}

// DurationProperty returns a property called name holding d, as
// FormatDuration writes it.
func DurationProperty(name string, d time.Duration) *Property {
	return &Property{Name: strings.ToUpper(name), Value: FormatDuration(d)}
}
