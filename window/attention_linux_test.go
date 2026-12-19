//go:build linux

package window

import (
	"encoding/binary"
	"testing"

	"git.radon.win/radon/radui-go/v2/internal/x11"
	"git.radon.win/radon/radui-go/v2/internal/x11/x11test"
)

// TestAttentionX11Fake checks that RequestAttention sends the root a
// _NET_WM_STATE client message that adds _NET_WM_STATE_DEMANDS_ATTENTION
// (EWMH: action 1, source 1 for an application).
func TestAttentionX11Fake(t *testing.T) {
	const opSendEvent = 25
	s, a, b := x11Fake(t, x11test.Options{})
	w, ww := x11FakeWindow(t, a)
	before := len(showHideX11Reqs(s, opSendEvent))
	x11Watchdog(t, s, func() {
		if !w.RequestAttention() {
			t.Error("RequestAttention = false on X11")
		}
		b.c.Sync()
	})
	sends := showHideX11Reqs(s, opSendEvent)[before:]
	if len(sends) != 1 {
		t.Fatalf("%d SendEvents, want 1", len(sends))
	}
	if dest := binary.LittleEndian.Uint32(sends[0].Data[4:]); dest != b.scr.Root {
		t.Errorf("sent to %#x, want the root %#x", dest, b.scr.Root)
	}
	ev := sends[0].Data[12:44]
	u := func(i int) uint32 { return binary.LittleEndian.Uint32(ev[i:]) }
	at := b.atoms
	if ev[0] != x11.EvClientMessage || ev[1] != 32 || u(4) != ww.id || u(8) != at.netWMState {
		t.Fatalf("client message % x", ev[:12])
	}
	if at.netWMStateDemandsAttention == 0 {
		t.Fatal("_NET_WM_STATE_DEMANDS_ATTENTION not interned")
	}
	if u(12) != 1 || u(16) != at.netWMStateDemandsAttention || u(20) != 0 || u(24) != 1 {
		t.Errorf("data %d %d %d %d, want 1 %d 0 1", u(12), u(16), u(20), u(24), at.netWMStateDemandsAttention)
	}
}

// TestAttentionWayland checks that RequestAttention asks for an
// activation token without an input serial or surface, and activates
// the window with it; without xdg-activation-v1 it reports false.
func TestAttentionWayland(t *testing.T) {
	s := showHideWlFake(t, true)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{AppID: "org.example.Attention"})
	if err != nil {
		t.Fatal(err)
	}
	ww := w.be.(*wlWindow)
	showHideFrame(t, w)
	if !w.RequestAttention() {
		t.Fatal("RequestAttention = false")
	}
	wlPump(t, a, "attention token", func() bool { toks, _ := showHideActivations(s); return len(toks) == 1 })
	toks, surfs := showHideActivations(s)
	if toks[0] != "fresh" || surfs[0] != ww.surface.ID() {
		t.Errorf("activate(%q, %d), want fresh on %d", toks[0], surfs[0], ww.surface.ID())
	}
	if n := showHideCount(s, "xdg_activation_token_v1", 0); n != 0 { // set_serial
		t.Errorf("%d set_serial, want 0", n)
	}
	if n := showHideCount(s, "xdg_activation_token_v1", 2); n != 0 { // set_surface
		t.Errorf("%d set_surface, want 0", n)
	}
	if n := showHideCount(s, "xdg_activation_token_v1", 1); n != 1 { // set_app_id
		t.Errorf("%d set_app_id, want 1", n)
	}
}

func TestAttentionWaylandNoActivation(t *testing.T) {
	showHideWlFake(t, false)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if w.RequestAttention() {
		t.Error("RequestAttention = true without xdg-activation-v1")
	}
}
