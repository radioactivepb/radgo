package cron

import (
	"math/bits"
	"time"
)

// horizonYears bounds every search: a schedule with no run within this
// many years of the starting time returns the zero time.
const horizonYears = 500

// Schedule is a parsed cron spec. It is immutable and safe for
// concurrent use. Use Parse or MustParse.
type Schedule struct {
	spec  string
	loc   *time.Location
	every time.Duration // "@every" interval; zero for field specs

	second, minute, hour, dom, month, dow uint64
	domStar, dowStar                      bool
	// fixed is true when none of the second, minute and hour fields
	// starts with "*": such a schedule names fixed times of day, which
	// run once around daylight saving time changes.
	fixed bool
}

// String returns the spec, with fields separated by single spaces.
func (s *Schedule) String() string { return s.spec }

// Location returns the time zone the schedule is read in.
func (s *Schedule) Location() *time.Location { return s.loc }

// Next returns the first run time strictly after t, in the schedule's
// Location, or the zero time if there is none within 500 years.
//
// Wall-clock fields are matched in the schedule's Location, following
// Vixie cron around daylight saving time changes:
//
//   - When the clock jumps forward, a schedule whose second, minute and
//     hour fields all name fixed values (none starts with "*", such as
//     "30 2 * * *") runs once at the moment of the jump for times that
//     were skipped; other schedules ("*/15 * * * *", "0 * * * *") skip
//     them.
//   - When the clock falls back, a fixed-time schedule runs only the
//     first time a repeated wall-clock time occurs; other schedules run
//     in both passes ("@hourly" runs twice in the repeated hour).
//
// "@every" schedules ignore the time zone: they run at the multiples of
// their interval since the Unix epoch (1970-01-01 00:00:00 UTC), so
// "@every 1h" runs on every UTC hour and "@every 90m" at 00:00, 01:30,
// 03:00 UTC and so on.
func (s *Schedule) Next(t time.Time) time.Time {
	if s.every > 0 {
		ds := int64(s.every / time.Second)
		return time.Unix(floorDiv(t.Unix(), ds)*ds+ds, 0).In(s.loc)
	}
	limit := t.Year() + horizonYears
	cur := t.In(s.loc)
	first := true
	for cur.Year() <= limit {
		start, end := cur.ZoneBounds()
		if !end.IsZero() && !end.After(cur) {
			// Go before 1.26.12, and 1.27 before 1.27.5, ends a leap year
			// at the start of its last UTC day (golang.org/issue/81583).
			// Without the day it left out the search never gets past it.
			end = end.Add(24 * time.Hour)
		}
		_, off := cur.Zone()
		var lo time.Time
		if first {
			lo = civil(cur, off).Add(time.Second)
		} else {
			lo = civil(cur, off)
		}
		if !start.IsZero() && s.fixed {
			// Wall-clock times before start+prevOff already happened in
			// the previous period.
			if _, prevOff := start.Add(-1).Zone(); prevOff > off {
				if b := civil(start, prevOff); lo.Before(b) {
					lo = b
				}
			}
		}
		var hi time.Time
		if !end.IsZero() {
			hi = civil(end, off)
		}
		if c, ok := s.nextCivil(lo, hi); ok {
			return time.Unix(c.Unix()-int64(off), 0).In(s.loc)
		}
		if end.IsZero() {
			return time.Time{}
		}
		if s.fixed {
			// The clock jumps forward at end: times in the gap run at end.
			if _, nextOff := end.In(s.loc).Zone(); nextOff > off {
				if _, ok := s.nextCivil(civil(end, off), civil(end, nextOff)); ok {
					return end.In(s.loc)
				}
			}
		}
		cur = end.In(s.loc)
		first = false
	}
	return time.Time{}
}

// Prev returns the last run time strictly before t, in the schedule's
// Location, or the zero time if there is none within 500 years. It
// follows the same rules as Next, so Next(Prev(t)) is the first run at
// or after t when there is one.
func (s *Schedule) Prev(t time.Time) time.Time {
	if s.every > 0 {
		ds := int64(s.every / time.Second)
		u := t.Unix()
		if t.Nanosecond() == 0 {
			u--
		}
		return time.Unix(floorDiv(u, ds)*ds, 0).In(s.loc)
	}
	limit := t.Year() - horizonYears
	cur := t.In(s.loc)
	for cur.Year() >= limit {
		x := cur.Add(-1)
		start, _ := x.ZoneBounds()
		if start.After(x) {
			// Before 1970 Go works out the rule for later years in a
			// zone's data (only hand-made zones use it that early) from
			// a start of the year that is a day late, and gives the
			// periods it finds a day late too. The search must go back
			// all the same.
			start = start.Add(-24 * time.Hour)
			if start.After(x) {
				start = x.Truncate(time.Second)
			}
		}
		_, off := x.Zone()
		hi := civil(x, off) // whole seconds at or before x, so before cur
		var lo time.Time
		var prevOff int
		if !start.IsZero() {
			lo = civil(start, off)
			_, prevOff = start.Add(-1).Zone()
			if s.fixed && prevOff > off {
				if b := civil(start, prevOff); lo.Before(b) {
					lo = b
				}
			}
		} else {
			lo = time.Date(limit, 1, 1, 0, 0, 0, 0, time.UTC)
		}
		if c, ok := s.prevCivil(hi, lo); ok {
			return time.Unix(c.Unix()-int64(off), 0).In(s.loc)
		}
		if start.IsZero() {
			return time.Time{}
		}
		if s.fixed && prevOff < off {
			if _, ok := s.nextCivil(civil(start, prevOff), civil(start, off)); ok {
				return start.In(s.loc)
			}
		}
		cur = start.In(s.loc)
	}
	return time.Time{}
}

// civil returns the wall-clock time of t at UTC offset off, rounded
// down to the second, as a UTC time.
func civil(t time.Time, off int) time.Time {
	return time.Unix(t.Unix()+int64(off), 0).UTC()
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func (s *Schedule) dayMatches(t time.Time) bool {
	dom := s.dom&(1<<t.Day()) != 0
	dow := s.dow&(1<<t.Weekday()) != 0
	if s.domStar || s.dowStar {
		return dom && dow
	}
	return dom || dow
}

// nextBit returns the lowest set bit of m at or above i, or -1.
func nextBit(m uint64, i int) int {
	m >>= uint(i)
	if m == 0 {
		return -1
	}
	return i + bits.TrailingZeros64(m)
}

// prevBit returns the highest set bit of m at or below i, or -1.
func prevBit(m uint64, i int) int {
	m &= (2 << uint(i)) - 1
	if m == 0 {
		return -1
	}
	return 63 - bits.LeadingZeros64(m)
}

// nextCivil returns the first matching wall-clock time (a UTC time
// standing for a time without zone) at or after from and before limit,
// or false. A zero limit means the search horizon.
func (s *Schedule) nextCivil(from, limit time.Time) (time.Time, bool) {
	t := from
	maxYear := from.Year() + horizonYears
	utc := time.UTC
	for {
		if t.Year() > maxYear || (!limit.IsZero() && !t.Before(limit)) {
			return time.Time{}, false
		}
		y, mo, d := t.Date()
		h, mi, sec := t.Clock()
		if s.month&(1<<uint(mo)) == 0 {
			t = time.Date(y, mo+1, 1, 0, 0, 0, 0, utc)
			continue
		}
		if !s.dayMatches(t) {
			t = time.Date(y, mo, d+1, 0, 0, 0, 0, utc)
			continue
		}
		if s.hour&(1<<uint(h)) == 0 {
			if n := nextBit(s.hour, h); n >= 0 {
				t = time.Date(y, mo, d, n, 0, 0, 0, utc)
			} else {
				t = time.Date(y, mo, d+1, 0, 0, 0, 0, utc)
			}
			continue
		}
		if s.minute&(1<<uint(mi)) == 0 {
			if n := nextBit(s.minute, mi); n >= 0 {
				t = time.Date(y, mo, d, h, n, 0, 0, utc)
			} else {
				t = time.Date(y, mo, d, h+1, 0, 0, 0, utc)
			}
			continue
		}
		if s.second&(1<<uint(sec)) == 0 {
			if n := nextBit(s.second, sec); n >= 0 {
				t = time.Date(y, mo, d, h, mi, n, 0, utc)
			} else {
				t = time.Date(y, mo, d, h, mi+1, 0, 0, utc)
			}
			continue
		}
		return t, true
	}
}

// prevCivil returns the last matching wall-clock time at or before at
// and at or after lower, or false.
func (s *Schedule) prevCivil(at, lower time.Time) (time.Time, bool) {
	t := at
	utc := time.UTC
	for {
		if t.Before(lower) {
			return time.Time{}, false
		}
		y, mo, d := t.Date()
		h, mi, sec := t.Clock()
		if s.month&(1<<uint(mo)) == 0 {
			t = time.Date(y, mo, 1, 0, 0, -1, 0, utc)
			continue
		}
		if !s.dayMatches(t) {
			t = time.Date(y, mo, d, 0, 0, -1, 0, utc)
			continue
		}
		if s.hour&(1<<uint(h)) == 0 {
			if n := prevBit(s.hour, h); n >= 0 {
				t = time.Date(y, mo, d, n, 59, 59, 0, utc)
			} else {
				t = time.Date(y, mo, d, 0, 0, -1, 0, utc)
			}
			continue
		}
		if s.minute&(1<<uint(mi)) == 0 {
			if n := prevBit(s.minute, mi); n >= 0 {
				t = time.Date(y, mo, d, h, n, 59, 0, utc)
			} else {
				t = time.Date(y, mo, d, h, 0, -1, 0, utc)
			}
			continue
		}
		if s.second&(1<<uint(sec)) == 0 {
			if n := prevBit(s.second, sec); n >= 0 {
				t = time.Date(y, mo, d, h, mi, n, 0, utc)
			} else {
				t = time.Date(y, mo, d, h, mi, -1, 0, utc)
			}
			continue
		}
		return t, true
	}
}
