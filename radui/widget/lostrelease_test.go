package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// pressLog is a widget that takes presses and lists its pointer events.
type pressLog struct {
	Button
	got  []PointerKind
	drag *Drag // begun by the first move of a press
}

func (l *pressLog) Event(e Event) bool {
	if e, ok := e.(*PointerEvent); ok {
		switch e.Kind {
		case PointerDown, PointerUp, PointerCancel:
			l.got = append(l.got, e.Kind)
		case PointerMove:
			if l.drag != nil && l.pressed {
				l.Root().BeginDrag(l.drag)
			}
		}
	}
	return true
}

// TestLostRelease: a press of a button that never was released (radgo
// #104) ends the old press, and goes where it lands.
func TestLostRelease(t *testing.T) {
	a, b := &pressLog{}, &pressLog{}
	r, _ := newTestRoot(t, 300, 200, Column(a, b))
	at := func(w Widget) (float64, float64) {
		wr := w.WidgetBase().WindowRect()
		return wr.X + wr.W/2, wr.Y + wr.H/2
	}
	send := func(w Widget, btn window.Button, down bool) {
		x, y := at(w)
		r.Handle(window.ButtonEvent{Button: btn, Pressed: down, X: x, Y: y})
	}
	want := func(step string, l *pressLog, kinds ...PointerKind) {
		t.Helper()
		if !slices.Equal(l.got, kinds) {
			t.Errorf("%s: got pointer events %v, want %v", step, l.got, kinds)
		}
		l.got = nil
	}

	send(a, window.ButtonLeft, true) // its release is lost
	send(b, window.ButtonLeft, true)
	send(b, window.ButtonLeft, false)
	want("lost release, old widget", a, PointerDown, PointerCancel)
	want("lost release, new widget", b, PointerDown, PointerUp)
	if r.capture != nil || r.buttons != 0 {
		t.Errorf("capture %T, buttons %b held", r.capture, r.buttons)
	}

	// A release the window found lost, and says so by its position,
	// cancels the press: no click, no paste, no drop.
	send(a, window.ButtonMiddle, true)
	r.Handle(window.ButtonEvent{Button: window.ButtonMiddle, X: -1 << 20, Y: -1 << 20})
	want("a release reported lost", a, PointerDown, PointerCancel)
	if r.capture != nil || r.buttons != 0 {
		t.Errorf("reported lost: capture %T, buttons %b held", r.capture, r.buttons)
	}

	// Two buttons at once are still one press, and a release that comes
	// twice does not end the other button's.
	send(a, window.ButtonLeft, true)
	send(b, window.ButtonRight, true)
	send(b, window.ButtonRight, false)
	send(b, window.ButtonRight, false)
	if r.capture != Widget(a) {
		t.Errorf("a doubled right release ended the left press: capture %T", r.capture)
	}
	send(b, window.ButtonLeft, false)
	want("two buttons", a, PointerDown, PointerDown, PointerUp, PointerUp)
	want("two buttons, the other widget", b)

	// A drag in the window whose release is lost ends with nothing
	// dropped.
	ended := []window.DragAction{}
	a.drag = &Drag{Text: "x", OnEnd: func(act window.DragAction) { ended = append(ended, act) }}
	send(a, window.ButtonLeft, true)
	x, y := at(a)
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: x + 1, Y: y})
	if r.Dragging() != a.drag {
		t.Fatal("no drag began")
	}
	a.got = nil
	send(b, window.ButtonLeft, true)
	send(b, window.ButtonLeft, false)
	want("after a drag", b, PointerDown, PointerUp)
	if r.Dragging() != nil || !slices.Equal(ended, []window.DragAction{window.DragNone}) {
		t.Errorf("drag %v still on, ended with %v", r.Dragging(), ended)
	}
}

// TestLostReleaseThenPopup: after a lost release on the window, a press
// that closes the popup it went down on is still over at once (#88).
func TestLostReleaseThenPopup(t *testing.T) {
	r, _, _ := newPopupRoot(t)
	btn := &pressLog{}
	r.SetContent(Column(btn, NewLabel("content")))
	r.Frame()
	r.PopupMenuAt([]*MenuItem{{Label: "One"}, {Label: "Two"}}, gfx.Rect{X: 100, Y: 60, W: 60, H: 20}, window.PopupBelow, nil)
	r.Frame()
	l := r.layers[0]
	if l.win == nil {
		t.Fatal("no popup")
	}
	r.buttons = buttonBit(window.ButtonLeft) // a press on the window, never released
	mr := l.Widget.WidgetBase().WindowRect()
	r.buttonOn(l, gfx.Point{X: mr.X + mr.W/2, Y: mr.Y - 5}, window.ButtonLeft, true) // its margin
	if len(r.layers) != 0 || r.buttons != 0 || r.capture != nil {
		t.Errorf("%d layers, buttons %b held, capture %T; want the menu closed and the press over", len(r.layers), r.buttons, r.capture)
	}
}
