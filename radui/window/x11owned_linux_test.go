//go:build linux

package window

import (
	"encoding/binary"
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
