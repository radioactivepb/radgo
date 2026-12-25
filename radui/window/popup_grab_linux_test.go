//go:build linux

package window

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// grabFixture is a renderFixture whose compositor has a seat, with a press
// just made.
func grabFixture(t *testing.T) *renderFixture {
	f := newRenderFixture(t, renderWlOptions{globals: []wlFakeGlobal{{"wl_seat", 9}}}, Options{})
	if f.ww.b.seat == nil {
		t.Fatal("no seat")
	}
	f.ww.b.grabSerial = 7
	f.draw(f.w, true)
	f.events()
	return f
}

// popup opens a popup and draws it. It returns the events up to its frame.
func (f *renderFixture) popup(parent *Window, grab bool) (*Window, []Event) {
	f.t.Helper()
	p, err := parent.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 30, W: 60, H: 20}, Width: 80, Height: 40, Grab: grab})
	if err != nil {
		f.t.Fatal(err)
	}
	evs := f.events()
	f.draw(p, true)
	return p, append(evs, f.events()...)
}

func closes(evs []Event) (ws []*Window) {
	for _, e := range evs {
		if e, ok := e.(CloseEvent); ok {
			ws = append(ws, e.Window)
		}
	}
	return ws
}

// popupOrder lists the grabs (+) and destroys (-) of xdg_popups in order. They
// are numbered as they were made.
func popupOrder(s *wlFake) (out []int) {
	n, made := map[uint32]int{}, 0
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.reqs {
		switch {
		case r.iface == "xdg_surface" && r.op == 2: // get_popup
			made++
			n[wle.Uint32(r.args)] = made
		case r.iface == "xdg_popup" && r.op == 0:
			out = append(out, -n[r.id])
		case r.iface == "xdg_popup" && r.op == 1:
			out = append(out, n[r.id])
		}
	}
	return out
}

// Mutter ends the connection when a popup grabs while another window of the
// app has a popup with a grab ("parent not top most surface"). The older one
// and its submenu go first, topmost first, and the app is told.
func TestPopupGrabOtherWindow(t *testing.T) {
	f := grabFixture(t)
	w2, err := f.a.NewWindow(Options{Width: 200, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	f.events()
	f.draw(w2, true)
	f.events()
	menu, _ := f.popup(f.w, true)
	sub, evs := f.popup(menu, true)
	if c := closes(evs); len(c) != 0 {
		t.Fatalf("a submenu closed %v", c)
	}
	other, evs := f.popup(w2, true)
	if c := closes(evs); !slices.Equal(c, []*Window{sub, menu}) {
		t.Errorf("closed %v, want the submenu and the menu of the first window", c)
	}
	if o := popupOrder(f.s); !slices.Equal(o, []int{1, 2, -2, -1, 3}) {
		t.Errorf("grabs and destroys %v, want 1 2 -2 -1 3", o)
	}
	// Until the app has closed them they take frames, and a popup over
	// them goes the same way.
	f.draw(menu, true)
	late, evs := f.popup(menu, true)
	if c := closes(evs); !slices.Equal(c, []*Window{late}) {
		t.Errorf("closed %v, want the popup over the dismissed one", c)
	}
	late.Close()
	sub.Close()
	menu.Close()
	f.draw(other, true)
	f.events()
	if f.a.Err() != nil {
		t.Fatal(f.a.Err())
	}
}

// So it is over a popup that the compositor itself has dismissed, until the
// app has closed that one.
func TestPopupOverDismissed(t *testing.T) {
	f := grabFixture(t)
	menu, _ := f.popup(f.w, true)
	f.s.send(menu.be.(*wlWindow).popup.ID(), 1) // popup_done
	f.ww.b.conn.Roundtrip()
	sub, evs := f.popup(menu, true)
	if c := closes(evs); !slices.Equal(c, []*Window{menu, sub}) {
		t.Errorf("closed %v, want the menu and the submenu", c)
	}
	if o := popupOrder(f.s); !slices.Equal(o, []int{1}) {
		t.Errorf("grabs and destroys %v, want the menu's grab alone", o)
	}
	sub.Close()
	menu.Close()
	f.events()
	if f.a.Err() != nil {
		t.Fatal(f.a.Err())
	}
}

// A menu that opens during a drag has no grab: with one, wlroots dropped the
// drag and never told its source. After the next press menus grab again.
func TestPopupGrabDuringDrag(t *testing.T) {
	f := grabFixture(t)
	b := f.ww.b
	b.pressSerial = 7
	b.clip.dnd.src, b.clip.dnd.srcSerial = &wayland.DataSource{}, 7
	menu, _ := f.popup(f.w, true)
	if o := popupOrder(f.s); len(o) != 0 {
		t.Errorf("grabs and destroys %v during a drag, want none", o)
	}
	menu.Close()
	b.pressSerial, b.grabSerial = 8, 8 // the old drag's target still reads
	f.popup(f.w, true)
	if o := popupOrder(f.s); !slices.Equal(o, []int{-1, 2}) {
		t.Errorf("grabs and destroys %v, want the first menu gone and the second's grab", o)
	}
	b.clip.dnd.src = nil
}

// A popup over one without a grab opens without one too: Mutter ends the
// connection otherwise.
func TestPopupGrabOverUngrabbed(t *testing.T) {
	f := grabFixture(t)
	tip, _ := f.popup(f.w, false)
	if _, evs := f.popup(tip, true); len(closes(evs)) != 0 {
		t.Errorf("closed %v", closes(evs))
	}
	if o := popupOrder(f.s); len(o) != 0 {
		t.Errorf("grabs and destroys %v, want none", o)
	}
}

// Mutter dismisses a popup that no longer touches its parent when it is next
// drawn, and ends the connection if that one has a popup of its own ("not
// top most popup"). Both go before that frame.
func TestPopupOutsideShrunkParent(t *testing.T) {
	f := grabFixture(t)
	menu, _ := f.popup(f.w, false)
	sub, _ := f.popup(menu, false)
	mw := menu.be.(*wlWindow)
	mw.pendX = 150 // the fixture's window is 200 wide
	f.draw(menu, true)
	if c := closes(f.events()); len(c) != 0 {
		t.Fatalf("closed %v inside the window", c)
	}
	f.w.SetSize(100, 100)
	f.draw(f.w, true)
	f.draw(menu, true)
	if c := closes(f.events()); !slices.Equal(c, []*Window{sub, menu}) {
		t.Errorf("closed %v, want the submenu and the menu", c)
	}
	if o := popupOrder(f.s); !slices.Equal(o, []int{-2, -1}) {
		t.Errorf("destroys %v, want both", o)
	}
	f.draw(menu, true)
	f.events()
	if f.a.Err() != nil {
		t.Fatal(f.a.Err())
	}
}

// Popups stay where they are on the screen when their window's title bar goes
// or comes, so Position, from the content's corner, changes.
func TestPopupPositionTitleBar(t *testing.T) {
	f := grabFixture(t)
	menu, _ := f.popup(f.w, false)
	h := f.ww.titleH()
	if h == 0 {
		t.Fatal("no title bar of its own")
	}
	x, y := menu.Position()
	f.w.SetDecorated(false)
	f.events()
	f.draw(f.w, true)
	if nx, ny := menu.Position(); nx != x || ny != y+h {
		t.Errorf("at %d,%d without the title bar, want %d,%d", nx, ny, x, y+h)
	}
	f.w.SetDecorated(true)
	f.events()
	f.draw(f.w, true)
	if nx, ny := menu.Position(); nx != x || ny != y {
		t.Errorf("at %d,%d with the title bar again, want %d,%d", nx, ny, x, y)
	}
}

// A press that was on its way to the title bar when the window hid does
// nothing.
func TestDecoButtonHidden(t *testing.T) {
	f := grabFixture(t)
	f.ww.b.ptrX, f.ww.b.ptrY = 100, 5
	f.w.Hide()
	f.ww.decoButton(8, 0x110, true)
	f.ww.decoButton(9, 0x111, true)
	f.ww.decoButton(9, 0x110, false)
	f.events()
	if f.a.Err() != nil {
		t.Fatal(f.a.Err())
	}
}

// A configure for the focus that was sent before the compositor saw the frame
// with SetSize's size doesn't take that size back.
func TestSetSizeLateConfigure(t *testing.T) {
	f := grabFixture(t)
	th := int32(f.ww.titleH())
	f.w.SetSize(300, 150)
	f.draw(f.w, true)
	f.events() // the answer to this frame, or it takes an entry set below away
	f.w.SetSize(320, 160)
	configure := func(w, h int32, states ...uint32) {
		f.s.mu.Lock()
		top, xs := f.s.top, f.s.xsurf
		f.s.mu.Unlock()
		f.s.send(top, 0, w, h, states)
		f.s.send(xs, 0, uint32(9))
		f.ww.b.conn.Roundtrip()
		for range f.a.PollTimeout(0) {
		}
	}
	// It read neither frame: the size is that of the first one. The
	// Roundtrip's answer is behind it.
	f.ww.geoms.old = [][2]int{{200, 100 + int(th)}}
	configure(200, 100+th, 4)
	if w, h := f.w.Size(); w != 320 || h != 160 {
		t.Errorf("%dx%d after a late configure, want 320x160", w, h)
	}
	// The user's own resize to such a size counts.
	f.ww.geoms.old = [][2]int{{250, 100 + int(th)}}
	configure(250, 100+th, 4, 3)
	if w, h := f.w.Size(); w != 250 || h != 100 {
		t.Errorf("%dx%d after the user's resize, want 250x100", w, h)
	}
}
