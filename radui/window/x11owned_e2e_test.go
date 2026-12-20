//go:build linux

package window

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/internal/x11"
)

// TestX11OwnedE2E opens a modal owned window on Xvfb and reads its
// properties back through a second connection: WM_TRANSIENT_FOR names
// the owner, the window type is a dialog and the state holds MODAL. It
// also checks the window was created centered over its owner.
//
//	Xvfb :99 -screen 0 1280x800x24 & RADUI_E2E=1 DISPLAY=:99 go test -run X11OwnedE2E ./window
func TestX11OwnedE2E(t *testing.T) {
	needX11E2E(t)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	owner, err := a.NewWindow(Options{Title: "owner", Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	d, err := a.NewWindow(Options{Title: "dialog", Width: 200, Height: 100, Owner: owner, Modal: true})
	if err != nil {
		t.Fatal(err)
	}
	oid, did := uint32(owner.Native()), uint32(d.Native())
	atom := func(name string) uint32 {
		v, err := ctl.InternAtom(name, false)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	prop := func(p uint32) []uint32 {
		v, err := ctl.GetProperty(did, p, 64)
		if err != nil {
			t.Fatal(err)
		}
		return v.Uint32s()
	}
	if v := prop(x11.AtomWMTransientFor); !slices.Equal(v, []uint32{oid}) {
		t.Errorf("WM_TRANSIENT_FOR = %v, want [%d]", v, oid)
	}
	if v := prop(atom("_NET_WM_WINDOW_TYPE")); !slices.Equal(v, []uint32{atom("_NET_WM_WINDOW_TYPE_DIALOG")}) {
		t.Errorf("_NET_WM_WINDOW_TYPE = %v, want the dialog type", v)
	}
	if v := prop(atom("_NET_WM_STATE")); !slices.Contains(v, atom("_NET_WM_STATE_MODAL")) {
		t.Errorf("_NET_WM_STATE = %v, want MODAL", v)
	}
	// Without a window manager the window stays where it was made.
	ox, oy, _ := owner.ScreenPosition()
	dx, dy, _ := d.ScreenPosition()
	ow, oh := owner.Size()
	dw, dh := d.Size()
	if cx, cy := ox+(ow-dw)/2, oy+(oh-dh)/2; abs(dx-cx) > 1 || abs(dy-cy) > 1 {
		t.Errorf("dialog at %d,%d, want centered over the owner at %d,%d", dx, dy, cx, cy)
	}
}
