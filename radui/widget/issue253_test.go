package widget

import (
	"testing"
	"time"
	_ "time/tzdata" // the zones below, on a machine without a zone database

	"git.radon.win/radon/radgo/radui/window"
)

// Days whose clocks go forward over midnight, so that they have no
// 00:00. For the first four time.Date gives 23:00 on the day before;
// for Asia/Beirut it gives 01:00 on the day.
var issue253Gaps = []struct {
	zone string
	y    int
	m    time.Month
	d    int
}{
	{"America/Havana", 2024, 3, 10},
	{"America/Santiago", 2024, 9, 8},
	{"America/Sao_Paulo", 2018, 11, 4},
	{"America/Asuncion", 2017, 10, 1}, // the first of a month
	{"Asia/Beirut", 2022, 3, 27},
	{"America/Havana", 2026, 3, 8},
	{"America/Santiago", 2026, 9, 6},
}

// A Calendar must show, choose and step over a day that has no
// midnight like any other day (#253).
func TestIssue253CalendarNoMidnight(t *testing.T) {
	for _, c := range issue253Gaps {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		name := c.zone + " " + time.Date(c.y, c.m, c.d, 12, 0, 0, 0, time.UTC).Format(time.DateOnly)
		if m := time.Date(c.y, c.m, c.d, 0, 0, 0, 0, loc); m.Day() == c.d && m.Hour() == 0 {
			if c.y < 2025 {
				t.Errorf("%s has a midnight: the test does not test what it means to", name)
			}
			continue // a later year's rule has changed
		}
		noon := time.Date(c.y, c.m, c.d, 12, 0, 0, 0, loc)
		cal := NewCalendar(noon, nil)
		cal.Locale = "en-US"

		// The chosen day is the day asked for, at its first instant.
		got := cal.Selected()
		if !sameDay(got, noon) {
			t.Errorf("%s: SetSelected chose %v", name, got)
		}
		if before := got.Add(-time.Second); sameDay(before, noon) || got.Sub(before) != time.Second {
			t.Errorf("%s: the chosen day %v is not at its first instant", name, got)
		}
		if y, m := cal.Month(); y != c.y || m != c.m {
			t.Errorf("%s: SetSelected shows %d-%d", name, y, m)
		}

		// The grid holds 42 days in a row, each once.
		cal.ShowMonth(c.y, c.m)
		if y, m := cal.Month(); y != c.y || m != c.m {
			t.Errorf("%s: ShowMonth shows %d-%d", name, y, m)
		}
		first := cal.firstCell()
		if first.Weekday() != time.Sunday {
			t.Errorf("%s: the grid starts on %v (%v)", name, first.Weekday(), first)
		}
		fy, fm, fd := first.Date()
		found := -1
		for i := 0; i < 42; i++ {
			day := cal.cellDay(i)
			want := time.Date(fy, fm, fd+i, 12, 0, 0, 0, time.UTC)
			if !sameDay(day, want) {
				t.Errorf("%s: cell %d is %v, want %s", name, i, day, want.Format(time.DateOnly))
			}
			if sameDay(day, noon) {
				found = i
			}
			if cal.cellOf(day) != i {
				t.Errorf("%s: cellOf(cell %d) = %d", name, i, cal.cellOf(day))
			}
		}
		if found < 0 {
			t.Errorf("%s: the day is not in the grid", name)
			continue
		}
		// Week numbers count on through the week of the change.
		if a, b := cal.weekOfYear(cal.cellDay(found-found%7)), cal.weekOfYear(cal.cellDay(found-found%7+7)); b != a+1 {
			t.Errorf("%s: week %d is followed by week %d", name, a, b)
		}

		// A click picks the day.
		var picked time.Time
		cal.OnChange = func(d time.Time) { picked = d }
		cal.SetSelected(time.Date(c.y, c.m, c.d+3, 12, 0, 0, 0, loc))
		cal.pick(cal.cellDay(cal.cellOf(noon)))
		if !sameDay(picked, noon) || !sameDay(cal.Selected(), noon) {
			t.Errorf("%s: picking the day's cell chose %v", name, picked)
		}

		// The keys step onto the day and off it, from every side.
		key := func(from int, k window.Key, want int) {
			t.Helper()
			cal.SetSelected(time.Date(c.y, c.m, c.d+from, 12, 0, 0, 0, loc))
			cal.Event(&KeyEvent{Key: k, Pressed: true})
			if w := time.Date(c.y, c.m, c.d+want, 12, 0, 0, 0, time.UTC); !sameDay(cal.cursor, w) {
				t.Errorf("%s: key %v from day %+d lands on %v, want %s", name, k, from, cal.cursor, w.Format(time.DateOnly))
			}
		}
		wd := int(noon.Weekday()) // days after the week's first day (Sunday)
		key(-1, window.KeyRight, 0)
		key(0, window.KeyRight, 1)
		key(1, window.KeyLeft, 0)
		key(0, window.KeyLeft, -1)
		key(-7, window.KeyDown, 0)
		key(0, window.KeyDown, 7)
		key(7, window.KeyUp, 0)
		key(0, window.KeyUp, -7)
		key(0, window.KeyHome, -wd)
		key(0, window.KeyEnd, 6-wd)
		key(6-wd, window.KeyHome, -wd)
		key(-wd, window.KeyEnd, 6-wd)

		// Stepping by months keeps the day of the month.
		cal.SetSelected(time.Date(c.y, c.m-1, c.d, 12, 0, 0, 0, loc))
		cal.step(1)
		if !sameDay(cal.cursor, noon) {
			t.Errorf("%s: a month on from %d-%d-%d is %v", name, c.y, c.m-1, c.d, cal.cursor)
		}
		cal.SetSelected(time.Date(c.y, c.m+1, c.d, 12, 0, 0, 0, loc))
		cal.step(-1)
		if !sameDay(cal.cursor, noon) {
			t.Errorf("%s: a month back from %d-%d-%d is %v", name, c.y, c.m+1, c.d, cal.cursor)
		}

		// Min and Max on the day keep it selectable and its neighbours not.
		cal.Min, cal.Max = noon, noon
		if !cal.Selectable(noon) || cal.Selectable(noon.AddDate(0, 0, -1)) || cal.Selectable(noon.AddDate(0, 0, 1)) {
			t.Errorf("%s: Min = Max = the day: Selectable is %v, %v, %v for the day before, the day and the day after", name,
				cal.Selectable(noon.AddDate(0, 0, -1)), cal.Selectable(noon), cal.Selectable(noon.AddDate(0, 0, 1)))
		}
		if !cal.canShow(0) || cal.canShow(-1) || cal.canShow(1) {
			t.Errorf("%s: Min = Max = the day: canShow is %v, %v, %v for the month before, the month and the month after", name,
				cal.canShow(-1), cal.canShow(0), cal.canShow(1))
		}
	}
}

// Every date of the years with a missing midnight starts on that date,
// at its first instant, and a date left out of a zone altogether does
// not stop the keys.
func TestIssue253StartOfDay(t *testing.T) {
	for _, c := range issue253Gaps {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		for u := time.Date(c.y, 1, 1, 12, 0, 0, 0, time.UTC); u.Year() == c.y; u = u.AddDate(0, 0, 1) {
			y, m, d := u.Date()
			s := startOfDay(y, m, d, loc)
			if !sameDay(s, u) {
				t.Fatalf("%s: startOfDay(%s) = %v", c.zone, u.Format(time.DateOnly), s)
			}
			if sameDay(s.Add(-time.Nanosecond), u) {
				t.Fatalf("%s: startOfDay(%s) = %v is not the day's first instant", c.zone, u.Format(time.DateOnly), s)
			}
		}
	}
	// 30 December 2011 does not exist in Pacific/Apia: the keys step
	// over it in both directions, and no day comes twice in a row.
	apia, err := time.LoadLocation("Pacific/Apia")
	if err != nil {
		t.Fatal(err)
	}
	at := func(d int) time.Time { return time.Date(2011, 12, d, 12, 0, 0, 0, apia) }
	cal := NewCalendar(at(29), nil)
	cal.Locale = "en-US"
	for i := 0; i < 42; i++ {
		cal.cellDay(i)
	}
	for _, c := range []struct {
		from int
		key  window.Key
		want int
	}{
		{29, window.KeyRight, 31}, {31, window.KeyLeft, 29}, {28, window.KeyRight, 29}, {29, window.KeyLeft, 28},
		{23, window.KeyDown, 31}, {31, window.KeyUp, 24}, {24, window.KeyDown, 31},
	} {
		cal.SetSelected(at(c.from))
		cal.Event(&KeyEvent{Key: c.key, Pressed: true})
		if !sameDay(cal.cursor, at(c.want)) {
			t.Errorf("Pacific/Apia: key %v from 2011-12-%d lands on %v, want 2011-12-%d", c.key, c.from, cal.cursor, c.want)
		}
	}
}
