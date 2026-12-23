package ics_test

import (
	"fmt"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/ics"
)

// Read the events of a calendar.
func ExampleParse() {
	const data = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//EN\r\n" +
		"BEGIN:VEVENT\r\nUID:1@example.com\r\nDTSTART:20261214T120000Z\r\nDURATION:PT1H\r\n" +
		"SUMMARY:Lunch\\, with friends\r\nBEGIN:VALARM\r\nTRIGGER:-PT15M\r\nACTION:DISPLAY\r\nEND:VALARM\r\nEND:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	cals, err := ics.Parse([]byte(data), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, ev := range cals[0].Subs("VEVENT") {
		start, _ := ev.Get("DTSTART").Time(nil)
		length, _ := ev.Get("DURATION").Duration()
		fmt.Println(ev.Get("SUMMARY").Text(), start.Format(time.RFC3339), length, len(ev.Subs("VALARM")))
	}
	// Output: Lunch, with friends 2026-12-14T12:00:00Z 1h0m0s 1
}

// Build and write a calendar.
func ExampleComponent_WriteTo() {
	cal := ics.New("-//Example Corp//Planner 1.0//EN")
	ev := &ics.Component{Name: "VEVENT"}
	ev.AddText("UID", "42@example.com")
	ev.Add(ics.TimeProperty("DTSTART", ics.Time{Time: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)}))
	ev.Add(ics.DurationProperty("DURATION", 90*time.Minute))
	ev.AddText("SUMMARY", "Lunch, with; friends")
	cal.AddComponent(ev)
	out, _ := cal.Bytes()
	fmt.Print(strings.ReplaceAll(string(out), "\r\n", "\n"))
	// Output:
	// BEGIN:VCALENDAR
	// PRODID:-//Example Corp//Planner 1.0//EN
	// VERSION:2.0
	// BEGIN:VEVENT
	// UID:42@example.com
	// DTSTART:20261214T120000Z
	// DURATION:PT1H30M
	// SUMMARY:Lunch\, with\; friends
	// END:VEVENT
	// END:VCALENDAR
}

// Build "every second Tuesday of the month" for a repeat picker, write
// it as an RRULE and preview the next dates.
func ExampleRule() {
	r := ics.Rule{Freq: ics.Monthly, ByDay: []ics.WeekdayNum{{N: 2, Day: time.Tuesday}}, Count: 3, WeekStart: time.Monday}
	fmt.Println(ics.RuleProperty("RRULE", r).Value)

	berlin := time.FixedZone("CET", 3600)
	rec := ics.Recurrence{Start: ics.Time{Time: time.Date(2027, 1, 12, 18, 30, 0, 0, berlin)}, Rules: []ics.Rule{r}}
	for t, err := range rec.Between(time.Time{}, time.Time{}, nil) {
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(t.Format("Mon Jan 2 15:04"))
	}
	// Output:
	// FREQ=MONTHLY;COUNT=3;BYDAY=2TU
	// Tue Jan 12 18:30
	// Tue Feb 9 18:30
	// Tue Mar 9 18:30
}

// Expand a DTSTART that the rule does not make: the start is in the set
// but COUNT counts only the rule's own instances, so COUNT=2 gives three.
func ExampleRecurrence() {
	start := time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC) // a Monday
	r := ics.Rule{Freq: ics.Weekly, ByDay: []ics.WeekdayNum{{Day: time.Tuesday}}, Count: 2, WeekStart: time.Monday}
	rec := ics.Recurrence{Start: ics.Time{Time: start}, Rules: []ics.Rule{r}}
	for t, err := range rec.Between(time.Time{}, time.Time{}, nil) {
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(t.Format("Mon Jan 2 15:04"))
	}
	// Output:
	// Mon Jan 4 09:00
	// Tue Jan 5 09:00
	// Tue Jan 12 09:00
}

// List the occurrences of a calendar's events in a window: a weekly
// event in a zone given by VTIMEZONE, one instance moved and one
// cancelled.
func ExampleOccurrences() {
	const data = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Example//EN\r\n" +
		"BEGIN:VTIMEZONE\r\nTZID:Office\r\n" +
		"BEGIN:STANDARD\r\nDTSTART:19701025T030000\r\nRRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU\r\nTZOFFSETFROM:+0200\r\nTZOFFSETTO:+0100\r\nTZNAME:CET\r\nEND:STANDARD\r\n" +
		"BEGIN:DAYLIGHT\r\nDTSTART:19700329T020000\r\nRRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU\r\nTZOFFSETFROM:+0100\r\nTZOFFSETTO:+0200\r\nTZNAME:CEST\r\nEND:DAYLIGHT\r\n" +
		"END:VTIMEZONE\r\n" +
		"BEGIN:VEVENT\r\nUID:sync@example.com\r\nDTSTART;TZID=Office:20270315T090000\r\nDURATION:PT30M\r\n" +
		"RRULE:FREQ=WEEKLY;BYDAY=MO\r\nEXDATE;TZID=Office:20270405T090000\r\nSUMMARY:Sync\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:sync@example.com\r\nRECURRENCE-ID;TZID=Office:20270329T090000\r\n" +
		"DTSTART;TZID=Office:20270330T140000\r\nDURATION:PT30M\r\nSUMMARY:Sync (moved)\r\nEND:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	cals, err := ics.Parse([]byte(data), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	from := time.Date(2027, 3, 15, 0, 0, 0, 0, time.UTC)
	for oc, err := range ics.Occurrences(cals[0], from, from.AddDate(0, 0, 29), nil) {
		if err != nil {
			fmt.Println(err)
			continue
		}
		fmt.Println(oc.Start.Format("Mon Jan 2 15:04 MST"), oc.Component.Get("SUMMARY").Text())
	}
	// Output:
	// Mon Mar 15 09:00 CET Sync
	// Mon Mar 22 09:00 CET Sync
	// Tue Mar 30 14:00 CEST Sync (moved)
	// Mon Apr 12 09:00 CEST Sync
}
