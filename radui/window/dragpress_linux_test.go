//go:build linux

package window

import (
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// dragFixture is a window with the pointer over it on a compositor with data
// devices.
func dragFixture(t *testing.T) (f *renderFixture, enter func(serial uint32) []Event, button func(serial, btn, state uint32) []Event) {
	bar := &titleBarWlFake{}
	s := newWlFake(t, wlFakeOptions{
		Globals: []wlFakeGlobal{{"wl_seat", 9}, {"wl_data_device_manager", 3}},
		Hook: func(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
			if iface == "wl_data_device_manager" {
				s.bind(wle.Uint32(a), []string{"wl_data_source", "wl_data_device"}[op])
				return true
			}
			return bar.hook(s, iface, id, op, a)
		},
	})
	t.Setenv("RADUI_BACKEND", "wayland")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	t.Cleanup(a.Close)
	w, err := a.NewWindow(Options{Width: 200, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	f = &renderFixture{t: t, s: s, a: a, w: w, ww: w.be.(*wlWindow)}
	f.events()
	f.draw(w, true)
	bar.mu.Lock()
	ptr := bar.pointer
	bar.mu.Unlock()
	enter = func(serial uint32) []Event {
		s.send(ptr, 0, serial, f.ww.surface.ID(), int32(80<<8), int32(90<<8))
		return f.events()
	}
	enter(5)
	return f, enter, func(serial, btn, state uint32) []Event {
		s.send(ptr, 3, serial, uint32(0), btn, state)
		return f.events()
	}
}

func buttons(evs []Event) (out []bool) {
	for _, e := range evs {
		if e, ok := e.(ButtonEvent); ok {
			out = append(out, e.Pressed)
		}
	}
	return out
}

// The button that began a drag out of the window belongs to the drag. The app
// gets its release and a leave when the drag starts: KWin sends no leave for
// it, and the button stayed held for the app.
func TestStartDragReleasesButtons(t *testing.T) {
	f, enter, button := dragFixture(t)
	if b := buttons(button(6, wayland.BtnLeft, 1)); len(b) != 1 || !b[0] {
		t.Fatalf("press gave %v", b)
	}
	if !f.w.StartDrag(map[string][]byte{MimeText: []byte("x")}) {
		t.Fatal("no drag")
	}
	evs := f.events()
	left := false
	for _, e := range evs {
		if e, ok := e.(PointerEvent); ok && e.Kind == PointerLeave {
			left = true
		}
	}
	if b := buttons(evs); len(b) != 1 || b[0] || !left {
		t.Errorf("events at the drag's start: %v, want a release and a leave", evs)
	}
	if f.w.StartDrag(map[string][]byte{MimeText: []byte("x")}) {
		t.Error("a second drag began with the same press")
	}
	// Escape ends the drag, the pointer comes back, and Mutter sends the
	// button's release then: the app has had it.
	f.s.send(f.ww.b.clip.dnd.src.ID(), 2) // cancelled
	f.events()
	enter(9)
	if b := buttons(button(10, wayland.BtnLeft, 0)); len(b) != 0 {
		t.Errorf("button events %v for a release the app has had", b)
	}
}

// A compositor that sent the button's release before it read start_drag
// ignores that request, and the source would wait for an end forever.
func TestStartDragAfterRelease(t *testing.T) {
	f, _, button := dragFixture(t)
	button(6, wayland.BtnLeft, 1)
	if !f.w.StartDrag(map[string][]byte{MimeText: []byte("x")}) {
		t.Fatal("no drag")
	}
	f.events()
	ends := func(evs []Event) (out []DragEndEvent) {
		for _, e := range evs {
			if e, ok := e.(DragEndEvent); ok {
				out = append(out, e)
			}
		}
		return out
	}
	// Another button's release says nothing.
	if e := ends(button(7, wayland.BtnRight, 0)); len(e) != 0 {
		t.Errorf("right button ended the drag: %v", e)
	}
	if e := ends(button(8, wayland.BtnLeft, 0)); len(e) != 1 || e[0].Action != DragNone || e[0].Window != f.w {
		t.Errorf("ends %v, want one without an action", e)
	}
	// After a drop the next press is another one's.
	button(9, wayland.BtnLeft, 1)
	if !f.w.StartDrag(map[string][]byte{MimeText: []byte("x")}) {
		t.Fatal("no second drag")
	}
	f.events()
	button(11, wayland.BtnLeft, 1)
	if e := ends(button(12, wayland.BtnLeft, 0)); len(e) != 0 {
		t.Errorf("a later click ended the drag: %v", e)
	}
	if f.a.Err() != nil {
		t.Fatal(f.a.Err())
	}
}

// A window hidden with a button held lets go of it at once: KWin 6 once sent
// neither its release nor a leave. What still comes for it is not reported.
func TestHideReleasesButton(t *testing.T) {
	f, enter, button := dragFixture(t)
	button(6, wayland.BtnLeft, 1)
	f.w.Hide()
	evs := f.events()
	leaves := 0
	for _, e := range evs {
		if e, ok := e.(PointerEvent); ok && e.Kind == PointerLeave {
			leaves++
		}
	}
	if b := buttons(evs); len(b) != 1 || b[0] || leaves != 1 {
		t.Errorf("Hide gave %v, want one release and one leave", evs)
	}
	evs = append(enter(7), button(8, wayland.BtnLeft, 0)...)
	for _, e := range evs {
		switch e.(type) {
		case ButtonEvent, PointerEvent:
			t.Errorf("%T%+v for the hidden window", e, e)
		}
	}
}

// What the compositor sent for a popup before it knew that the popup was
// dismissed.
func TestDismissedPopupPointer(t *testing.T) {
	f, _, _ := dragFixture(t)
	b := f.ww.b
	pw := &wlWindow{w: &Window{app: f.a, width: 100, height: 100, scale: 1, parent: f.w}, b: b, parent: f.ww, dismissed: true}
	b.ptrFocus, b.ptrX, b.ptrY = pw, 10, 10
	f.a.queue = nil
	pw.pointerMoved()
	pw.pointerButton(9, wayland.BtnLeft, true)
	for _, e := range f.a.queue {
		t.Errorf("%T%+v for the dismissed popup", e, e)
	}
	b.ptrFocus, f.a.queue = nil, nil
}
