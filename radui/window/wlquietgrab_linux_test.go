//go:build linux

package window

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

func quietFixture(t *testing.T, takeGrab uint32, globals ...wlFakeGlobal) *renderFixture {
	f := newRenderFixture(t, renderWlOptions{takeGrab: takeGrab, globals: append(globals, wlFakeGlobal{"wl_seat", 9})}, Options{})
	b := f.ww.b
	b.pressSerial, b.grabSerial, b.quietSerial = 7, 7, 8
	f.draw(f.w, true)
	f.events()
	return f
}

// grabSerials lists the serials of the grabs asked for.
func grabSerials(s *wlFake) (out []uint32) {
	for _, q := range s.requests("xdg_popup") {
		if q.op == 1 {
			out = append(out, wle.Uint32(q.args[4:]))
		}
	}
	return out
}

// On Mutter a popup without a grab over a menu asks for one, with the serial
// of the latest input, else that of the last button press, and opens without
// a grab when neither is taken (#577).
func TestQuietGrabSerials(t *testing.T) {
	for _, tc := range []struct {
		take  uint32
		want  []uint32
		quiet bool
	}{
		{8, []uint32{8, 8}, true},
		{7, []uint32{8, 8, 7}, true},
		{99, []uint32{8, 8, 7}, false},
	} {
		f := quietFixture(t, tc.take, wlFakeGlobal{"gtk_shell1", 5})
		f.ww.b.grabSerial = 8
		if tc.take != 8 {
			f.wl.mu.Lock()
			f.wl.opts.takeGrab = 0 // for the menu
			f.wl.mu.Unlock()
		}
		menu, _ := f.popup(f.w, true)
		f.wl.mu.Lock()
		f.wl.opts.takeGrab = tc.take
		f.wl.mu.Unlock()
		p, evs := f.popup(menu, false)
		if c := closes(evs); len(c) > 0 {
			t.Errorf("serial %d taken: %d popups were closed", tc.take, len(c))
		}
		if got := grabSerials(f.s); !slices.Equal(got, tc.want) {
			t.Errorf("serial %d taken: grabs with %v, want %v", tc.take, got, tc.want)
		}
		ww := p.be.(*wlWindow)
		if ww.quiet.on != tc.quiet || ww.grabbed != tc.quiet || !ww.configured || ww.dismissed {
			t.Errorf("serial %d taken: quiet %v, grabbed %v, configured %v, dismissed %v", tc.take, ww.quiet.on, ww.grabbed, ww.configured, ww.dismissed)
		}
	}
}

// Other compositors get no quiet grab, and neither does a popup over the
// window itself.
func TestQuietGrabOnlyWhereNeeded(t *testing.T) {
	f := quietFixture(t, 0)
	menu, _ := f.popup(f.w, true)
	f.popup(menu, false)
	if got := grabSerials(f.s); len(got) != 1 {
		t.Errorf("without Mutter: grabs with %v, want only the menu's", got)
	}
	f = quietFixture(t, 0, wlFakeGlobal{"gtk_shell1", 5})
	f.popup(f.w, false)
	if got := grabSerials(f.s); len(got) != 0 {
		t.Errorf("over the window: grabs with %v, want none", got)
	}
}

// The keyboard goes to the popup with the quiet grab and back: the menu keeps
// it, for the app. When it goes elsewhere the menu loses it once.
func TestQuietGrabKeepsKeys(t *testing.T) {
	f := quietFixture(t, 0, wlFakeGlobal{"gtk_shell1", 5})
	menu, _ := f.popup(f.w, true)
	f.ww.b.seatCaps(wayland.SeatKeyboard)
	k := f.ww.b.keyboard
	id := func(w *Window) uint32 { return w.be.(*wlWindow).surface.ID() }
	focus := func() (out []bool) {
		for _, e := range f.events() {
			if e, ok := e.(FocusEvent); ok {
				if e.Window != menu {
					t.Error("another window than the menu had the focus")
				}
				out = append(out, e.Focused)
			}
		}
		return out
	}
	k.OnEnter(20, id(menu), nil)
	if got := focus(); !slices.Equal(got, []bool{true}) {
		t.Fatalf("the menu's focus: %v", got)
	}
	p, _ := f.popup(menu, false)
	k.OnLeave(21, id(menu))
	k.OnEnter(22, id(p), nil)
	if got := focus(); len(got) > 0 || f.ww.b.kbFocus != menu.be {
		t.Errorf("under the popup the menu's focus went %v", got)
	}
	k.OnLeave(23, id(p))
	k.OnEnter(24, id(menu), nil)
	if got := focus(); len(got) > 0 || f.ww.b.kbFocus != menu.be {
		t.Errorf("after the popup the menu's focus went %v", got)
	}
	k.OnLeave(25, id(menu))
	k.OnEnter(26, id(p), nil)
	gone := id(p)
	p.Close()
	k.OnLeave(27, gone) // it was closed before the leave was read
	if got := focus(); !slices.Equal(got, []bool{false}) || f.ww.b.kbFocus != nil {
		t.Errorf("when the keyboard left the app the menu's focus went %v", got)
	}
}
