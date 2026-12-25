package ics

import (
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"
)

// failOnce returns its data, then err one time, then io.EOF.
type failOnce struct {
	data string
	err  error
}

func (r *failOnce) Read(p []byte) (int, error) {
	if r.data != "" {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	if err := r.err; err != nil {
		r.err = nil
		return 0, err
	}
	return 0, io.EOF
}

// A read error seen while looking for a folded line must not be lost: a
// stream cut off between calendars would look complete.
func TestDecodeKeepsReadError(t *testing.T) {
	boom := errors.New("boom")
	d := NewDecoder(&failOnce{data: "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n", err: boom}, nil)
	if c, err := d.Decode(); err != nil || c.Name != "VCALENDAR" {
		t.Fatalf("first: %v %v", c, err)
	}
	for range 2 {
		if _, err := d.Decode(); !errors.Is(err, boom) {
			t.Fatalf("after the calendar: %v, want boom", err)
		}
	}
}

// RFC 5545 3.3.5: a time in a daylight saving gap takes the offset from
// before the gap, and a time that occurs twice is the first.
func TestTimeInGapAndOverlap(t *testing.T) {
	for _, zone := range []string{"America/New_York", "Europe/Berlin", "Australia/Lord_Howe", "Europe/Dublin", "America/Havana"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Skip(err)
		}
		// Every transition of 2026, read half a step inside it.
		for at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).In(loc); ; {
			_, end := at.ZoneBounds()
			if end.IsZero() || end.Year() > 2026 {
				break
			}
			at = end
			_, before := end.Add(-time.Second).Zone()
			_, after := end.Zone()
			// The wall clock in the middle of the gap or the repeat.
			step := after - before
			wall := end.Unix() + int64(min(before, after)) + int64(max(step, -step)/2)
			v := time.Unix(wall, 0).UTC().Format("20060102T150405")
			want := wall - int64(before)
			p := &Property{Name: "DTSTART", Params: Params{"TZID": {zone}}, Value: v}
			got, err := p.Time(nil)
			if err != nil || got.Time.Unix() != want {
				t.Errorf("%s %s: Property.Time %v, %v, want %v", zone, v, got.Time, err, time.Unix(want, 0).In(loc))
			}
			direct, err := ParseDateTime(v, loc)
			if err != nil || direct.Unix() != want {
				t.Errorf("%s %s: ParseDateTime %v, %v, want %v", zone, v, direct, err, time.Unix(want, 0).In(loc))
			}
		}
	}
}

// A Rule built by hand with a huge Interval is an error, not a panic.
func TestHugeInterval(t *testing.T) {
	big := []int{math.MaxInt32, math.MaxInt, math.MaxInt/2 + 1}
	for f := Secondly; f <= Yearly; f++ {
		for _, iv := range big {
			r := Recurrence{Start: Time{Time: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}, Rules: []Rule{{Freq: f, Interval: iv}}}
			n := 0
			for _, err := range r.Between(time.Time{}, time.Time{}, nil) {
				if err == nil {
					n++
				} else if iv <= math.MaxInt32 {
					t.Errorf("%v %d: %v", f, iv, err)
				}
			}
			if n > 2000 {
				t.Errorf("%v %d: %d instances", f, iv, n)
			}
		}
	}
}

// RFC 5545 3.3.6: the days of a DURATION are calendar days and its time
// part is exact, across a change of clocks too.
func TestDurationDaysAndTime(t *testing.T) {
	cal := parseOne(t, "BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART;TZID=America/New_York:20260307T120000\n"+
		"DURATION:P1DT2H\nEND:VEVENT\nEND:VCALENDAR\n")
	var got []string
	for oc, err := range Occurrences(cal, time.Time{}, time.Time{}, nil) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, oc.End.Time.Format(time.RFC3339))
	}
	// Clocks go forward on 8 March: a day later is 12:00, two hours more 14:00.
	if strings.Join(got, " ") != "2026-03-08T14:00:00-04:00" {
		t.Errorf("end %v", got)
	}
}

// Some programs write RDATE or EXDATE with no value. It names no
// instance; it must not hide the event or spoil the zone.
func TestEmptyDateList(t *testing.T) {
	cal := parseOne(t, "BEGIN:VCALENDAR\nBEGIN:VTIMEZONE\nTZID:Own\nBEGIN:STANDARD\nDTSTART:19700101T000000\n"+
		"TZOFFSETFROM:+0100\nTZOFFSETTO:+0100\nRDATE:\nEND:STANDARD\nEND:VTIMEZONE\n"+
		"BEGIN:VEVENT\nDTSTART;TZID=Own:20260101T120000\nRRULE:FREQ=DAILY;COUNT=2\nEXDATE:\nRDATE:\nRDATE;VALUE=PERIOD:\nEND:VEVENT\nEND:VCALENDAR\n")
	n := 0
	for oc, err := range Occurrences(cal, time.Time{}, time.Time{}, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if _, off := oc.Start.Time.Zone(); off != 3600 {
			t.Errorf("offset %d", off)
		}
		n++
	}
	if n != 2 {
		t.Errorf("%d occurrences, want 2", n)
	}
}

// ZoneResolver must not read every VTIMEZONE again for each TZID: a
// calendar made with many of both took minutes to expand.
func TestZoneResolverReadsZonesOnce(t *testing.T) {
	cal := New("-//Example//test//EN")
	for i := range 2000 {
		z := &Component{Name: "VTIMEZONE"}
		// The escape makes each look at the TZID visible as an allocation.
		cal.AddComponent(z.AddText("TZID", "zone,"+strconv.Itoa(i)))
	}
	n := testing.AllocsPerRun(1, func() {
		resolve := ZoneResolver(cal)
		for i := range 100 {
			resolve("none-" + strconv.Itoa(i))
		}
	})
	if n > 20000 {
		t.Errorf("%.0f allocations for 100 names over 2000 zones", n)
	}
}

func parseOne(t *testing.T, s string) *Component {
	t.Helper()
	c, err := Parse([]byte(s), nil)
	if err != nil || len(c) != 1 {
		t.Fatal(c, err)
	}
	return c[0]
}

// The second of a repeated wall time cannot be written with a TZID
// (readers take the first), so TimeProperty writes it in UTC.
func TestTimePropertySecondOfRepeat(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	for _, at := range []time.Time{
		time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC).In(loc), // 02:30 CEST
		time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC).In(loc), // 02:30 CET
	} {
		p := TimeProperty("DTSTART", Time{Time: at})
		back, err := p.Time(nil)
		if err != nil || !back.Time.Equal(at) {
			t.Errorf("%v written as %v %s, read back %v %v", at, p.Params, p.Value, back.Time, err)
		}
	}
}
