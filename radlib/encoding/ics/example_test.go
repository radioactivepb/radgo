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
