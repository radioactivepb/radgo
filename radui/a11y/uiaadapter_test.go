package a11y

// Tests of the Windows adapter on top of the fake UIA (UIA_DESIGN.md
// section 12.1): tree mapping, properties, patterns, events, requests,
// Remove and Close, and the lock rule, all through the vtables a UIA
// client uses. They run on every platform.

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/unicode/segment"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/internal/winhook"
	"git.radon.win/radon/radgo/radui/internal/words"
)

type uiaRig struct {
	t      *testing.T
	u      *fakeUIA
	ad     *uiaAdapter
	reqs   chan Request
	active chan bool
	hook   winhook.Hook
	ptrs   []uintptr // client references to release at the end
}

const rigHWND = 0x1001 // window 1

func newRig(t *testing.T) *rig {
	t.Helper()
	checkLive(t)
	u := newFakeUIA(true)
	useFake(t, u)
	r := &uiaRig{t: t, u: u, reqs: make(chan Request, 64), active: make(chan bool, 4), hook: uiaHook(uiaHookFuncs)}
	r.ad = newUIAAdapter(&Options{
		Native:    func(win uint32) uintptr { return 0x1000 + uintptr(win) },
		OnRequest: func(q Request) { r.reqs <- q },
		OnActive:  func(on bool) { r.active <- on },
	})
	r.ad.forced = false
	t.Cleanup(func() {
		for _, p := range r.ptrs {
			clientRelease(p)
		}
		r.ad.Close()
		<-r.ad.done
		// WM_DESTROY of every window the test used: the fake core drops
		// what it kept, as a real one does.
		for _, h := range []uintptr{rigHWND, 0x1002} {
			r.hook(h, winhook.WM_DESTROY, 0, 0)
		}
		if n := u.outstanding(); n != 0 || u.misfree != 0 {
			t.Errorf("fake allocator: %d outstanding, %d bad frees", n, u.misfree)
		}
	})
	return r
}

type rig = uiaRig

// flush waits until the adapter thread has run every job posted so far.
func (r *uiaRig) flush() {
	done := make(chan struct{})
	r.ad.post(func() bool { close(done); return false })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		r.t.Fatal("adapter thread stuck")
	}
}

// keep files a client reference for release at the end.
func (r *uiaRig) keep(p uintptr) uintptr {
	if p != 0 {
		r.ptrs = append(r.ptrs, p)
	}
	return p
}

// root asks for window hwnd's root as UIA does (WM_GETOBJECT) and
// returns its Simple pointer with a client reference.
func (r *uiaRig) root(hwnd uintptr) uintptr {
	r.t.Helper()
	if _, ok := r.hook(hwnd, winhook.WM_GETOBJECT, 0, lParamRoot()); !ok {
		r.t.Fatal("WM_GETOBJECT not handled")
	}
	r.u.mu.Lock()
	p := r.u.roots[hwnd]
	r.u.mu.Unlock()
	clientAddRef(p)
	return r.keep(p)
}

func (r *uiaRig) qi(p uintptr, iid *guid) uintptr {
	q, hr := clientQI(p, iid)
	if hr != sOK {
		r.t.Fatalf("QueryInterface: %#x", hr)
	}
	return r.keep(q)
}

// nav calls Navigate on p's Fragment interface.
func (r *uiaRig) nav(p uintptr, dir int32) uintptr {
	f := r.qi(p, &iidIRawElementProviderFragment)
	out := testMem.alloc(ptrSize)
	if hr := hresult(comCall(f, 3, uintptr(dir), out)); hr != sOK {
		r.t.Fatalf("Navigate(%d): %#x", dir, hr)
	}
	return r.keep(readWord(out))
}

// prop calls GetPropertyValue and decodes the VARIANT, freeing it.
func prop(p uintptr, id int32) (any, hresult) {
	if q, hr := clientQI(p, &iidIRawElementProviderSimple); hr == sOK {
		defer clientRelease(q)
		p = q
	}
	out := testMem.alloc(unsafe.Sizeof(variant{}))
	hr := hresult(comCall(p, 5, uintptr(id), out))
	v := (*variant)(ptrAt(out))
	var val any
	switch v.vt {
	case vtI4:
		val = v.i4()
	case vtBool:
		val = v.boolean()
	case vtR8:
		val = v.r8()
	case vtBSTR:
		val, _ = bstrString(v.ptr(), maxInUnits)
	}
	outside.clearVariant(v)
	return val, hr
}

// nodeID is the node behind p, from its AutomationId.
func (r *uiaRig) nodeID(p uintptr) uint64 {
	r.t.Helper()
	if p == 0 {
		return 0
	}
	s := r.qi(p, &iidIRawElementProviderSimple)
	v, _ := prop(s, uiaAutomationIDPropertyID)
	str, _ := v.(string)
	id, err := strconv.ParseUint(str, 10, 64)
	if err != nil {
		return 1 // the root answers no AutomationId: the window
	}
	return id
}

// pattern calls GetPatternProvider; 0 when not served.
func (r *uiaRig) pattern(p uintptr, id int32) uintptr {
	s := r.qi(p, &iidIRawElementProviderSimple)
	out := testMem.alloc(ptrSize)
	if hr := hresult(comCall(s, 4, uintptr(id), out)); hr != sOK {
		r.t.Fatalf("GetPatternProvider(%d): %#x", id, hr)
	}
	return r.keep(readWord(out))
}

// element walks from the root to node id through the exposed tree.
func (r *uiaRig) element(root uintptr, id uint64) uintptr {
	r.t.Helper()
	var walk func(p uintptr, depth int) uintptr
	walk = func(p uintptr, depth int) uintptr {
		if r.nodeID(p) == id && depth > 0 {
			return p
		}
		for c := r.nav(p, navFirstChild); c != 0; c = r.nav(c, navNextSibling) {
			if f := walk(c, depth+1); f != 0 {
				return f
			}
		}
		return 0
	}
	p := walk(root, 0)
	if p == 0 {
		r.t.Fatalf("node %d not reachable from the root", id)
	}
	return p
}

func (r *uiaRig) request() Request {
	r.t.Helper()
	select {
	case q := <-r.reqs:
		return q
	case <-time.After(5 * time.Second):
		r.t.Fatal("no request delivered")
	}
	return Request{}
}

func (r *uiaRig) noRequest() {
	r.t.Helper()
	select {
	case q := <-r.reqs:
		r.t.Errorf("unexpected request %+v", q)
	case <-time.After(50 * time.Millisecond):
	}
}

// f64Args is a double in the host's argument form.
func f64Args(f float64) []uintptr {
	b := math.Float64bits(f)
	if hostABI == abi386 {
		return []uintptr{uintptr(uint32(b)), uintptr(uint32(b >> 32))}
	}
	return []uintptr{uintptr(b)}
}

// pointArgs is a UiaPoint in the host's argument form.
func pointArgs(x, y float64) []uintptr {
	switch hostABI {
	case abi386:
		return append(f64Args(x), f64Args(y)...)
	case abiARM64:
		return []uintptr{uintptr(math.Float64bits(x)), uintptr(math.Float64bits(y))}
	}
	p := testMem.alloc(unsafe.Sizeof(uiaPoint{}))
	*(*uiaPoint)(ptrAt(p)) = uiaPoint{x, y}
	return []uintptr{p}
}

func testTree() *Tree {
	line := TextLine{Start: 0, End: 11, Bounds: gfx.Rect{X: 10, Y: 150, W: 110, H: 20}}
	for i := 0; i <= 11; i++ {
		line.X = append(line.X, 10+float64(i)*10)
	}
	return &Tree{Root: 1, Focus: 4, Nodes: map[uint64]*Node{
		1:  {ID: 1, Role: RoleWindow, Name: "App", States: Active, Bounds: gfx.Rect{W: 400, H: 300}, Children: []uint64{2, 3}},
		2:  {ID: 2, Role: RoleNone, Children: []uint64{4, 5}},
		4:  {ID: 4, Role: RoleButton, Name: "OK", States: Focusable | Focused, Actions: []Action{Click}, Bounds: gfx.Rect{X: 10, Y: 10, W: 80, H: 30}},
		5:  {ID: 5, Role: RoleCheckBox, Name: "Wrap", States: Checkable | Checked | Focusable, Actions: []Action{Click}, Bounds: gfx.Rect{X: 100, Y: 10, W: 80, H: 30}},
		3:  {ID: 3, Role: RoleGroup, Name: "G", Bounds: gfx.Rect{Y: 50, W: 400, H: 250}, Children: []uint64{6, 7, 8, 9, 10}},
		6:  {ID: 6, Role: RoleSlider, Name: "Vol", Value: &Value{Min: 0, Max: 100, Step: 1, Now: 50}, Bounds: gfx.Rect{X: 10, Y: 100, W: 200, H: 20}},
		7:  {ID: 7, Role: RoleTextField, Name: "Text", States: Editable | Focusable, Text: &Text{Value: "hello world", Caret: 5, SelStart: 5, SelEnd: 5, Lines: []TextLine{line}}, Bounds: gfx.Rect{X: 10, Y: 150, W: 200, H: 20}},
		8:  {ID: 8, Role: RolePassword, Name: "Pass", States: Editable},
		9:  {ID: 9, Role: RoleList, Name: "L", Children: []uint64{11, 12}},
		11: {ID: 11, Role: RoleListItem, Name: "a", States: Selectable | Selected, Actions: []Action{Click}},
		12: {ID: 12, Role: RoleListItem, Name: "b", States: Selectable, Actions: []Action{Click}},
		10: {ID: 10, Role: RoleTreeItem, Name: "T", States: Expandable, Actions: []Action{Expand, Collapse}, Level: 2},
		99: {ID: 99, Role: RoleLabel, Name: "unreachable"},
	}}
}

// change returns a copy of t with node id replaced by f's result, made
// incrementally (Prev and Changed).
func change(t *Tree, f func(n Node) Node, ids ...uint64) *Tree {
	nt := &Tree{Root: t.Root, Focus: t.Focus, Nodes: map[uint64]*Node{}, Prev: t, Changed: ids}
	for k, v := range t.Nodes {
		nt.Nodes[k] = v
	}
	for _, id := range ids {
		n := f(*nt.Nodes[id])
		nt.Nodes[id] = &n
	}
	return nt
}

// TestUIATreeMapping: navigation with RoleNone flattened, properties,
// geometry, hit testing and focus, read through the vtables.
func TestUIATreeMapping(t *testing.T) {
	r := newRig(t)
	r.u.originX, r.u.originY, r.u.scale = 100, 200, 1.5
	r.ad.Update(1, testTree())
	r.flush()
	root := r.root(rigHWND)

	var kids []uint64
	for c := r.nav(root, navFirstChild); c != 0; c = r.nav(c, navNextSibling) {
		kids = append(kids, r.nodeID(c))
		if p := r.nav(c, navParent); r.nodeID(p) != 1 || p != r.qi(root, &iidIRawElementProviderFragment) {
			t.Errorf("parent of %d is %#x", r.nodeID(c), p)
		}
	}
	if !slices.Equal(kids, []uint64{4, 5, 3}) {
		t.Errorf("root's children %v, want [4 5 3] (RoleNone flattened)", kids)
	}
	if p := r.nav(root, navParent); p != 0 {
		t.Errorf("the root has a parent %#x; the host provider answers that", p)
	}
	last := r.nav(root, navLastChild)
	if r.nodeID(last) != 3 || r.nodeID(r.nav(last, navPreviousSibling)) != 5 || r.nav(last, navNextSibling) != 0 {
		t.Errorf("last child or siblings wrong")
	}

	ok := r.element(root, 4)
	want := map[int32]any{
		uiaNamePropertyID:                "OK",
		uiaControlTypePropertyID:         int32(uiaButtonControlTypeID),
		uiaIsEnabledPropertyID:           true,
		uiaHasKeyboardFocusPropertyID:    true,
		uiaIsKeyboardFocusablePropertyID: true,
		uiaAutomationIDPropertyID:        "4",
		uiaFrameworkIDPropertyID:         "radui",
		uiaHelpTextPropertyID:            nil,
		uiaIsPasswordPropertyID:          false,
	}
	for id, w := range want {
		if v, hr := prop(ok, id); hr != sOK || v != w {
			t.Errorf("property %d = %v %#x, want %v", id, v, hr, w)
		}
	}
	if v, _ := prop(r.element(root, 5), uiaHasKeyboardFocusPropertyID); v != false {
		t.Errorf("checkbox has keyboard focus: %v", v)
	}
	if v, _ := prop(root, uiaNamePropertyID); v != "App" {
		t.Errorf("root name %v", v)
	}
	if v, _ := prop(root, uiaControlTypePropertyID); v != int32(uiaWindowControlTypeID) {
		t.Errorf("root control type %v, want a window: Narrator stops listening to another (#544)", v)
	}

	// Bounds: origin (100, 200) plus logical * 1.5.
	rect := testMem.alloc(unsafe.Sizeof(uiaRect{}))
	f := r.qi(ok, &iidIRawElementProviderFragment)
	if hr := hresult(comCall(f, 5, rect)); hr != sOK || *(*uiaRect)(ptrAt(rect)) != (uiaRect{115, 215, 120, 45}) {
		t.Errorf("bounding rectangle %+v %#x", *(*uiaRect)(ptrAt(rect)), hr)
	}

	// Hit testing: screen (100+20*1.5, 200+15*1.5) is the OK button;
	// a point on the root only gives NULL.
	fr := r.qi(root, &iidIRawElementProviderFragmentRoot)
	hit := func(x, y float64) uintptr {
		out := testMem.alloc(ptrSize)
		args := append(append(f64Args(x), f64Args(y)...), out)
		if hr := hresult(comCall(fr, 3, args...)); hr != sOK {
			t.Fatalf("ElementProviderFromPoint: %#x", hr)
		}
		return r.keep(readWord(out))
	}
	if id := r.nodeID(hit(130, 222.5)); id != 4 {
		t.Errorf("hit at the button gives node %d", id)
	}
	if p := hit(100+390*1.5, 200+5*1.5); p != 0 {
		t.Errorf("hit on the bare window gives %#x, want NULL", p)
	}
	out := testMem.alloc(ptrSize)
	if hr := hresult(comCall(fr, 4, out)); hr != sOK || r.nodeID(r.keep(readWord(out))) != 4 {
		t.Errorf("GetFocus: %#x", hr)
	}

	// A node outside the exposed tree is never served, and the element
	// of a node that disappears stops answering.
	r.ad.Update(1, change(testTree(), func(n Node) Node { n.Children = []uint64{3}; return n }, 1))
	r.flush()
	if _, hr := prop(ok, uiaNamePropertyID); hr != uiaEElementNotAvailable {
		t.Errorf("element of a removed node answers %#x", hr)
	}
}

// TestUIAPendingRoot: UIA asks before any tree: an empty root is served,
// the adapter becomes active and calls OnActive, and the first tree
// invalidates the root's children.
func TestUIAPendingRoot(t *testing.T) {
	r := newRig(t)
	if r.ad.Active() != !r.u.quiet {
		t.Fatalf("Active before any request: %v", r.ad.Active())
	}
	r.u.quiet = true
	if r.ad.Active() {
		t.Fatal("active with no client")
	}
	root := r.root(rigHWND)
	if !r.ad.Active() {
		t.Error("not active after a client asked for a root")
	}
	select {
	case on := <-r.active:
		if !on {
			t.Error("OnActive(false)")
		}
	case <-time.After(5 * time.Second):
		t.Error("OnActive not called")
	}
	if c := r.nav(root, navFirstChild); c != 0 {
		t.Errorf("pending root has a child %#x", c)
	}
	if v, hr := prop(root, uiaNamePropertyID); hr != sOK || v != nil {
		t.Errorf("pending root name %v %#x", v, hr)
	}
	r.u.quiet = false
	r.ad.Update(1, testTree())
	r.flush()
	if !slices.Contains(r.u.structs, fmt.Sprint(structureChangeChildrenInvalidated, []int32(nil))) {
		t.Errorf("structure events %q, want ChildrenInvalidated on the root", r.u.structs)
	}
	if r.nodeID(r.nav(root, navFirstChild)) != 4 {
		t.Error("the same root object does not serve the tree after binding")
	}
}

// TestUIAPatterns: each pattern's reads and the requests its actions
// queue.
func TestUIAPatterns(t *testing.T) {
	r := newRig(t)
	r.ad.Update(1, testTree())
	r.flush()
	root := r.root(rigHWND)

	// Invoke on the button.
	inv := r.pattern(r.element(root, 4), uiaInvokePatternID)
	if inv == 0 || r.pattern(r.element(root, 4), uiaTogglePatternID) != 0 {
		t.Fatal("button: want Invoke and no Toggle")
	}
	if hr := hresult(comCall(inv, 3)); hr != sOK {
		t.Fatalf("Invoke: %#x", hr)
	}
	if q := r.request(); q != (Request{Window: 1, Node: 4, Kind: DoAction, Action: Click}) {
		t.Errorf("Invoke queued %+v", q)
	}

	// Toggle on the checkbox; no Invoke (one primary pattern for Click).
	cb := r.element(root, 5)
	tog := r.pattern(cb, uiaTogglePatternID)
	if tog == 0 || r.pattern(cb, uiaInvokePatternID) != 0 {
		t.Fatal("checkbox: want Toggle and no Invoke")
	}
	out := testMem.alloc(8)
	if hr := hresult(comCall(tog, 4, out)); hr != sOK || *(*int32)(ptrAt(out)) != toggleStateOn {
		t.Errorf("ToggleState %d %#x", *(*int32)(ptrAt(out)), hr)
	}
	comCall(tog, 3)
	if q := r.request(); q.Node != 5 || q.Action != Click {
		t.Errorf("Toggle queued %+v", q)
	}

	// RangeValue on the slider: a double arrives in the host's form.
	rv := r.pattern(r.element(root, 6), uiaRangeValuePatternID)
	if hr := hresult(comCall(rv, 3, f64Args(37.5)...)); hr != sOK {
		t.Fatalf("SetValue: %#x", hr)
	}
	if q := r.request(); q.Kind != SetValue || q.Number != 37.5 || q.Node != 6 {
		t.Errorf("SetValue queued %+v", q)
	}
	if hr := hresult(comCall(rv, 3, f64Args(500)...)); hr != eInvalidArg {
		t.Errorf("SetValue out of range: %#x", hr)
	}
	for slot, w := range map[int]float64{4: 50, 6: 100, 7: 0, 8: 10, 9: 1} {
		if hr := hresult(comCall(rv, slot, out)); hr != sOK || *(*float64)(ptrAt(out)) != w {
			t.Errorf("RangeValue slot %d = %v %#x, want %v", slot, *(*float64)(ptrAt(out)), hr, w)
		}
	}

	// Value on the text field and the password field.
	tf := r.element(root, 7)
	val := r.pattern(tf, uiaValuePatternID)
	if hr := hresult(comCall(val, 4, out)); hr != sOK {
		t.Fatalf("get_Value: %#x", hr)
	} else if s, _ := bstrString(readWord(out), 100); s != "hello world" {
		t.Errorf("get_Value %q", s)
	} else {
		outside.freeBSTR(readWord(out))
	}
	ws := testMem.alloc(64)
	copy(unsafe.Slice((*uint16)(ptrAt(ws)), 4), []uint16{'n', 'e', 'w', 0})
	if hr := hresult(comCall(val, 3, ws)); hr != sOK {
		t.Fatalf("SetValue: %#x", hr)
	}
	if q := r.request(); q.Kind != SetText || q.Str != "new" {
		t.Errorf("Value.SetValue queued %+v", q)
	}
	pw := r.element(root, 8)
	if r.pattern(pw, uiaTextPatternID) != 0 {
		t.Error("password serves Text")
	}
	if v, _ := prop(pw, uiaIsPasswordPropertyID); v != true {
		t.Error("password: IsPassword not true")
	}
	writeWord(out, 0x55)
	if hr := hresult(comCall(r.pattern(pw, uiaValuePatternID), 4, out)); hr != uiaENotSupported || readWord(out) != 0 {
		t.Errorf("password get_Value %#x, out %#x", hr, readWord(out))
	}

	// A node that refuses a request says so and gets none (radgo #257).
	refuse := func(kinds RequestKinds) {
		r.ad.Update(1, change(testTree(), func(n Node) Node { n.Refuses = kinds; return n }, 6, 7))
		r.flush()
	}
	refuse(KindsOf(SetValue, SetText))
	if hr := hresult(comCall(rv, 3, f64Args(37.5)...)); hr != uiaEElementNotEnabled {
		t.Errorf("refused RangeValue.SetValue: %#x", hr)
	}
	if hr := hresult(comCall(rv, 5, out)); hr != sOK || *(*int32)(ptrAt(out)) == 0 {
		t.Errorf("RangeValue.IsReadOnly of a refusing slider: %#x, %d", hr, *(*int32)(ptrAt(out)))
	}
	if hr := hresult(comCall(val, 3, ws)); hr != uiaEInvalidOperation {
		t.Errorf("refused Value.SetValue: %#x", hr)
	}
	r.noRequest()
	refuse(0)

	// Selection and SelectionItem on the list.
	list := r.element(root, 9)
	sel := r.pattern(list, uiaSelectionPatternID)
	if hr := hresult(comCall(sel, 3, out)); hr != sOK {
		t.Fatalf("GetSelection: %#x", hr)
	}
	sa := readWord(out)
	items := arrayWords(sa)
	if len(items) != 1 || r.nodeID(items[0]) != 11 {
		t.Errorf("selection %v", items)
	}
	outside.destroyArray(sa)
	b := r.element(root, 12)
	si := r.pattern(b, uiaSelectionItemPatternID)
	if hr := hresult(comCall(si, 4)); hr != uiaEInvalidOperation { // AddToSelection on a single-select list
		t.Errorf("AddToSelection: %#x", hr)
	}
	comCall(si, 3) // Select
	if q := r.request(); q.Node != 12 || q.Action != Click {
		t.Errorf("Select queued %+v", q)
	}
	if hr := hresult(comCall(si, 7, out)); hr != sOK || r.nodeID(r.keep(readWord(out))) != 9 {
		t.Errorf("SelectionContainer %#x", hr)
	}

	// ExpandCollapse on the tree item: its own Expand action.
	ec := r.pattern(r.element(root, 10), uiaExpandCollapsePatternID)
	if hr := hresult(comCall(ec, 5, out)); hr != sOK || *(*int32)(ptrAt(out)) != expandCollapseStateCollapsed {
		t.Errorf("ExpandCollapseState %d", *(*int32)(ptrAt(out)))
	}
	if hr := hresult(comCall(ec, 4)); hr != sOK { // Collapse when collapsed: nothing
		t.Errorf("Collapse: %#x", hr)
	}
	comCall(ec, 3)
	if q := r.request(); q.Node != 10 || q.Action != Expand {
		t.Errorf("Expand queued %+v", q)
	}
	r.noRequest()

	// A disabled node refuses actions; a pattern that no longer applies
	// says invalid operation.
	r.ad.Update(1, change(testTree(), func(n Node) Node { n.States |= Disabled; return n }, 4))
	r.flush()
	if hr := hresult(comCall(inv, 3)); hr != uiaEElementNotEnabled {
		t.Errorf("Invoke on a disabled button: %#x", hr)
	}
	r.ad.Update(1, change(testTree(), func(n Node) Node { n.Value = nil; return n }, 6))
	r.flush()
	if hr := hresult(comCall(rv, 4, out)); hr != uiaEInvalidOperation {
		t.Errorf("RangeValue after the value went: %#x", hr)
	}
	r.noRequest()
}

// TestUIAEvents: focus, property and structure events from Update.
func TestUIAEvents(t *testing.T) {
	r := newRig(t)
	t1 := testTree()
	r.ad.Update(1, t1)
	r.flush()
	root := r.root(rigHWND)
	r.element(root, 5) // a client has seen the checkbox
	r.u.events, r.u.structs, r.u.props = nil, nil, nil

	// Focus moves to the checkbox, which is renamed and unchecked.
	t2 := change(t1, func(n Node) Node { n.Name = "Wrap lines"; n.States &^= Checked; return n }, 5)
	t2.Focus = 5
	r.ad.Update(1, t2)
	r.flush()
	wantProps := []string{
		fmt.Sprint(uiaNamePropertyID, ` "Wrap lines"`),
		fmt.Sprint(uiaToggleToggleStatePropertyID, " ", toggleStateOff),
	}
	if !slices.Equal(r.u.props, wantProps) {
		t.Errorf("property events %q, want %q", r.u.props, wantProps)
	}
	if !slices.Equal(r.u.events, []int32{uiaAutomationFocusChangedEventID}) {
		t.Errorf("events %v, want one focus change", r.u.events)
	}

	// One child added under the group, then removed.
	r.u.events, r.u.structs, r.u.props = nil, nil, nil
	t3 := change(t2, func(n Node) Node { n.Children = append(slices.Clone(n.Children), 13); return n }, 3)
	t3.Nodes[13] = &Node{ID: 13, Role: RoleButton, Name: "new"}
	t3.Changed = append(t3.Changed, 13)
	r.ad.Update(1, t3)
	r.flush()
	if !slices.Equal(r.u.structs, []string{fmt.Sprint(structureChangeChildAdded, []int32(nil))}) {
		t.Errorf("child added: %q", r.u.structs)
	}
	newBtn := r.element(root, 13)
	r.u.structs = nil
	t4 := change(t3, func(n Node) Node { n.Children = n.Children[:len(n.Children)-1]; return n }, 3)
	delete(t4.Nodes, 13)
	t4.Removed = []uint64{13}
	r.ad.Update(1, t4)
	r.flush()
	if !slices.Equal(r.u.structs, []string{fmt.Sprint(structureChangeChildRemoved, elemRuntimeID(13, RoleButton))}) {
		t.Errorf("child removed: %q", r.u.structs)
	}
	if _, hr := prop(newBtn, uiaNamePropertyID); hr != uiaEElementNotAvailable {
		t.Errorf("removed element answers %#x", hr)
	}
	if r.u.keptCount(fmt.Sprint(elemRuntimeID(13, RoleButton))) != 0 {
		t.Error("the removed element was not disconnected")
	}

	// A role change: invalidated under the parent, a new object.
	r.u.structs = nil
	t5 := change(t4, func(n Node) Node { n.Role = RoleToggleButton; return n }, 4)
	r.ad.Update(1, t5)
	r.flush()
	if !slices.Contains(r.u.structs, fmt.Sprint(structureChangeChildrenInvalidated, []int32(nil))) {
		t.Errorf("role change: %q", r.u.structs)
	}

	// A whole new tree (no Prev) with many changes is capped.
	r.u.structs, r.u.events = nil, nil
	big := testTree()
	big.Focus = 7
	for i := uint64(100); i < 500; i++ {
		big.Nodes[i] = &Node{ID: i, Role: RoleLabel}
		big.Nodes[9].Children = append(big.Nodes[9].Children, i)
	}
	r.ad.Update(1, big)
	r.flush()
	if len(r.u.events)+len(r.u.structs) > maxEventsPerUpdate+1 {
		t.Errorf("%d events for one update", len(r.u.events)+len(r.u.structs))
	}

	// Nothing is raised while no client listens.
	r.u.quiet = true
	r.u.events, r.u.structs, r.u.props = nil, nil, nil
	t6 := change(big, func(n Node) Node { n.Name = "x"; return n }, 5)
	t6.Focus = 4
	r.ad.Update(1, t6)
	r.flush()
	if len(r.u.events)+len(r.u.structs)+len(r.u.props) != 0 {
		t.Error("events raised with no client listening")
	}
}

// TestUIAAlert: a new alert is announced by notification, or by
// LiveRegionChanged where the system has no notifications.
func TestUIAAlert(t *testing.T) {
	r := newRig(t)
	t1 := testTree()
	r.ad.Update(1, t1)
	r.flush()
	for _, noNotify := range []bool{false, true} {
		r.u.noNotify = noNotify
		r.u.events, r.u.notes = nil, nil
		t2 := change(t1, func(n Node) Node { n.Children = append(slices.Clone(n.Children), 50); return n }, 3)
		t2.Nodes[50] = &Node{ID: 50, Role: RoleAlert, Name: "Saved"}
		t2.Changed = append(t2.Changed, 50)
		r.ad.Update(1, t2)
		r.ad.Update(1, t1)
		r.flush()
		if noNotify && !slices.Contains(r.u.events, uiaLiveRegionChangedEventID) {
			t.Errorf("no LiveRegionChanged fallback: %v", r.u.events)
		}
		if !noNotify && !slices.Equal(r.u.notes, []string{"Saved"}) {
			t.Errorf("notifications %q", r.u.notes)
		}
	}
}

// TestUIARemoveClose: after Remove and Close, actions are refused and
// nothing is delivered; elements are disconnected; Update after Remove
// makes a new root; all objects go once clients let go.
func TestUIARemoveClose(t *testing.T) {
	r := newRig(t)
	r.ad.Update(1, testTree())
	r.flush()
	root := r.root(rigHWND)
	inv := r.pattern(r.element(root, 4), uiaInvokePatternID)
	rootObj := lookup(root, uiSimple)

	// A request queued just before Remove is never delivered: hold the
	// callback goroutine on deliverMu while queueing.
	r.ad.deliverMu.Lock()
	if hr := hresult(comCall(inv, 3)); hr != sOK {
		t.Fatalf("Invoke: %#x", hr)
	}
	go func() { time.Sleep(20 * time.Millisecond); r.ad.deliverMu.Unlock() }()
	r.ad.Remove(1)
	r.noRequest()
	if hr := hresult(comCall(inv, 3)); hr != uiaEElementNotAvailable {
		t.Errorf("Invoke after Remove: %#x", hr)
	}
	r.flush()
	if !rootObj.dead.Load() {
		t.Error("the removed window's root is not dead")
	}
	if r.u.keptCount(fmt.Sprint(elemRuntimeID(4, RoleButton))) != 0 {
		t.Error("the removed window's element is still kept by the core")
	}

	// Update after Remove: a new record and a new root.
	r.ad.Update(1, testTree())
	r.flush()
	root2 := r.root(rigHWND)
	if root2 == root {
		t.Error("Update after Remove reuses the old root")
	}
	inv2 := r.pattern(r.element(root2, 4), uiaInvokePatternID)
	if hr := hresult(comCall(inv, 3)); hr != uiaEElementNotAvailable {
		t.Errorf("old element after the new Update: %#x", hr)
	}
	comCall(inv2, 3)
	r.request()

	r.ad.Close()
	if hr := hresult(comCall(inv2, 3)); hr != uiaEElementNotAvailable {
		t.Errorf("Invoke after Close: %#x", hr)
	}
	if _, ok := r.hook(0x1002, winhook.WM_GETOBJECT, 0, lParamRoot()); ok {
		t.Error("WM_GETOBJECT handled with no adapter open")
	}
	r.ad.Close() // twice is fine
	<-r.ad.done
	r.noRequest()
}

// TestUIAWindowDestroyed: WM_DESTROY kills the root at once and the
// elements on the adapter thread; a later Update serves a new root.
func TestUIAWindowDestroyed(t *testing.T) {
	r := newRig(t)
	r.ad.Update(1, testTree())
	r.flush()
	root := r.root(rigHWND)
	el := r.element(root, 6)
	r.hook(rigHWND, winhook.WM_DESTROY, 0, 0)
	r.flush()
	if _, hr := prop(root, uiaNamePropertyID); hr != uiaEElementNotAvailable {
		t.Errorf("root after WM_DESTROY: %#x", hr)
	}
	if o := lookup(el, uiFragment); o == nil || !o.dead.Load() {
		t.Error("element not dead after WM_DESTROY")
	}
}

// TestUIAText: the text pattern's ranges, units and selection.
func TestUIAText(t *testing.T) {
	r := newRig(t)
	tr := testTree()
	tr.Nodes[7].Text.Value = "hello world\nsecond line"
	tr.Nodes[7].Text.Lines = nil
	r.ad.Update(1, tr)
	r.flush()
	root := r.root(rigHWND)
	tp := r.pattern(r.element(root, 7), uiaTextPatternID)
	if tp == 0 {
		t.Fatal("no Text pattern on the text field")
	}
	out := testMem.alloc(ptrSize)
	text := func(rg uintptr) string {
		t.Helper()
		if hr := hresult(comCall(rg, 12, uintptr(math.MaxUint32), out)); hr != sOK { // GetText(-1)
			t.Fatalf("GetText: %#x", hr)
		}
		s, _ := bstrString(readWord(out), 1000)
		outside.freeBSTR(readWord(out))
		return s
	}
	if hr := hresult(comCall(tp, 7, out)); hr != sOK { // get_DocumentRange
		t.Fatalf("DocumentRange: %#x", hr)
	}
	doc := r.keep(readWord(out))
	if s := text(doc); s != "hello world\nsecond line" {
		t.Errorf("document text %q", s)
	}
	if hr := hresult(comCall(doc, 12, 5, out)); hr != sOK {
		t.Fatalf("GetText(5): %#x", hr)
	} else if s, _ := bstrString(readWord(out), 100); s != "hello" {
		t.Errorf("GetText(5) = %q", s)
	} else {
		outside.freeBSTR(readWord(out))
	}

	// The selection is the caret at 5: expand to the word, then move.
	if hr := hresult(comCall(tp, 3, out)); hr != sOK {
		t.Fatalf("GetSelection: %#x", hr)
	}
	sa := readWord(out)
	rg := arrayWords(sa)[0]
	clientAddRef(rg)
	r.keep(rg)
	outside.destroyArray(sa)
	if s := text(rg); s != "" {
		t.Errorf("caret range text %q", s)
	}
	comCall(rg, 6, textUnitWord) // ExpandToEnclosingUnit
	if s := text(rg); s != "hello " {
		t.Errorf("word at the caret %q, want hello with its space", s)
	}
	moved := testMem.alloc(4)
	comCall(rg, 13, textUnitWord, 1, moved) // Move(word, 1)
	if s := text(rg); s != "world" || *(*int32)(ptrAt(moved)) != 1 {
		t.Errorf("after Move(word, 1): %q moved %d", s, *(*int32)(ptrAt(moved)))
	}
	comCall(rg, 6, textUnitLine)
	if s := text(rg); s != "hello world\n" {
		t.Errorf("line %q", s)
	}
	comCall(rg, 13, textUnitLine, 5, moved)
	if s := text(rg); s != "second line" || *(*int32)(ptrAt(moved)) != 1 {
		t.Errorf("after Move(line, 5): %q moved %d", s, *(*int32)(ptrAt(moved)))
	}
	// MoveEndpointByUnit(Start, Character, -1) then GetText.
	comCall(rg, 14, textEndpointStart, textUnitCharacter, uintptr(math.MaxUint32), moved)
	if s := text(rg); s != "\nsecond line" {
		t.Errorf("after moving the start back one character: %q", s)
	}
	// CompareEndpoints(start, doc, end) is negative.
	if hr := hresult(comCall(rg, 5, textEndpointStart, doc, textEndpointEnd, moved)); hr != sOK || *(*int32)(ptrAt(moved)) >= 0 {
		t.Errorf("CompareEndpoints %d %#x", *(*int32)(ptrAt(moved)), hr)
	}
	// FindText("WORLD", forward, ignore case).
	needle := outside.bstr("WORLD")
	if hr := hresult(comCall(doc, 8, needle, 0, 1, out)); hr != sOK || readWord(out) == 0 {
		t.Fatalf("FindText: %#x", hr)
	}
	outside.freeBSTR(needle)
	found := r.keep(readWord(out))
	if s := text(found); s != "world" {
		t.Errorf("found %q", s)
	}
	// Select queues a selection in bytes.
	comCall(found, 16)
	if q := r.request(); q.Kind != SetSelection || q.Start != 6 || q.End != 11 {
		t.Errorf("Select queued %+v", q)
	}
	r.ad.Update(1, change(tr, func(n Node) Node { n.Refuses = KindsOf(SetSelection); return n }, 7))
	r.flush()
	if hr := hresult(comCall(found, 16)); hr != uiaEInvalidOperation {
		t.Errorf("refused Select: %#x", hr)
	}
	if hr := hresult(comCall(tp, 8, out)); hr != sOK || *(*int32)(ptrAt(out)) != supportedTextSelectionNone {
		t.Errorf("SupportedTextSelection of a text that refuses: %#x, %d", hr, *(*int32)(ptrAt(out)))
	}
	r.noRequest()
	r.ad.Update(1, tr)
	r.flush()
	// GetBoundingRectangles: no lines, so none.
	if hr := hresult(comCall(found, 10, out)); hr != sOK || len(arrayHeaderFloats(readWord(out))) != 0 {
		t.Errorf("GetBoundingRectangles: %#x", hr)
	}
	outside.destroyArray(readWord(out))

	// After an edit that shortens the text the range clamps.
	r.ad.Update(1, change(tr, func(n Node) Node {
		tx := *n.Text
		tx.Value = "hi"
		n.Text = &tx
		return n
	}, 7))
	r.flush()
	if s := text(found); s != "" {
		t.Errorf("range after the text shrank: %q", s)
	}
}

func arrayHeaderFloats(sa uintptr) []float64 {
	h := arrayHeader(sa)
	return append([]float64(nil), unsafe.Slice((*float64)(ptrAt(h.data)), h.count)...)
}

// TestUIATextBounds: GetBoundingRectangles and RangeFromPoint with lines.
func TestUIATextBounds(t *testing.T) {
	r := newRig(t)
	r.ad.Update(1, testTree())
	r.flush()
	root := r.root(rigHWND)
	tp := r.pattern(r.element(root, 7), uiaTextPatternID)
	out := testMem.alloc(ptrSize)
	// RangeFromPoint at x 35 (inside "l", offset 2), y 160.
	args := append(pointArgs(35, 160), out)
	if hr := hresult(comCall(tp, 6, args...)); hr != sOK {
		t.Fatalf("RangeFromPoint: %#x", hr)
	}
	rg := r.keep(readWord(out))
	comCall(rg, 6, textUnitCharacter)
	if hr := hresult(comCall(rg, 10, out)); hr != sOK {
		t.Fatalf("GetBoundingRectangles: %#x", hr)
	}
	if v := arrayHeaderFloats(readWord(out)); !slices.Equal(v, []float64{30, 150, 10, 20}) {
		t.Errorf("character box %v", v)
	}
	outside.destroyArray(readWord(out))
}

// TestUIAAdapterLockRule: 12.1 item 10 over the adapter: no lock of
// ours is held across any call out while trees are updated, events
// raised, methods answered and windows removed.
func TestUIAAdapterLockRule(t *testing.T) {
	r := newRig(t)
	probe := newElement(elemKey{hwnd: 9, id: 9, role: RoleButton}, nil, nil)
	defer probe.release()
	checkedAdapter = r.ad
	defer func() { checkedAdapter = nil }()
	c := installLockCheck(t, probe.ptr(uiSimple))
	t1 := testTree()
	r.ad.Update(1, t1)
	r.flush()
	root := r.root(rigHWND)
	cb := r.element(root, 5)
	prop(cb, uiaNamePropertyID)
	t2 := change(t1, func(n Node) Node { n.Name = "z"; return n }, 5)
	t2.Focus = 5
	r.ad.Update(1, t2)
	r.flush()
	out := testMem.alloc(ptrSize)
	comCall(r.pattern(r.element(root, 9), uiaSelectionPatternID), 3, out)
	outside.destroyArray(readWord(out))
	r.ad.Remove(1)
	r.flush()
	for _, name := range []string{"UiaReturnRawElementProvider", "UiaRaiseAutomationEvent",
		"UiaRaiseAutomationPropertyChangedEvent", "UiaDisconnectProvider", "UiaClientsAreListening",
		"SafeArrayCreateVector(VT_UNKNOWN)", "Release"} {
		if c.calls[name] == 0 {
			t.Errorf("call out %s was not exercised", name)
		}
	}
}

// TestUIAPatternsOf: the one-primary-pattern rule and the fixed sets.
func TestUIAPatternsOf(t *testing.T) {
	cases := []struct {
		n    Node
		want ifaceSet
	}{
		{Node{Role: RoleButton, Actions: []Action{Click}}, setOf(uiInvoke)},
		{Node{Role: RoleButton, States: Expandable, Actions: []Action{Click}}, setOf(uiInvoke, uiExpandCollapse)},
		{Node{Role: RoleCheckBox, Actions: []Action{Click}}, setOf(uiToggle)},
		{Node{Role: RoleRadioButton, Actions: []Action{Click}}, setOf(uiSelectionItem)},
		{Node{Role: RoleListItem, States: Selectable, Actions: []Action{Click}}, setOf(uiSelectionItem)},
		{Node{Role: RoleListItem, Actions: []Action{Click}}, setOf(uiInvoke)},
		{Node{Role: RoleTreeItem}, setOf(uiExpandCollapse)},
		{Node{Role: RoleProgressBar, Value: &Value{}, States: Busy}, 0},
		{Node{Role: RoleProgressBar, Value: &Value{}}, setOf(uiRangeValue)},
		// Busy hides the value only of a progress bar (indeterminate), as
		// on AT-SPI and macOS (#335).
		{Node{Role: RoleSlider, Value: &Value{Min: 0, Max: 10, Step: 1, Now: 3}, States: Busy}, setOf(uiRangeValue)},
		{Node{Role: RoleSlider, Value: &Value{Max: 10, Now: 3, Text: "0:03 / 0:10"}}, setOf(uiRangeValue, uiValue)},
		{Node{Role: RoleSpinButton, Value: &Value{}, States: Busy}, setOf(uiRangeValue)},
		{Node{Role: RoleSplitPane, Value: &Value{}, States: Busy}, setOf(uiRangeValue)},
		{Node{Role: RoleTextField, Text: &Text{}}, setOf(uiValue, uiText)},
		{Node{Role: RolePassword}, setOf(uiValue)},
		{Node{Role: RoleComboBox, States: HasPopup, Text: &Text{}}, setOf(uiExpandCollapse, uiValue)},
		{Node{Role: RoleList}, setOf(uiSelection)},
		{Node{Role: RoleLabel, Actions: []Action{Click}}, 0},
		// Read-only text has no Value: its name is the text already.
		{Node{Role: RoleLabel, Name: "a", Text: &Text{Value: "a"}}, setOf(uiText)},
		{Node{Role: RoleHeading, Name: "a", Text: &Text{Value: "a"}}, setOf(uiText)},
	}
	for _, c := range cases {
		if got := patternsOf(&c.n); got != c.want {
			t.Errorf("%+v: patterns %b, want %b", c.n, got, c.want)
		}
	}
	for r := Role(0); int(r) < len(rolePatterns); r++ {
		n := Node{Role: r, States: ^State(0), Actions: []Action{Click, Expand, ShowMenu}, Value: &Value{}, Text: &Text{}}
		if p := patternsOf(&n); p&^rolePatterns[r] != 0 {
			t.Errorf("role %d serves %b outside its fixed set %b", r, p, rolePatterns[r])
		}
		if r != RoleNone && controlType(r) == uiaCustomControlTypeID {
			t.Errorf("role %d has no control type", r)
		}
	}
}

// TestUIAUnits: unit boundaries in bytes.
func TestUIAUnits(t *testing.T) {
	tx := &Text{Value: "ab cd\ne\u0301f"}
	for _, c := range []struct {
		unit   int32
		b      int
		st, en int
	}{
		{textUnitCharacter, 0, 0, 1},
		{textUnitCharacter, 7, 6, 9}, // inside e + combining acute
		{textUnitWord, 1, 0, 3},
		{textUnitWord, 2, 0, 3}, // a word has the space after it
		{textUnitWord, 4, 3, 5},
		{textUnitLine, 2, 0, 6},
		{textUnitParagraph, 8, 6, 10},
		{textUnitDocument, 3, 0, 10},
		{textUnitCharacter, 10, 9, 10}, // the end: the last unit
	} {
		if st, en := enclosing(tx, c.unit, c.b); st != c.st || en != c.en {
			t.Errorf("unit %d at %d: [%d %d), want [%d %d)", c.unit, c.b, st, en, c.st, c.en)
		}
	}
	if b, n := moveBy(tx, textUnitWord, 0, 100); b != len(tx.Value) || n < 3 {
		t.Errorf("moveBy to the end: %d moved %d", b, n)
	}
	s := "a\U0001F600b"
	if u16Len(s) != 4 || u16ToByte(s, 2) != 1 || u16ToByte(s, 3) != 5 || byteToU16(s, 5) != 3 {
		t.Errorf("UTF-16 conversions: %d %d %d %d", u16Len(s), u16ToByte(s, 2), u16ToByte(s, 3), byteToU16(s, 5))
	}
}

// TestUIAMoveLongLine: unit moves on one long line cost O(steps), not
// O(line length) per step (review 2, U1). A screen reader picks the
// count, up to maxMoves.
func TestUIAMoveLongLine(t *testing.T) {
	slack := time.Duration(1)
	if testutil.RaceEnabled {
		slack = 10 // slower, and CI runs several race jobs on one machine
	}
	big := strings.Repeat("word é ", 1<<20/8) // about 1 MB, one line
	tx := &Text{Value: big}
	start := time.Now()
	for _, unit := range []int32{textUnitCharacter, textUnitWord, textUnitLine, textUnitParagraph} {
		for _, count := range []int{maxMoves, -maxMoves, 2000, -2000} {
			moveBy(tx, unit, len(big)/2, count)
		}
		enclosing(tx, unit, len(big)/2)
	}
	if d := time.Since(start); d > slack*5*time.Second {
		t.Fatalf("moves on a 1 MB line took %v", d)
	}
	// 200 KB, 2000 Character steps from the middle (the review's shape).
	tx = &Text{Value: strings.Repeat("x", 200<<10)}
	start = time.Now()
	if b, n := moveBy(tx, textUnitCharacter, 100<<10, 2000); n != 2000 || b != 100<<10+2000 {
		t.Errorf("moveBy: %d moved %d", b, n)
	}
	if d := time.Since(start); d > slack*time.Second {
		t.Fatalf("2000 steps on a 200 KB line took %v", d)
	}
}

// TestUIASegIndex: the cached boundaries give the same Character and
// Word units as segmenting from the "\n" line start (the 0.3 code before
// review 2), at every offset, with the spaces after a word in the word.
func TestUIASegIndex(t *testing.T) {
	ref := func(s string, unit int32, b int) (int, int) {
		b = max(0, min(b, len(s)))
		if b == len(s) {
			b = prevRune(s, b)
		}
		for b > 0 && !utf8.RuneStart(s[b]) {
			b--
		}
		ls := strings.LastIndexByte(s[:b], '\n') + 1
		first := segment.FirstGrapheme[string]
		if unit == textUnitWord {
			first = func(s string) int {
				n := 0
				for w := range segment.WordsOptions(s, &words.Options) {
					if n > 0 && strings.Trim(w, " \t\u00a0") != "" {
						break
					}
					if n += len(w); n == len(w) && strings.Trim(w, " \t\u00a0\r\n") == "" {
						break // spaces before the first word, or a line break
					}
				}
				return n
			}
		}
		for p := ls; p < len(s); {
			n := max(first(s[p:]), 1)
			if b < p+n {
				return p, p + n
			}
			p += n
		}
		return b, len(s)
	}
	for _, s := range []string{
		"ab cd\ne\u0301f",
		"a\r\nb\n\nc\r\rd",
		"can't stop 3.14 \U0001F1E9\U0001F1EA\U0001F1EB\U0001F1F7 x",
		"\U0001F469\u200d\U0001F469\u200d\U0001F467 family\u00a0nbsp",
		"日本語のテキスト。한국어 text",
		"ภาษาไทย ภาษาไทย\nภาษาไทย",
		"  in a \t b  \n  c ",
		"\n",
		"x",
	} {
		tx := &Text{Value: s}
		for _, unit := range []int32{textUnitCharacter, textUnitWord} {
			for b := 0; b <= len(s); b++ {
				st, en := enclosing(tx, unit, b)
				if rs, re := ref(s, unit, b); st != rs || en != re {
					t.Errorf("%q unit %d at %d: [%d %d), want [%d %d)", s, unit, b, st, en, rs, re)
				}
			}
		}
	}
}

// TestUIAIndexFold: the case-insensitive FindText search matches the
// plain EqualFold scan it replaced, and stays linear on a needle that
// almost matches everywhere (review 2, U3).
func TestUIAIndexFold(t *testing.T) {
	naive := func(hay, needle string, backward bool) int {
		at := -1
		for i := 0; i+len(needle) <= len(hay); i++ {
			if utf8.RuneStart(hay[i]) && strings.EqualFold(hay[i:i+len(needle)], needle) {
				at = i
				if !backward {
					break
				}
			}
		}
		return at
	}
	alpha := []string{"a", "A", "b", "ß", "ẞ", "k", "K", "\u212a", "σ", "Σ", "ς", "é", "\xff"}
	rnd := uint32(1)
	gen := func(n int) string {
		var sb strings.Builder
		for range n {
			rnd = rnd*1664525 + 1013904223
			sb.WriteString(alpha[int(rnd>>16)%len(alpha)])
		}
		return sb.String()
	}
	for i := range 3000 {
		hay, needle := gen(i%40), gen(1+i%4)
		if !utf8.ValidString(needle) {
			// EqualFold over a byte slice matches "\xff" with any cut
			// rune; indexFold matches whole characters only.
			continue
		}
		for _, back := range []bool{false, true} {
			if got, want := indexFold(hay, needle, back), naive(hay, needle, back); got != want {
				t.Fatalf("indexFold(%q, %q, %v) = %d, want %d", hay, needle, back, got, want)
			}
		}
	}
	hay := strings.Repeat("a", 1<<20)
	needle := strings.Repeat("A", 1<<19) + "b"
	start := time.Now()
	if at := indexFold(hay, needle, true); at != -1 {
		t.Errorf("found at %d", at)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("1 MB search took %v", d)
	}
}

// TestRangeCompareDeadlock: two threads comparing a with b and b with a
// never hold both ranges' locks, so they cannot deadlock (#305).
func TestRangeCompareDeadlock(t *testing.T) {
	r := newRig(t)
	tr := testTree()
	tr.Nodes[7].Text.Value = "hello world"
	tr.Nodes[7].Text.Lines = nil
	r.ad.Update(1, tr)
	r.flush()
	root := r.root(rigHWND)
	tp := r.pattern(r.element(root, 7), uiaTextPatternID)
	mk := func() uintptr {
		out := testMem.alloc(ptrSize)
		if hr := hresult(comCall(tp, 7, out)); hr != sOK { // get_DocumentRange
			t.Fatalf("DocumentRange: %#x", hr)
		}
		return r.keep(readWord(out))
	}
	a, b := mk(), mk()
	n := 200000
	if testing.Short() {
		n = 50000
	}
	var wg sync.WaitGroup
	done := make(chan struct{})
	for k, p := range [][2]uintptr{{a, b}, {b, a}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out := testMem.alloc(4)
			sb := testMem.alloc(4)
			for range n {
				switch k {
				case 0:
					comCall(p[0], 5, textEndpointStart, p[1], textEndpointEnd, out) // CompareEndpoints
				default:
					comCall(p[0], 4, p[1], sb) // Compare
				}
				comCall(p[0], 5, textEndpointEnd, p[1], textEndpointStart, out)
			}
		}()
	}
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("CompareEndpoints(a, b) and CompareEndpoints(b, a) on two threads never returned: deadlock")
	}
}

// TestUIAAnnounce: Announce raises an ActionCompleted notification on
// the window's root, MostRecent for Polite and ImportantMostRecent for
// Assertive; empty text, unknown windows and no listener raise none
// (#299).
func TestUIAAnnounce(t *testing.T) {
	r := newRig(t)
	r.ad.Update(1, testTree())
	r.flush()
	r.u.notes, r.u.noteHow = nil, nil
	r.ad.Announce(1, "  Saved ", Polite)
	r.ad.Announce(1, "Disk full", Assertive)
	r.ad.Announce(1, "   ", Polite)
	r.ad.Announce(9, "nowhere", Polite)
	r.u.quiet = true
	r.ad.Announce(1, "unheard", Polite)
	r.u.quiet = false
	r.flush()
	if !slices.Equal(r.u.notes, []string{"Saved", "Disk full"}) {
		t.Errorf("notifications %q", r.u.notes)
	}
	want := []string{
		fmt.Sprint(notificationKindActionCompleted, " ", notificationProcessingMostRecent, " ", announceActivity),
		fmt.Sprint(notificationKindActionCompleted, " ", notificationProcessingImportantMostRecent, " ", announceActivity),
	}
	if !slices.Equal(r.u.noteHow, want) {
		t.Errorf("notification kinds %q, want %q", r.u.noteHow, want)
	}
	r.ad.Close()
	r.ad.Announce(1, "after close", Polite)
}

// TestUIAInvalidBusy: Invalid is served as IsDataValidForForm false and
// Busy as AriaProperties "busy=true", with property events when they
// change (#299).
func TestUIAInvalidBusy(t *testing.T) {
	n := &Node{ID: 2, Role: RoleTextField, Name: "Email"}
	if v := property(n, uiaIsDataValidForFormPropertyID, false, ""); v != pBool(true) {
		t.Errorf("valid field: IsDataValidForForm %+v", v)
	}
	if v := property(n, uiaAriaPropertiesPropertyID, false, ""); v != (propValue{}) {
		t.Errorf("idle field: AriaProperties %+v", v)
	}
	n.States |= Invalid | Busy
	if v := property(n, uiaIsDataValidForFormPropertyID, false, ""); v != pBool(false) {
		t.Errorf("invalid field: IsDataValidForForm %+v", v)
	}
	if v := property(n, uiaAriaPropertiesPropertyID, false, ""); v != pStr("busy=true") {
		t.Errorf("busy field: AriaProperties %+v", v)
	}

	r := newRig(t)
	t1 := testTree()
	r.ad.Update(1, t1)
	r.flush()
	r.element(r.root(rigHWND), 5) // a client has seen it
	r.u.props = nil
	r.ad.Update(1, change(t1, func(n Node) Node { n.States |= Invalid | Busy; return n }, 5))
	r.flush()
	want := []string{
		fmt.Sprint(uiaIsDataValidForFormPropertyID, " false"),
		fmt.Sprint(uiaAriaPropertiesPropertyID, ` "busy=true"`),
	}
	if !slices.Equal(r.u.props, want) {
		t.Errorf("property events %q, want %q", r.u.props, want)
	}
}

// TestUIADone checks that Done is closed by Close and not before (radgo
// #262): UI Automation has no connection to lose.
func TestUIADone(t *testing.T) {
	r := newRig(t)
	select {
	case <-r.ad.Done():
		t.Fatal("done before Close")
	default:
	}
	r.ad.Close()
	select {
	case <-r.ad.Done():
	default:
		t.Fatal("not done after Close")
	}
}

// notesOf waits until the terminal's output has been raised, and returns
// the notifications since the last call: "text (kind processing activity)".
func (r *uiaRig) notesOf(n int) (out []string) {
	r.t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		r.u.mu.Lock()
		if len(r.u.notes) >= n || time.Now().After(end) {
			for i, s := range r.u.notes {
				out = append(out, fmt.Sprintf("%s (%s)", s, r.u.noteHow[i]))
			}
			r.u.notes, r.u.noteHow = nil, nil
			r.u.mu.Unlock()
			return out
		}
		r.u.mu.Unlock()
	}
}

// What the focused terminal prints is raised as Windows Terminal does it:
// one notification after another, not the letters that are typed (radgo
// #544).
func TestUIATerminalOutput(t *testing.T) {
	r := newRig(t)
	r.root(rigHWND)
	show := func(s string) { r.ad.Update(1, termTree(textAt(s))) }
	quiet := func(what string) {
		t.Helper()
		time.Sleep(3 * terminalHold)
		r.flush()
		if got := r.notesOf(0); len(got) > 0 {
			t.Errorf("%s: %q", what, got)
		}
	}
	const how = " (2 2 TerminalTextOutput)" // ActionCompleted, All
	show("$ make|")
	quiet("the first tree")
	show("$ make\nbuild failed\n|")
	show("$ make\nbuild failed\n$ |")
	if got, want := r.notesOf(1), []string{"build failed\n$" + how}; !slices.Equal(got, want) {
		t.Errorf("output: %q, want %q", got, want)
	}
	show("$ make\nbuild failed\n$ l|")
	show("$ make\nbuild failed\n$ ls|")
	quiet("typed")

	// A completed name is said at once, although what may be progress
	// waits longer (termrow.go).
	var keys TypedKeys
	keys.Enter()
	row := func(s string) {
		tx := textAt(s)
		tx.Typed = keys
		r.ad.Update(1, termTree(tx))
	}
	row("$ make\nbuild failed\nWait|")
	quiet("another text")
	row("$ make\nbuild failed\nWait for Doc|")
	keys.Tab()
	start := time.Now()
	row("$ make\nbuild failed\nWait for Documents/|")
	if got, want := r.notesOf(1), []string{"for Doc\nDocuments/" + how}; !slices.Equal(got, want) {
		t.Errorf("completed: %q, want %q", got, want)
	}
	if d := time.Since(start); d >= speechPause {
		t.Errorf("completed: said after %v", d)
	}

	// So is the * for a letter of a password, which Narrator would say.
	keys.Enter()
	row("$ make\nbuild failed\nPassword: |")
	r.notesOf(1)
	keys.Text("z")
	row("$ make\nbuild failed\nPassword: *|")
	if got, want := r.notesOf(1), []string{"*" + how}; !slices.Equal(got, want) {
		t.Errorf("hidden letter: %q, want %q", got, want)
	}
	show("$ make\nbuild failed\n$ ls|")

	// The provider raising it is the terminal's element.
	r.u.mu.Lock()
	by := r.u.noteBy
	r.u.mu.Unlock()
	if by != fmt.Sprint(elemRuntimeID(2, RoleTerminal)) {
		t.Errorf("raised by %s", by)
	}

	// More than 1000 characters are said in parts, in order.
	line := strings.Repeat("x", 600)
	show("$ make\nbuild failed\n$ ls\n1" + line + "\n2" + line + "\n$ |")
	if got, want := r.notesOf(2), []string{"1" + line + how, "2" + line + "\n$" + how}; !slices.Equal(got, want) {
		t.Errorf("long output: %q", got)
	}

	// What waits is dropped with the focus, the window and the adapter.
	show("$ a|")
	show("$ a\nout\n$ |")
	away := termTree(textAt("$ a\nout\n$ |"))
	away.Focus = 3
	r.ad.Update(1, away)
	quiet("the focus went elsewhere")
	show("$ b|")
	show("$ b\nout\n$ |")
	r.ad.Remove(1)
	quiet("the window went")
	r.u.quiet = true // no client listens
	show("$ c|")
	show("$ c\nout\n$ |")
	quiet("nobody listens")
	r.u.quiet = false
	show("$ d|")
	show("$ d\nout\n$ |")
	r.ad.Close()
	time.Sleep(3 * terminalHold)
	if got := r.notesOf(0); len(got) > 0 {
		t.Errorf("after Close: %q", got)
	}
}

func TestUIAQuietValue(t *testing.T) {
	r := newRig(t)
	slider := &Node{ID: 2, Role: RoleSlider, Name: "Position", Value: &Value{Max: 10, Now: 1}}
	tree := &Tree{Root: 1, Nodes: map[uint64]*Node{1: {ID: 1, Role: RoleWindow, Name: "App", Children: []uint64{2}}, 2: slider}}
	r.ad.Update(1, tree)
	r.flush()
	r.element(r.root(rigHWND), 2) // a client has seen it
	for _, c := range []struct {
		now    float64
		quiet  bool
		events int
	}{{2, true, 0}, {3, false, 1}} {
		r.u.props = nil
		tree = change(tree, func(n Node) Node { n.Value = &Value{Max: 10, Now: c.now, Quiet: c.quiet}; return n }, 2)
		r.ad.Update(1, tree)
		r.flush()
		if len(r.u.props) != c.events {
			t.Errorf("quiet %v: property events %q, want %d", c.quiet, r.u.props, c.events)
		}
	}
}
