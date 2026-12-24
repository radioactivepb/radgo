//go:build linux

package window

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/internal/x11/x11test"
)

// Options.Maximized is in _NET_WM_STATE before the window is mapped, beside
// the states of an owned window (#280).
func TestX11OpenMaximized(t *testing.T) {
	const opMapWindow, opChangeProperty = 8, 18
	s, a, b := x11Fake(t, x11test.Options{})
	owner, _ := x11FakeWindow(t, a)
	for _, modal := range []bool{false, true} {
		o := Options{Maximized: true}
		if modal {
			o.Owner, o.Modal = owner, true
		}
		var w *Window
		x11Watchdog(t, s, func() {
			var err error
			if w, err = a.NewWindow(o); err != nil {
				t.Error(err)
			}
		})
		if w == nil {
			return
		}
		id := w.be.(*x11Window).id
		var state []uint32
		for _, r := range s.Requests() {
			wd := showHideX11Words(r)
			if r.Major == opMapWindow && wd[0] == id {
				break
			}
			if r.Major == opChangeProperty && wd[0] == id && wd[1] == b.atoms.netWMState {
				state = wd[5 : 5+wd[4]]
			}
		}
		want := []uint32{b.atoms.netWMStateMaxH, b.atoms.netWMStateMaxV}
		if modal {
			want = append(want, b.ownedAtoms().stateModal)
		}
		if !slices.Equal(state, want) {
			t.Errorf("modal %v: _NET_WM_STATE %v, want %v", modal, state, want)
		}
	}
}
