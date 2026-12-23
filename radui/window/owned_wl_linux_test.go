//go:build linux

package window

import "testing"

// ownedWlFake starts the fake compositor, with xdg-dialog-v1 when
// dialogs is set, configuring each new toplevel on its first commit.
func ownedWlFake(t *testing.T, dialogs bool) *wlFake {
	t.Setenv("RADUI_BACKEND", "wayland")
	var gs []wlFakeGlobal
	if dialogs {
		gs = []wlFakeGlobal{{"xdg_wm_dialog_v1", 1}}
	}
	return newWlFake(t, wlFakeOptions{
		Globals: gs,
		Hook: func(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
			switch {
			case iface == "xdg_surface" && op == 1: // get_toplevel
				s.mu.Lock()
				clear(s.conf)
				s.mu.Unlock()
			case iface == "xdg_wm_dialog_v1" && op == 1: // get_xdg_dialog(id, toplevel)
				s.bind(wle.Uint32(a), "xdg_dialog_v1")
				return true
			}
			return false
		},
	})
}

// ownedTop returns the fake's latest xdg_toplevel id.
func ownedTop(s *wlFake) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.top
}

// reqIndex returns the position in the request log of the first
// request on object id with opcode op, or -1.
func reqIndex(s *wlFake, id uint32, op uint16) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, r := range s.reqs {
		if r.id == id && r.op == op {
			return i
		}
	}
	return -1
}

func TestWaylandOwnedDialog(t *testing.T) {
	s := ownedWlFake(t, true)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	owner, err := a.NewWindow(Options{Title: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	ownerTop := ownedTop(s)
	d, err := a.NewWindow(Options{Title: "dialog", Owner: owner, Modal: true})
	if err != nil {
		t.Fatal(err)
	}
	dTop := ownedTop(s)
	sync := func() {
		if err := a.be.(*wlBackend).conn.Roundtrip(); err != nil {
			t.Fatal(err)
		}
	}

	// The owner has no buffer yet, so it is no parent: set_parent
	// (xdg_toplevel op 1) waits for its first frame, then names it.
	sync()
	if i := reqIndex(s, dTop, 1); i >= 0 {
		t.Error("set_parent sent before the owner mapped")
	}
	showHideFrame(t, owner)
	sync()
	parents := 0
	for _, r := range s.requests("xdg_toplevel") {
		if r.id == dTop && r.op == 1 {
			parents++
			if p := wle.Uint32(r.args); p != ownerTop {
				t.Errorf("set_parent(%d), want the owner's toplevel %d", p, ownerTop)
			}
		}
	}
	if parents != 1 {
		t.Errorf("%d set_parent requests, want 1", parents)
	}
	gets := s.requests("xdg_wm_dialog_v1")
	if len(gets) != 1 || wle.Uint32(gets[0].args[4:]) != dTop {
		t.Fatalf("get_xdg_dialog requests %v, want one for toplevel %d", gets, dTop)
	}
	dlg := wle.Uint32(gets[0].args)
	if reqIndex(s, dlg, 1) < 0 {
		t.Error("no set_modal")
	}

	// The owner's Hide hides the dialog, destroying its xdg_dialog_v1
	// before its toplevel; Show makes both again with the new parent.
	owner.Hide()
	sync()
	if d.Visible() {
		t.Error("dialog visible after its owner's Hide")
	}
	if di, ti := reqIndex(s, dlg, 0), reqIndex(s, dTop, 0); di < 0 || ti < 0 || di > ti {
		t.Errorf("hide: xdg_dialog destroy at %d, toplevel destroy at %d", di, ti)
	}
	owner.Show()
	if !d.Visible() {
		t.Fatal("dialog not shown with its owner")
	}
	newDTop := ownedTop(s)
	sync()
	if i := reqIndex(s, newDTop, 1); i >= 0 {
		t.Error("after Show: set_parent sent before the owner mapped again")
	}
	showHideFrame(t, owner)
	sync()
	var newOwnerTop uint32
	for _, r := range s.requests("xdg_toplevel") {
		if r.id == newDTop && r.op == 1 {
			newOwnerTop = wle.Uint32(r.args)
		}
	}
	if newOwnerTop == 0 || newOwnerTop == ownerTop || newOwnerTop == newDTop {
		t.Errorf("after Show: set_parent(%d), want the owner's new toplevel (old %d)", newOwnerTop, ownerTop)
	}
	gets = s.requests("xdg_wm_dialog_v1")
	if len(gets) != 2 || wle.Uint32(gets[1].args[4:]) != newDTop {
		t.Fatalf("after Show: get_xdg_dialog requests %v", gets)
	}
	dlg2 := wle.Uint32(gets[1].args)
	if reqIndex(s, dlg2, 1) < 0 {
		t.Error("after Show: no set_modal")
	}

	// Closing the owner closes the dialog first, xdg_dialog before
	// its toplevel, and that toplevel before the owner's.
	owner.Close() // ends with a roundtrip
	if !d.Closed() {
		t.Fatal("dialog open after its owner closed")
	}
	di, ti, oi := reqIndex(s, dlg2, 0), reqIndex(s, newDTop, 0), reqIndex(s, newOwnerTop, 0)
	if di < 0 || ti < 0 || oi < 0 || di > ti || ti > oi {
		t.Errorf("close order: xdg_dialog %d, dialog toplevel %d, owner toplevel %d", di, ti, oi)
	}
}

func TestWaylandOwnedWithoutDialogProtocol(t *testing.T) {
	s := ownedWlFake(t, false)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	owner, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	ownerTop := ownedTop(s)
	showHideFrame(t, owner) // mapped: set_parent goes with the dialog's toplevel
	if _, err := a.NewWindow(Options{Owner: owner, Modal: true}); err != nil {
		t.Fatal(err)
	}
	dTop := ownedTop(s)
	if i := reqIndex(s, dTop, 1); i < 0 {
		t.Error("no set_parent without xdg-dialog-v1")
	} else if p := reqParent(s, i); p != ownerTop {
		t.Errorf("set_parent(%d), want %d", p, ownerTop)
	}
	if n := len(s.requests("xdg_wm_dialog_v1")); n != 0 {
		t.Errorf("%d xdg_wm_dialog_v1 requests without the global", n)
	}
}

// reqParent returns the first argument of request i in the log.
func reqParent(s *wlFake, i int) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return wle.Uint32(s.reqs[i].args)
}

func TestWaylandToolWindow(t *testing.T) {
	s := ownedWlFake(t, true)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	owner, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	ownerTop := ownedTop(s)
	showHideFrame(t, owner)
	tw, err := a.NewWindow(Options{Owner: owner, Modal: true, ToolWindow: true, Positioned: true, ScreenX: 50, ScreenY: 60})
	if err != nil {
		t.Fatal(err)
	}
	if !tw.ToolWindow() || tw.Modal() {
		t.Errorf("ToolWindow %v, Modal %v; want true, false", tw.ToolWindow(), tw.Modal())
	}
	if err := a.be.(*wlBackend).conn.Roundtrip(); err != nil {
		t.Fatal(err)
	}
	tTop := ownedTop(s)
	if i := reqIndex(s, tTop, 1); i < 0 {
		t.Error("no set_parent for a tool window")
	} else if p := reqParent(s, i); p != ownerTop {
		t.Errorf("set_parent(%d), want %d", p, ownerTop)
	}
	if n := len(s.requests("xdg_wm_dialog_v1")); n != 0 {
		t.Errorf("%d xdg_wm_dialog_v1 requests for a tool window, want 0", n)
	}
	owner.Close()
	if !tw.Closed() {
		t.Error("tool window open after its owner closed")
	}
}
