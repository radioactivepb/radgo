package ics

import (
	"errors"
	"os"
	"testing"
	"time"
)

func FuzzParse(f *testing.F) {
	for _, name := range []string{"rfc5545-3.6.1.ics", "planner.ics"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Add([]byte("BEGIN:VCALENDAR\nX;P=\"a:b\";Q=^^^n,r:v\n \xe2\n \x82\xac\nBEGIN:VEVENT\nEND:VEVENT\nEND:VCALENDAR"))
	f.Add([]byte("BEGIN:A\nBEGIN:B\nEND:A\n"))
	opt := &Options{MaxLineLength: 4096, MaxSize: 1 << 16, MaxProperties: 200, MaxParams: 400, MaxComponents: 50, MaxDepth: 6, MaxCalendars: 20}
	f.Fuzz(func(t *testing.T, b []byte) {
		cals, err := Parse(b, opt)
		if err != nil {
			var se *SyntaxError
			if !errors.Is(err, ErrTooLarge) && !errors.As(err, &se) {
				t.Fatalf("unexpected error type %T: %v", err, err)
			}
			return
		}
		for _, c := range cals {
			var walk func(*Component)
			walk = func(c *Component) {
				for _, p := range c.Properties {
					p.Text()
					p.Values()
					p.Time(nil)
					p.Times(nil)
					p.Duration()
				}
				for _, s := range c.Components {
					walk(s)
				}
			}
			walk(c)
			out, err := c.Bytes()
			if err != nil {
				continue // control characters in values cannot be written
			}
			again, err := Parse(out, nil)
			if err != nil || len(again) != 1 {
				t.Fatalf("reparse of written component: %v\n%q\nfrom %q", err, out, b)
			}
			out2, err := again[0].Bytes()
			if err != nil || string(out2) != string(out) {
				t.Fatalf("write not stable:\n%q\n%q", out, out2)
			}
		}
	})
}

func FuzzDuration(f *testing.F) {
	for _, s := range []string{"PT15M", "-P1W", "P1DT2H3M4S", "P", "PT"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		d, err := ParseDuration(s)
		if err != nil {
			return
		}
		d2, err := ParseDuration(FormatDuration(d))
		if err != nil || d2 != d {
			t.Fatalf("%q: %v -> %q -> %v, %v", s, d, FormatDuration(d), d2, err)
		}
	})
}

func FuzzRule(f *testing.F) {
	for _, c := range rruleRFCCases {
		f.Add(c.rule, int64(0))
	}
	f.Add("FREQ=SECONDLY;BYSECOND=60;BYMINUTE=59;BYHOUR=23", int64(86399))
	f.Add("FREQ=YEARLY;BYWEEKNO=53,-53;BYDAY=SU;WKST=SA", int64(-1e10))
	f.Fuzz(func(t *testing.T, s string, start int64) {
		r, err := ParseRule(s)
		if err != nil {
			return
		}
		again, err := ParseRule(r.String())
		if err != nil || again.String() != r.String() {
			t.Fatalf("%q: String %q does not reparse: %v", s, r.String(), err)
		}
		start = start%(1<<36) + 1e9
		rec := &Recurrence{Start: Time{Time: time.Unix(start, 0).UTC()}, Rules: []Rule{r}}
		var last time.Time
		n := 0
		for tm, err := range rec.Between(time.Time{}, time.Time{}, &ExpandOptions{MaxSteps: 20000, MaxOccurrences: 100}) {
			if err != nil {
				if !errors.Is(err, ErrTooLarge) {
					t.Fatalf("%q: %v", s, err)
				}
				break
			}
			if n > 0 && !tm.Time.After(last) {
				t.Fatalf("%q: %v after %v", s, tm, last)
			}
			last = tm.Time
			n++
		}
	})
}

func FuzzOccurrences(f *testing.F) {
	for _, name := range []string{"rfc5545-3.6.1.ics", "planner.ics"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Add([]byte(occurCal))
	f.Add([]byte("BEGIN:VCALENDAR\n" + vtzBerlin + "\nBEGIN:VEVENT\nDTSTART;TZID=W. Europe Standard Time:20260329T023000\nRRULE:FREQ=DAILY;COUNT=3\nEND:VEVENT\nEND:VCALENDAR\n"))
	// Ranges that move across a daylight saving change and into another
	// kind of time, with periods.
	f.Add([]byte("BEGIN:VCALENDAR\n" + vtzBerlin + "\nBEGIN:VEVENT\nUID:r\nDTSTART;TZID=W. Europe Standard Time:20260327T000000\n" +
		"RRULE:FREQ=HOURLY;COUNT=60\nRDATE;VALUE=PERIOD:20260401T000000Z/PT2H,20260402T000000Z/20260403T000000Z\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nUID:r\nRECURRENCE-ID;RANGE=THISANDFUTURE;TZID=W. Europe Standard Time:20260327T030000\n" +
		"DTSTART;TZID=W. Europe Standard Time:20260329T020500\nDURATION:P1D\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nUID:r\nRECURRENCE-ID;RANGE=THISANDFUTURE:20260328T030000Z\nDTSTART;VALUE=DATE:20260301\nEND:VEVENT\nEND:VCALENDAR\n"))
	opt := &Options{MaxLineLength: 4096, MaxSize: 1 << 16, MaxProperties: 200, MaxParams: 400, MaxComponents: 50, MaxDepth: 6, MaxCalendars: 4}
	f.Fuzz(func(t *testing.T, b []byte) {
		cals, _ := Parse(b, opt)
		for _, c := range cals {
			var last int64
			n := 0
			from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			for oc, err := range Occurrences(c, from, from.AddDate(2, 0, 0), &ExpandOptions{MaxSteps: 50000, MaxOccurrences: 300}) {
				if err != nil {
					continue
				}
				s := oc.Start.Time.Unix() // floating and dates are held in UTC, the default Floating zone
				if n > 0 && s < last {
					t.Fatalf("out of order: %v after %d", oc.Start, last)
				}
				last = s
				n++
			}
		}
	})
}
