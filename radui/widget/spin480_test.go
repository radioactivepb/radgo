package widget_test

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// animates reports whether w looks different a moment later.
func animates(h *widgettest.Harness) bool {
	h.Frame()
	before := h.Image()
	h.Advance(300 * time.Millisecond)
	after := h.Image()
	for i := range before.Pix {
		if before.Pix[i] != after.Pix[i] {
			return true
		}
	}
	return false
}

// A Spinner that was hidden spins again when it is shown (#480).
func TestSpinnerSpinsWhenShownAgain(t *testing.T) {
	s := widget.NewSpinner()
	s.SetHidden(true) // nothing is loading yet
	h := widgettest.New(t, widget.Column(widget.NewLabel("x"), s), nil)
	h.Advance(100 * time.Millisecond)
	s.SetHidden(false)
	if !animates(h) {
		t.Error("shown for the first time: stands still")
	}
	s.SetHidden(true)
	h.Advance(100 * time.Millisecond)
	s.SetHidden(false)
	if !animates(h) {
		t.Error("shown again: stands still")
	}
}

// A Spinner and a busy ProgressBar go on in the window they are moved
// to, as when a dock panel is floated (#480).
func TestBusyWidgetsMoveWindows(t *testing.T) {
	bar := widget.NewProgressBar(0)
	bar.SetValue(-1)
	for name, w := range map[string]widget.Widget{"Spinner": widget.NewSpinner(), "ProgressBar": bar} {
		from := widget.Column(w)
		a := widgettest.New(t, from, nil)
		a.Advance(100 * time.Millisecond)
		if !animates(a) {
			t.Fatalf("%s stands still before the move", name)
		}
		from.Remove(w)
		b := widgettest.New(t, widget.Column(w), nil)
		// The first window draws no frame in between, as one that is
		// minimized or gone.
		if !animates(b) {
			t.Errorf("%s stands still in its new window", name)
		}
	}
}

// A list moved to another window in the middle of a wheel glide still
// takes the wheel there (#480).
func TestScrollViewMovedMidGlide(t *testing.T) {
	rows := widget.Column()
	for range 100 {
		rows.Add(widget.NewLabel("row"))
	}
	sv := widget.NewScrollView(rows)
	sv.Grow = 1
	from := widget.Column(sv)
	a := widgettest.New(t, from, nil)
	a.Frame()
	a.Scroll(50, 50, 0, 3) // the glide starts, and no frame follows
	from.Remove(sv)
	b := widgettest.New(t, widget.Column(sv), nil)
	b.Frame()
	before := b.Image()
	b.Scroll(50, 50, 0, 3)
	b.Advance(time.Second)
	after := b.Image()
	for i := range before.Pix {
		if before.Pix[i] != after.Pix[i] {
			return
		}
	}
	t.Error("the wheel does nothing in the new window")
}
