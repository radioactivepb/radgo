package toml

import (
	"fmt"
	"strconv"
	"time"
)

// LocalDate is a TOML local date: a calendar day with no time zone.
type LocalDate struct {
	Year  int
	Month time.Month
	Day   int
}

// LocalTime is a TOML local time of day with no date or time zone.
type LocalTime struct {
	Hour       int
	Minute     int
	Second     int
	Nanosecond int
}

// LocalDateTime is a TOML local date-time: a date and time of day with no
// time zone.
type LocalDateTime struct {
	LocalDate
	LocalTime
}

// String formats d as YYYY-MM-DD.
func (d LocalDate) String() string {
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day)
}

// String formats t as HH:MM:SS with as many fractional digits as needed.
// A Nanosecond outside 0-999999999 is written in full after the point.
func (t LocalTime) String() string {
	s := fmt.Sprintf("%02d:%02d:%02d", t.Hour, t.Minute, t.Second)
	if t.Nanosecond < 0 || t.Nanosecond >= 1e9 {
		// Out of range: the trimming below would run out of digits (#449).
		return s + "." + strconv.Itoa(t.Nanosecond)
	}
	if t.Nanosecond != 0 {
		f := strconv.Itoa(1000000000 + t.Nanosecond)[1:]
		for f[len(f)-1] == '0' {
			f = f[:len(f)-1]
		}
		s += "." + f
	}
	return s
}

// String formats dt as YYYY-MM-DDTHH:MM:SS[.fraction].
func (dt LocalDateTime) String() string {
	return dt.LocalDate.String() + "T" + dt.LocalTime.String()
}

// In returns the time.Time for d at midnight in loc.
func (d LocalDate) In(loc *time.Location) time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, loc)
}

// In returns the time.Time for dt in loc.
func (dt LocalDateTime) In(loc *time.Location) time.Time {
	return time.Date(dt.Year, dt.Month, dt.Day, dt.Hour, dt.Minute, dt.Second, dt.Nanosecond, loc)
}

// MarshalText implements encoding.TextMarshaler. It returns the String
// text, as encoding/json and other encoders expect, even for a date TOML
// cannot hold, such as the zero LocalDate; Marshal refuses those (#449).
func (d LocalDate) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// MarshalText implements encoding.TextMarshaler. It returns the String
// text even for a time TOML cannot hold; Marshal refuses those (#449).
func (t LocalTime) MarshalText() ([]byte, error) { return []byte(t.String()), nil }

// MarshalText implements encoding.TextMarshaler. It returns the String
// text even for a date-time TOML cannot hold; Marshal refuses those
// (#449).
func (dt LocalDateTime) MarshalText() ([]byte, error) { return []byte(dt.String()), nil }

// localText returns the text of a LocalDate, LocalTime or LocalDateTime,
// or an error when that text would not read back as the same value (a
// field out of range), so Marshal never writes invalid TOML (#449). Only
// Marshal uses it: MarshalText and String never fail.
func localText(v fmt.Stringer) ([]byte, error) {
	s := v.String()
	if back, err := parseDateTimeText([]byte(s)); err != nil || back != any(v) {
		return nil, fmt.Errorf("toml: %T %s is out of range", v, s)
	}
	return []byte(s), nil
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (d *LocalDate) UnmarshalText(b []byte) error {
	v, err := parseDateTimeText(b)
	if x, ok := v.(LocalDate); ok && err == nil {
		*d = x
		return nil
	}
	return fmt.Errorf("toml: invalid local date %q", b)
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (t *LocalTime) UnmarshalText(b []byte) error {
	v, err := parseDateTimeText(b)
	if x, ok := v.(LocalTime); ok && err == nil {
		*t = x
		return nil
	}
	return fmt.Errorf("toml: invalid local time %q", b)
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (dt *LocalDateTime) UnmarshalText(b []byte) error {
	v, err := parseDateTimeText(b)
	if x, ok := v.(LocalDateTime); ok && err == nil {
		*dt = x
		return nil
	}
	return fmt.Errorf("toml: invalid local date-time %q", b)
}

// parseDateTimeText parses a whole TOML date/time value (any of the four
// kinds).
func parseDateTimeText(b []byte) (any, error) {
	p := &parser{src: b, v11: true}
	if !p.atDateTime() {
		return nil, fmt.Errorf("toml: not a date or time")
	}
	v, err := p.tryDateTime()
	if err != nil {
		return nil, err
	}
	if p.pos != len(b) {
		return nil, fmt.Errorf("toml: trailing data after date or time")
	}
	return v, nil
}
