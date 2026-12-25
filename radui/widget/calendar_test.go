package widget

import (
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func calRoot(t *testing.T, tag string, w Widget) *Root {
	r, _ := newTestRoot(t, 400, 420, Column(w).WithAlign(AlignStart).WithPadding(Pad(10)))
	lt, err := locale.Parse(tag)
	if err != nil {
		t.Fatal(err)
	}
	r.SetLocale(lt)
	r.Layout()
	return r
}

func TestCalendarWeekLayout(t *testing.T) {
	for _, c := range []struct {
		tag   string
		first time.Time // top left cell for December 2026
	}{
		{"en-US", date(2026, 11, 29)}, // Sunday
		{"de-DE", date(2026, 11, 30)}, // Monday
		{"ar-EG", date(2026, 11, 28)}, // Saturday
	} {
		cal := NewCalendar(date(2026, 12, 8), nil)
		calRoot(t, c.tag, cal)
		if got := cal.cellDay(0); !got.Equal(c.first) {
			t.Errorf("%s: first cell %v, want %v", c.tag, got.Format(time.DateOnly), c.first.Format(time.DateOnly))
		}
	}
	cal := NewCalendar(date(2026, 12, 8), nil)
	r := calRoot(t, "ar-EG", cal)
	// The grid follows the layout direction, not the locale (#27): an
	// Arabic locale in a left-to-right layout keeps Saturday at the left.
	if a, b := cal.cellRect(0), cal.cellRect(6); a.X >= b.X {
		t.Errorf("ar-EG in a left-to-right layout: first column at %v, last at %v", a.X, b.X)
	}
	r.SetDirection(LocaleDirection(r.Locale()))
	r.Layout()
	snapshot(t, r, "calendar-ar")
	if n := cal.localeData(); n.days[8] != "٨" {
		t.Errorf("ar-EG day 8 = %q", n.days[8])
	}
	if s := cal.state(0, date(2026, 12, 4)); !s.Weekend {
		t.Error("ar-EG: Friday is not a weekend day")
	}
	// Right to left: Saturday, the first column, is on the right, the
	// previous month button too, and the left arrow goes forward.
	if a, b := cal.cellRect(0), cal.cellRect(6); a.X <= b.X {
		t.Errorf("ar-EG grid not mirrored: first column at %v, last at %v", a.X, b.X)
	}
	if p, n := cal.arrowRect(false), cal.arrowRect(true); p.X <= n.X {
		t.Error("ar-EG: previous month button is not on the right")
	}
	cal.Focus()
	press(cal.Root(), window.KeyLeft, 0)
	if !cal.cursor.Equal(date(2026, 12, 9)) {
		t.Errorf("ar-EG: left arrow moved to %v", cal.cursor.Format(time.DateOnly))
	}
}

func TestCalendarWeekNumbers(t *testing.T) {
	cal := NewCalendar(date(2026, 12, 8), nil)
	cal.WeekNumbers = true
	r := calRoot(t, "de-DE", cal) // ISO 8601: Monday, 4 days
	r.SetTheme(r.Theme().WithScheme(Dark))
	snapshot(t, r, "calendar-weeks-de-dark")
	for d := date(1999, 12, 27); d.Year() < 2041; d = d.AddDate(0, 0, 7) {
		_, want := d.ISOWeek()
		if got := cal.weekOfYear(d); got != want {
			t.Fatalf("de %s: week %d, want %d", d.Format(time.DateOnly), got, want)
		}
	}
	us := NewCalendar(date(2026, 12, 8), nil)
	calRoot(t, "en-US", us) // Sunday, 1 day: the week with 1 January is week 1
	for _, c := range []struct {
		start time.Time
		want  int
	}{
		{date(2026, 12, 27), 1}, // holds 1 Jan 2027
		{date(2026, 12, 20), 52},
		{date(2027, 1, 3), 2},
		{date(2022, 1, 2), 2}, // 1 Jan 2022 was a Saturday, alone in week 1
	} {
		if got := us.weekOfYear(c.start); got != c.want {
			t.Errorf("en-US %s: week %d, want %d", c.start.Format(time.DateOnly), got, c.want)
		}
	}
}

func TestCalendarKeys(t *testing.T) {
	var picked []time.Time
	cal := NewCalendar(date(2027, 1, 31), func(d time.Time) { picked = append(picked, d) })
	r := calRoot(t, "en-US", cal)
	cal.Focus()
	steps := []struct {
		key  window.Key
		mods window.Mods
		want time.Time
	}{
		{window.KeyPageDown, 0, date(2027, 2, 28)}, // clamped to February's end
		{window.KeyLeft, 0, date(2027, 2, 27)},
		{window.KeyDown, 0, date(2027, 3, 6)},
		{window.KeyHome, 0, date(2027, 2, 28)}, // Sunday starts the week
		{window.KeyEnd, 0, date(2027, 3, 6)},
		{window.KeyPageUp, window.ModShift, date(2026, 3, 6)},
		{window.KeyUp, 0, date(2026, 2, 27)},
	}
	for _, s := range steps {
		press(r, s.key, s.mods)
		if !cal.cursor.Equal(s.want) {
			t.Fatalf("after %v: cursor %v, want %v", s.key, cal.cursor.Format(time.DateOnly), s.want.Format(time.DateOnly))
		}
	}
	if y, m := cal.Month(); y != 2026 || m != time.February {
		t.Errorf("month shown %d-%d", y, m)
	}
	press(r, window.KeyEnter, 0)
	if len(picked) != 1 || !picked[0].Equal(date(2026, 2, 27)) || !cal.Selected().Equal(date(2026, 2, 27)) {
		t.Errorf("picked %v, selected %v", picked, cal.Selected())
	}
}

func TestCalendarBounds(t *testing.T) {
	var picked []time.Time
	cal := NewCalendar(date(2026, 12, 8), func(d time.Time) { picked = append(picked, d) })
	cal.Min, cal.Max = date(2026, 12, 3), date(2027, 1, 10)
	cal.DayDisabled = func(d time.Time) bool { return d.Weekday() == time.Sunday }
	r := calRoot(t, "en-US", cal)
	cal.Focus()
	if cal.canShow(-1) || !cal.canShow(1) {
		t.Error("month buttons ignore Min")
	}
	for i := 0; i < 6; i++ {
		press(r, window.KeyLeft, 0)
	}
	if !cal.cursor.Equal(cal.Min) {
		t.Errorf("cursor went past Min: %v", cal.cursor)
	}
	press(r, window.KeyPageDown, 0)
	press(r, window.KeyPageDown, 0)
	if !cal.cursor.Equal(date(2027, 1, 3)) {
		t.Errorf("cursor after two Page Downs: %v", cal.cursor.Format(time.DateOnly))
	}
	press(r, window.KeyEnter, 0) // 3 Jan 2027 is a Sunday: disabled
	if len(picked) != 0 {
		t.Errorf("picked a disabled day: %v", picked)
	}
	// Click 5 December.
	cal.ShowMonth(2026, 12)
	r.Layout()
	i := cal.cellOf(date(2026, 12, 5))
	cr := cal.cellRect(i)
	wr := cal.WindowRect()
	click(r, wr.X+cr.X+cr.W/2, wr.Y+cr.Y+cr.H/2)
	if len(picked) != 1 || !picked[0].Equal(date(2026, 12, 5)) {
		t.Errorf("click picked %v", picked)
	}
	// Previous month button does nothing at Min.
	click(r, wr.X+10, wr.Y+10)
	if _, m := cal.Month(); m != time.December {
		t.Errorf("went to month %v before Min", m)
	}
	click(r, wr.X+wr.W-10, wr.Y+10)
	if _, m := cal.Month(); m != time.January {
		t.Errorf("next month button: month %v", m)
	}
}

func TestCalendarAccess(t *testing.T) {
	cal := NewCalendar(date(2026, 12, 8), nil)
	r := calRoot(t, "en-US", cal)
	cal.Focus()
	tr := r.AccessTree("cal")
	if find(tr, a11y.RoleTable, "December 2026") == nil {
		t.Fatalf("no calendar table:\n%s", dump(tr))
	}
	n := find(tr, a11y.RoleTableCell, "Tuesday, December 8, 2026")
	if n == nil || n.States&a11y.Selected == 0 {
		t.Fatalf("selected cell missing or not selected:\n%s", dump(tr))
	}
	if tr.Focus != n.ID {
		t.Errorf("focus is %x, want the cursor cell %x", tr.Focus, n.ID)
	}
	next := find(tr, a11y.RoleButton, "Next month")
	if next == nil {
		t.Fatal("no next month button")
	}
	r.HandleAccess(a11y.Request{Node: next.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if _, m := cal.Month(); m != time.January {
		t.Errorf("next month action: month %v", m)
	}
}

func TestDatePicker(t *testing.T) {
	var got []time.Time
	dp := NewDatePicker(date(2026, 12, 8), func(d time.Time) { got = append(got, d) })
	r := calRoot(t, "en-US", dp)
	if s := dp.Text(); s != "Dec 8, 2026" {
		t.Errorf("text %q", s)
	}
	w0 := dp.Rect().W
	dp.Focus()
	press(r, window.KeySpace, 0)
	r.Layout()
	if !dp.IsOpen() || len(r.Layers()) != 1 {
		t.Fatal("calendar did not open")
	}
	if r.Focus() != dp.Calendar() {
		r.runTimers(time.Now())
	}
	if r.Focus() != dp.Calendar() {
		t.Fatalf("focus is %T, want the calendar", r.Focus())
	}
	snapshot(t, r, "datepicker")
	press(r, window.KeyRight, 0)
	press(r, window.KeyEnter, 0)
	r.Layout()
	if dp.IsOpen() || len(r.Layers()) != 0 {
		t.Fatal("calendar still open after picking")
	}
	if len(got) != 1 || !got[0].Equal(date(2026, 12, 9)) || dp.Text() != "Dec 9, 2026" {
		t.Errorf("picked %v, text %q", got, dp.Text())
	}
	if r.Focus() != dp {
		t.Errorf("focus did not come back: %T", r.Focus())
	}
	if dp.Rect().W != w0 {
		t.Errorf("field width changed from %v to %v", w0, dp.Rect().W)
	}
	// Escape closes without a change.
	press(r, window.KeyDown, window.ModAlt)
	r.runTimers(time.Now())
	press(r, window.KeyLeft, 0)
	press(r, window.KeyEscape, 0)
	r.Layout()
	if dp.IsOpen() || len(got) != 1 {
		t.Errorf("escape: open %v, picks %d", dp.IsOpen(), len(got))
	}
	// German long style.
	dp.DateStyle = "long"
	de, _ := locale.Parse("de")
	r.SetLocale(de)
	if s := dp.Text(); !strings.Contains(s, "Dezember") {
		t.Errorf("de long: %q", s)
	}
	// No date.
	dp.SetSelected(time.Time{})
	if dp.Text() != dp.Placeholder {
		t.Errorf("empty picker shows %q", dp.Text())
	}
}

// A screen reader opens the picker without focusing it. The keyboard goes
// back to the picker when a day is picked, not to where it was before
// (#249).
func TestDatePickerAccessFocus(t *testing.T) {
	d := NewDatePicker(time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), nil)
	other := NewTextField("")
	r := calRoot(t, "en-US", Column(other, d))
	click := func(role a11y.Role, name string) {
		t.Helper()
		n := findNode(r.AccessTree("w"), role, name)
		if n == nil {
			t.Fatalf("no node %q", name)
		}
		r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.DoAction, Action: a11y.Click})
	}
	for _, before := range []Widget{nil, other} {
		r.SetFocus(before)
		click(a11y.RoleComboBox, "")
		if !d.IsOpen() || r.Focus() == Widget(d) {
			t.Fatalf("open %v, the focus is on the picker before a day is picked: %v", d.IsOpen(), r.Focus() == Widget(d))
		}
		click(a11y.RoleTableCell, "Thursday, December 24, 2026")
		if d.IsOpen() || r.Focus() != Widget(d) {
			t.Errorf("the focus was on %T: picker open %v, focus on %T, want it on the picker", before, d.IsOpen(), r.Focus())
		}
	}
}

// From a month with no day inside Min and Max, a step toward them goes
// there: a date of birth picker (Max years back) opens on today's month.
func TestCalendarStepsIntoRange(t *testing.T) {
	month := func(c *Calendar) string { y, m := c.Month(); return date(y, m, 1).Format("2006-01") }
	for _, tc := range []struct {
		name     string
		min, max time.Time
		act      func(r *Root, c *Calendar)
		want     string
	}{
		{"previous button after Max", time.Time{}, date(2008, 12, 25), func(r *Root, c *Calendar) {
			wr, a := c.WindowRect(), c.arrowRect(false)
			click(r, wr.X+a.X+a.W/2, wr.Y+a.Y+a.H/2)
		}, "2008-12"},
		{"PageUp after Max", time.Time{}, date(2008, 12, 25), func(r *Root, c *Calendar) { press(r, window.KeyPageUp, 0) }, "2008-12"},
		{"wheel after Max", time.Time{}, date(2008, 12, 25), func(r *Root, c *Calendar) {
			wr := c.WindowRect()
			r.Handle(window.ScrollEvent{X: wr.X + 50, Y: wr.Y + 100, DY: -1})
		}, "2008-12"},
		{"next button before Min", date(2027, 6, 1), time.Time{}, func(r *Root, c *Calendar) {
			wr, a := c.WindowRect(), c.arrowRect(true)
			click(r, wr.X+a.X+a.W/2, wr.Y+a.Y+a.H/2)
		}, "2027-06"},
		{"a year on, past the whole range", date(2027, 6, 1), date(2027, 8, 1), func(r *Root, c *Calendar) { press(r, window.KeyPageDown, window.ModShift) }, "2027-08"},
		{"a year back, past the whole range", date(2026, 3, 1), date(2026, 5, 1), func(r *Root, c *Calendar) { press(r, window.KeyPageUp, window.ModShift) }, "2026-03"},
		{"away from the range", time.Time{}, date(2008, 12, 25), func(r *Root, c *Calendar) { press(r, window.KeyPageDown, 0) }, "2026-12"},
	} {
		c := NewCalendar(time.Time{}, nil)
		c.Today = date(2026, 12, 25)
		c.SetSelected(time.Time{})
		c.Min, c.Max = tc.min, tc.max
		r := calRoot(t, "en-US", c)
		c.Focus()
		tc.act(r, c)
		if got := month(c); got != tc.want {
			t.Errorf("%s: shows %s, want %s", tc.name, got, tc.want)
		}
	}
}
