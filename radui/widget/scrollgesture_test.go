package widget

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// scrollLog records the scroll events a widget is sent, and takes the
// scrolls (not their ends) when take is set.
type scrollLog struct {
	Base
	take bool
	got  []PointerEvent
}

func (l *scrollLog) Measure(c Constraints) Size { return Size{W: 100, H: 100} }
func (l *scrollLog) Paint(*Painter)             {}
func (l *scrollLog) Event(e Event) bool {
	p, ok := e.(*PointerEvent)
	if !ok || p.Kind != PointerScroll && p.Kind != PointerScrollEnd {
		return false
	}
	l.got = append(l.got, *p)
	return l.take
}

// TestPointerScrollEnd: a touchpad scroll's Time and Momentum reach widgets, and
// its end reaches the widget that took it, wherever the pointer is by
// then (#282).
func TestPointerScrollEnd(t *testing.T) {
	a, b := &scrollLog{take: true}, &scrollLog{}
	r, _ := newTestRoot(t, 100, 200, Column(a, b).WithGap(0))
	r.Handle(window.ScrollEvent{X: 50, Y: 50, DY: 1, Precise: true, Time: 5 * time.Millisecond})
	r.Handle(window.ScrollEvent{X: 50, Y: 150, Precise: true, Time: 9 * time.Millisecond, End: true})
	if len(a.got) != 2 || len(b.got) != 0 {
		t.Fatalf("the taker got %+v, the other %+v", a.got, b.got)
	}
	if e := a.got[0]; e.Kind != PointerScroll || e.Time != 5*time.Millisecond || e.Momentum || e.Scroll.Y != 1 {
		t.Errorf("scroll %+v", e)
	}
	if e := a.got[1]; e.Kind != PointerScrollEnd || e.Time != 9*time.Millisecond || !e.Precise || e.Momentum || e.Scroll != (gfx.Point{}) {
		t.Errorf("end %+v", e)
	}

	// An end with a delta of its own, on macOS: the scroll, then the end.
	a.got = nil
	r.Handle(window.ScrollEvent{X: 50, Y: 50, DY: 0.5, Precise: true, End: true, Momentum: true})
	if len(a.got) != 2 || a.got[0].Kind != PointerScroll || !a.got[0].Momentum ||
		a.got[1].Kind != PointerScrollEnd || !a.got[1].Momentum {
		t.Errorf("end with a delta: %+v", a.got)
	}

	// What scrolled on after it does not leave a taker for a later end.
	r.Handle(window.ScrollEvent{X: 50, Y: 50, DY: 1, Precise: true, Momentum: true})
	a.got = nil
	r.Handle(window.ScrollEvent{X: 50, Y: 150, Precise: true, End: true})
	if len(a.got) != 0 || len(b.got) != 1 {
		t.Errorf("end with no taker: taker %+v, under the pointer %+v", a.got, b.got)
	}

	// A widget that leaves the tree is not told.
	r.Handle(window.ScrollEvent{X: 50, Y: 50, DY: 1, Precise: true})
	r.SetContent(b)
	r.Layout()
	a.got = nil
	r.Handle(window.ScrollEvent{X: 50, Y: 50, Precise: true, End: true})
	if len(a.got) != 0 {
		t.Errorf("a removed widget got %+v", a.got)
	}
}

// TestPointerScrollEndDoesNothing: the built-in widgets that step on a scroll do
// nothing for its end, and nothing is drawn again (#282).
func TestPointerScrollEndDoesNothing(t *testing.T) {
	cal := NewCalendar(time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC), nil)
	slider := NewSlider(0, 10, 5, nil)
	spin := NewSpinBox(0, 10, 5, 1, nil)
	clock := NewTimePicker(time.Date(2026, 12, 24, 12, 30, 0, 0, time.UTC), nil)
	tabs := NewTabs()
	tabs.AddTab("one", NewSpacer())
	tabs.AddTab("two", NewSpacer())
	tabs.AddTab("three", NewSpacer())
	tabs.Select(1)
	zoom := NewZoomView()
	zoom.SetImage(zoomViewImage(400, 400))
	zoom.WheelZooms = true
	page := NewScrollView(WithSize(NewSpacer(), 100, 1000))

	state := func() [8]any {
		y, m := cal.Month()
		return [8]any{[2]any{y, m}, slider.Value(), spin.Value(), clock.Time(), tabs.Selected(), zoom.Zoom(), zoom.Center(), page.Offset()}
	}
	for _, w := range []Widget{cal, slider, spin, clock, tabs, zoom, page} {
		r, _ := newTestRoot(t, 300, 300, w)
		at := w.WidgetBase().WindowRect()
		x, y := at.X+at.W/2, at.Y+at.H/2
		if w == tabs {
			y = at.Y + 10 // over the tab titles
		}
		// Sliders, spin boxes and time pickers scroll only with the focus.
		r.SetFocus(w)
		if w == spin {
			r.SetFocus(spin.field)
		}
		r.Frame()
		before := state()
		for _, mods := range []window.Mods{0, window.ModCtrl} {
			r.Handle(window.ScrollEvent{X: x, Y: y, Precise: true, End: true, Mods: mods})
		}
		if got := state(); got != before {
			t.Errorf("%T: an end changed %v to %v", w, before, got)
		}
		if r.dirty || r.needLayout {
			t.Errorf("%T: an end asked for a frame", w)
		}
	}

	menu, m, _ := openTallMenu(t)
	wr := m.WindowRect()
	menu.Frame()
	sel, off, layers := m.hover, m.scroll, len(menu.layers)
	menu.Handle(window.ScrollEvent{X: wr.X + wr.W/2, Y: wr.Y + wr.H/2, Precise: true, End: true})
	menu.Handle(window.ScrollEvent{X: 1, Y: 1, Precise: true, End: true}) // beside it
	if m.hover != sel || m.scroll != off || len(menu.layers) != layers || menu.dirty {
		t.Errorf("menu: hover %d, scroll %v, %d layers after an end", m.hover, m.scroll, len(menu.layers))
	}
}
