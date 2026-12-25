package ics_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/ics"
)

// occLines expands a calendar made of the given events and returns one
// line per occurrence: start, end, SUMMARY and, when it differs from the
// start, the RECURRENCE-ID.
func occLines(t *testing.T, from, to time.Time, events ...string) []string {
	t.Helper()
	data := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n"
	for _, e := range events {
		data += "BEGIN:VEVENT\r\nUID:r\r\n" + strings.ReplaceAll(strings.TrimSpace(e), "\n", "\r\n") + "\r\nEND:VEVENT\r\n"
	}
	cals, err := ics.Parse([]byte(data+"END:VCALENDAR\r\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	format := func(x ics.Time) string {
		switch {
		case x.Date:
			return x.Time.Format("01-02")
		case x.Floating:
			return x.Time.Format("01-02T15:04")
		}
		return x.Time.Format("01-02T15:04 MST")
	}
	var out []string
	last := int64(-1 << 62)
	for oc, err := range ics.Occurrences(cals[0], from, to, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if u := oc.Start.Time.Unix(); u < last {
			t.Errorf("out of order at %v", oc.Start.Time)
		} else {
			last = u
		}
		s := format(oc.Start) + " " + format(oc.End) + " " + oc.Component.Get("SUMMARY").Text()
		if !oc.RecurrenceID.Time.Equal(oc.Start.Time) {
			s += " (was " + format(oc.RecurrenceID) + ")"
		}
		out = append(out, s)
	}
	return out
}

func checkLines(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func utc(month time.Month, day int) time.Time {
	return time.Date(2027, month, day, 0, 0, 0, 0, time.UTC)
}

// The move is on the wall clock: 09:00 moved to 11:00 stays at 11:00
// after the clocks change. A later override takes over, one for a single
// instance still replaces it, and EXDATE names original starts.
func TestThisAndFuture(t *testing.T) {
	master := `
DTSTART;TZID=Europe/Berlin:20270315T090000
DURATION:PT1H
RRULE:FREQ=WEEKLY;COUNT=7
EXDATE;TZID=Europe/Berlin:20270405T090000
SUMMARY:a`
	later := `
RECURRENCE-ID;TZID=Europe/Berlin;RANGE=THISANDFUTURE:20270322T090000
DTSTART;TZID=Europe/Berlin:20270322T110000
DURATION:PT2H
SUMMARY:b`
	one := `
RECURRENCE-ID;TZID=Europe/Berlin:20270412T090000
DTSTART;TZID=Europe/Berlin:20270413T150000
DURATION:PT30M
SUMMARY:one`
	last := `
RECURRENCE-ID;TZID=Europe/Berlin;RANGE=thisandfuture:20270419T090000
DTSTART;TZID=Europe/Berlin:20270417T080000
DURATION:PT15M
SUMMARY:c`
	want := []string{
		"03-15T09:00 CET 03-15T10:00 CET a",
		"03-22T11:00 CET 03-22T13:00 CET b (was 03-22T09:00 CET)",
		"03-29T11:00 CEST 03-29T13:00 CEST b (was 03-29T09:00 CEST)",
		"04-13T15:00 CEST 04-13T15:30 CEST one (was 04-12T09:00 CEST)",
		"04-17T08:00 CEST 04-17T08:15 CEST c (was 04-19T09:00 CEST)",
		"04-24T08:00 CEST 04-24T08:15 CEST c (was 04-26T09:00 CEST)",
	}
	// The order of the components doesn't matter.
	checkLines(t, occLines(t, utc(3, 1), utc(6, 1), master, later, one, last), want...)
	checkLines(t, occLines(t, utc(3, 1), utc(6, 1), last, one, later, master), want...)
	// A window finds moved instances by where they are now.
	checkLines(t, occLines(t, utc(4, 24), utc(4, 25), master, later, one, last), want[5])
	checkLines(t, occLines(t, utc(3, 29), utc(3, 30), master, later, one, last), want[2])
	checkLines(t, occLines(t, utc(4, 19), utc(5, 1), master, later, one, last), want[5])
}

// Instances moved far from their starts are found in a window far from
// those, both ways, with no COUNT to walk from.
func TestThisAndFutureFarMove(t *testing.T) {
	master := `
DTSTART:20270101T090000Z
DURATION:PT1H
RRULE:FREQ=DAILY
SUMMARY:a`
	ahead := `
RECURRENCE-ID;RANGE=THISANDFUTURE:20270110T090000Z
DTSTART:20270410T090000Z
DURATION:PT1H
SUMMARY:b`
	checkLines(t, occLines(t, utc(7, 1), utc(7, 2), master, ahead),
		"07-01T09:00 UTC 07-01T10:00 UTC b (was 04-02T09:00 UTC)")
	checkLines(t, occLines(t, utc(3, 1), utc(3, 2), master, ahead))
	back := `
RECURRENCE-ID;RANGE=THISANDFUTURE:20270601T090000Z
DTSTART:20270301T090000Z
DURATION:PT1H
SUMMARY:b`
	checkLines(t, occLines(t, utc(3, 2), utc(3, 3), master, back),
		"03-02T09:00 UTC 03-02T10:00 UTC a",
		"03-02T09:00 UTC 03-02T10:00 UTC b (was 06-02T09:00 UTC)")
}

func TestThisAndFutureKinds(t *testing.T) {
	// All-day, moved a day later.
	checkLines(t, occLines(t, utc(1, 1), utc(2, 1), `
DTSTART;VALUE=DATE:20270104
RRULE:FREQ=WEEKLY;COUNT=3
SUMMARY:a`, `
RECURRENCE-ID;VALUE=DATE;RANGE=THISANDFUTURE:20270111
DTSTART;VALUE=DATE:20270112
DTEND;VALUE=DATE:20270114
SUMMARY:b`),
		"01-04 01-05 a",
		"01-12 01-14 b (was 01-11)",
		"01-19 01-21 b (was 01-18)")
	// All-day that becomes a time in a zone.
	checkLines(t, occLines(t, utc(1, 1), utc(2, 1), `
DTSTART;VALUE=DATE:20270104
RRULE:FREQ=WEEKLY;COUNT=2
SUMMARY:a`, `
RECURRENCE-ID;VALUE=DATE;RANGE=THISANDFUTURE:20270104
DTSTART;TZID=America/New_York:20270105T140000
DURATION:PT1H
SUMMARY:b`),
		"01-05T14:00 EST 01-05T15:00 EST b (was 01-04)",
		"01-12T14:00 EST 01-12T15:00 EST b (was 01-11)")
	// Floating.
	checkLines(t, occLines(t, utc(1, 1), utc(2, 1), `
DTSTART:20270104T090000
RRULE:FREQ=DAILY;COUNT=3
SUMMARY:a`, `
RECURRENCE-ID;RANGE=THISANDFUTURE:20270105T090000
DTSTART:20270105T073000
SUMMARY:b`),
		"01-04T09:00 01-04T09:00 a",
		"01-05T07:30 01-05T07:30 b (was 01-05T09:00)",
		"01-06T07:30 01-06T07:30 b (was 01-06T09:00)")
	// A RECURRENCE-ID and DTSTART written in UTC, as some servers do,
	// still move on the series' wall clock.
	checkLines(t, occLines(t, utc(3, 1), utc(5, 1), `
DTSTART;TZID=Europe/Berlin:20270322T090000
RRULE:FREQ=WEEKLY;COUNT=3
SUMMARY:a`, `
RECURRENCE-ID;RANGE=THISANDFUTURE:20270322T080000Z
DTSTART:20270322T090000Z
SUMMARY:b`),
		"03-22T09:00 UTC 03-22T09:00 UTC b (was 03-22T08:00 UTC)", // as written
		"03-29T10:00 CEST 03-29T10:00 CEST b (was 03-29T09:00 CEST)",
		"04-05T10:00 CEST 04-05T10:00 CEST b (was 04-05T09:00 CEST)")
}

// Instances moved into a daylight saving gap go forward by it, past ones
// after them, and are still yielded in order.
func TestThisAndFutureIntoGap(t *testing.T) {
	got := occLines(t, utc(3, 27), utc(3, 29), `
DTSTART;TZID=Europe/Berlin:20270327T000000
RRULE:FREQ=MINUTELY;INTERVAL=30
SUMMARY:a`, `
RECURRENCE-ID;TZID=Europe/Berlin;RANGE=THISANDFUTURE:20270327T000000
DTSTART;TZID=Europe/Berlin:20270327T000500
SUMMARY:b`)
	var gap []string
	for _, s := range got {
		if strings.HasPrefix(s, "03-28T03:") {
			gap = append(gap, s)
		}
	}
	// 02:05 and 02:35 don't exist and go to 03:05 and 03:35.
	checkLines(t, gap,
		"03-28T03:05 CEST 03-28T03:05 CEST b (was 03-28T03:00 CEST)",
		"03-28T03:35 CEST 03-28T03:35 CEST b (was 03-28T03:30 CEST)")
}

// What the range does not reach, and what it costs.
func TestThisAndFutureLimits(t *testing.T) {
	// No master: the override stands alone.
	override := `
RECURRENCE-ID;RANGE=THISANDFUTURE:20270105T090000Z
DTSTART:20270105T100000Z
SUMMARY:b`
	checkLines(t, occLines(t, utc(1, 1), utc(2, 1), override),
		"01-05T10:00 UTC 01-05T10:00 UTC b (was 01-05T09:00 UTC)")
	// THISANDPRIOR and an override without DTSTART reach one instance.
	master := `
DTSTART:20270104T090000Z
RRULE:FREQ=DAILY;COUNT=3
SUMMARY:a`
	checkLines(t, occLines(t, utc(1, 1), utc(2, 1), master, strings.Replace(override, "FUTURE", "PRIOR", 1)),
		"01-04T09:00 UTC 01-04T09:00 UTC a",
		"01-05T10:00 UTC 01-05T10:00 UTC b (was 01-05T09:00 UTC)",
		"01-06T09:00 UTC 01-06T09:00 UTC a")
	checkLines(t, occLines(t, utc(1, 1), utc(2, 1), master, `
RECURRENCE-ID;RANGE=THISANDFUTURE:20270105T090000Z
SUMMARY:b`),
		"01-04T09:00 UTC 01-04T09:00 UTC a",
		"01-06T09:00 UTC 01-06T09:00 UTC a")

	// Many ranges over a counted rule make many walks, which MaxSteps
	// bounds.
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:r\r\nDTSTART:20000101T000000Z\r\nRRULE:FREQ=SECONDLY;COUNT=1000000\r\nEND:VEVENT\r\n")
	for i := range 2000 {
		at := time.Date(2000, 1, 1, 0, i*5, 0, 0, time.UTC).Format("20060102T150405Z")
		fmt.Fprintf(&b, "BEGIN:VEVENT\r\nUID:r\r\nRECURRENCE-ID;RANGE=THISANDFUTURE:%s\r\nDTSTART:%s\r\nEND:VEVENT\r\n", at, at)
	}
	b.WriteString("END:VCALENDAR\r\n")
	cals, err := ics.Parse([]byte(b.String()), nil)
	if err != nil {
		t.Fatal(err)
	}
	var last error
	for _, err := range ics.Occurrences(cals[0], utc(1, 1), utc(2, 1), nil) {
		last = err
	}
	if !errors.Is(last, ics.ErrTooLarge) {
		t.Errorf("got %v, want ErrTooLarge", last)
	}
}
