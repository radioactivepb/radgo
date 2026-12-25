// Package ics reads and writes iCalendar files (RFC 5545), the .ics
// format of calendar invitations, exports and subscriptions.
//
// A file is a tree of Components (VCALENDAR holding VEVENT, VTODO,
// VJOURNAL, VFREEBUSY and VTIMEZONE, which in turn hold VALARM or
// STANDARD and DAYLIGHT) with Properties and their Params. The tree is
// generic: reading a file and writing it back keeps components,
// properties and values the package does not interpret, including
// X- extensions. Property has helpers for the value types an app needs:
// TEXT (Text, Values), DATE and DATE-TIME (Time, Times) and DURATION
// (Duration), with TimeProperty and DurationProperty to build them.
//
//	cals, err := ics.Parse(data, nil)
//	if err != nil {
//		return err
//	}
//	for _, ev := range cals[0].Subs("VEVENT") {
//		start, err := ev.Get("DTSTART").Time(nil)
//		if err != nil {
//			continue
//		}
//		fmt.Println(ev.Get("SUMMARY").Text(), start.Time.Format(time.RFC3339))
//	}
//
// Writing:
//
//	cal := ics.New("-//Example Corp//Planner 1.0//EN")
//	ev := &ics.Component{Name: "VEVENT"}
//	ev.AddText("UID", "42@example.com")
//	ev.AddText("SUMMARY", "Lunch, with; friends")
//	ev.Add(ics.TimeProperty("DTSTART", ics.Time{Time: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)}))
//	ev.Add(ics.DurationProperty("DURATION", time.Hour))
//	cal.AddComponent(ev)
//	_, err := cal.WriteTo(w)
//
// Reading undoes line folding (lines may be folded in the middle of a
// UTF-8 sequence) and RFC 6868 parameter escapes. Property.Value keeps
// TEXT backslash escapes so structured values can still be split; Text
// and Values remove them. Writing folds lines at 75 octets without
// splitting a UTF-8 sequence, quotes parameter values where RFC 5545
// requires it, and ends every line with CRLF.
//
// # Recurrence
//
// Occurrences expands the events, to-dos and journal entries of a
// calendar into the instances that overlap a time window, in order:
// RRULE, RDATE and EXDATE make the recurrence set, and components with a
// RECURRENCE-ID replace the instance they name, or with
// RANGE=THISANDFUTURE that one and the later ones. TZIDs resolve through
// the calendar's VTIMEZONE components (TimeZone turns one into a
// time.Location) and then time.LoadLocation; ZoneResolver gives the same
// resolver for Property.Time. Rule is a typed RRULE (ParseRule, String)
// for apps that offer "repeat every second Tuesday", and Recurrence
// expands a DTSTART with rules and dates without a Component.
//
//	for oc, err := range ics.Occurrences(cal, from, to, nil) {
//		if err != nil {
//			continue // one bad component; limits end the loop
//		}
//		fmt.Println(oc.Start.Time, oc.Component.Get("SUMMARY").Text())
//	}
//
// Rules repeat in local time across daylight saving changes, in the
// Gregorian calendar only (no RFC 7529 RSCALE). A local time a rule
// makes in a daylight saving gap does not exist and is left out, not
// counted toward COUNT (RFC 5545 3.3.10): FREQ=HOURLY from midnight on
// the day New York goes from 02:00 to 03:00 gives 00:00, 01:00, 03:00.
// A time that occurs twice is the first. A DTSTART, RDATE, EXDATE or
// RECURRENCE-ID written in a gap moves forward by the gap (3.3.5), and
// a series starting in a gap keeps its written time on later days. The
// moved DTSTART still counts as the first instance toward COUNT, a rule
// time at the same instant is the same instance, and rule times between
// the written and the moved start come first: FREQ=MINUTELY;INTERVAL=30;
// COUNT=6 from 02:30 that day gives 03:00, 03:30, 04:00, 04:30, 05:00,
// 05:30. Expansion work is bounded (ExpandOptions.MaxSteps and MaxOccurrences), so hostile rules
// such as FREQ=SECONDLY with every BYxxx value end with ErrTooLarge
// instead of running for hours; a window far from DTSTART is reached
// without walking there unless the rule has a COUNT.
//
// Not supported: EXRULE, the PERIOD value type outside RDATE, and the
// vCard-style encodings of iCalendar 1.0 (vCalendar). Parse refuses a
// file with a line it cannot read rather than skip the line. A TZID that
// has no VTIMEZONE and is not in the system's zone database, such as a
// Windows zone name, is an error unless ExpandOptions.Resolve knows it.
//
// Every limit on untrusted input has a DefaultMax constant and an
// Options or ExpandOptions field; going over one returns an error
// wrapping ErrTooLarge.
//
// # Status
//
// Experimental: the shapes of Time and Rule changed shortly before radgo
// 1.0, and no app has used them; the one package that uses this one,
// net/webdav/caldav, is experimental too.
//
// Behaviour is checked against libical 3.0.17. Of the 164 .ics files in
// the tests of the Python icalendar library 7.3.3, Parse reads 149 and
// refuses 15 that are malformed (libical skips their bad lines).
// VTIMEZONEs libical makes for 312 IANA zones give the same offsets,
// 1971 to 2037. Of 12000 random rules of the shapes calendar apps write,
// 99 expand differently, all WEEKLY ones where libical leaves out the
// first week.
//
// Recurrence expansion also passes every example of RFC 5545 3.8.5.3
// and agrees with python-dateutil 2.9.0 on 400 random rules
// (testdata/rrule-dateutil.txt) and on all but 2 of a further 2500, both
// dateutil errors (BYWEEKNO near the turn of a year); it differs from
// dateutil on purpose where dateutil departs from RFC 5545: BYDAY mixing
// plain and numbered weekdays is a union, and WEEKLY BYSETPOS counts the
// whole first week.
//
// Overrides are compared with python recurring-ical-events 3.10.3: of
// 8000 random calendars with RANGE=THISANDFUTURE, 7992 give the same
// instances, and the others differ only in the end of an instance across
// a clock change, where this package adds a DURATION's hours exactly
// (3.3.6). Also on the .ics files in the tests of that library, ical.js,
// node-ical, golang-ical and go-ical, among them exports of Google,
// Thunderbird, Exchange, Outlook, Evolution and DAVx5. Known differences
// there, on purpose: a VTIMEZONE is believed even where the system knows
// the zone better, so one that starts after an event gives it the offset
// from before its first rule (pass a Resolve that tries
// time.LoadLocation first to prefer the system's); a DTSTART that the
// rule does not make is still an instance; an override is listed even
// when an EXDATE names its instance; and X-WR-TIMEZONE is not read. No
// files from a user's own accounts have been tried.
package ics

import (
	"errors"
	"strconv"
	"strings"
)

// Errors returned by the package. Errors about limits wrap ErrTooLarge.
var (
	// ErrTooLarge means the input went over one of the Options limits.
	ErrTooLarge = errors.New("ics: input too large")
	// ErrNoProperty is returned by the Property value helpers when
	// called on a nil property.
	ErrNoProperty = errors.New("ics: no such property")
)

// SyntaxError reports a malformed line, or a component that does not
// end before the input does.
type SyntaxError struct {
	Line int    // 1-based physical line number where the problem was found
	Msg  string // what was wrong
}

func (e *SyntaxError) Error() string {
	return "ics: line " + strconv.Itoa(e.Line) + ": " + e.Msg
}

// Params holds a property's parameters. Keys are upper case; each key
// may have several values (a comma-separated list), in the order they
// appeared. Spaces around a value outside quotes are dropped, then
// quotes are removed and RFC 6868 escapes undone.
type Params map[string][]string

// Get returns the first value of the parameter key (any case), or "".
func (p Params) Get(key string) string {
	if v := p[strings.ToUpper(key)]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// Property is one content line, such as SUMMARY:Lunch or
// DTSTART;TZID=Europe/Berlin:20261214T120000.
type Property struct {
	// Name is the property name in upper case.
	Name string
	// Params holds the parameters; nil means none.
	Params Params
	// Value is the value as UTF-8 text with TEXT backslash escapes kept.
	// Use Text or Values to read a TEXT value.
	Value string
}

// Text returns Value as a TEXT value: \n and \N become a newline, and
// \\, \; and \, become the character. A nil property returns "".
func (p *Property) Text() string {
	if p == nil {
		return ""
	}
	return unescape(p.Value)
}

// Values splits a list value such as CATEGORIES on unescaped commas and
// unescapes each part. A nil property returns nil.
func (p *Property) Values() []string {
	if p == nil {
		return nil
	}
	f := splitRaw(p.Value, ',')
	for i := range f {
		f[i] = unescape(f[i])
	}
	return f
}

// EscapeText returns s escaped as an iCalendar TEXT value: backslash,
// semicolon and comma get a backslash and line breaks become \n. Use it
// to build Property.Value by hand; Component.AddText does it for you.
func EscapeText(s string) string {
	if !strings.ContainsAny(s, "\\;,\r\n") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\', ';', ',':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\r':
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			b.WriteString(`\n`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func unescape(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n', 'N':
			b.WriteByte('\n')
		default:
			b.WriteByte(s[i]) // \\ \; \, and unknown escapes keep the character
		}
	}
	return b.String()
}

// splitRaw splits s on sep where sep is not escaped by a backslash.
func splitRaw(s string, sep byte) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case sep:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// Component is a BEGIN/END block: a VCALENDAR, VEVENT, VTODO, VALARM,
// VTIMEZONE or any other. The zero value is an empty component with no
// name; set Name before writing. A Component is not safe for concurrent
// modification.
type Component struct {
	// Name is the component name in upper case, such as "VEVENT".
	Name string
	// Properties in file order.
	Properties []*Property
	// Components are the nested components in file order.
	Components []*Component
}

// New returns an empty VCALENDAR with VERSION:2.0 and the given PRODID
// (RFC 5545 requires both), such as "-//Example Corp//Planner 1.0//EN".
func New(prodID string) *Component {
	c := &Component{Name: "VCALENDAR"}
	c.AddText("PRODID", prodID)
	c.Add(&Property{Name: "VERSION", Value: "2.0"})
	return c
}

// Get returns the first property called name (any case), or nil.
func (c *Component) Get(name string) *Property {
	name = strings.ToUpper(name)
	for _, p := range c.Properties {
		if p.Name == name {
			return p
		}
	}
	return nil
}

// All returns every property called name (any case), in order.
func (c *Component) All(name string) []*Property {
	name = strings.ToUpper(name)
	var out []*Property
	for _, p := range c.Properties {
		if p.Name == name {
			out = append(out, p)
		}
	}
	return out
}

// Sub returns the first nested component called name (any case), or nil.
func (c *Component) Sub(name string) *Component {
	name = strings.ToUpper(name)
	for _, s := range c.Components {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// Subs returns every nested component called name (any case), in order.
func (c *Component) Subs(name string) []*Component {
	name = strings.ToUpper(name)
	var out []*Component
	for _, s := range c.Components {
		if s.Name == name {
			out = append(out, s)
		}
	}
	return out
}

// Add appends properties and returns c.
func (c *Component) Add(p ...*Property) *Component {
	c.Properties = append(c.Properties, p...)
	return c
}

// AddText appends a TEXT property, escaping text, and returns c.
func (c *Component) AddText(name, text string) *Component {
	return c.Add(&Property{Name: strings.ToUpper(name), Value: EscapeText(text)})
}

// AddComponent appends nested components and returns c.
func (c *Component) AddComponent(s ...*Component) *Component {
	c.Components = append(c.Components, s...)
	return c
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func truncate(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return s
}
