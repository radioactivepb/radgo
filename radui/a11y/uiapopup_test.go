package a11y

import (
	"fmt"
	"slices"
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/a11ypopup"
	"git.radon.win/radon/radgo/radui/internal/winhook"
)

// Native popup windows as fragment roots of their own (radgo #36), on
// the fake UIA.

const popHWND = 0x2001

// popupTree is a window with a button and an open menu that reaches
// past the window's bottom edge (300).
func popupTree() *Tree {
	return &Tree{Root: 1, Focus: 21, Nodes: map[uint64]*Node{
		1:  {ID: 1, Role: RoleWindow, Name: "App", States: Active, Bounds: gfx.Rect{W: 400, H: 300}, Children: []uint64{2, 20}},
		2:  {ID: 2, Role: RoleButton, Name: "OK", Actions: []Action{Click}, Bounds: gfx.Rect{X: 10, Y: 10, W: 80, H: 30}},
		20: {ID: 20, Role: RoleMenu, Name: "Edit", Bounds: gfx.Rect{X: 50, Y: 250, W: 100, H: 60}, Children: []uint64{21, 22}},
		21: {ID: 21, Role: RoleMenuItem, Name: "Cut", States: Focusable | Focused, Actions: []Action{Click}, Bounds: gfx.Rect{X: 50, Y: 255, W: 100, H: 25}},
		22: {ID: 22, Role: RoleMenuItem, Name: "Copy", States: Focusable, Actions: []Action{Click}, Bounds: gfx.Rect{X: 50, Y: 280, W: 100, H: 25}},
	}}
}

// the menu's popup window: client area from (45, 245) in the tree.
var popMenu = []a11ypopup.Popup{{Node: 20, Native: popHWND, X: 45, Y: 245}}

func (r *uiaRig) bounds(p uintptr) uiaRect {
	r.t.Helper()
	rect := testMem.alloc(unsafe.Sizeof(uiaRect{}))
	if hr := hresult(comCall(r.qi(p, &iidIRawElementProviderFragment), 5, rect)); hr != sOK {
		r.t.Fatalf("get_BoundingRectangle: %#x", hr)
	}
	return *(*uiaRect)(ptrAt(rect))
}

func (r *uiaRig) fragRoot(p uintptr) uintptr {
	r.t.Helper()
	out := testMem.alloc(ptrSize)
	if hr := hresult(comCall(r.qi(p, &iidIRawElementProviderFragment), 8, out)); hr != sOK {
		r.t.Fatalf("get_FragmentRoot: %#x", hr)
	}
	return r.keep(readWord(out))
}

func (r *uiaRig) hitAt(root uintptr, x, y float64) uintptr {
	r.t.Helper()
	out := testMem.alloc(ptrSize)
	args := append(append(f64Args(x), f64Args(y)...), out)
	if hr := hresult(comCall(r.qi(root, &iidIRawElementProviderFragmentRoot), 3, args...)); hr != sOK {
		r.t.Fatalf("ElementProviderFromPoint: %#x", hr)
	}
	return r.keep(readWord(out))
}

// popupRoot asks for popup window hwnd's root as UIA does, through the
// hook with winhook.Popup set as package window sets it.
func (r *uiaRig) popupRoot(hwnd uintptr) uintptr {
	r.t.Helper()
	if _, ok := r.hook(hwnd, winhook.WM_GETOBJECT|winhook.Popup, 0, lParamRoot()); !ok {
		r.t.Fatal("WM_GETOBJECT of the popup not handled")
	}
	r.u.mu.Lock()
	p := r.u.roots[hwnd]
	r.u.mu.Unlock()
	clientAddRef(p)
	return r.keep(p)
}

func (r *uiaRig) children(p uintptr) []uint64 {
	var ids []uint64
	for c := r.nav(p, navFirstChild); c != 0; c = r.nav(c, navNextSibling) {
		ids = append(ids, r.nodeID(c))
	}
	return ids
}

func TestUIAPopupFragments(t *testing.T) {
	r := newRig(t)
	t.Cleanup(func() { r.hook(popHWND, winhook.WM_DESTROY, 0, 0) })
	r.u.perWin = map[uintptr][3]float64{rigHWND: {100, 200, 1.5}, popHWND: {300, 700, 2}}
	r.ad.setPopups(1, popMenu)
	r.ad.Update(1, popupTree())
	r.flush()

	// The window's root does not reach into the popup.
	root := r.root(rigHWND)
	if got := r.children(root); !slices.Equal(got, []uint64{2}) {
		t.Errorf("window root's children %v, want [2]", got)
	}
	if id := r.nodeID(r.nav(root, navLastChild)); id != 2 {
		t.Errorf("window root's last child %d", id)
	}

	// The popup's root is the menu, with its items under it.
	proot := r.popupRoot(popHWND)
	if v, _ := prop(proot, uiaControlTypePropertyID); v != int32(uiaMenuControlTypeID) {
		t.Errorf("popup root control type %v, want the menu's", v)
	}
	if v, _ := prop(proot, uiaNamePropertyID); v != "Edit" {
		t.Errorf("popup root name %v", v)
	}
	if got := r.children(proot); !slices.Equal(got, []uint64{21, 22}) {
		t.Errorf("popup root's children %v, want [21 22]", got)
	}
	if p := r.nav(proot, navParent); p != 0 {
		t.Errorf("popup root has a parent: node %d", r.nodeID(p))
	}
	cut := r.nav(proot, navFirstChild)
	if id := r.nodeID(r.nav(cut, navParent)); id != 20 {
		t.Errorf("parent of Cut is node %d, want the menu", id)
	}
	if fr := r.fragRoot(cut); r.nodeID(fr) != 20 {
		t.Errorf("Cut's fragment root is node %d, want the menu", r.nodeID(fr))
	}
	if fr := r.fragRoot(r.nav(root, navFirstChild)); fr == 0 || r.nodeID(fr) != 1 {
		t.Errorf("OK's fragment root is not the window's root")
	}

	// Bounds at each window's own scale: the popup's from its origin
	// (300, 700) at 2, the window's from (100, 200) at 1.5.
	if b := r.bounds(cut); b != (uiaRect{300 + 5*2, 700 + 10*2, 200, 50}) {
		t.Errorf("Cut's bounds %+v", b)
	}
	if b := r.bounds(proot); b != (uiaRect{300 + 5*2, 700 + 5*2, 200, 120}) {
		t.Errorf("menu's bounds %+v", b)
	}
	if b := r.bounds(r.nav(root, navFirstChild)); b != (uiaRect{115, 215, 120, 45}) {
		t.Errorf("OK's bounds %+v", b)
	}

	// Hit testing: the popup's root finds Copy; the window's root does
	// not find the menu under its own area.
	if id := r.nodeID(r.hitAt(proot, 300+10*2, 700+40*2)); id != 22 {
		t.Errorf("hit in the popup gives node %d, want Copy", id)
	}
	if p := r.hitAt(root, 100+60*1.5, 200+260*1.5); p != 0 {
		t.Errorf("hit on the window over the menu gives node %d, want NULL", r.nodeID(p))
	}

	// Focus is on Cut: both roots answer it.
	for _, rt := range []uintptr{proot, root} {
		out := testMem.alloc(ptrSize)
		if hr := hresult(comCall(r.qi(rt, &iidIRawElementProviderFragmentRoot), 4, out)); hr != sOK || r.nodeID(r.keep(readWord(out))) != 21 {
			t.Errorf("GetFocus: %#x", hr)
		}
	}

	// The layer falls back into the window: the popup's objects stop
	// answering and the menu is a child of the window's root again.
	r.ad.setPopups(1, nil)
	r.ad.Update(1, popupTree())
	r.flush()
	if _, hr := prop(cut, uiaNamePropertyID); hr != uiaEElementNotAvailable {
		t.Errorf("Cut of the gone popup answers %#x", hr)
	}
	if _, hr := prop(proot, uiaNamePropertyID); hr != uiaEElementNotAvailable {
		t.Errorf("root of the gone popup answers %#x", hr)
	}
	if got := r.children(root); !slices.Equal(got, []uint64{2, 20}) {
		t.Errorf("window root's children %v, want [2 20]", got)
	}
	cut2 := r.element(root, 21)
	if fr := r.fragRoot(cut2); r.nodeID(fr) != 1 {
		t.Errorf("Cut in the window: fragment root node %d", r.nodeID(fr))
	}

	// Shown in a popup again, then the popup window is destroyed: its
	// objects go, the window's stay.
	r.ad.setPopups(1, popMenu)
	r.ad.Update(1, popupTree())
	r.flush()
	if _, hr := prop(cut2, uiaNamePropertyID); hr != uiaEElementNotAvailable {
		t.Errorf("Cut's window element answers %#x after moving into a popup", hr)
	}
	proot = r.popupRoot(popHWND)
	cut = r.nav(proot, navFirstChild)
	ok := r.nav(root, navFirstChild)
	r.hook(popHWND, winhook.WM_DESTROY, 0, 0)
	r.flush()
	if _, hr := prop(cut, uiaNamePropertyID); hr != uiaEElementNotAvailable {
		t.Errorf("Cut answers %#x after its popup window was destroyed", hr)
	}
	if v, hr := prop(ok, uiaNamePropertyID); hr != sOK || v != "OK" {
		t.Errorf("OK answers %v %#x after the popup window was destroyed", v, hr)
	}
	// The gone window is not served again, though widget has not named
	// its popups since: its handle may be reused.
	r.ad.Update(1, popupTree())
	r.flush()
	if _, ok := r.hook(popHWND, winhook.WM_GETOBJECT|winhook.Popup, 0, lParamRoot()); ok {
		t.Error("the destroyed popup window is served after the next Update")
	}
	if got := r.children(root); !slices.Equal(got, []uint64{2, 20}) {
		t.Errorf("window root's children %v after the popup window went, want [2 20]", got)
	}
	// Another window's list does not end window 1's record of it.
	r.ad.setPopups(2, nil)
	// A list made before the window went still names it: filtered.
	r.ad.setPopups(1, popMenu)
	r.ad.Update(1, popupTree())
	r.flush()
	if _, ok := r.hook(popHWND, winhook.WM_GETOBJECT|winhook.Popup, 0, lParamRoot()); ok {
		t.Error("a late list served the destroyed popup window")
	}
	// Once a list leaves it out, a new popup with the same handle is
	// served.
	r.ad.setPopups(1, nil)
	r.ad.setPopups(1, popMenu)
	r.ad.Update(1, popupTree())
	r.flush()
	if v, _ := prop(r.popupRoot(popHWND), uiaNamePropertyID); v != "Edit" {
		t.Errorf("a new popup window with the old handle: root name %v", v)
	}
}

// TestUIAPopupHook: a popup window nobody named is left to
// DefWindowProc; a top-level window whose handle a popup had gets a
// window root.
func TestUIAPopupHook(t *testing.T) {
	r := newRig(t)
	t.Cleanup(func() { r.hook(popHWND, winhook.WM_DESTROY|winhook.Popup, 0, 0) })
	r.ad.Update(1, popupTree())
	r.flush()
	if _, ok := r.hook(popHWND, winhook.WM_GETOBJECT|winhook.Popup, 0, lParamRoot()); ok {
		t.Error("an unnamed popup window was served")
	}
	r.ad.setPopups(1, popMenu)
	r.ad.Update(1, popupTree())
	r.flush()
	if v, _ := prop(r.popupRoot(popHWND), uiaControlTypePropertyID); v != int32(uiaMenuControlTypeID) {
		t.Errorf("popup root control type %v", v)
	}
	// Window 2 gets the popup's handle (Windows reused it): its root
	// is a window root, not the menu.
	r.ad.o.Native = func(win uint32) uintptr {
		if win == 2 {
			return popHWND
		}
		return 0x1000 + uintptr(win)
	}
	r.ad.Update(2, testTree())
	r.flush()
	root2 := r.root(popHWND)
	if v, _ := prop(root2, uiaNamePropertyID); v != "App" {
		t.Errorf("window 2's root answers name %v, want its tree's", v)
	}
	// Window 1 still names the popup: window 2's root stays.
	r.ad.Update(1, popupTree())
	r.flush()
	if v, hr := prop(root2, uiaNamePropertyID); hr != sOK || v != "App" {
		t.Errorf("window 2's root answers %v %#x after window 1 named the handle as its popup", v, hr)
	}
	// The menu window 1 cannot serve there stays in window 1's root.
	if got := r.children(r.root(0x1001)); !slices.Equal(got, []uint64{2, 20}) {
		t.Errorf("window 1's root children %v, want [2 20]", got)
	}
}

// TestUIAPopupPropertyEvents: an item of a menu in a popup that a client
// has seen raises its property events, and so does the popup's root.
func TestUIAPopupPropertyEvents(t *testing.T) {
	r := newRig(t)
	t.Cleanup(func() { r.hook(popHWND, winhook.WM_DESTROY|winhook.Popup, 0, 0) })
	r.ad.setPopups(1, popMenu)
	t1 := popupTree()
	r.ad.Update(1, t1)
	r.flush()
	proot := r.popupRoot(popHWND)
	r.nav(proot, navFirstChild) // a client has seen Cut
	r.u.events, r.u.structs, r.u.props = nil, nil, nil
	t2 := change(t1, func(n Node) Node { n.Name += "!"; return n }, 20, 21)
	r.ad.Update(1, t2)
	r.flush()
	want := []string{fmt.Sprint(uiaNamePropertyID, ` "Edit!"`), fmt.Sprint(uiaNamePropertyID, ` "Cut!"`)}
	for _, w := range want {
		if !slices.Contains(r.u.props, w) {
			t.Errorf("property events %q lack %q", r.u.props, w)
		}
	}
}

// TestUIAPopupEvents: a menu that opens in a popup raises MenuOpened on
// the popup's root.
func TestUIAPopupEvents(t *testing.T) {
	r := newRig(t)
	t.Cleanup(func() { r.hook(popHWND, winhook.WM_DESTROY, 0, 0) })
	t1 := popupTree()
	t1.Nodes[1] = &Node{ID: 1, Role: RoleWindow, Name: "App", States: Active, Bounds: gfx.Rect{W: 400, H: 300}, Children: []uint64{2}}
	t1.Focus = 2
	r.ad.Update(1, t1)
	r.flush()
	r.root(rigHWND)
	r.u.events, r.u.structs, r.u.props = nil, nil, nil
	r.ad.setPopups(1, popMenu)
	r.ad.Update(1, popupTree())
	r.flush()
	if !slices.Contains(r.u.events, uiaMenuOpenedEventID) {
		t.Errorf("events %v, want MenuOpened", r.u.events)
	}
}

func TestUIASnapPopups(t *testing.T) {
	s := newSnap(popupTree())
	s.setPopups([]a11ypopup.Popup{
		{Node: 20, Native: popHWND, X: 45, Y: 245},
		{Node: 21, Native: 0x2002}, // already in a popup
		{Node: 2, Native: popHWND}, // the window listed twice
		{Node: 1, Native: 0x2003},  // the root
		{Node: 99, Native: 0x2004}, // no such node
		{Node: 2, Native: 0},       // no window
	})
	if len(s.pops) != 1 || s.pops[popHWND].top != 20 {
		t.Errorf("pops %+v", s.pops)
	}
	for id, want := range map[uint64]uintptr{1: 0, 2: 0, 20: popHWND, 21: popHWND, 22: popHWND} {
		if got := s.frag[id]; got != want {
			t.Errorf("frag[%d] = %#x, want %#x", id, got, want)
		}
	}
	if !s.isPopupTop(20) || s.isPopupTop(21) || s.isPopupTop(2) {
		t.Error("isPopupTop")
	}
	if got := s.fragChildren(1); !slices.Equal(got, []uint64{2}) {
		t.Errorf("fragChildren(root) = %v", got)
	}
	if s.sibling(2, 1) != 0 {
		t.Error("the button has the menu as a sibling")
	}
}

// TestUIASnapDropPopup: a popup that cannot be served gives its nodes to
// the fragment its top hangs from.
func TestUIASnapDropPopup(t *testing.T) {
	s := newSnap(popupTree())
	s.setPopups([]a11ypopup.Popup{{Node: 21, Native: 0x2002}, {Node: 20, Native: popHWND}})
	if s.frag[21] != 0x2002 || s.frag[22] != popHWND {
		t.Fatalf("frag %v", s.frag)
	}
	s.dropPopup(0x2002)
	for id, want := range map[uint64]uintptr{20: popHWND, 21: popHWND, 22: popHWND} {
		if got := s.frag[id]; got != want {
			t.Errorf("after the inner popup: frag[%d] = %#x, want %#x", id, got, want)
		}
	}
	if got := s.fragChildren(20); !slices.Equal(got, []uint64{21, 22}) {
		t.Errorf("fragChildren(menu) = %v", got)
	}
	s.dropPopup(popHWND)
	s.dropPopup(popHWND) // not there: nothing
	if len(s.frag) != 0 || len(s.pops) != 0 {
		t.Errorf("after both: frag %v, pops %v", s.frag, s.pops)
	}
	if got := s.fragChildren(1); !slices.Equal(got, []uint64{2, 20}) {
		t.Errorf("fragChildren(root) = %v", got)
	}
}
