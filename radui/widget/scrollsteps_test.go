package widget

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/window"
)

// swipe scrolls over w by n touchpad events of dy (pixels / 10) each.
func swipe(r *Root, w Widget, dy float64, n int) {
	wr := w.WidgetBase().WindowRect()
	for range n {
		r.Handle(window.ScrollEvent{X: wr.X + 20, Y: wr.Y + 10, DY: dy, Precise: true})
	}
}

// A touchpad's small events add up to steps, one per line (10 px),
// where a wheel event is a step by itself.
func TestTouchpadStepsByDistance(t *testing.T) {
	sp := NewSpinBox(0, 1000, 500, 1, nil)
	tp := NewTimePicker(time.Date(2026, 6, 15, 12, 30, 0, 0, time.UTC), nil)
	cal := NewCalendar(date(2026, 6, 15), nil)
	tabs := NewTabs()
	for _, s := range []string{"A", "B", "C", "D", "E", "F", "G", "H"} {
		tabs.AddTab(s, NewLabel(s))
	}
	r, _ := newTestRoot(t, 600, 800, Column(sp, tp, cal, tabs).WithAlign(AlignStart))

	r.SetFocus(sp.Field())
	swipe(r, sp, -0.1, 9)
	if sp.Value() != 500 {
		t.Errorf("spin box: 9 px moved it to %v", sp.Value())
	}
	swipe(r, sp, -0.1, 21)
	if sp.Value() != 503 {
		t.Errorf("spin box: 30 px moved it to %v, want 503", sp.Value())
	}
	wr := sp.WindowRect()
	r.Handle(window.ScrollEvent{X: wr.X + 20, Y: wr.Y + 10, DY: -1})
	if sp.Value() != 504 {
		t.Errorf("spin box: a wheel notch moved it to %v, want 504", sp.Value())
	}

	r.SetFocus(tp)
	swipe(r, tp, -0.1, 30)
	if h := tp.Time().Hour(); h != 15 {
		t.Errorf("time picker: 30 px moved the hour to %d, want 15", h)
	}

	swipe(r, cal, 0.1, 20)
	if _, m := cal.Month(); m != time.August {
		t.Errorf("calendar: 20 px moved to %v, want August", m)
	}

	swipe(r, tabs, 0.1, 9)
	if tabs.Selected() != 0 {
		t.Errorf("tabs: 9 px moved to tab %d", tabs.Selected())
	}
	swipe(r, tabs, 0.1, 21)
	if tabs.Selected() != 3 {
		t.Errorf("tabs: 30 px moved to tab %d, want 3", tabs.Selected())
	}
}

// Small scrolls move a slider with a Step, which would round each of
// them away.
func TestSliderSmallScrollsStep(t *testing.T) {
	s := NewSlider(0, 10, 5, nil)
	s.Step = 1
	r, _ := newTestRoot(t, 400, 300, Column(s))
	r.SetFocus(s)
	swipe(r, s, -0.1, 30)
	if s.Value() != 8 {
		t.Errorf("30 px of touchpad scroll: %v, want 8", s.Value())
	}
	wr := s.WindowRect()
	r.Handle(window.ScrollEvent{X: wr.X + 20, Y: wr.Y + 10, DY: 0.1})
	if s.Value() != 7 {
		t.Errorf("part of a wheel notch: %v, want 7", s.Value())
	}
}
