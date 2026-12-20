package window

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// evString describes the events without their windows, for comparing.
func evString(evs []Event) string {
	var b strings.Builder
	for _, e := range evs {
		switch e := e.(type) {
		case TouchEvent:
			fmt.Fprintf(&b, "touch%d %d %g,%g; ", e.Kind, e.ID, e.X, e.Y)
		case PenEvent:
			fmt.Fprintf(&b, "pen%d %g,%g; ", e.Kind, e.X, e.Y)
		case PointerEvent:
			fmt.Fprintf(&b, "ptr%d %g,%g; ", e.Kind, e.X, e.Y)
		case ButtonEvent:
			fmt.Fprintf(&b, "btn%d %v %g,%g; ", e.Button, e.Pressed, e.X, e.Y)
		default:
			fmt.Fprintf(&b, "%T; ", e)
		}
	}
	return b.String()
}

func drain(a *App) []Event {
	var evs []Event
	for e := range a.PollTimeout(0) {
		evs = append(evs, e)
	}
	return evs
}

func TestTouchEmulation(t *testing.T) {
	a, _ := newFakeApp()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	a.pushTouch(TouchEvent{w, TouchDown, 7, 10, 20, 0})
	a.pushTouch(TouchEvent{w, TouchDown, 8, 50, 60, 0}) // a second finger: touch only
	a.pushTouch(TouchEvent{w, TouchMove, 8, 51, 61, 0})
	a.pushTouch(TouchEvent{w, TouchMove, 7, 11, 21, 0})
	a.pushTouch(TouchEvent{w, TouchUp, 7, 12, 22, 0})
	// The first finger is up but the second is still down: a new finger
	// does not take the pointer over.
	a.pushTouch(TouchEvent{w, TouchDown, 9, 5, 5, 0})
	a.pushTouch(TouchEvent{w, TouchCancel, 8, 51, 61, 0})
	a.pushTouch(TouchEvent{w, TouchUp, 9, 5, 5, 0})
	a.pushTouch(TouchEvent{w, TouchDown, 3, 1, 2, 0})
	a.pushTouch(TouchEvent{w, TouchCancel, 3, 1, 2, 0})
	got := evString(drain(a))
	want := "touch0 7 10,20; ptr0 10,20; btn1 true 10,20; " +
		"touch0 8 50,60; touch1 8 51,61; " +
		"touch1 7 11,21; ptr0 11,21; " +
		"touch2 7 12,22; btn1 false 12,22; ptr2 12,22; " +
		"touch0 9 5,5; touch3 8 51,61; touch2 9 5,5; " +
		"touch0 3 1,2; ptr0 1,2; btn1 true 1,2; touch3 3 1,2; btn1 false 1,2; ptr2 1,2; "
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestTouchNoEmulation(t *testing.T) {
	a, _ := newFakeApp()
	w, _ := a.NewWindow(Options{NoTouchEmulation: true})
	a.pushTouch(TouchEvent{w, TouchDown, 1, 10, 20, 0})
	a.pushTouch(TouchEvent{w, TouchUp, 1, 10, 20, 0})
	a.pushPen(PenEvent{Window: w, Kind: PenEnter})
	a.pushPen(PenEvent{Window: w, Kind: PenDown})
	a.pushPen(PenEvent{Window: w, Kind: PenUp})
	a.pushPen(PenEvent{Window: w, Kind: PenLeave})
	got := evString(drain(a))
	want := "touch0 1 10,20; touch2 1 10,20; pen0 0,0; pen3 0,0; pen4 0,0; pen1 0,0; "
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	p, err := w.NewPopup(PopupOptions{Width: 10, Height: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !p.noTouchEmu {
		t.Error("a popup does not inherit NoTouchEmulation")
	}
}

func TestPenEmulation(t *testing.T) {
	a, _ := newFakeApp()
	w, _ := a.NewWindow(Options{})
	a.pushPen(PenEvent{Window: w, Kind: PenEnter, X: 1, Y: 1})
	a.pushPen(PenEvent{Window: w, Kind: PenMove, X: 2, Y: 2})
	a.pushPen(PenEvent{Window: w, Kind: PenDown, X: 2, Y: 2, Pressure: 0.5})
	a.pushPen(PenEvent{Window: w, Kind: PenUp, X: 3, Y: 3})
	a.pushPen(PenEvent{Window: w, Kind: PenDown, X: 4, Y: 4, BarrelButton: true})
	// The pen leaves with its tip down (the backend lost the release):
	// the emulated right button is released all the same.
	a.pushPen(PenEvent{Window: w, Kind: PenLeave, X: 5, Y: 5})
	got := evString(drain(a))
	want := "pen0 1,1; ptr1 1,1; pen2 2,2; ptr0 2,2; pen3 2,2; btn1 true 2,2; pen4 3,3; btn1 false 3,3; " +
		"pen3 4,4; btn2 true 4,4; pen1 5,5; btn2 false 5,5; ptr2 5,5; "
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestTouchInputUnsupported(t *testing.T) {
	a, _ := newFakeApp()
	if err := a.TouchInput(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("fake backend: TouchInput = %v, want ErrUnsupported", err)
	}
	a.err = errors.New("gone")
	if err := a.TouchInput(); err != a.err {
		t.Errorf("TouchInput = %v, want the app's error", err)
	}
}

func TestGestureEventTarget(t *testing.T) {
	w := &Window{}
	for _, e := range []Event{TouchEvent{Window: w}, PenEvent{Window: w}, GestureEvent{Window: w}} {
		if e.Target() != w {
			t.Errorf("%T.Target is not its Window", e)
		}
	}
}
