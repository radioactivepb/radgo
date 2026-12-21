//go:build linux

package window

import (
	"encoding/binary"
	"math"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/internal/x11"
	"git.radon.win/radon/radgo/radui/internal/x11/x11test"
)

// x11PropSets returns, in order, the ChangeProperty (18) requests on
// window win as property atom and 32-bit values, with -1 standing for
// each MapWindow (8) of win.
func x11PropSets(s *x11test.Server, win uint32) (props []uint32, vals [][]uint32) {
	le := binary.LittleEndian
	for _, r := range s.Requests() {
		switch {
		case r.Major == 8 && len(r.Data) >= 8 && le.Uint32(r.Data[4:]) == win:
			props, vals = append(props, ^uint32(0)), append(vals, nil)
		case r.Major == 18 && len(r.Data) >= 24 && le.Uint32(r.Data[4:]) == win && r.Data[16] == 32:
			n := int(le.Uint32(r.Data[20:]))
			var vs []uint32
			for i := 0; i < n && 24+4*i+4 <= len(r.Data); i++ {
				vs = append(vs, le.Uint32(r.Data[24+4*i:]))
			}
			props, vals = append(props, le.Uint32(r.Data[8:])), append(vals, vs)
		}
	}
	return props, vals
}

// x11PropBeforeMap returns the values of the last ChangeProperty of
// prop on win before its n-th MapWindow (from 1), and whether there
// was one.
func x11PropBeforeMap(s *x11test.Server, win, prop uint32, n int) ([]uint32, bool) {
	props, vals := x11PropSets(s, win)
	var got []uint32
	found := false
	for i, p := range props {
		if p == ^uint32(0) {
			if n--; n == 0 {
				return got, found
			}
			continue
		}
		if p == prop {
			got, found = vals[i], true
		}
	}
	return nil, false
}

func TestX11OwnedDialog(t *testing.T) {
	s, a, _ := x11Fake(t, x11test.Options{})
	var owner, d *Window
	x11Watchdog(t, s, func() {
		var err error
		if owner, err = a.NewWindow(Options{Title: "owner"}); err != nil {
			t.Fatal(err)
		}
		if d, err = a.NewWindow(Options{Title: "dialog", Owner: owner, Modal: true}); err != nil {
			t.Fatal(err)
		}
	})
	oid, did := owner.be.(*x11Window).id, d.be.(*x11Window).id
	if v, ok := x11PropBeforeMap(s, did, x11.AtomWMTransientFor, 1); !ok || !slices.Equal(v, []uint32{oid}) {
		t.Errorf("WM_TRANSIENT_FOR before map = %v %v, want [%d]", v, ok, oid)
	}
	if v, ok := x11PropBeforeMap(s, did, s.Atom("_NET_WM_WINDOW_TYPE"), 1); !ok || !slices.Equal(v, []uint32{s.Atom("_NET_WM_WINDOW_TYPE_DIALOG")}) {
		t.Errorf("_NET_WM_WINDOW_TYPE before map = %v %v, want the dialog type", v, ok)
	}
	modal := s.Atom("_NET_WM_STATE_MODAL")
	if v, ok := x11PropBeforeMap(s, did, s.Atom("_NET_WM_STATE"), 1); !ok || !slices.Contains(v, modal) {
		t.Errorf("_NET_WM_STATE before map = %v %v, want MODAL", v, ok)
	}
	if _, ok := x11PropBeforeMap(s, oid, x11.AtomWMTransientFor, 1); ok {
		t.Error("the owner got WM_TRANSIENT_FOR")
	}

	// Hidden and shown with the owner: mapped again with MODAL.
	x11Watchdog(t, s, func() {
		owner.Hide()
		owner.Show()
		a.be.(*x11Backend).c.Sync()
	})
	if !d.Visible() {
		t.Fatal("dialog not shown with its owner")
	}
	if v, ok := x11PropBeforeMap(s, did, s.Atom("_NET_WM_STATE"), 2); !ok || !slices.Contains(v, modal) {
		t.Errorf("_NET_WM_STATE before the second map = %v %v, want MODAL", v, ok)
	}
	x11Watchdog(t, s, owner.Close)
	if !d.Closed() {
		t.Error("dialog open after its owner closed")
	}
}

func TestX11OwnedModeless(t *testing.T) {
	s, a, _ := x11Fake(t, x11test.Options{})
	var d *Window
	x11Watchdog(t, s, func() {
		owner, err := a.NewWindow(Options{})
		if err != nil {
			t.Fatal(err)
		}
		if d, err = a.NewWindow(Options{Owner: owner}); err != nil {
			t.Fatal(err)
		}
	})
	if v, ok := x11PropBeforeMap(s, d.be.(*x11Window).id, s.Atom("_NET_WM_STATE"), 1); ok && slices.Contains(v, s.Atom("_NET_WM_STATE_MODAL")) {
		t.Error("a modeless owned window is modal")
	}
}

func TestX11ToolWindow(t *testing.T) {
	s, a, _ := x11Fake(t, x11test.Options{})
	var owner, tw *Window
	x11Watchdog(t, s, func() {
		var err error
		if owner, err = a.NewWindow(Options{Title: "owner"}); err != nil {
			t.Fatal(err)
		}
		if tw, err = a.NewWindow(Options{Title: "tool", Width: 100, Height: 80, Owner: owner, Modal: true, ToolWindow: true,
			Positioned: true, ScreenX: 120, ScreenY: 70}); err != nil {
			t.Fatal(err)
		}
	})
	if !tw.ToolWindow() || tw.Modal() || owner.ToolWindow() {
		t.Errorf("ToolWindow %v, Modal %v, owner's ToolWindow %v; want true, false, false", tw.ToolWindow(), tw.Modal(), owner.ToolWindow())
	}
	oid, tid := owner.be.(*x11Window).id, tw.be.(*x11Window).id
	if v, ok := x11PropBeforeMap(s, tid, x11.AtomWMTransientFor, 1); !ok || !slices.Equal(v, []uint32{oid}) {
		t.Errorf("WM_TRANSIENT_FOR before map = %v %v, want [%d]", v, ok, oid)
	}
	if v, ok := x11PropBeforeMap(s, tid, s.Atom("_NET_WM_WINDOW_TYPE"), 1); !ok || !slices.Equal(v, []uint32{s.Atom("_NET_WM_WINDOW_TYPE_UTILITY")}) {
		t.Errorf("_NET_WM_WINDOW_TYPE before map = %v %v, want the utility type", v, ok)
	}
	skip := []uint32{s.Atom("_NET_WM_STATE_SKIP_TASKBAR"), s.Atom("_NET_WM_STATE_SKIP_PAGER")}
	checkState := func(n int) {
		t.Helper()
		v, ok := x11PropBeforeMap(s, tid, s.Atom("_NET_WM_STATE"), n)
		if !ok || !slices.Contains(v, skip[0]) || !slices.Contains(v, skip[1]) || slices.Contains(v, s.Atom("_NET_WM_STATE_MODAL")) {
			t.Errorf("_NET_WM_STATE before map %d = %v %v, want SKIP_TASKBAR and SKIP_PAGER, no MODAL", n, v, ok)
		}
	}
	checkState(1)
	// Created at the start position, kept there with USPosition.
	sc := tw.Scale()
	wantX, wantY := uint32(int32(math.Round(120*sc))), uint32(int32(math.Round(70*sc)))
	le := binary.LittleEndian
	created := false
	for _, r := range s.Requests() {
		if r.Major == 1 && len(r.Data) >= 16 && le.Uint32(r.Data[4:]) == tid {
			created = true
			if x, y := int16(le.Uint16(r.Data[12:])), int16(le.Uint16(r.Data[14:])); uint32(int32(x)) != wantX || uint32(int32(y)) != wantY {
				t.Errorf("created at %d,%d, want %d,%d", x, y, wantX, wantY)
			}
		}
	}
	if !created {
		t.Error("no CreateWindow seen")
	}
	if v, ok := x11PropBeforeMap(s, tid, x11.AtomWMNormalHints, 1); !ok || len(v) < 3 || v[0]&1 == 0 || v[1] != wantX || v[2] != wantY {
		t.Errorf("WM_NORMAL_HINTS before map = %v %v, want USPosition at %d,%d", v, ok, wantX, wantY)
	}

	// Hidden and shown with the owner: mapped again with its states.
	x11Watchdog(t, s, func() {
		owner.Hide()
		owner.Show()
		a.be.(*x11Backend).c.Sync()
	})
	if !tw.Visible() {
		t.Fatal("tool window not shown with its owner")
	}
	checkState(2)
	x11Watchdog(t, s, owner.Close)
	if !tw.Closed() {
		t.Error("tool window open after its owner closed")
	}
}
