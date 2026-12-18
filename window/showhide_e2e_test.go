//go:build linux

package window

import (
	"encoding/binary"
	"os"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/internal/x11"
)

// TestShowHideWaylandE2E hides and shows a window twice under a real
// compositor and activates it: the compositor must take the new
// toplevel without a protocol error, and frames must flow again after
// Show (a frame callback only comes for a mapped surface). It runs
// under headless sway or Weston with RADUI_E2E=1.
func TestShowHideWaylandE2E(t *testing.T) {
	needWaylandE2E(t, "headless sway or Weston")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "show-hide", AppID: "radui-showhide", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	// frame presents and waits for the frame callback.
	frame := func(what string) {
		t.Helper()
		w.Framebuffer().Clear(gfxWhite)
		if err := w.Present(); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(3 * time.Second); w.FramePending(); {
			for range a.PollTimeout(20 * time.Millisecond) {
			}
			if a.Err() != nil {
				t.Fatalf("%s: %v", what, a.Err())
			}
			if time.Now().After(end) {
				t.Fatalf("%s: no frame callback", what)
			}
		}
	}
	frame("first frame")
	for i := range 2 {
		w.Hide()
		for range a.PollTimeout(100 * time.Millisecond) {
		}
		if a.Err() != nil {
			t.Fatalf("hide %d: %v", i, a.Err())
		}
		if !w.FramePending() {
			t.Fatal("FramePending false while hidden")
		}
		w.Show()
		frame("frame after Show")
	}
	// A maximized window comes back maximized (where the compositor
	// maximizes floating windows: Weston, not tiling sway).
	w.SetMaximized(true)
	for end := time.Now().Add(2 * time.Second); !w.State().Maximized && time.Now().Before(end); {
		frame("maximizing")
	}
	if !w.State().Maximized {
		t.Log("the compositor did not maximize the window; not checking that Show keeps it")
	} else {
		w.Hide()
		w.Show()
		for end := time.Now().Add(2 * time.Second); !w.State().Maximized && time.Now().Before(end); {
			frame("maximized after Show")
		}
		if !w.State().Maximized {
			t.Errorf("state %+v after Hide and Show of a maximized window", w.State())
		}
	}
	if !w.Activate("") {
		t.Log("no xdg-activation-v1 in this compositor")
	}
	for range a.PollTimeout(200 * time.Millisecond) {
	}
	frame("frame after Activate")
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
}

// TestShowHideX11E2E hides, shows and activates a window on a real X
// server (Xvfb, with RADUI_E2E=1 and DISPLAY set). With no window
// manager running, a second connection watches the root window: the
// window must be unmapped and withdrawn (the synthetic UnmapNotify),
// mapped again, and _NET_ACTIVE_WINDOW and _NET_WM_STATE requests must
// reach the root. The window keeps working afterwards.
func TestShowHideX11E2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	t.Setenv("RADUI_BACKEND", "x11")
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
	root := ctl.Screen().Root
	ctl.ChangeWindowAttributes(root, x11.Values{{Bit: x11.CWEventMask, Val: x11.SubstructureNotify}})
	ctl.Sync()
	w, err := a.NewWindow(Options{Title: "show-hide", Width: 120, Height: 80})
	if err != nil {
		t.Fatal(err)
	}
	id := uint32(w.Native())
	atoms, err := ctl.InternAtoms("_NET_ACTIVE_WINDOW", "_NET_WM_STATE", "_NET_WM_STATE_ABOVE")
	if err != nil {
		t.Fatal(err)
	}
	// expect waits for an event about our window that ok accepts.
	expect := func(what string, ok func(ev []byte) bool) {
		t.Helper()
		for range a.PollTimeout(0) {
		}
		if err := ctl.WaitEvent(time.Now().Add(2*time.Second), func(ev []byte) (bool, bool) {
			return true, ok(ev)
		}); err != nil {
			t.Fatalf("no %s: %v", what, err)
		}
	}
	unmap := func(synthetic bool) func(ev []byte) bool {
		return func(ev []byte) bool {
			return ev[0]&0x7f == x11.EvUnmapNotify && (ev[0]&0x80 != 0) == synthetic &&
				binary.LittleEndian.Uint32(ev[8:]) == id
		}
	}
	message := func(typ, d0, d1 uint32) func(ev []byte) bool {
		return func(ev []byte) bool {
			if x11.Code(ev) != x11.EvClientMessage {
				return false
			}
			cm := x11.DecodeClientMessage(ev)
			return cm.Window == id && cm.Type == typ && cm.Data[0] == d0 && cm.Data[1] == d1
		}
	}

	w.Hide()
	expect("UnmapNotify", unmap(false))
	expect("synthetic UnmapNotify", unmap(true))
	w.SetKeepAbove(true) // hidden: kept for Show
	w.Show()
	expect("MapNotify", func(ev []byte) bool {
		return x11.Code(ev) == x11.EvMapNotify && binary.LittleEndian.Uint32(ev[8:]) == id
	})
	p, err := ctl.GetProperty(id, atoms[1], 64)
	if err != nil || !slices.Contains(p.Uint32s(), atoms[2]) {
		t.Errorf("_NET_WM_STATE after Show %v (%v), want _NET_WM_STATE_ABOVE", p.Uint32s(), err)
	}
	w.Activate("x_TIME99")
	expect("_NET_ACTIVE_WINDOW", message(atoms[0], 1, 99))
	w.SetKeepAbove(false)
	expect("_NET_WM_STATE remove", message(atoms[1], 0, atoms[2]))

	w.Framebuffer().Clear(gfxWhite)
	if err := w.Present(); err != nil {
		t.Fatal(err)
	}
	for range a.PollTimeout(100 * time.Millisecond) {
	}
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
}
