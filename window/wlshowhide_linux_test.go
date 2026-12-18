//go:build linux

package window

import (
	"image"
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
)

// showHideWlFake starts the fake compositor with icons, and with
// xdg-activation-v1 when activation is set. It configures each new
// toplevel on its first commit, and answers a token request with
// "fresh".
func showHideWlFake(t *testing.T, activation bool) *wlFake {
	t.Setenv("RADUI_BACKEND", "wayland")
	var gs []wlFakeGlobal
	if activation {
		gs = []wlFakeGlobal{{"xdg_activation_v1", 1}}
	}
	return newWlFake(t, wlFakeOptions{
		Icons:   true,
		Globals: gs,
		Hook: func(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
			switch {
			case iface == "xdg_surface" && op == 1: // get_toplevel: configure on its first commit
				s.mu.Lock()
				clear(s.conf)
				s.mu.Unlock()
			case iface == "xdg_activation_v1" && op == 1: // get_activation_token
				s.bind(wle.Uint32(a), "xdg_activation_token_v1")
				return true
			case iface == "xdg_activation_token_v1" && op == 3: // commit
				s.send(id, 0, "fresh")
				return true
			}
			return false
		},
	})
}

// showHideActivations returns the tokens of xdg_activation_v1.activate
// requests and the surfaces they name.
func showHideActivations(s *wlFake) (tokens []string, surfaces []uint32) {
	for _, r := range s.requests("xdg_activation_v1") {
		if r.op == 2 {
			tok, rest := str(r.args)
			tokens, surfaces = append(tokens, tok), append(surfaces, wle.Uint32(rest))
		}
	}
	return tokens, surfaces
}

func showHideAttaches(s *wlFake) (all, null int) {
	for _, r := range s.requests("wl_surface") {
		if r.op == 1 {
			all++
			if wle.Uint32(r.args) == 0 {
				null++
			}
		}
	}
	return all, null
}

func showHideCount(s *wlFake, iface string, op uint16) int {
	n := 0
	for _, r := range s.requests(iface) {
		if r.op == op {
			n++
		}
	}
	return n
}

func showHideFrame(t *testing.T, w *Window) {
	t.Helper()
	fb := w.Framebuffer()
	if fb == nil {
		t.Fatal("no framebuffer")
	}
	fb.Clear(gfx.RGB(10, 20, 30))
	if err := w.Present(); err != nil {
		t.Fatal(err)
	}
}

// Hide destroys the toplevel and attaches a null buffer; Show makes a
// new toplevel with the window's title, app ID, limits and icon, waits
// for its configure and reports a ResizeEvent; an activation token is
// held until the first frame after Show; Activate("") asks for a token.
func TestShowHideWayland(t *testing.T) {
	s := showHideWlFake(t, true)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "hide me", AppID: "org.example.Hide", MinWidth: 100, MinHeight: 80})
	if err != nil {
		t.Fatal(err)
	}
	ww := w.be.(*wlWindow)
	if err := w.SetIcon(image.NewNRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	showHideFrame(t, w)
	for range a.PollTimeout(0) {
	}

	w.Hide()
	wlPump(t, a, "toplevel destroyed", func() bool { return showHideCount(s, "xdg_surface", 0) == 1 })
	if n := showHideCount(s, "xdg_toplevel", 0); n != 1 {
		t.Errorf("%d xdg_toplevel.destroy, want 1", n)
	}
	all, null := showHideAttaches(s)
	if null != 1 {
		t.Errorf("%d null attaches after Hide, want 1", null)
	}
	if w.SetKeepAbove(true) {
		t.Error("SetKeepAbove = true on Wayland")
	}
	if w.be.activate("x") {
		t.Error("activate on a hidden window's backend = true") // Window.Activate would show it first
	}
	// Drawing while hidden attaches nothing, and changes are kept.
	showHideFrame(t, w)
	if err := w.SetMinSize(120, 90); err != nil {
		t.Fatal(err)
	}
	if err := w.SetSize(400, 300); err != nil {
		t.Fatal(err)
	}
	w.SetMaximized(true) // kept for Show
	if n, _ := showHideAttaches(s); n != all {
		t.Errorf("present while hidden attached a buffer")
	}
	if ww.exportHandle() != "" {
		t.Error("export handle while hidden")
	}

	wlPump(t, a, "events while hidden", func() bool { return true })
	w.Show()
	if ww.top == nil || !ww.configured {
		t.Fatal("Show returned without a configured toplevel")
	}
	if n := showHideCount(s, "xdg_wm_base", 2); n != 2 {
		t.Errorf("%d get_xdg_surface, want 2", n)
	}
	titles := 0
	for _, r := range s.requests("xdg_toplevel") {
		if r.op == 2 {
			if tt, _ := str(r.args); tt == "hide me" {
				titles++
			}
		}
	}
	if titles != 2 || showHideCount(s, "xdg_toplevel", 3) != 2 {
		t.Errorf("title sent %d times, app ID %d, want 2 each", titles, showHideCount(s, "xdg_toplevel", 3))
	}
	var minW int32
	for _, r := range s.requests("xdg_toplevel") {
		if r.op == 8 { // set_min_size
			minW = int32(wle.Uint32(r.args))
		}
	}
	if minW != 120 {
		t.Errorf("last min width %d, want 120 (set while hidden)", minW)
	}
	if n := showHideCount(s, "xdg_toplevel", 9); n != 1 { // set_maximized
		t.Errorf("%d set_maximized, want 1 (asked for while hidden)", n)
	}
	if n := showHideCount(s, "xdg_toplevel_icon_manager_v1", 2); n != 2 { // set_icon
		t.Errorf("%d set_icon, want 2", n)
	}
	evs := wlPump(t, a, "resize after show", func() bool { return true })
	resized := false
	for _, e := range evs {
		if r, ok := e.(ResizeEvent); ok && r.Width == 400 && r.Height == 300 {
			resized = true
		}
	}
	if !resized {
		t.Errorf("no 400x300 ResizeEvent after Show; events %#v", evs)
	}

	// Activate with a token: held until the first frame.
	if !w.Activate("launch-token") {
		t.Fatal("Activate = false")
	}
	// A round trip makes sure an activate sent now would have reached
	// the fake compositor.
	if err := ww.b.conn.Roundtrip(); err != nil {
		t.Fatal(err)
	}
	if toks, _ := showHideActivations(s); len(toks) != 0 {
		t.Fatalf("activated before the first frame after Show: %q", toks)
	}
	showHideFrame(t, w)
	wlPump(t, a, "held activation", func() bool { toks, _ := showHideActivations(s); return len(toks) == 1 })
	toks, surfs := showHideActivations(s)
	if toks[0] != "launch-token" || surfs[0] != ww.surface.ID() {
		t.Errorf("activate(%q, %d), want launch-token on %d", toks[0], surfs[0], ww.surface.ID())
	}

	// Without a token: one is asked for, then used.
	if !w.Activate("") {
		t.Fatal("Activate(\"\") = false")
	}
	wlPump(t, a, "own token", func() bool { toks, _ := showHideActivations(s); return len(toks) == 2 })
	if toks, _ := showHideActivations(s); toks[1] != "fresh" {
		t.Errorf("second activation token %q, want fresh", toks[1])
	}
	if n := showHideCount(s, "xdg_activation_token_v1", 4); n != 1 { // destroy
		t.Errorf("%d token destroys, want 1", n)
	}
}

// Without xdg-activation-v1, Activate reports false; a frame callback
// from before Hide does not mark a hidden window ready.
func TestShowHideWaylandNoActivation(t *testing.T) {
	s := showHideWlFake(t, false)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	ww := w.be.(*wlWindow)
	showHideFrame(t, w)
	if !ww.frameWait {
		t.Fatal("no frame callback pending")
	}
	var cb uint32
	for _, r := range s.requests("wl_surface") {
		if r.op == 3 { // frame
			cb = wle.Uint32(r.args)
		}
	}
	w.Hide()
	if ww.frameWait {
		t.Error("frame still awaited after Hide")
	}
	s.send(cb, 0, uint32(1)) // wl_callback.done, late
	wlPump(t, a, "late frame callback", func() bool { return true })
	if ww.frameWait || w.frameReady {
		t.Errorf("late callback: frameWait %v frameReady %v", ww.frameWait, w.frameReady)
	}
	if w.Activate("tok") {
		t.Error("Activate = true without xdg-activation-v1")
	}
	if !w.Visible() {
		t.Error("Activate did not show the window")
	}
}

// A frame callback asked for before Hide and delivered after Show, when
// a new one is awaited, leaves the window waiting for the new one.
func TestShowHideWaylandOldFrameAfterShow(t *testing.T) {
	s := showHideWlFake(t, false)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	ww := w.be.(*wlWindow)
	frames := func() []uint32 {
		var out []uint32
		for _, r := range s.requests("wl_surface") {
			if r.op == 3 { // frame
				out = append(out, wle.Uint32(r.args))
			}
		}
		return out
	}
	showHideFrame(t, w)
	if err := ww.b.conn.Roundtrip(); err != nil {
		t.Fatal(err)
	}
	old := frames()
	if len(old) != 1 {
		t.Fatalf("%d frame callbacks, want 1", len(old))
	}
	w.Hide()
	w.Show()
	if ww.top == nil || !ww.configured {
		t.Fatal("Show returned without a configured toplevel")
	}
	showHideFrame(t, w)
	if err := ww.b.conn.Roundtrip(); err != nil {
		t.Fatal(err)
	}
	if n := len(frames()); n != 2 || !w.FramePending() {
		t.Fatalf("after Show: %d frame callbacks, FramePending %v", n, w.FramePending())
	}
	s.send(old[0], 0, uint32(1)) // wl_callback.done for the old one
	if err := ww.b.conn.Roundtrip(); err != nil {
		t.Fatal(err)
	}
	if !w.FramePending() {
		t.Error("an old frame callback after Show ended the wait for the new one")
	}
}
