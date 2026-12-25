package ics

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const occurCal = `
BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//test//EN
` + vtzEastern + `
BEGIN:VEVENT
UID:e
DTSTART:20261101T000000Z
RRULE:FREQ=SOMETIMES
SUMMARY:broken
END:VEVENT
BEGIN:VEVENT
UID:a
DTSTART;TZID=Test/Eastern:20261102T100000
DTEND;TZID=Test/Eastern:20261102T110000
RRULE:FREQ=WEEKLY;COUNT=5
EXDATE;TZID=Test/Eastern:20261116T100000
SUMMARY:Standup
END:VEVENT
BEGIN:VEVENT
UID:a
RECURRENCE-ID;TZID=Test/Eastern:20261109T100000
DTSTART;TZID=Test/Eastern:20261110T150000
DTEND;TZID=Test/Eastern:20261110T153000
SUMMARY:Standup (moved)
END:VEVENT
BEGIN:VEVENT
UID:b
DTSTART:20261105T120000Z
DURATION:PT1H
SUMMARY:Lunch
END:VEVENT
BEGIN:VEVENT
UID:c
DTSTART;VALUE=DATE:19801112
RRULE:FREQ=YEARLY
SUMMARY:Birthday
END:VEVENT
BEGIN:VTODO
UID:d
DTSTART:20261103T090000
DUE:20261103T170000
RRULE:FREQ=DAILY;COUNT=2
SUMMARY:Review
END:VTODO
BEGIN:VEVENT
UID:f
RECURRENCE-ID:20261119T080000Z
DTSTART:20261120T080000Z
SUMMARY:Orphan
END:VEVENT
BEGIN:VEVENT
UID:g
SUMMARY:no start
END:VEVENT
END:VCALENDAR`

func occurList(t *testing.T, cal *Component, from, to time.Time, opt *ExpandOptions) (out []string, errs []error) {
	t.Helper()
	for oc, err := range Occurrences(cal, from, to, opt) {
		if err != nil {
			errs = append(errs, err)
			continue
		}
		s := oc.Component.Get("SUMMARY").Text() + " " + oc.Start.Time.UTC().Format("Jan 2 15:04") + "-" + oc.End.Time.UTC().Format("Jan 2 15:04")
		if !oc.RecurrenceID.Time.Equal(oc.Start.Time) {
			s += " rid " + oc.RecurrenceID.Time.UTC().Format("Jan 2 15:04")
		}
		out = append(out, s)
	}
	return out, errs
}

func TestOccurrences(t *testing.T) {
	cal := vtzParse(t, occurCal)
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	got, errs := occurList(t, cal, from, to, nil)
	want := []string{
		"Standup Nov 2 15:00-Nov 2 16:00",
		"Review Nov 3 09:00-Nov 3 17:00",
		"Review Nov 4 09:00-Nov 4 17:00",
		"Lunch Nov 5 12:00-Nov 5 13:00",
		"Standup (moved) Nov 10 20:00-Nov 10 20:30 rid Nov 9 15:00",
		"Birthday Nov 12 00:00-Nov 13 00:00",
		"Orphan Nov 20 08:00-Nov 20 08:00 rid Nov 19 08:00",
		"Standup Nov 23 15:00-Nov 23 16:00",
		"Standup Nov 30 15:00-Nov 30 16:00",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "SOMETIMES") {
		t.Errorf("errors: %v", errs)
	}

	// Overlap: Lunch started before from and is still on; the floating
	// to-do is read in New York.
	ny := rruleNY(t)
	got, _ = occurList(t, cal, time.Date(2026, 11, 5, 12, 30, 0, 0, time.UTC), time.Date(2026, 11, 5, 15, 0, 0, 0, time.UTC), &ExpandOptions{Floating: ny})
	if strings.Join(got, ",") != "Lunch Nov 5 12:00-Nov 5 13:00" {
		t.Errorf("overlap: %v", got)
	}
	got, _ = occurList(t, cal, time.Date(2026, 11, 3, 13, 30, 0, 0, time.UTC), time.Date(2026, 11, 3, 14, 30, 0, 0, time.UTC), &ExpandOptions{Floating: ny})
	if strings.Join(got, ",") != "Review Nov 3 09:00-Nov 3 17:00" {
		t.Errorf("floating in New York: %v", got)
	}

	// One component on its own; stopping early.
	n := 0
	for oc, err := range Occurrences(cal.Components[2], from, time.Time{}, &ExpandOptions{Resolve: ZoneResolver(cal)}) {
		if err != nil || oc.Component != cal.Components[2] {
			t.Fatal(oc, err)
		}
		if n++; n == 3 {
			break
		}
	}
	if n != 3 {
		t.Errorf("stopped after %d", n)
	}
}

func TestOccurrencesLimits(t *testing.T) {
	cal := vtzParse(t, strings.Replace(occurCal, "RRULE:FREQ=YEARLY", "RRULE:FREQ=DAILY", 1))
	var err error
	n := 0
	for _, e := range Occurrences(cal, time.Time{}, time.Time{}, &ExpandOptions{MaxOccurrences: 50}) {
		if e != nil {
			err = e
		}
		n++
	}
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxOccurrences: %v after %d", err, n)
	}
	// A hostile rule fails the whole iteration with ErrTooLarge.
	cal = vtzParse(t, strings.Replace(occurCal, "RRULE:FREQ=YEARLY", "RRULE:FREQ=YEARLY;BYHOUR=1;BYMINUTE=1,2;BYMONTH=2;BYMONTHDAY=30", 1))
	err = nil
	for _, e := range Occurrences(cal, time.Time{}, time.Time{}, &ExpandOptions{MaxSteps: 5000}) {
		if e != nil {
			err = e
		}
	}
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxSteps: %v", err)
	}
	// An unknown TZID is that component's error only.
	cal = vtzParse(t, strings.ReplaceAll(occurCal, "TZID=Test/Eastern", "TZID=No/Such_Zone"))
	got, errs := occurList(t, cal, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), nil)
	if len(errs) != 2 || len(got) != 5 {
		t.Errorf("unknown zone: %d occurrences, errors %v", len(got), errs)
	}
}

// Of two overrides of one instance the higher SEQUENCE wins; a bad
// override yields its error and the master's other instances stay.
func TestOccurrencesOverrideSequenceAndErrors(t *testing.T) {
	const data = "BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\nUID:m\nDTSTART:20260105T100000Z\nRRULE:FREQ=DAILY;COUNT=4\nSUMMARY:master\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nUID:m\nSEQUENCE:2\nRECURRENCE-ID:20260106T100000Z\nDTSTART:20260106T120000Z\nSUMMARY:seq2\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nUID:m\nSEQUENCE:1\nRECURRENCE-ID:20260106T100000Z\nDTSTART:20260106T110000Z\nSUMMARY:seq1\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nUID:m\nRECURRENCE-ID:20260107T100000Z\nDTSTART;TZID=No/Such:20260107T120000\nSUMMARY:badzone\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nUID:m\nRECURRENCE-ID:2026-01-08\nDTSTART:20260108T120000Z\nSUMMARY:badrid\nEND:VEVENT\n" +
		"END:VCALENDAR\n"
	cals, err := Parse([]byte(strings.ReplaceAll(data, "\n", "\r\n")), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got, errs []string
	for oc, err := range Occurrences(cals[0], time.Time{}, time.Time{}, nil) {
		if err != nil {
			errs = append(errs, oc.Component.Get("SUMMARY").Value)
			continue
		}
		got = append(got, oc.Start.Time.UTC().Format("02T15")+" "+oc.Component.Get("SUMMARY").Value)
	}
	if s := strings.Join(got, ", "); s != "05T10 master, 06T12 seq2, 08T10 master" {
		t.Errorf("occurrences: %s", s)
	}
	if s := strings.Join(errs, ", "); s != "badrid, badzone" {
		t.Errorf("errors from: %s", s)
	}
}
