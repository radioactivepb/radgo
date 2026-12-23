package ics

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func vtzParse(t *testing.T, s string) *Component {
	t.Helper()
	cals, err := Parse([]byte(strings.ReplaceAll(strings.TrimSpace(s), "\n", "\r\n")+"\r\n"), nil)
	if err != nil || len(cals) != 1 {
		t.Fatalf("parse: %v", err)
	}
	return cals[0]
}

// The US Eastern VTIMEZONE of RFC 5545 3.6.5 (rules since 2007), under a
// made-up TZID so that time.LoadLocation cannot answer for it.
const vtzEastern = `
BEGIN:VTIMEZONE
TZID:Test/Eastern
BEGIN:DAYLIGHT
DTSTART:20070311T020000
RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=2SU
TZOFFSETFROM:-0500
TZOFFSETTO:-0400
TZNAME:EDT
END:DAYLIGHT
BEGIN:STANDARD
DTSTART:20071104T020000
RRULE:FREQ=YEARLY;BYMONTH=11;BYDAY=1SU
TZOFFSETFROM:-0400
TZOFFSETTO:-0500
TZNAME:EST
END:STANDARD
END:VTIMEZONE`

// Outlook writes DTSTART in 1601 and the old BYMONTHDAY style is still
// around; Berlin under another name.
const vtzBerlin = `
BEGIN:VTIMEZONE
TZID:W. Europe Standard Time
BEGIN:STANDARD
DTSTART:16011028T030000
RRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=10
TZOFFSETFROM:+0200
TZOFFSETTO:+0100
END:STANDARD
BEGIN:DAYLIGHT
DTSTART:16010325T020000
RRULE:FREQ=YEARLY;BYDAY=SU;BYMONTHDAY=25,26,27,28,29,30,31;BYMONTH=3
TZOFFSETFROM:+0100
TZOFFSETTO:+0200
END:DAYLIGHT
END:VTIMEZONE`

func TestTimeZoneRules(t *testing.T) {
	for _, c := range []struct {
		vtz, iana string
		from      int
	}{
		{vtzEastern, "America/New_York", 2007},
		{vtzBerlin, "Europe/Berlin", 1997},
	} {
		cal := vtzParse(t, c.vtz)
		loc, err := TimeZone(cal)
		if err != nil {
			t.Fatal(err)
		}
		ref, err := time.LoadLocation(c.iana)
		if err != nil {
			t.Fatal(err)
		}
		// Every 6 hours from the rules' start to 2200, past the
		// transitions into the POSIX rule.
		start := time.Date(c.from, 1, 1, 0, 0, 0, 0, time.UTC)
		end := time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)
		bad := 0
		for tm := start; tm.Before(end); tm = tm.Add(6 * time.Hour) {
			n1, o1 := tm.In(loc).Zone()
			_, o2 := tm.In(ref).Zone()
			if o1 != o2 && bad < 5 {
				t.Errorf("%s at %v: offset %d (%s), %s has %d", loc, tm, o1, n1, c.iana, o2)
				bad++
			}
		}
		// Wall time of the change itself.
		if c.iana == "America/New_York" {
			at := time.Date(2026, 3, 8, 7, 0, 0, 0, time.UTC)
			if s := at.In(loc).Format("15:04 MST"); s != "03:00 EDT" {
				t.Errorf("at the change: %s", s)
			}
			if s := at.Add(-time.Second).In(loc).Format("15:04:05 MST"); s != "01:59:59 EST" {
				t.Errorf("before the change: %s", s)
			}
		}
	}
}

func TestTimeZoneFixedAndOld(t *testing.T) {
	cal := vtzParse(t, `
BEGIN:VTIMEZONE
TZID:Fixed/Tokyo
BEGIN:STANDARD
DTSTART:16010101T000000
TZOFFSETFROM:+0900
TZOFFSETTO:+0900
TZNAME:JST
END:STANDARD
END:VTIMEZONE`)
	loc, err := TimeZone(cal)
	if err != nil {
		t.Fatal(err)
	}
	for _, y := range []int{1800, 1950, 2026, 2300} {
		if name, off := time.Date(y, 6, 1, 0, 0, 0, 0, time.UTC).In(loc).Zone(); off != 9*3600 || name != "JST" {
			t.Errorf("%d: %s %d", y, name, off)
		}
	}
	// RDATE-only history with an ending rule: the last offset holds.
	cal = vtzParse(t, `
BEGIN:VTIMEZONE
TZID:Test/Changing
BEGIN:STANDARD
DTSTART:19700101T000000
RDATE:19800101T000000,20000101T000000
TZOFFSETFROM:+0100
TZOFFSETTO:+0130
TZNAME:Odd
END:STANDARD
BEGIN:DAYLIGHT
DTSTART:19900401T000000
RRULE:FREQ=YEARLY;UNTIL=19950401T000000Z
TZOFFSETFROM:+0130
TZOFFSETTO:+023015
TZNAME:X
END:DAYLIGHT
END:VTIMEZONE`)
	loc, err = TimeZone(cal)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		at   time.Time
		off  int
		name string
	}{
		{time.Date(1960, 1, 1, 0, 0, 0, 0, time.UTC), 3600, "+0100"},
		{time.Date(1975, 1, 1, 0, 0, 0, 0, time.UTC), 5400, "Odd"},
		{time.Date(1993, 6, 1, 0, 0, 0, 0, time.UTC), 9015, "+023015"},
		{time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), 5400, "Odd"},
		{time.Date(2500, 6, 1, 0, 0, 0, 0, time.UTC), 5400, "Odd"},
	} {
		if name, off := c.at.In(loc).Zone(); off != c.off || name != c.name {
			t.Errorf("%v: %s %d, want %s %d", c.at, name, off, c.name, c.off)
		}
	}
	for _, bad := range []string{
		"BEGIN:VTIMEZONE\nTZID:A\nEND:VTIMEZONE",
		"BEGIN:VTIMEZONE\nBEGIN:STANDARD\nDTSTART:19700101T000000\nTZOFFSETFROM:+0100\nTZOFFSETTO:+0100\nEND:STANDARD\nEND:VTIMEZONE",
		"BEGIN:VTIMEZONE\nTZID:A\nBEGIN:STANDARD\nDTSTART:19700101T000000\nTZOFFSETFROM:+0100\nTZOFFSETTO:+2500\nEND:STANDARD\nEND:VTIMEZONE",
		"BEGIN:VTIMEZONE\nTZID:A\nBEGIN:STANDARD\nTZOFFSETFROM:+0100\nTZOFFSETTO:+0100\nEND:STANDARD\nEND:VTIMEZONE",
		"BEGIN:VTIMEZONE\nTZID:A\nBEGIN:STANDARD\nDTSTART:19700101T000000\nRRULE:FREQ=SECONDLY\nTZOFFSETFROM:+0100\nTZOFFSETTO:+0100\nEND:STANDARD\nEND:VTIMEZONE",
	} {
		if _, err := TimeZone(vtzParse(t, bad)); err == nil {
			t.Errorf("no error for %q", bad)
		}
	}
	_, err = TimeZone(vtzParse(t, "BEGIN:VTIMEZONE\nTZID:A\nBEGIN:STANDARD\nDTSTART:19700101T000000\nRRULE:FREQ=MINUTELY\nTZOFFSETFROM:+0100\nTZOFFSETTO:+0100\nEND:STANDARD\nEND:VTIMEZONE"))
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("minutely VTIMEZONE: %v", err)
	}
}
