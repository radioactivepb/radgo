package ics_test

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/encoding/ics"
)

// An RDATE period gives its instance its own end, written either way,
// also in a window that only its end reaches.
func TestRDatePeriodEnds(t *testing.T) {
	master := `
DTSTART;TZID=Europe/Berlin:20270104T120000
DURATION:PT1H
RDATE;TZID=Europe/Berlin;VALUE=PERIOD:20270105T150000/PT2H,20270106T150000/20270108T150000
SUMMARY:a`
	checkLines(t, occLines(t, utc(1, 1), utc(2, 1), master),
		"01-04T12:00 CET 01-04T13:00 CET a",
		"01-05T15:00 CET 01-05T17:00 CET a",
		"01-06T15:00 CET 01-08T15:00 CET a")
	checkLines(t, occLines(t, utc(1, 8), utc(1, 9), master),
		"01-06T15:00 CET 01-08T15:00 CET a")
	cals, err := ics.Parse([]byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nDTSTART:20270104T120000Z\r\n"+
		"RDATE;VALUE=PERIOD:20270105T120000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range ics.Occurrences(cals[0], utc(1, 1), utc(2, 1), nil) {
		if err == nil || !strings.Contains(err.Error(), "PERIOD") {
			t.Errorf("period without an end: %v", err)
		}
		break
	}
}

// Thunderbird and others write to-dos that have a DUE and no DTSTART.
func TestToDoWithOnlyDue(t *testing.T) {
	data := "BEGIN:VCALENDAR\r\n" +
		"BEGIN:VTODO\r\nUID:1\r\nDUE:20270105T090000Z\r\nSUMMARY:once\r\nEND:VTODO\r\n" +
		"BEGIN:VTODO\r\nUID:2\r\nDUE;VALUE=DATE:20270104\r\nRRULE:FREQ=WEEKLY;COUNT=2\r\nSUMMARY:weekly\r\nEND:VTODO\r\n" +
		"BEGIN:VTODO\r\nUID:3\r\nSUMMARY:whenever\r\nEND:VTODO\r\n" +
		"BEGIN:VJOURNAL\r\nUID:4\r\nDUE:20270105T090000Z\r\nEND:VJOURNAL\r\n" +
		"END:VCALENDAR\r\n"
	cals, err := ics.Parse([]byte(data), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for oc, err := range ics.Occurrences(cals[0], utc(1, 1), utc(2, 1), nil) {
		if err != nil {
			t.Fatal(err)
		}
		if !oc.End.Time.Equal(oc.Start.Time) {
			t.Errorf("a length: %v to %v", oc.Start.Time, oc.End.Time)
		}
		got = append(got, oc.Start.Time.Format("01-02T15:04")+" "+oc.Component.Get("SUMMARY").Text())
	}
	checkLines(t, got, "01-04T00:00 weekly", "01-05T09:00 once", "01-11T00:00 weekly")
}

// An empty RRULE and a ";" too many, both found in files programs wrote,
// no longer cost the event.
func TestEmptyRuleAndPart(t *testing.T) {
	checkLines(t, occLines(t, utc(1, 1), utc(2, 1), "DTSTART:20270104T090000Z\nRRULE:\nSUMMARY:a"),
		"01-04T09:00 UTC 01-04T09:00 UTC a")
	checkLines(t, occLines(t, utc(1, 1), utc(2, 1), "DTSTART:20270104T090000Z\nRRULE:FREQ=DAILY;;COUNT=2;\nSUMMARY:a"),
		"01-04T09:00 UTC 01-04T09:00 UTC a",
		"01-05T09:00 UTC 01-05T09:00 UTC a")
	for _, s := range []string{"", ";", " ; "} {
		if _, err := ics.ParseRule(s); err == nil {
			t.Errorf("ParseRule(%q) took a rule without FREQ", s)
		}
	}
}
