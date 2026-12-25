//go:build linux

package window

import (
	"os"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/radui/platform/wayland"
	"git.radon.win/radon/radgo/radui/platform/wayland/xkb"
)

// The compositor sends keys, new sizes and a repeat time so short that a busy
// app gets repeats too, all in one go.
func TestWaylandKeyText(t *testing.T) {
	var kb atomic.Uint32
	s := newWlFake(t, wlFakeOptions{
		Globals: []wlFakeGlobal{{"wl_seat", 9}},
		Hook: func(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
			switch {
			case iface == "wl_registry":
				ifc, rest := str(a[4:])
				nid := wle.Uint32(rest[4:])
				s.bind(nid, ifc)
				if ifc == "wl_seat" {
					s.send(nid, 0, uint32(wayland.SeatKeyboard))
				}
				return true
			case iface == "wl_seat" && op == 1:
				s.bind(wle.Uint32(a), "wl_keyboard")
				kb.Store(wle.Uint32(a))
				return true
			}
			return false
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
	f := &renderFixture{t: t, s: s, a: a, w: w, ww: w.be.(*wlWindow)}
	f.events()
	f.draw(w, true)
	src, err := os.ReadFile("../platform/wayland/xkb/testdata/golden/us.xkb")
	if err != nil {
		t.Fatal(err)
	}
	if f.ww.b.keymap, err = xkb.Parse(string(src)); err != nil {
		t.Fatal(err)
	}
	s.send(kb.Load(), 5, int32(1000), int32(1)) // repeat_info
	s.send(kb.Load(), 1, uint32(1), f.ww.surface.ID(), []uint32{})
	f.events()
	key := func(code, state uint32) { s.send(kb.Load(), 3, uint32(2), uint32(0), code, state) }
	size := func(n int32) {
		s.send(s.top, 0, 300+n, int32(200), []uint32{})
		s.send(s.xsurf, 0, uint32(100+n))
	}
	const evA, evB, evShift, evEnter = 30, 48, 42, 28
	var evs []Event
	for i := range int32(10) {
		key(evA, 1)
		size(2 * i)
		key(evShift, 1)
		key(evB, 1)
		a.Post(betweenEvent{})
		size(2*i + 1)
		key(evShift, 0)
		key(evB, 0)
		key(evA, 0)
		key(evEnter, 1)
		key(evEnter, 0)
		evs = append(evs, f.events()...)
	}
	checkKeyText(t, evs, "abababababababababab", 20)

	key(evA, 1)
	evs = nil
	for n, posts := 0, 0; n < 5 || posts < 5; {
		size(int32(30 + len(evs)))
		time.Sleep(2 * time.Millisecond)
		a.Post(betweenEvent{})
		for _, e := range f.events() {
			switch e := e.(type) {
			case KeyEvent:
				if e.Repeat {
					n++
				}
			case betweenEvent:
				posts++
			}
			evs = append(evs, e)
		}
	}
	want := ""
	for _, e := range evs {
		if k, ok := e.(KeyEvent); ok && k.Pressed {
			want += "a"
		}
	}
	checkKeyText(t, evs, want, 5)
}

// Without and with an input method, which gets the keys first and lets them
// pass.
func TestX11KeyTextE2E(t *testing.T) {
	for _, ime := range []bool{false, true} {
		r := newIMERig(t)
		if ime {
			r.enable(TextInputSpec{CaretH: 16})
		}
		r.settle(50 * time.Millisecond)
		r.evs = nil
		id := uint32(r.w.Native())
		for i := range uint32(10) {
			r.tap('a')
			r.ctl.ConfigureWindow(id, x11.Values{{Bit: x11.ConfigWidth, Val: 320 + i}})
			r.tap(0xff0d) // Return
			r.a.Post(betweenEvent{})
			r.tap('b')
			r.ctl.FakeInput(x11.EvMotionNotify, 0, int16(120+i), 150)
		}
		r.ctl.Sync()
		r.settle(500 * time.Millisecond)
		checkKeyText(t, r.evs, "abababababababababab", 20)
	}
}
