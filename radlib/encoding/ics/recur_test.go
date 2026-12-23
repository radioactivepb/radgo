package ics

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func recurCollect(t *testing.T, rec *Recurrence, from, to time.Time, opt *ExpandOptions) []time.Time {
	t.Helper()
	var out []time.Time
	for tm, err := range rec.Between(from, to, opt) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, tm.Time)
	}
	return out
}

func recurDate(y int, m time.Month, d, h, min int, loc *time.Location) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, loc)
}

// Daily at 09:00 in New York keeps 09:00 local across both changes.
func TestRecurrenceDST(t *testing.T) {
	ny := rruleNY(t)
	rec := &Recurrence{Start: Time{Time: recurDate(2026, 3, 6, 9, 0, ny)}, Rules: []Rule{{Freq: Daily, Count: 4, WeekStart: time.Monday}}}
	got := recurCollect(t, rec, time.Time{}, time.Time{}, nil)
	wantUTC := []string{"2026-03-06T14:00:00Z", "2026-03-07T14:00:00Z", "2026-03-08T13:00:00Z", "2026-03-09T13:00:00Z"}
	for i, g := range got {
		if g.UTC().Format(time.RFC3339) != wantUTC[i] || g.Hour() != 9 {
			t.Errorf("instance %d = %v (%v)", i, g, g.UTC())
		}
	}
	if len(got) != 4 {
		t.Fatalf("got %d instances", len(got))
	}
}

// A local time the rule makes in the spring gap is left out and not
// counted (RFC 5545 3.3.10); a time that occurs twice in the autumn is
// the first.
func TestRecurrenceGapAndOverlap(t *testing.T) {
	ny := rruleNY(t)
	gap := &Recurrence{Start: Time{Time: recurDate(2026, 3, 7, 2, 30, ny)}, Rules: []Rule{{Freq: Daily, Count: 3, WeekStart: time.Monday}}}
	got := recurCollect(t, gap, time.Time{}, time.Time{}, nil)
	want := []string{"2026-03-07T02:30:00-05:00", "2026-03-09T02:30:00-04:00", "2026-03-10T02:30:00-04:00"}
	if len(got) != 3 {
		t.Fatalf("gap: %v", got)
	}
	for i := range want {
		if got[i].Format(time.RFC3339) != want[i] {
			t.Errorf("gap %d = %v, want %v", i, got[i].Format(time.RFC3339), want[i])
		}
	}
	over := &Recurrence{Start: Time{Time: recurDate(2026, 10, 31, 1, 30, ny)}, Rules: []Rule{{Freq: Daily, Count: 3, WeekStart: time.Monday}}}
	got = recurCollect(t, over, time.Time{}, time.Time{}, nil)
	want = []string{"2026-10-31T01:30:00-04:00", "2026-11-01T01:30:00-04:00", "2026-11-02T01:30:00-05:00"}
	for i := range want {
		if got[i].Format(time.RFC3339) != want[i] {
			t.Errorf("overlap %d = %v, want %v", i, got[i].Format(time.RFC3339), want[i])
		}
	}
	// Hourly across the autumn change: strictly increasing, no repeats.
	hourly := &Recurrence{Start: Time{Time: recurDate(2026, 10, 31, 23, 0, ny)}, Rules: []Rule{{Freq: Hourly, Count: 6, WeekStart: time.Monday}}}
	got = recurCollect(t, hourly, time.Time{}, time.Time{}, nil)
	for i := 1; i < len(got); i++ {
		if !got[i].After(got[i-1]) {
			t.Errorf("hourly not increasing: %v", got)
		}
	}
}

func nyWall(ts []time.Time, ny *time.Location) string {
	var out []string
	for _, t := range ts {
		out = append(out, t.In(ny).Format("01-02T15:04Z07"))
	}
	return strings.Join(out, " ")
}

// Sub-daily rules across the spring gap stay in order and keep every
// time that exists.
func TestRecurrenceSubDailyGap(t *testing.T) {
	ny := rruleNY(t)
	for _, c := range []struct {
		start time.Time
		rule  Rule
		want  string
	}{
		{recurDate(2026, 3, 8, 0, 0, ny), Rule{Freq: Hourly, Count: 5},
			"03-08T00:00-05 03-08T01:00-05 03-08T03:00-04 03-08T04:00-04 03-08T05:00-04"},
		{recurDate(2026, 3, 8, 1, 55, ny), Rule{Freq: Minutely, Interval: 25, Count: 8},
			"03-08T01:55-05 03-08T03:10-04 03-08T03:35-04 03-08T04:00-04 03-08T04:25-04 03-08T04:50-04 03-08T05:15-04 03-08T05:40-04"},
		{recurDate(2026, 3, 8, 1, 0, ny), Rule{Freq: Minutely, Interval: 30, Until: Time{Time: recurDate(2026, 3, 8, 3, 30, ny).UTC()}},
			"03-08T01:00-05 03-08T01:30-05 03-08T03:00-04 03-08T03:30-04"},
	} {
		c.rule.WeekStart = time.Monday
		rec := &Recurrence{Start: Time{Time: c.start}, Rules: []Rule{c.rule}}
		if got := nyWall(recurCollect(t, rec, time.Time{}, time.Time{}, nil), ny); got != c.want {
			t.Errorf("%v:\n got %s\nwant %s", c.rule, got, c.want)
		}
	}
}

// A DTSTART in the gap moves forward (RFC 5545 3.3.5) and the series
// keeps the written time on later days; an EXDATE written with the same
// gap time removes it.
func TestOccurrencesStartInGap(t *testing.T) {
	ny := rruleNY(t)
	resolve := func(string) (*time.Location, error) { return ny, nil }
	for _, c := range []struct{ extra, want string }{
		{"", "03-08T03:30-04 03-09T02:30-04 03-10T02:30-04"},
		{"EXDATE;TZID=America/New_York:20260308T023000\n", "03-09T02:30-04 03-10T02:30-04"},
		{"RDATE;TZID=America/New_York:20260315T023000\n", "03-08T03:30-04 03-09T02:30-04 03-10T02:30-04 03-15T02:30-04"},
	} {
		cals, err := Parse([]byte(strings.ReplaceAll("BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:g\n"+
			"DTSTART;TZID=America/New_York:20260308T023000\nRRULE:FREQ=DAILY;COUNT=3\n"+c.extra+
			"END:VEVENT\nEND:VCALENDAR\n", "\n", "\r\n")), nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []time.Time
		for oc, err := range Occurrences(cals[0], time.Time{}, time.Time{}, &ExpandOptions{Resolve: resolve}) {
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, oc.Start.Time)
		}
		if s := nyWall(got, ny); s != c.want {
			t.Errorf("%q:\n got %s\nwant %s", c.extra, s, c.want)
		}
	}
}

// A DTSTART in the gap with a sub-daily rule (#542): the moved start
// counts as the first instance toward COUNT, the rule's time at the
// same instant is not counted again, and rule times between the
// written start and the moved one come first, in time order.
func TestOccurrencesGapStartCount(t *testing.T) {
	ny := rruleNY(t)
	resolve := func(string) (*time.Location, error) { return ny, nil }
	for _, c := range []struct {
		lines string
		from  time.Time
		want  string
	}{
		{"RRULE:FREQ=HOURLY;COUNT=5\n", time.Time{},
			"03-08T03:30-04 03-08T04:30-04 03-08T05:30-04 03-08T06:30-04 03-08T07:30-04"},
		{"RRULE:FREQ=MINUTELY;INTERVAL=30;COUNT=6\n", time.Time{},
			"03-08T03:00-04 03-08T03:30-04 03-08T04:00-04 03-08T04:30-04 03-08T05:00-04 03-08T05:30-04"},
		{"RRULE:FREQ=MINUTELY;INTERVAL=30;COUNT=6\n", recurDate(2026, 3, 8, 4, 30, ny),
			"03-08T04:30-04 03-08T05:00-04 03-08T05:30-04"},
		{"RRULE:FREQ=HOURLY;COUNT=1\n", time.Time{}, "03-08T03:30-04"},
		{"RRULE:FREQ=MINUTELY;INTERVAL=30;COUNT=2\n", time.Time{}, "03-08T03:00-04 03-08T03:30-04"},
		// An EXDATE removes the start but it still used up a COUNT.
		{"RRULE:FREQ=MINUTELY;INTERVAL=30;COUNT=4\nEXDATE;TZID=America/New_York:20260308T023000\n", time.Time{},
			"03-08T03:00-04 03-08T04:00-04 03-08T04:30-04"},
		// Without COUNT: the same set, the duplicate made once.
		{"RRULE:FREQ=HOURLY;UNTIL=20260308T100000Z\n", time.Time{},
			"03-08T03:30-04 03-08T04:30-04 03-08T05:30-04"},
		// A start the rule does not make is extra and not counted, and
		// a rule time at its instant counts as the rule's.
		{"RRULE:FREQ=DAILY;BYHOUR=3;BYMINUTE=30;COUNT=2\n", time.Time{},
			"03-08T03:30-04 03-09T03:30-04"},
		{"RRULE:FREQ=HOURLY;BYMINUTE=0;COUNT=3\n", time.Time{},
			"03-08T03:00-04 03-08T03:30-04 03-08T04:00-04 03-08T05:00-04"},
	} {
		cals, err := Parse([]byte(strings.ReplaceAll("BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:g\n"+
			"DTSTART;TZID=America/New_York:20260308T023000\n"+c.lines+
			"END:VEVENT\nEND:VCALENDAR\n", "\n", "\r\n")), nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []time.Time
		for oc, err := range Occurrences(cals[0], c.from, time.Time{}, &ExpandOptions{Resolve: resolve}) {
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, oc.Start.Time)
		}
		if s := nyWall(got, ny); s != c.want {
			t.Errorf("%q from %v:\n got %s\nwant %s", c.lines, c.from, s, c.want)
		}
	}
}

// A DATE UNTIL against a DATE-TIME start allows every instance on that
// day.
func TestRecurrenceDateUntil(t *testing.T) {
	ny := rruleNY(t)
	until := Time{Time: time.Date(2026, 1, 7, 0, 0, 0, 0, time.UTC), Date: true}
	rec := &Recurrence{Start: Time{Time: recurDate(2026, 1, 5, 23, 0, ny)}, Rules: []Rule{{Freq: Daily, Until: until, WeekStart: time.Monday}}}
	if got := nyWall(recurCollect(t, rec, time.Time{}, time.Time{}, nil), ny); got != "01-05T23:00-05 01-06T23:00-05 01-07T23:00-05" {
		t.Errorf("got %s", got)
	}
}

// RDATE, EXDATE and DTSTART make one ordered set; a DATE EXDATE removes
// a whole day of a DATE-TIME set.
func TestRecurrenceSet(t *testing.T) {
	ny := rruleNY(t)
	start := recurDate(2026, 1, 5, 10, 0, ny) // a Monday
	rec := &Recurrence{
		Start: Time{Time: start},
		Rules: []Rule{{Freq: Weekly, Count: 4, WeekStart: time.Monday}},
		Dates: []Time{
			{Time: time.Date(2026, 1, 7, 20, 0, 0, 0, time.UTC)},            // 15:00 New York
			{Time: time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC), Date: true}, // at Start's 10:00
			{Time: start}, // duplicate of DTSTART
		},
		Exceptions: []Time{
			{Time: time.Date(2026, 1, 19, 0, 0, 0, 0, time.UTC), Date: true},
		},
	}
	var got []string
	for tm, err := range rec.Between(time.Time{}, time.Time{}, nil) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, tm.In(ny).Format("Jan 2 15:04"))
	}
	want := "Jan 5 10:00,Jan 7 15:00,Jan 8 10:00,Jan 12 10:00,Jan 26 10:00"
	if strings.Join(got, ",") != want {
		t.Errorf("got %v\nwant %v", strings.Join(got, ","), want)
	}
	// The window: [Jan 8 10:00, Jan 26 10:00).
	got = got[:0]
	for tm, err := range rec.Between(recurDate(2026, 1, 8, 10, 0, ny), recurDate(2026, 1, 26, 10, 0, ny), nil) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, tm.In(ny).Format("Jan 2 15:04"))
	}
	if strings.Join(got, ",") != "Jan 8 10:00,Jan 12 10:00" {
		t.Errorf("window got %v", got)
	}
}

// A window far from DTSTART skips straight to it, and gives the same
// instances as walking there.
func TestRecurrenceSeek(t *testing.T) {
	ny := rruleNY(t)
	for _, rule := range []string{
		"FREQ=SECONDLY;INTERVAL=7", "FREQ=MINUTELY;INTERVAL=13;BYHOUR=9", "FREQ=HOURLY;INTERVAL=5",
		"FREQ=DAILY;INTERVAL=3", "FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,FR", "FREQ=MONTHLY;INTERVAL=5;BYDAY=-1FR",
		"FREQ=YEARLY;BYWEEKNO=1,-1;BYDAY=MO", "FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-1",
	} {
		r, err := ParseRule(rule)
		if err != nil {
			t.Fatal(err)
		}
		from := recurDate(2026, 6, 1, 0, 0, ny)
		to := from.AddDate(3, 0, 0)
		start := recurDate(1990, 2, 3, 9, 15, ny)
		if r.Freq < Daily {
			// Walking from 1990 would take too long.
			to = from.AddDate(0, 0, 1)
			start = from.AddDate(0, -3, -1).Add(9*time.Hour + 15*time.Minute + 7*time.Second)
		}
		rec := &Recurrence{Start: Time{Time: start}, Rules: []Rule{r}}
		opt := &ExpandOptions{MaxSteps: 200000}
		fast := recurCollect(t, rec, from, to, opt)
		var slow []time.Time
		for tm, err := range rec.Between(time.Time{}, to, &ExpandOptions{MaxSteps: -1, MaxOccurrences: -1}) {
			if err != nil {
				t.Fatal(err)
			}
			if !tm.Before(from) {
				slow = append(slow, tm.Time)
			}
		}
		if len(fast) == 0 || len(fast) != len(slow) {
			t.Errorf("%s: %d instances seeking, %d walking", rule, len(fast), len(slow))
			continue
		}
		for i := range fast {
			if !fast[i].Equal(slow[i]) {
				t.Errorf("%s: instance %d %v != %v", rule, i, fast[i], slow[i])
				break
			}
		}
	}
}

// Hostile rules end with ErrTooLarge quickly instead of running for
// ages; rules that can never match end.
func TestRecurrenceBounds(t *testing.T) {
	start := Time{Time: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	all := func(lo, hi int) []int {
		var v []int
		for i := lo; i <= hi; i++ {
			v = append(v, i)
		}
		return v
	}
	for _, c := range []struct {
		name string
		r    Rule
		to   time.Time
		err  bool
	}{
		{"secondly forever", Rule{Freq: Secondly}, time.Time{}, true},
		{"secondly every set", Rule{Freq: Secondly, BySecond: all(0, 60), ByMinute: all(0, 59), ByHour: all(0, 23), ByMonthDay: all(1, 31)}, time.Time{}, true},
		{"yearly huge sets", Rule{Freq: Yearly, BySecond: all(0, 60), ByMinute: all(0, 59), ByHour: all(0, 23), ByYearDay: all(1, 366)}, time.Time{}, true},
		{"setpos over huge set", Rule{Freq: Yearly, BySecond: all(0, 59), ByMinute: all(0, 59), ByHour: all(0, 23), ByYearDay: all(1, 366), BySetPos: []int{-1}}, time.Time{}, false},
		{"never matches", Rule{Freq: Yearly, ByMonth: []int{2}, ByMonthDay: []int{30}}, time.Time{}, false},
		{"never matches secondly", Rule{Freq: Secondly, Interval: 2, BySecond: []int{1}}, time.Date(2036, 1, 1, 0, 0, 0, 0, time.UTC), true},
		{"secondly skips days", Rule{Freq: Secondly, ByMonth: []int{2}, ByHour: []int{3}, ByMinute: []int{4}, BySecond: []int{5}}, time.Date(2126, 1, 1, 0, 0, 0, 0, time.UTC), false},
		{"huge interval", Rule{Freq: Daily, Interval: 1<<31 - 1}, time.Time{}, false},
		{"huge interval secondly", Rule{Freq: Secondly, Interval: 1<<31 - 1}, time.Time{}, false},
	} {
		// Work is bounded by MaxSteps (DefaultMaxSteps here): each case
		// ends or fails with ErrTooLarge; no wall-clock check, which
		// fails under -race and load.
		rec := &Recurrence{Start: start, Rules: []Rule{c.r}}
		var err error
		n := 0
		for _, e := range rec.Between(time.Time{}, c.to, &ExpandOptions{MaxOccurrences: -1}) {
			if e != nil {
				err = e
			}
			n++
		}
		if c.err != (err != nil) || err != nil && !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %d instances, err %v", c.name, n, err)
		}
	}
	rec := &Recurrence{Start: start, Rules: []Rule{{Freq: Daily}}}
	n := 0
	var err error
	for _, e := range rec.Between(time.Time{}, time.Time{}, &ExpandOptions{MaxOccurrences: 10}) {
		err = e
		n++
	}
	if n != 11 || !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxOccurrences: %d, %v", n, err)
	}
}

func TestRuleParseFormat(t *testing.T) {
	for _, c := range []struct{ in, out string }{
		{"FREQ=WEEKLY;INTERVAL=2;WKST=SU;BYDAY=TU,TH", "FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,TH;WKST=SU"},
		{"rrule:freq=monthly;byday=-1fr;count=3", "FREQ=MONTHLY;COUNT=3;BYDAY=-1FR"},
		{"FREQ=YEARLY;UNTIL=20261231;BYMONTH=12;BYMONTHDAY=25", "FREQ=YEARLY;UNTIL=20261231;BYMONTHDAY=25;BYMONTH=12"},
		{"FREQ=DAILY;UNTIL=20261231T120000Z;INTERVAL=1", "FREQ=DAILY;UNTIL=20261231T120000Z"},
		{"FREQ=DAILY;UNTIL=20261231T120000", "FREQ=DAILY;UNTIL=20261231T120000"},
		{"FREQ=YEARLY;BYWEEKNO=-1;BYYEARDAY=-366,366;BYSETPOS=+2;WKST=MO", "FREQ=YEARLY;BYYEARDAY=-366,366;BYWEEKNO=-1;BYSETPOS=2"},
	} {
		r, err := ParseRule(c.in)
		if err != nil {
			t.Errorf("%s: %v", c.in, err)
			continue
		}
		if r.String() != c.out {
			t.Errorf("%s: String = %s, want %s", c.in, r.String(), c.out)
		}
		again, err := ParseRule(r.String())
		if err != nil || again.String() != c.out {
			t.Errorf("%s: reparse %v %v", c.in, again, err)
		}
	}
	for _, bad := range []string{
		"", "INTERVAL=2", "FREQ=FORTNIGHTLY", "FREQ=DAILY;FREQ=DAILY", "FREQ=DAILY;COUNT=2;UNTIL=20260101",
		"FREQ=DAILY;COUNT=0", "FREQ=DAILY;INTERVAL=-1", "FREQ=DAILY;BYHOUR=24", "FREQ=DAILY;BYMONTHDAY=0",
		"FREQ=DAILY;BYMONTHDAY=-32", "FREQ=WEEKLY;BYDAY=1MO", "FREQ=WEEKLY;BYMONTHDAY=1", "FREQ=MONTHLY;BYYEARDAY=1",
		"FREQ=MONTHLY;BYWEEKNO=1", "FREQ=YEARLY;BYWEEKNO=1;BYDAY=1MO", "FREQ=DAILY;BYDAY=0MO", "FREQ=DAILY;BYDAY=XX",
		"FREQ=DAILY;RSCALE=GREGORIAN", "FREQ=DAILY;X-FOO=1", "FREQ=DAILY;BYMONTH=1,", "FREQ=DAILY;BYMONTH=-1",
		"FREQ=DAILY;UNTIL=2026", "FREQ=DAILY;WKST=XX", "FREQ=DAILY;COUNT", "FREQ=MONTHLY;BYDAY=54MO",
		"FREQ=DAILY;BYSECOND=" + strings.Repeat("1,", maxRuleList) + "1",
	} {
		if r, err := ParseRule(bad); err == nil {
			t.Errorf("%q parsed as %v", bad, r)
		}
	}
	dateStart := &Recurrence{Start: Time{Time: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Date: true}, Rules: []Rule{{Freq: Hourly}}}
	for _, err := range dateStart.Between(time.Time{}, time.Time{}, nil) {
		if err == nil {
			t.Error("FREQ=HOURLY with an all-day start expanded")
		}
		break
	}
}

// Mixed plain and numbered weekdays are a union (BYDAY=TU,-1FR is every
// Tuesday and the last Friday), as RFC 5545 reads.
func TestRuleMixedByDay(t *testing.T) {
	got, err := rruleWalls("20260101T090000", "FREQ=MONTHLY;COUNT=6;BYDAY=TU,-1FR", 10, 2100)
	if err != nil {
		t.Fatal(err)
	}
	want := "20260106T090000 20260113T090000 20260120T090000 20260127T090000 20260130T090000 20260203T090000"
	if strings.Join(got, " ") != want {
		t.Errorf("got %v", got)
	}
	// BYSETPOS counts the whole week, also the part before DTSTART.
	got, err = rruleWalls("19980701T223000", "FREQ=WEEKLY;COUNT=3;BYDAY=MO,WE,SA,SU;BYSETPOS=-4,4", 10, 2100)
	if err != nil {
		t.Fatal(err)
	}
	if want := "19980705T223000 19980706T223000 19980712T223000"; strings.Join(got, " ") != want {
		t.Errorf("weekly BYSETPOS got %v", got)
	}
}
