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
// (EWMH: action 1, source 1 for an application) and sets the ICCCM
// UrgencyHint (with InputHint and input 1, as GTK and Qt write it),
// which FocusIn clears down to InputHint alone.
func TestAttentionX11Fake(t *testing.T) {
	const opSendEvent = 25
	s, a, b := x11Fake(t, x11test.Options{})
	w, ww := x11FakeWindow(t, a)
	ww.b.kbFocus = nil // not focused: attention is wanted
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

	// The ICCCM UrgencyHint in WM_HINTS, cleared again on FocusIn.
	if flags := attentionWMHints(t, s); len(flags) != 1 || flags[0] != wmHintsInput|wmHintsUrgency {
		t.Fatalf("WM_HINTS flags %#x, want one with InputHint|UrgencyHint", flags)
	}
	var focus [32]byte
	focus[0], focus[1] = x11.EvFocusIn, 3 // NotifyNonlinear, mode Normal
	binary.LittleEndian.PutUint32(focus[4:], ww.id)
	x11Watchdog(t, s, func() {
		b.dispatch([][]byte{focus[:]})
		b.c.Sync()
	})
	if flags := attentionWMHints(t, s); len(flags) != 2 || flags[1] != wmHintsInput || ww.urgent {
		t.Errorf("WM_HINTS flags %#x after FocusIn (urgent %v), want InputHint|UrgencyHint then InputHint", flags, ww.urgent)
	}
}

// TestAttentionX11Focused checks that RequestAttention on a window
// that has the keyboard focus sends nothing and reports true.
func TestAttentionX11Focused(t *testing.T) {
	const opSendEvent = 25
	s, a, b := x11Fake(t, x11test.Options{})
	w, ww := x11FakeWindow(t, a)
	b.kbFocus = ww
	sends, hints := len(showHideX11Reqs(s, opSendEvent)), len(attentionWMHints(t, s))
	x11Watchdog(t, s, func() {
		if !w.RequestAttention() {
			t.Error("RequestAttention = false on a focused window")
		}
		b.c.Sync()
	})
	if n := len(showHideX11Reqs(s, opSendEvent)) - sends; n != 0 {
		t.Errorf("%d SendEvents for a focused window, want 0", n)
	}
	if n := len(attentionWMHints(t, s)) - hints; n != 0 || ww.urgent {
		t.Errorf("%d WM_HINTS writes (urgent %v) for a focused window, want 0", n, ww.urgent)
	}
}

// attentionWMHints returns the flags of every WM_HINTS ChangeProperty.
func attentionWMHints(t *testing.T, s *x11test.Server) []uint32 {
	t.Helper()
	const opChangeProperty = 18
	var flags []uint32
	for _, r := range showHideX11Reqs(s, opChangeProperty) {
		d := r.Data
		if binary.LittleEndian.Uint32(d[8:]) != x11.AtomWMHints {
			continue
		}
		if typ, n := binary.LittleEndian.Uint32(d[12:]), binary.LittleEndian.Uint32(d[20:]); typ != x11.AtomWMHints || d[16] != 32 || n != 9 {
			t.Errorf("WM_HINTS type %d format %d, %d items; want WM_HINTS, 32, 9", typ, d[16], n)
		}
		flags = append(flags, binary.LittleEndian.Uint32(d[24:]))
	}
	return flags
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
	ww.b.kbFocus = ww // a focused surface the token must not name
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

// TestAttentionWaylandThenActivate checks that Activate("") while a
// RequestAttention token is on its way asks again, naming the input
// (here the focused surface), and activates only with the new token.
func TestAttentionWaylandThenActivate(t *testing.T) {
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
	ww.b.kbFocus = ww
	// No dispatch between the two: the first token is still pending.
	if !w.RequestAttention() || !w.Activate("") {
		t.Fatal("RequestAttention or Activate(\"\") = false")
	}
	if !w.RequestAttention() { // a pending token with input is good enough
		t.Fatal("second RequestAttention = false")
	}
	wlPump(t, a, "activation", func() bool { toks, _ := showHideActivations(s); return len(toks) >= 1 })
	if err := ww.b.conn.Roundtrip(); err != nil {
		t.Fatal(err)
	}
	if toks, _ := showHideActivations(s); len(toks) != 1 {
		t.Errorf("%d activations %q, want 1", len(toks), toks)
	}
	if n := showHideCount(s, "xdg_activation_v1", 1); n != 2 { // get_activation_token
		t.Errorf("%d tokens asked for, want 2", n)
	}
	if n := showHideCount(s, "xdg_activation_token_v1", 2); n != 1 { // set_surface
		t.Errorf("%d set_surface, want 1 (the Activate token's)", n)
	}
	if n := showHideCount(s, "xdg_activation_token_v1", 4); n != 2 { // destroy
		t.Errorf("%d token destroys, want 2", n)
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
