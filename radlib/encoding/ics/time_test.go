package ics_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/ics"
)

func starts(t *testing.T, rec ics.Recurrence, layout string) string {
	t.Helper()
	var out []string
	for x, err := range rec.Between(time.Time{}, time.Time{}, nil) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, x.Time.Format(layout))
	}
	return strings.Join(out, " ")
}

// A date or floating time that a caller builds in its own zone means the
// reading it shows there, not the instant.
func TestCallerBuiltDateAndFloating(t *testing.T) {
	for _, off := range []int{-11 * 3600, -5 * 3600, 3600, 14 * 3600} {
		zone := time.FixedZone("x", off)
		daily := []ics.Rule{{Freq: ics.Daily, Count: 2}}
		date := ics.Recurrence{Start: ics.Time{Time: time.Date(2027, 1, 1, 0, 0, 0, 0, zone), Date: true}, Rules: daily}
		if got, want := starts(t, date, "01-02"), "01-01 01-02"; got != want {
			t.Errorf("date at offset %d: %s, want %s", off, got, want)
		}
		float := ics.Recurrence{
			Start: ics.Time{Time: time.Date(2027, 1, 1, 12, 0, 0, 0, zone), Floating: true}, Rules: daily,
			Exceptions: []ics.Time{{Time: time.Date(2027, 1, 2, 12, 0, 0, 0, zone), Floating: true}},
		}
		if got, want := starts(t, float, "01-02T15:04"), "01-01T12:00"; got != want {
			t.Errorf("floating at offset %d: %s, want %s", off, got, want)
		}
	}
}

// RFC 5545 3.8.5.3 shows WKST changing the result; the zero WeekStart
// is its default, Monday.
func TestWeekStart(t *testing.T) {
	start := ics.Time{Time: time.Date(1997, 8, 5, 9, 0, 0, 0, time.UTC)}
	r := ics.Rule{Freq: ics.Weekly, Interval: 2, Count: 4, ByDay: []ics.WeekdayNum{{Day: time.Tuesday}, {Day: time.Sunday}}}
	for _, c := range []struct {
		week ics.WeekStart
		want string
		text string
	}{
		{0, "05 10 19 24", ""},
		{ics.WeekStartOn(time.Monday), "05 10 19 24", ""},
		{ics.WeekStartOn(time.Sunday), "05 17 19 31", ";WKST=SU"},
	} {
		r.WeekStart = c.week
		if got := starts(t, ics.Recurrence{Start: start, Rules: []ics.Rule{r}}, "02"); got != c.want {
			t.Errorf("WKST %v: %s, want %s", c.week, got, c.want)
		}
		text := "FREQ=WEEKLY;COUNT=4;INTERVAL=2;BYDAY=TU,SU" + c.text
		if got := r.String(); got != text {
			t.Errorf("String: %s, want %s", got, text)
		}
		back, err := ics.ParseRule(text)
		if err != nil || back.WeekStart != c.week {
			t.Errorf("ParseRule(%s): %v %v", text, back.WeekStart, err)
		}
	}
	for d := time.Sunday; d <= time.Saturday; d++ {
		w := ics.WeekStartOn(d)
		if w.Weekday() != d || w.String() != strings.ToUpper(d.String()[:2]) {
			t.Errorf("WeekStartOn(%v) = %v, %v", d, w.Weekday(), w)
		}
	}
	for _, w := range []ics.WeekStart{ics.WeekStartOn(-1), ics.WeekStartOn(7), 200} {
		r.WeekStart = w
		if w.Weekday() != -1 || w.String() != "" || r.Validate() == nil {
			t.Errorf("WeekStart(%d) is accepted", uint8(w))
		}
	}
}

// JSON keeps what kind of value a Time is. (With time.Time embedded, its
// MarshalJSON took over and dropped Date and Floating.)
func TestTimeJSON(t *testing.T) {
	for _, in := range []ics.Time{
		{Time: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), Date: true},
		{Time: time.Date(2027, 1, 1, 12, 30, 0, 0, time.UTC), Floating: true},
		{Time: time.Date(2027, 1, 1, 12, 30, 0, 0, time.UTC)},
		{},
	} {
		b, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		var out ics.Time
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
		if out.Date != in.Date || out.Floating != in.Floating || !out.Time.Equal(in.Time) || out.IsZero() != in.IsZero() {
			t.Errorf("%s reads back as %+v, was %+v", b, out, in)
		}
	}
}
