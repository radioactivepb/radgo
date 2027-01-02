package widget

import (
	"errors"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

// Every locale reads back what it writes, and the ways people type a
// date are understood; what is not a date is refused.
func TestDateFieldParse(t *testing.T) {
	want := day(2027, 3, 9)
	for _, tag := range []string{"en-US", "en-GB", "de-DE", "fr-FR", "es-ES", "ja-JP", "ko-KR", "zh-CN",
		"ar-EG", "ar-SA", "fa-IR", "he-IL", "hi-IN", "th-TH", "bg-BG", "hu-HU", "lt-LT", "nl-NL", "pl-PL", "pt-BR", "ru-RU"} {
		d := NewDateField(time.Time{}, nil)
		d.Calendar().Locale = tag
		s := d.format(want)
		got, err := d.check(s)
		if err != nil || !got.Equal(want) {
			t.Errorf("%s: wrote %q, read %v, %v (order %s, words %q)", tag, s, got, err, d.order, d.words)
		}
	}
	d := NewDateField(time.Time{}, nil)
	d.now = func() time.Time { return day(2027, 6, 1) }
	for _, tc := range []struct {
		loc, in string
		want    time.Time // zero: refused
	}{
		{"en-US", "3/9/2027", want},
		{"en-US", "03-09-2027", want},
		{"en-US", " 3 9 27 ", want},
		{"en-US", "3.9", want},
		{"en-US", "2027-03-09", want},
		{"en-US", "12/31/46", day(2046, 12, 31)},
		{"en-US", "1/1/47", day(1947, 1, 1)},
		{"de-DE", "9.3.2027", want},
		{"de-DE", "2027-03-09", want},
		{"de-DE", "29.2.2028", day(2028, 2, 29)},
		{"en-US", "2/29/2027", time.Time{}},
		{"en-US", "13/1/2027", time.Time{}},
		{"en-US", "9/3", day(2027, 9, 3)},
		{"en-US", "3/9/027", time.Time{}},
		{"en-US", "3/9/2027 x", time.Time{}},
		{"en-US", "3/9/2027/1", time.Time{}},
		{"en-US", "tomorrow", time.Time{}},
		{"en-US", "9", time.Time{}},
		{"en-US", "3/009/2027", time.Time{}},
	} {
		d.Calendar().Locale = tc.loc
		got, err := d.check(tc.in)
		if tc.want.IsZero() && (err == nil || !got.IsZero()) || !tc.want.IsZero() && (err != nil || !got.Equal(tc.want)) {
			t.Errorf("%s %q: %v, %v; want %v", tc.loc, tc.in, got, err, tc.want)
		}
	}
}

// What is typed counts on Enter or on leaving; a bad date shows a
// message and leaves no date; the calendar fills the field.
func TestDateFieldInput(t *testing.T) {
	var told []time.Time
	d := NewDateField(day(2027, 3, 9), func(v time.Time) { told = append(told, v) })
	d.Calendar().Locale = "en-US"
	d.Label = "Expires"
	other := NewButton("OK", nil)
	r, _ := newTestRoot(t, 400, 400, Column(d, other))
	r.Layout()
	f := d.Field()
	if f.Text() != "03/09/2027" || f.Placeholder != "mm/dd/yyyy" {
		t.Fatalf("shows %q, placeholder %q", f.Text(), f.Placeholder)
	}
	type_ := func(s string) {
		r.SetFocus(f)
		f.Select(0, len(f.Text()))
		r.Handle(window.TextEvent{Text: s})
	}
	enter := func() { r.Handle(window.KeyEvent{Key: window.KeyEnter, Pressed: true}) }

	type_("4/1/2027")
	if len(told) != 0 {
		t.Fatalf("told while typing: %v", told)
	}
	enter()
	if !d.Selected().Equal(day(2027, 4, 1)) || len(told) != 1 || f.Text() != "04/01/2027" {
		t.Fatalf("after Enter: %v, %v, %q", d.Selected(), told, f.Text())
	}
	type_("never")
	r.SetFocus(other)
	if !d.Selected().IsZero() || len(told) != 2 || f.Err() == nil || f.Err().Error() != "Not a date" || f.Text() != "never" {
		t.Fatalf("bad text: %v, %v, %v, %q", d.Selected(), told, f.Err(), f.Text())
	}
	if err := ValidateAll(d); err == nil {
		t.Error("ValidateAll accepts a bad date")
	}
	type_("")
	r.SetFocus(other)
	if f.Err() != nil || !d.Selected().IsZero() || len(told) != 2 {
		t.Fatalf("emptied: %v %v %v", f.Err(), d.Selected(), told)
	}

	// The calendar's limits, and the app's own rule.
	d.Calendar().Min = day(2027, 1, 1)
	type_("12/31/2026")
	enter()
	if f.Err() == nil || f.Err().Error() != "This date cannot be chosen" || !d.Selected().IsZero() {
		t.Fatalf("below Min: %v %v", f.Err(), d.Selected())
	}
	d.Validate = func(v time.Time) error {
		if v.IsZero() {
			return errors.New("required")
		}
		if v.Weekday() == time.Sunday {
			return FieldWarning("a Sunday")
		}
		return nil
	}
	type_("1/3/2027") // a Sunday: only a warning
	enter()
	if !d.Selected().Equal(day(2027, 1, 3)) || ValidateAll(d) != nil || f.Err() == nil {
		t.Fatalf("warning: %v %v", d.Selected(), f.Err())
	}
	type_("")
	enter()
	if err := ValidateAll(d); err == nil || err.Error() != "required" {
		t.Errorf("required: %v", err)
	}

	// SetSelected does not report and clears the message.
	told = nil
	d.SetSelected(day(2027, 5, 6))
	if f.Text() != "05/06/2027" || f.Err() != nil || len(told) != 0 {
		t.Fatalf("SetSelected: %q %v %v", f.Text(), f.Err(), told)
	}
	// Leaving without an edit says nothing.
	r.SetFocus(f)
	r.SetFocus(other)
	if len(told) != 0 {
		t.Fatalf("told on leaving: %v", told)
	}

	// The calendar: Down opens it at the date, Enter picks.
	r.SetFocus(f)
	r.Handle(window.KeyEvent{Key: window.KeyDown, Pressed: true})
	r.Frame()
	if !d.IsOpen() || !d.Calendar().Selected().Equal(day(2027, 5, 6)) {
		t.Fatalf("open %v at %v", d.IsOpen(), d.Calendar().Selected())
	}
	r.Handle(window.KeyEvent{Key: window.KeyRight, Pressed: true})
	r.Handle(window.KeyEvent{Key: window.KeyEnter, Pressed: true})
	r.Frame()
	if d.IsOpen() || f.Text() != "05/07/2027" || len(told) != 1 || !told[0].Equal(day(2027, 5, 7)) {
		t.Fatalf("picked: open %v %q %v", d.IsOpen(), f.Text(), told)
	}
}

// A screen reader hears the field by the DateField's label and finds
// the calendar button, which opens the calendar; a bound Value follows.
func TestDateFieldAccessAndBind(t *testing.T) {
	v := NewValueFunc(day(2027, 3, 9), time.Time.Equal)
	d := NewDateField(time.Time{}, nil)
	d.Calendar().Locale = "en-US"
	d.Label = "Expires"
	unbind := d.BindSelected(v)
	defer unbind()
	r, _ := newTestRoot(t, 400, 400, Column(d))
	r.Layout()
	tree := r.AccessTree("x")
	field := find(tree, a11y.RoleTextField, "Expires")
	btn := find(tree, a11y.RoleButton, "Pick a date")
	if field == nil || btn == nil {
		t.Fatalf("no field or button:\n%s", dump(tree))
	}
	if d.Field().Text() != "03/09/2027" {
		t.Errorf("bound: %q", d.Field().Text())
	}
	v.Set(day(2027, 3, 10))
	if d.Field().Text() != "03/10/2027" {
		t.Errorf("bound: %q", d.Field().Text())
	}
	if !d.Field().AccessRequest(int(calendarButton), a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) || !d.IsOpen() {
		t.Fatal("the button did not open the calendar")
	}
	r.Frame()
	d.toggle()
	// A click on the button in the box.
	br := d.Field().buttonRect(0)
	org := d.Field().WindowRect()
	click(r, org.X+br.X+br.W/2, org.Y+br.Y+br.H/2)
	if !d.IsOpen() {
		t.Error("a click on the button did not open the calendar")
	}
	// An edit made from outside, with the focus elsewhere, counts at once.
	d.toggle()
	r.SetFocus(nil)
	d.Field().AccessRequest(-1, a11y.Request{Kind: a11y.SetText, Str: "4/5/2027"})
	if !v.Get().Equal(day(2027, 4, 5)) {
		t.Errorf("outside edit: %v", v.Get())
	}
}
