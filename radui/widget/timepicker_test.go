package widget

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// timePickerFixture returns a focused picker at 13:05:09 on a fixed day
// in locale tag, recording OnChange calls in got.
func timePickerFixture(t *testing.T, tag string, got *[]time.Time) (*TimePicker, *Root) {
	t.Helper()
	p := NewTimePicker(time.Date(2026, 3, 4, 13, 5, 9, 7, time.UTC), func(x time.Time) { *got = append(*got, x) })
	p.Locale = tag
	p.Label = "Start"
	r, _ := newTestRoot(t, 400, 200, Column(p, NewButton("x", nil)))
	r.Layout()
	p.Focus()
	return p, r
}

func hms(t time.Time) [3]int { return [3]int{t.Hour(), t.Minute(), t.Second()} }

func TestTimePickerLocales(t *testing.T) {
	for _, c := range []struct {
		tag, want string
		fields    int
	}{
		{"en-US", "1:05\u202fPM", 3},
		{"de-DE", "13:05", 2},
		{"ar-EG", "١:٠٥ م", 3},
		{"ko", "오후 1:05", 3},
	} {
		p, _ := timePickerFixture(t, c.tag, new([]time.Time))
		if got := p.Text(); got != c.want {
			t.Errorf("%s: %q, want %q", c.tag, got, c.want)
		}
		if n := len(p.format().fields()); n != c.fields {
			t.Errorf("%s: %d fields, want %d", c.tag, n, c.fields)
		}
	}
	p, _ := timePickerFixture(t, "de-DE", new([]time.Time))
	p.Seconds = true
	if got := p.Text(); got != "13:05:09" {
		t.Errorf("de-DE with seconds: %q", got)
	}
}

func TestTimePickerKeyboard12h(t *testing.T) {
	var got []time.Time
	p, r := timePickerFixture(t, "en-US", &got)
	press(r, window.KeyUp, 0) // hour 1 PM -> 2 PM
	if hms(p.Time()) != [3]int{14, 5, 9} {
		t.Fatalf("Up: %v", p.Time())
	}
	press(r, window.KeyRight, 0)
	press(r, window.KeyDown, 0) // minute 5 -> 4
	press(r, window.KeyRight, 0)
	typeText(r, "a") // AM
	if hms(p.Time()) != [3]int{2, 4, 9} {
		t.Fatalf("after Down and a: %v", p.Time())
	}
	press(r, window.KeyLeft, 0)
	press(r, window.KeyLeft, 0) // back to the hour
	typeText(r, "1")
	typeText(r, "2") // 12 AM is midnight; full, moves on
	if hms(p.Time()) != [3]int{0, 4, 9} {
		t.Fatalf("typed 12: %v", p.Time())
	}
	typeText(r, "7") // minute: 7 could take a second digit? 70 > 59: full
	if hms(p.Time()) != [3]int{0, 7, 9} {
		t.Fatalf("typed 7: %v", p.Time())
	}
	typeText(r, "p")
	if hms(p.Time()) != [3]int{12, 7, 9} {
		t.Fatalf("typed p: %v", p.Time())
	}
	press(r, window.KeyLeft, 0)
	press(r, window.KeyEnd, 0)
	if p.Time().Minute() != 59 {
		t.Fatalf("End: %v", p.Time())
	}
	press(r, window.KeyUp, 0) // wraps without carrying
	if hms(p.Time()) != [3]int{12, 0, 9} {
		t.Fatalf("wrap: %v", p.Time())
	}
	// The date, location and sub-second part stay.
	if y, m, d := p.Time().Date(); y != 2026 || m != 3 || d != 4 || p.Time().Nanosecond() != 7 {
		t.Fatalf("date changed: %v", p.Time())
	}
	if len(got) != 9 {
		t.Fatalf("OnChange called %d times", len(got))
	}
	p.SetTime(time.Date(2026, 1, 1, 9, 30, 0, 0, time.UTC))
	if len(got) != 9 || p.Text() != "9:30\u202fAM" {
		t.Fatalf("SetTime: %d calls, %q", len(got), p.Text())
	}
}

func TestTimePickerKeyboard24hNativeDigits(t *testing.T) {
	var got []time.Time
	p, r := timePickerFixture(t, "de-DE", &got)
	typeText(r, "2")
	typeText(r, "3")
	typeText(r, "4")
	typeText(r, "5")
	if hms(p.Time()) != [3]int{23, 45, 9} {
		t.Fatalf("typed 2345: %v", p.Time())
	}
	press(r, window.KeyLeft, 0)
	press(r, window.KeyHome, 0)
	if p.Time().Hour() != 0 {
		t.Fatalf("Home: %v", p.Time())
	}
	press(r, window.KeyDown, 0) // wraps to 23
	if p.Time().Hour() != 23 {
		t.Fatalf("wrap down: %v", p.Time())
	}
	// Arabic-Indic digits type in ar-EG.
	q, r2 := timePickerFixture(t, "ar-EG", new([]time.Time))
	typeText(r2, "٣")
	if q.Time().Hour() != 15 { // 3 PM: the period stays
		t.Fatalf("ar-EG typed ٣: %v", q.Time())
	}
}

func TestTimePickerRTL(t *testing.T) {
	p, r := timePickerFixture(t, "ar-EG", new([]time.Time))
	p.SetDirection(DirRTL)
	r.Layout()
	rects := p.segRects()
	fm := p.format()
	var hour, period int
	for i, s := range fm.segs {
		switch s.kind {
		case segHour:
			hour = i
		case segPeriod:
			period = i
		}
	}
	// "١:٠٥ م" right to left shows "م ١:٠٥": the period at the left,
	// and the digits left to right.
	if rects[period].X >= rects[hour].X {
		t.Fatalf("period at %v, hour at %v", rects[period], rects[hour])
	}
	if up, _ := p.arrows(); up.X != 0 {
		t.Fatalf("arrows at %v", up)
	}
	// Left and Right follow the screen: from the hour, Right is the
	// minute and Left the period.
	press(r, window.KeyRight, 0)
	if fm.segs[p.active()].kind != segMinute {
		t.Fatalf("Right chose %d", fm.segs[p.active()].kind)
	}
	press(r, window.KeyLeft, 0)
	press(r, window.KeyLeft, 0)
	if fm.segs[p.active()].kind != segPeriod {
		t.Fatalf("Left chose %d", fm.segs[p.active()].kind)
	}
	r.Paint(r.host.(*testHost).Framebuffer())
}

func TestTimePickerMouse(t *testing.T) {
	var got []time.Time
	p, r := timePickerFixture(t, "en-US", &got)
	wr := p.WindowRect()
	fm := p.format()
	var minute int
	for i, s := range fm.segs {
		if s.kind == segMinute {
			minute = i
		}
	}
	m := p.segRects()[minute]
	click(r, wr.X+m.X+m.W/2, wr.Y+m.Y+m.H/2)
	up, down := p.arrows()
	click(r, wr.X+up.X+up.W/2, wr.Y+up.Y+up.H/2)
	click(r, wr.X+up.X+up.W/2, wr.Y+up.Y+up.H/2)
	click(r, wr.X+down.X+down.W/2, wr.Y+down.Y+down.H/2)
	if hms(p.Time()) != [3]int{13, 6, 9} {
		t.Fatalf("arrows: %v", p.Time())
	}
}

func TestTimePickerAccess(t *testing.T) {
	p, r := timePickerFixture(t, "en-US", new([]time.Time))
	tree := r.AccessTree("t")
	n := tree.Nodes[tree.Focus]
	if n == nil || n.Role != a11y.RoleSpinButton || n.Name != "Hour" || n.Value == nil || n.Value.Now != 1 || n.Value.Max != 12 || n.Value.Text != "1" {
		t.Fatalf("focused %+v", n)
	}
	var group *a11y.Node
	for _, x := range tree.Nodes {
		if x.Role == a11y.RoleGroup && x.Name == "Start" {
			group = x
		}
	}
	if group == nil || len(group.Children) != 3 || group.Description != "1:05\u202fPM" {
		t.Fatalf("group %+v", group)
	}
	names := []string{}
	for _, id := range group.Children {
		names = append(names, tree.Nodes[id].Name)
	}
	if names[0] != "Hour" || names[1] != "Minute" || names[2] != "AM/PM" {
		t.Fatalf("fields %v", names)
	}
	if pr := a11y.Check(tree); len(pr) != 0 {
		t.Fatalf("a11y.Check: %v", pr)
	}
	// A screen reader sets the minute.
	key := int(tree.Nodes[group.Children[1]].ID&0xffffffff) - 1
	if !p.AccessRequest(key, a11y.Request{Kind: a11y.SetValue, Number: 30}) || p.Time().Minute() != 30 {
		t.Fatalf("SetValue: %v", p.Time())
	}
	if p.AccessRequest(key, a11y.Request{Kind: a11y.SetValue, Number: 60}) {
		t.Fatal("SetValue took 60 minutes")
	}
	v := NewValueFunc(time.Time{}, time.Time.Equal)
	p.BindTime(v)
	if p.Time().Hour() != 0 || p.Text() != "12:00\u202fAM" {
		t.Fatalf("bound to the zero time: %q", p.Text())
	}
	press(r, window.KeyUp, 0)
	if v.Get().Minute() != 1 { // the minute stays chosen after SetValue
		t.Fatalf("bound value %v", v.Get())
	}
}

// TestTimePickerTypeRTL types a whole time in ar-EG right to left: the
// fields fill in reading order, not screen order.
func TestTimePickerTypeRTL(t *testing.T) {
	p, r := timePickerFixture(t, "ar-EG", new([]time.Time))
	p.SetDirection(DirRTL)
	r.Layout()
	for _, s := range []string{"٩", "٤", "٥", "ص"} {
		typeText(r, s)
	}
	if hms(p.Time()) != [3]int{9, 45, 9} {
		t.Fatalf("typed ٩٤٥ص: %v", p.Time())
	}
}

// TestTimePickerStepsAcrossDSTGap: stepping the hour on a daylight
// saving change day skips the missing hour instead of sticking (#296).
func TestTimePickerStepsAcrossDSTGap(t *testing.T) {
	for _, c := range []struct {
		zone string
		day  time.Time
		key  window.Key
	}{
		{"America/New_York", time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC), window.KeyUp},
		{"Europe/Berlin", time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC), window.KeyDown},
		{"Africa/Cairo", time.Date(2026, 4, 24, 0, 0, 0, 0, time.UTC), window.KeyDown},
		{"America/New_York", time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC), window.KeyDown},
		{"Europe/Berlin", time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC), window.KeyUp},
	} {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Skip(err)
		}
		p := NewTimePicker(time.Date(c.day.Year(), c.day.Month(), c.day.Day(), 12, 30, 0, 0, loc), nil)
		p.Locale = "de-DE"
		r, _ := newTestRoot(t, 300, 100, p)
		r.Layout()
		p.Focus()
		seen := map[int]bool{}
		for range 30 {
			press(r, c.key, 0)
			seen[p.Time().Hour()] = true
		}
		if len(seen) < 23 { // every hour but the missing one
			t.Errorf("%s %v: stepping the hour is stuck at %d after %d distinct hours", c.zone, c.key, p.Time().Hour(), len(seen))
		}
	}
}

// In the hour that comes twice when daylight saving time ends, a change
// stays on the side the time is on.
func TestTimePickerRepeatedHour(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	first := time.Date(2026, 11, 1, 5, 30, 15, 0, time.UTC).In(ny) // 01:30:15 EDT
	second := first.Add(time.Hour)                                 // 01:30:15 EST
	for _, start := range []time.Time{first, second} {
		p := NewTimePicker(start, nil)
		p.Seconds, p.Locale = true, "en-US"
		r, _ := newTestRoot(t, 400, 300, Column(p).WithAlign(AlignStart))
		r.SetFocus(p)
		for _, want := range []time.Duration{time.Minute, time.Second} {
			press(r, window.KeyRight, 0) // the minutes, then the seconds
			was := p.Time()
			press(r, window.KeyUp, 0)
			if d := p.Time().Sub(was); d != want {
				t.Errorf("Up from %v moved by %v, want %v", was, d, want)
			}
		}
	}
}
