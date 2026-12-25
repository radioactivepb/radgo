package a11y

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"testing"
	"unicode/utf16"
	"unsafe"
)

// These tests share the package's live map and vtables; none of them
// runs in parallel. Each checks that it leaves live as it found it.

func checkLive(t *testing.T) {
	t.Helper()
	start := liveCount()
	t.Cleanup(func() {
		if n := liveCount(); n != start {
			t.Errorf("live holds %d objects after the test, want %d: a reference leaked", n, start)
			liveMu.Lock()
			for _, o := range live {
				t.Logf("live: key %+v refs %d dead %v ifaces %b", o.key, o.refs.Load(), o.dead.Load(), o.ifaces)
			}
			liveMu.Unlock()
		}
	})
}

func allIIDs() []*guid {
	var s []*guid
	for i := range nIfaces {
		s = append(s, comIfaces[i].iid)
	}
	return s
}

func lParamRoot() uintptr {
	n := int64(uiaRootObjectID)
	return uintptr(n)
}

// TestUIAQueryInterfaceSets: the fixed interface set per role (section
// 4.2, 12.1 item 12 for the part slice 2 owns), COM identity through
// IUnknown, and that a dead object answers the same.
func TestUIAQueryInterfaceSets(t *testing.T) {
	checkLive(t)
	for r := RoleNone; r <= RoleTerminal+1; r++ {
		for _, root := range []bool{false, true} {
			k := elemKey{hwnd: 1, id: 9, role: r}
			var o *comObject
			if root {
				o = newRoot(k, nil)
			} else {
				o = newElement(k, nil, nil)
			}
			want := ifacesOf(r, root)
			for pass := range 2 {
				for from := range nIfaces {
					if !want.has(from) {
						continue
					}
					for j, iid := range allIIDs() {
						q, hr := clientQI(o.ptr(from), iid)
						if has := want.has(ifaceIndex(j)); has != (hr == sOK) {
							t.Errorf("role %d root %v pass %d: QI %s from %s = %#x", r, root, pass, comIfaces[j].name, comIfaces[from].name, hr)
						}
						if hr == sOK {
							if q != o.ptr(ifaceIndex(j)) {
								t.Errorf("QI %s gave %#x, want %#x", comIfaces[j].name, q, o.ptr(ifaceIndex(j)))
							}
							clientRelease(q)
						} else if q != 0 || hr != eNoInterface {
							t.Errorf("refused QI stored %#x and returned %#x", q, hr)
						}
					}
					if q, hr := clientQI(o.ptr(from), &iidIUnknown); hr != sOK || q != o.unknown() || q != o.ptr(uiSimple) {
						t.Errorf("IUnknown from %s = %#x %#x, want %#x", comIfaces[from].name, q, hr, o.ptr(uiSimple))
					} else {
						clientRelease(q)
					}
				}
				o.markDead() // the second pass checks the same answers when dead
			}
			if n := o.refs.Load(); n != 1 {
				t.Errorf("role %d: %d references after balanced QIs, want 1", r, n)
			}
			o.release()
		}
	}
	tr := newTextRange(nil)
	if q, hr := clientQI(tr.ptr(uiTextRange), &iidIUnknown); hr != sOK || q != tr.ptr(uiTextRange) {
		t.Errorf("text range IUnknown = %#x %#x", q, hr)
	} else {
		clientRelease(q)
	}
	if _, hr := clientQI(tr.ptr(uiTextRange), &iidIRawElementProviderSimple); hr != eNoInterface {
		t.Errorf("text range answered Simple: %#x", hr)
	}
	tr.release()
}

func TestUIARefcount(t *testing.T) {
	checkLive(t)
	start := liveCount()
	o := newElement(elemKey{hwnd: 1, id: 2, role: RoleButton}, nil, nil)
	if liveCount() != start+1 {
		t.Fatalf("new object not in live")
	}
	p := o.ptr(uiInvoke)
	if n := clientAddRef(p); n != 2 {
		t.Errorf("AddRef = %d, want 2", n)
	}
	if n := clientRelease(p); n != 1 {
		t.Errorf("Release = %d, want 1", n)
	}
	o.release()
	if liveCount() != start {
		t.Errorf("object at zero still in live")
	}
	u := refUnderflows.Load()
	if n := o.decRef(); n != 0 || refUnderflows.Load() != u+1 {
		t.Errorf("release below zero = %d, underflows %d, want 0 and one counted", n, refUnderflows.Load()-u)
	}
	// A call on the freed address finds no object.
	b := badThisCalls.Load()
	if r := dispatch(uiInvoke, 3, p, nil); hresult(r) != uiaEElementNotAvailable {
		t.Errorf("Invoke on a freed object = %#x", r)
	}
	if r := dispatch(uiInvoke, 1, p, nil); r != 0 {
		t.Errorf("AddRef on a freed object = %d", r)
	}
	if badThisCalls.Load() != b+2 {
		t.Errorf("bad calls counted %d, want 2", badThisCalls.Load()-b)
	}
}

// TestUIADeadIdentity: a dead object answers IUnknown, get_ProviderOptions
// and GetRuntimeId from frozen values, everything else with
// UIA_E_ELEMENTNOTAVAILABLE and empty out-parameters; the runtime ID is
// {UiaAppendRuntimeId, hi, lo, role}.
func TestUIADeadIdentity(t *testing.T) {
	checkLive(t)
	u := newFakeUIA(true)
	useFake(t, u)
	const id = 0xFFFF_FFFE_0000_0003
	root := newRoot(elemKey{hwnd: 1, id: 1, role: RoleWindow}, nil)
	o := newElement(elemKey{hwnd: 1, id: id, role: RoleCheckBox}, root, nil)
	wantRID := []int32{3, -2, 3, int32(RoleCheckBox)}
	for _, dead := range []bool{false, true} {
		if dead {
			o.markDead()
		}
		if opts, hr := clientOptions(o.ptr(uiSimple)); hr != sOK || opts != providerOptionsServerSide|providerOptionsUseComThreading {
			t.Errorf("dead %v: options %#x %#x", dead, opts, hr)
		}
		if rid, hr := clientRuntimeID(o.ptr(uiToggle)); hr != sOK || !slices.Equal(rid, wantRID) {
			t.Errorf("dead %v: runtime ID %v %#x, want %v", dead, rid, hr, wantRID)
		}
		// get_FragmentRoot is an identity call too: the root captured at
		// creation, with a new reference.
		before := root.refs.Load()
		if r, hr := clientFragmentRoot(o.ptr(uiSimple)); hr != sOK || r != root.ptr(uiFragmentRoot) || root.refs.Load() != before+1 {
			t.Errorf("dead %v: get_FragmentRoot = %#x %#x, refs %d; want %#x and one more reference", dead, r, hr, root.refs.Load(), root.ptr(uiFragmentRoot))
		} else {
			clientRelease(r)
		}
		// GetPropertyValue(Name, out VARIANT), with garbage in the out.
		out := testMem.alloc(unsafe.Sizeof(variant{}))
		clear(unsafe.Slice((*byte)(ptrAt(out)), unsafe.Sizeof(variant{})))
		*(*uint64)(ptrAt(out)) = 0x5555
		hr := hresult(comCall(o.ptr(uiSimple), 5, uiaNamePropertyID, out))
		want := eNotImpl // an object with no node behind it (the core's own tests)
		if dead {
			want = uiaEElementNotAvailable
		}
		if hr != want || *(*variant)(ptrAt(out)) != (variant{}) {
			t.Errorf("dead %v: GetPropertyValue = %#x, out %+v", dead, hr, *(*variant)(ptrAt(out)))
		}
		nav := testMem.alloc(ptrSize)
		writeWord(nav, 0x5555)
		hr = hresult(comCall(o.ptr(uiFragment), 3, navParent, nav))
		if hr != want || readWord(nav) != 0 {
			t.Errorf("dead %v: Navigate = %#x, out %#x", dead, hr, readWord(nav))
		}
	}
	// The core can identify and disconnect the dead object, following
	// get_FragmentRoot as Wine does. (The adapter disconnects before it
	// marks dead, see retire; a dead object must still be identifiable
	// because UIA can be asked about it at any later time.)
	if hr := raiseEvent(o, uiaAutomationFocusChangedEventID); hr != sOK {
		t.Fatalf("raise on dead object: %#x", hr)
	}
	if hr := disconnect(o); hr != sOK || u.keptCount(fmt.Sprint(wantRID)) != 0 {
		t.Errorf("disconnect of a dead object: %#x, still kept %d", hr, u.keptCount(fmt.Sprint(wantRID)))
	}
	if u.deadDisconns != 1 {
		t.Errorf("the fake counted %d disconnects of a dead object, want 1", u.deadDisconns)
	}
	o.release()
	if n := root.refs.Load(); n != 1 {
		t.Errorf("root holds %d references after its element was freed, want 1", n)
	}

	// A root has no runtime ID (NULL, S_OK), dead or not, and is its own
	// fragment root.
	root.markDead()
	if rid, hr := clientRuntimeID(root.ptr(uiFragmentRoot)); hr != sOK || rid != nil {
		t.Errorf("root runtime ID %v %#x, want NULL", rid, hr)
	}
	if r, hr := clientFragmentRoot(root.ptr(uiSimple)); hr != sOK || r != root.ptr(uiFragmentRoot) {
		t.Errorf("root's get_FragmentRoot = %#x %#x", r, hr)
	} else {
		clientRelease(r)
	}
	root.release()

	// An element with no fragment root cannot be disconnected: the fake
	// fails as Wine does, so a missing root is caught here.
	lone := newElement(elemKey{hwnd: 1, id: 8, role: RoleButton}, nil, nil)
	if hr := retire(lone); hr != eFail {
		t.Errorf("disconnect without a fragment root = %#x, want E_FAIL", hr)
	}
	lone.release()
	if n := u.outstanding(); n != 0 || u.misfree != 0 {
		t.Errorf("fake allocator: %d outstanding, %d bad frees", n, u.misfree)
	}
}

// TestUIARoleChange: a node whose role changes gets a new object with a
// different runtime ID, and disconnecting the old one leaves the new one
// with the core (design review, blocker B).
func TestUIARoleChange(t *testing.T) {
	checkLive(t)
	u := newFakeUIA(true)
	useFake(t, u)
	root := newRoot(elemKey{hwnd: 1, id: 1, role: RoleWindow}, nil)
	old := newElement(elemKey{hwnd: 1, id: 7, role: RoleButton}, root, nil)
	nu := newElement(elemKey{hwnd: 1, id: 7, role: RoleToggleButton}, root, nil)
	root.release() // the elements keep it
	oldRID, _ := clientRuntimeID(old.ptr(uiSimple))
	newRID, _ := clientRuntimeID(nu.ptr(uiSimple))
	if slices.Equal(oldRID, newRID) {
		t.Fatalf("old and new objects share runtime ID %v", oldRID)
	}
	raiseEvent(old, uiaAutomationFocusChangedEventID)
	raiseEvent(nu, uiaAutomationFocusChangedEventID)
	if hr := retire(old); hr != sOK || !old.dead.Load() {
		t.Fatalf("retire old: %#x, dead %v", hr, old.dead.Load())
	}
	// retire disconnects first: the core still got answers from the
	// element's non-identity methods (review 5992, finding 3).
	if u.deadDisconns != 0 {
		t.Errorf("retire marked the element dead before disconnecting it (%d dead disconnects)", u.deadDisconns)
	}
	if u.keptCount(fmt.Sprint(oldRID)) != 0 || u.keptCount(fmt.Sprint(newRID)) != 1 {
		t.Errorf("after disconnecting the old object the core keeps old %d, new %d; want 0, 1",
			u.keptCount(fmt.Sprint(oldRID)), u.keptCount(fmt.Sprint(newRID)))
	}
	if n := nu.refs.Load(); n != 2 || nu.dead.Load() {
		t.Errorf("new object: %d references, dead %v; want 2 and alive", n, nu.dead.Load())
	}
	if _, hr := clientQI(nu.ptr(uiSimple), &iidIToggleProvider); hr != sOK {
		t.Errorf("new object refused its Toggle interface: %#x", hr)
	} else {
		clientRelease(nu.ptr(uiToggle))
	}
	old.release()
	retire(nu)
	nu.release()
}

// TestUIABorrowedReferences: 12.1 item 9. Pointers passed in to UIA are
// borrowed; a core that keeps one takes and later drops its own
// reference. Either way the counts end where they started.
func TestUIABorrowedReferences(t *testing.T) {
	for _, keep := range []bool{false, true} {
		t.Run(fmt.Sprintf("keep=%v", keep), func(t *testing.T) {
			checkLive(t)
			u := newFakeUIA(keep)
			useFake(t, u)
			var rootsMu sync.Mutex // stands in for the hook's map lock
			roots := map[uintptr]*comObject{}
			const hwnd = 0x20
			roots[hwnd] = newRoot(elemKey{hwnd: hwnd, id: 1, role: RoleWindow}, nil)
			root := roots[hwnd]
			start := root.refs.Load()

			// WM_GETOBJECT, as the hook does it (section 3.3).
			for range 100 {
				rootsMu.Lock()
				r := roots[hwnd]
				r.addRef() // temporary reference, an atomic add under the lock
				rootsMu.Unlock()
				if res := provideRoot(hwnd, 0, lParamRoot(), r); res != 1 {
					t.Fatalf("UiaReturnRawElementProvider = %d", res)
				}
				r.release()
			}
			want := start
			if keep {
				want += 100
			}
			if n := root.refs.Load(); n != want {
				t.Errorf("after 100 WM_GETOBJECT: %d references, want %d", n, want)
			}
			// WM_DESTROY: UiaReturnRawElementProvider(hwnd, 0, 0, NULL).
			rootsMu.Lock()
			delete(roots, hwnd)
			rootsMu.Unlock()
			root.markDead()
			provideRoot(hwnd, 0, 0, nil)
			if n := root.refs.Load(); n != start {
				t.Errorf("after WM_DESTROY: %d references, want %d", n, start)
			}

			// Events and disconnect borrow too.
			el := newElement(elemKey{hwnd: hwnd, id: 5, role: RoleButton}, root, nil)
			for range 100 {
				if hr := raiseEvent(el, uiaMenuOpenedEventID); hr != sOK {
					t.Fatalf("raise: %#x", hr)
				}
			}
			if n, w := el.refs.Load(), int32(1); keep && n != w+100 || !keep && n != w {
				t.Errorf("after 100 events: %d references (keep %v)", n, keep)
			}
			if hr := retire(el); hr != sOK || u.deadDisconns != 0 {
				t.Errorf("disconnect: %#x, %d of a dead element (retire must disconnect first)", hr, u.deadDisconns)
			}
			if n := el.refs.Load(); n != 1 {
				t.Errorf("after disconnect: %d references, want 1", n)
			}

			// A VT_UNKNOWN array takes its own references; destroying it
			// drops them.
			objs := []*comObject{el, root, newElement(elemKey{hwnd: hwnd, id: 6, role: RoleLink}, root, nil)}
			before := []int32{objs[0].refs.Load(), objs[1].refs.Load(), objs[2].refs.Load()}
			sa := newUnknownArray(objs)
			for k, o := range objs {
				if o.refs.Load() != before[k]+1 {
					t.Errorf("array element %d: %d references, want %d", k, o.refs.Load(), before[k]+1)
				}
			}
			if got := arrayWords(sa); !slices.Equal(got, []uintptr{el.unknown(), root.unknown(), objs[2].unknown()}) {
				t.Errorf("array holds %#x", got)
			}
			outside.destroyArray(sa)
			for k, o := range objs {
				if o.refs.Load() != before[k] {
					t.Errorf("after SafeArrayDestroy element %d: %d references, want %d", k, o.refs.Load(), before[k])
				}
			}

			for _, o := range objs {
				o.release()
			}
			if n := u.outstanding(); n != 0 || u.misfree != 0 {
				t.Errorf("fake allocator: %d outstanding, %d bad frees", n, u.misfree)
			}
		})
	}
}

// TestUIALockRule: 12.1 item 10. During every call out the hook checks
// that none of our locks is held and calls into the provider. A lock held
// across a call out fails the test at once.
func TestUIALockRule(t *testing.T) {
	checkLive(t)
	u := newFakeUIA(true)
	useFake(t, u)
	base := liveCount()
	probe := newElement(elemKey{hwnd: 3, id: 99, role: RoleButton}, nil, nil)
	defer probe.release()
	c := installLockCheck(t, probe.ptr(uiSimple))

	root := newRoot(elemKey{hwnd: 3, id: 1, role: RoleWindow}, nil)
	root.addRef()
	provideRoot(3, 0, lParamRoot(), root)
	root.release()
	root.markDead()
	provideRoot(3, 0, 0, nil)
	root.release()

	root2 := newRoot(elemKey{hwnd: 4, id: 1, role: RoleWindow}, nil)
	provideRoot(4, 0, lParamRoot(), root2)                                                   // the core keeps root2 until WM_DESTROY
	if out := testMem.alloc(ptrSize); hresult(comCall(root2.ptr(uiSimple), 6, out)) != sOK { // get_HostRawElementProvider
		t.Error("get_HostRawElementProvider failed")
	}
	el := newElement(elemKey{hwnd: 4, id: 4, role: RoleSlider}, root2, nil)
	root2.release() // el keeps it until el is freed
	raiseEvent(el, uiaAutomationFocusChangedEventID)
	raiseStructureChanged(root2, structureChangeChildRemoved, el.rid)
	clientRuntimeID(el.ptr(uiRangeValue)) // SafeArrayCreateVector from inside a method
	sa := newUnknownArray([]*comObject{el})
	outside.destroyArray(sa)
	retire(el)

	var v variant
	v.setPtr(vtBSTR, newBSTR("x"))
	clearVariant(&v)
	v.setUnknown(el)
	el.release()              // the VARIANT now holds the last reference
	clearVariant(&v)          // and VariantClear releases it
	provideRoot(4, 0, 0, nil) // WM_DESTROY: the core lets go of root2
	if n := liveCount() - base; n != 1 {
		t.Errorf("live holds %d new objects, want only the probe (the element's root went with it)", n)
	}
	sa = newFloat64Array([]float64{1, 2})
	outside.destroyArray(sa)

	for _, name := range []string{"UiaReturnRawElementProvider", "UiaRaiseAutomationEvent", "UiaDisconnectProvider",
		"UiaHostProviderFromHwnd", "UiaRaiseStructureChangedEvent",
		"SafeArrayCreateVector(VT_I4)", "SafeArrayCreateVector(VT_R8)", "SafeArrayCreateVector(VT_UNKNOWN)",
		"SysAllocStringLen", "VariantClear", "Release"} {
		if c.calls[name] == 0 {
			t.Errorf("call out %s was not exercised", name)
		}
	}
}

// TestUIALockRuleCatches shows the check fails a lock held across a call
// out (without re-entering, which would deadlock on purpose).
func TestUIALockRuleCatches(t *testing.T) {
	c := &lockCheck{calls: map[string]int{}}
	callOutHook = c.hook
	defer func() { callOutHook = nil }()
	liveMu.Lock()
	callOut("test", func(uiaOS) int { return 0 })
	liveMu.Unlock()
	if len(c.violations) != 1 {
		t.Errorf("violations %q, want one for liveMu", c.violations)
	}
}

func TestUIAVariantRoundTrip(t *testing.T) {
	checkLive(t)
	u := newFakeUIA(false)
	useFake(t, u)
	vp := (*variant)(ptrAt(testMem.alloc(unsafe.Sizeof(variant{}))))
	raw := func() (vt uint16, val uint64) {
		b := uintptr(unsafe.Pointer(vp))
		return *(*uint16)(ptrAt(b)), *(*uint64)(ptrAt(b + 8))
	}
	for _, i := range []int32{0, -5, math.MaxInt32, math.MinInt32} {
		vp.setI4(i)
		if vt, val := raw(); vt != vtI4 || uint32(val) != uint32(i) || vp.i4() != i {
			t.Errorf("I4 %d: vt %d val %#x", i, vt, val)
		}
	}
	for _, b := range []bool{true, false} {
		vp.setBool(b)
		want := uint64(0)
		if b {
			want = 0xFFFF
		}
		if vt, val := raw(); vt != vtBool || val != want || vp.boolean() != b {
			t.Errorf("BOOL %v: vt %d val %#x", b, vt, val)
		}
	}
	for _, f := range []float64{0, math.Copysign(0, -1), 1.5e300, math.Inf(-1), math.NaN()} {
		vp.setR8(f)
		if vt, val := raw(); vt != vtR8 || val != math.Float64bits(f) || math.Float64bits(vp.r8()) != math.Float64bits(f) {
			t.Errorf("R8 %v: vt %d val %#x", f, vt, val)
		}
	}
	for _, s := range []string{"", "abc", "a\x00b", "é😀z"} {
		b := newBSTR(s)
		units := len(utf16.Encode([]rune(s)))
		if n := *(*uint32)(ptrAt(b - 4)); n != uint32(2*units) {
			t.Errorf("BSTR %q length prefix %d, want %d", s, n, 2*units)
		}
		vp.setPtr(vtBSTR, b)
		if got, ok := bstrString(vp.ptr(), maxInUnits); !ok || got != s {
			t.Errorf("BSTR round trip %q -> %q %v", s, got, ok)
		}
		if units > 0 {
			if _, ok := bstrString(b, units-1); ok {
				t.Errorf("BSTR %q passed a cap of %d units", s, units-1)
			}
		}
		clearVariant(vp)
		if vt, val := raw(); vt != vtEmpty || val != 0 {
			t.Errorf("VariantClear left vt %d val %#x", vt, val)
		}
	}
	if s, ok := bstrString(0, 0); !ok || s != "" {
		t.Error("NULL BSTR is not the empty string")
	}

	// VT_UNKNOWN holds a new reference, which VariantClear drops.
	o := newElement(elemKey{hwnd: 1, id: 3, role: RoleLink}, nil, nil)
	vp.setUnknown(o)
	if vt, val := raw(); vt != vtUnknown || uintptr(val) != o.unknown() || o.refs.Load() != 2 {
		t.Errorf("VT_UNKNOWN: vt %d val %#x refs %d", vt, val, o.refs.Load())
	}
	clearVariant(vp)
	if o.refs.Load() != 1 {
		t.Errorf("after VariantClear: %d references, want 1", o.refs.Load())
	}
	o.release()

	// An incoming LPCWSTR.
	w := utf16.Encode([]rune("hé😀"))
	p := testMem.alloc(uintptr(len(w)+1) * 2)
	copy(unsafe.Slice((*uint16)(ptrAt(p)), len(w)), w)
	if s, ok := wstrString(p, maxInUnits); !ok || s != "hé😀" {
		t.Errorf("LPCWSTR -> %q %v", s, ok)
	}
	if _, ok := wstrString(p, len(w)-1); ok {
		t.Error("LPCWSTR longer than the cap was accepted")
	}
	if s, ok := wstrString(p, len(w)); !ok || s != "hé😀" {
		t.Errorf("LPCWSTR exactly at the cap: %q %v", s, ok)
	}
	if n := u.outstanding(); n != 0 || u.misfree != 0 {
		t.Errorf("fake allocator: %d outstanding, %d bad frees", n, u.misfree)
	}
}

// TestUIAOutParams: NULL out-parameters and NULL IIDs are refused, and
// a wrong number of argument words fails without reading them.
func TestUIAOutParams(t *testing.T) {
	checkLive(t)
	o := newElement(elemKey{hwnd: 1, id: 3, role: RoleButton}, nil, nil)
	defer o.release()
	if hr := hresult(comCall(o.ptr(uiSimple), 3, 0)); hr != eInvalidArg {
		t.Errorf("get_ProviderOptions(NULL) = %#x", hr)
	}
	out := testMem.alloc(ptrSize)
	if hr := hresult(comCall(o.ptr(uiSimple), 0, 0, out)); hr != eInvalidArg || readWord(out) != 0 {
		t.Errorf("QueryInterface(NULL IID) = %#x", hr)
	}
	if hr := hresult(dispatch(uiSimple, 3, o.ptr(uiSimple), nil)); hr != eFail {
		t.Errorf("get_ProviderOptions with no argument words = %#x", hr)
	}
}

// TestUIAPanicInCallback: section 8.5. A panic in a method returns
// E_FAIL with empty out-parameters and is handed on.
func TestUIAPanicInCallback(t *testing.T) {
	checkLive(t)
	m := &comIfaces[uiToggle].methods[4] // get_ToggleState
	if m.name != "get_ToggleState" {
		t.Fatalf("slot 4 of IToggleProvider is %s", m.name)
	}
	oldFn, oldSink := m.fn, callbackPanic
	defer func() { m.fn, callbackPanic = oldFn, oldSink }()
	m.fn = func(o *comObject, a *callArgs) uintptr {
		*(*int32)(ptrAt(a.out(0))) = 77
		panic("boom")
	}
	var got any
	callbackPanic = func(v any, stack []byte) { got = v }

	o := newElement(elemKey{hwnd: 1, id: 3, role: RoleCheckBox}, nil, nil)
	defer o.release()
	out := testMem.alloc(4)
	*(*int32)(ptrAt(out)) = 55
	if hr := hresult(comCall(o.ptr(uiToggle), 4, out)); hr != eFail {
		t.Errorf("panicking method returned %#x, want E_FAIL", hr)
	}
	if v := *(*int32)(ptrAt(out)); v != 0 {
		t.Errorf("out-parameter %d after the panic, want 0", v)
	}
	if got != "boom" {
		t.Errorf("panic value handed on: %v", got)
	}
}

// TestUIAConcurrentRefs runs QueryInterface, AddRef and Release on shared
// objects while other goroutines create and free objects, for -race.
func TestUIAConcurrentRefs(t *testing.T) {
	checkLive(t)
	shared := []*comObject{
		newRoot(elemKey{hwnd: 1, id: 1, role: RoleWindow}, nil),
		newElement(elemKey{hwnd: 1, id: 2, role: RoleTreeItem}, nil, nil),
	}
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range 200 {
				if g%2 == 0 {
					o := newElement(elemKey{hwnd: 2, id: uint64(k), role: RoleButton}, nil, nil)
					o.addRef()
					o.release()
					o.release()
					continue
				}
				o := shared[k%len(shared)]
				q, hr := clientQI(o.ptr(uiFragment), &iidIRawElementProviderSimple)
				if hr != sOK {
					t.Errorf("QI: %#x", hr)
					return
				}
				clientAddRef(q)
				clientRelease(q)
				clientRelease(q)
			}
		}()
	}
	wg.Wait()
	for _, o := range shared {
		if o.refs.Load() != 1 {
			t.Errorf("shared object ends with %d references", o.refs.Load())
		}
		o.release()
	}
}

// TestUIARefFromZero: #51 review 5920, finding 2. An AddRef that lands
// after the count reached zero (between decRef and free, or on a stale
// Go pointer) is refused and counted, and a second free of the same
// object, or a free of a stale copy after its block was reused, does
// nothing: no block is freed twice, no live object loses its block.
func TestUIARefFromZero(t *testing.T) {
	checkLive(t)
	o := newElement(elemKey{hwnd: 1, id: 2, role: RoleButton}, nil, nil)
	p := o.ptr(uiSimple)

	// The window between decRef reaching zero and free.
	o.refs.Store(0)
	z := refFromZero.Load()
	if n := clientAddRef(p); n != 0 || o.refs.Load() != 0 {
		t.Errorf("AddRef at zero = %d, count %d; want 0 and 0", n, o.refs.Load())
	}
	if q, hr := clientQI(p, &iidIUnknown); hr != uiaEElementNotAvailable || q != 0 {
		t.Errorf("QueryInterface at zero = %#x %#x; want UIA_E_ELEMENTNOTAVAILABLE and NULL", q, hr)
	}
	if o.addRef() {
		t.Error("addRef at zero succeeded")
	}
	var v variant
	if v.setUnknown(o) || v != (variant{}) {
		t.Errorf("setUnknown at zero stored %+v", v)
	}
	if got := refFromZero.Load() - z; got != 4 {
		t.Errorf("refused AddRefs counted %d, want 4", got)
	}
	o.free()
	base := o.base
	liveMu.Lock()
	onList := 0
	for _, b := range freeBlocks {
		if b == base {
			onList++
		}
	}
	liveMu.Unlock()
	if onList != 1 {
		t.Fatalf("block on the free list %d times, want once", onList)
	}

	// The same block, reused by a new object; the stale object is freed
	// again and released again.
	o2 := newElement(elemKey{hwnd: 1, id: 3, role: RoleLink}, nil, nil)
	if o2.base != base {
		t.Fatalf("new object did not reuse the freed block (%#x, %#x)", o2.base, base)
	}
	sf, uf := staleFrees.Load(), refUnderflows.Load()
	o.free()
	if n := o.decRef(); n != 0 {
		t.Errorf("stale Release = %d", n)
	}
	if staleFrees.Load() != sf+1 || refUnderflows.Load() != uf+1 {
		t.Errorf("stale free counted %d, underflow %d; want 1 and 1", staleFrees.Load()-sf, refUnderflows.Load()-uf)
	}
	if lookup(o2.ptr(uiInvoke), uiInvoke) != o2 {
		t.Fatal("the stale free removed the block's new owner from live")
	}
	if opts, hr := clientOptions(o2.ptr(uiSimple)); hr != sOK || opts != providerOptionsServerSide|providerOptionsUseComThreading {
		t.Errorf("new owner's vtable damaged: %#x %#x", opts, hr)
	}
	o2.release()
}

// TestUIAElementHoldsRoot: an element keeps a reference on its root
// from creation until it is freed, so its frozen get_FragmentRoot stays
// valid; the root goes when the last element and its own reference go.
func TestUIAElementHoldsRoot(t *testing.T) {
	checkLive(t)
	root := newRoot(elemKey{hwnd: 7, id: 1, role: RoleWindow}, nil)
	a := newElement(elemKey{hwnd: 7, id: 2, role: RoleButton}, root, nil)
	b := newElement(elemKey{hwnd: 7, id: 3, role: RoleLabel}, root, nil)
	if n := root.refs.Load(); n != 3 {
		t.Fatalf("root has %d references with two elements, want 3", n)
	}
	start := liveCount()
	root.release()
	a.release()
	if liveCount() != start-1 {
		t.Fatalf("live %d, want %d: only the first element should be gone", liveCount(), start-1)
	}
	if r, hr := clientFragmentRoot(b.ptr(uiFragment)); hr != sOK || r != root.ptr(uiFragmentRoot) {
		t.Errorf("get_FragmentRoot after the owner let go = %#x %#x", r, hr)
	} else {
		clientRelease(r)
	}
	b.release()
	if liveCount() != start-3 {
		t.Errorf("live %d after the last element, want %d: the root should be gone too", liveCount(), start-3)
	}
}

// TestUIAHostProvider: a root answers get_HostRawElementProvider from
// UiaHostProviderFromHwnd for its own window; an element answers NULL;
// a dead root answers UIA_E_ELEMENTNOTAVAILABLE.
func TestUIAHostProvider(t *testing.T) {
	checkLive(t)
	u := newFakeUIA(false)
	useFake(t, u)
	root := newRoot(elemKey{hwnd: 0x42, id: 1, role: RoleWindow}, nil)
	el := newElement(elemKey{hwnd: 0x42, id: 2, role: RoleButton}, root, nil)
	out := testMem.alloc(ptrSize)
	if hr := hresult(comCall(root.ptr(uiSimple), 6, out)); hr != sOK || u.calls["UiaHostProviderFromHwnd"] != 1 {
		t.Errorf("root: %#x, %d host calls", hr, u.calls["UiaHostProviderFromHwnd"])
	}
	writeWord(out, 0x5555)
	if hr := hresult(comCall(el.ptr(uiSimple), 6, out)); hr != sOK || readWord(out) != 0 || u.calls["UiaHostProviderFromHwnd"] != 1 {
		t.Errorf("element: %#x out %#x", hr, readWord(out))
	}
	root.markDead()
	if hr := hresult(comCall(root.ptr(uiSimple), 6, out)); hr != uiaEElementNotAvailable {
		t.Errorf("dead root: %#x", hr)
	}
	el.release()
	root.release()
}

// TestUIALoadError: a failed load matches both a11y.ErrUnsupported and
// errors.ErrUnsupported, keeps its cause in one line of text, and does
// not wrap the cause (it is not part of the contract).
func TestUIALoadError(t *testing.T) {
	err := uiaLoadError(errors.New("win32: UIAutomationCore.dll!UiaDisconnectProvider not found"))
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("errors.Is(%v, a11y.ErrUnsupported) = false", err)
	}
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("errors.Is(%v, errors.ErrUnsupported) = false", err)
	}
	want := "a11y: no accessibility service: win32: UIAutomationCore.dll!UiaDisconnectProvider not found"
	if err.Error() != want {
		t.Errorf("text %q, want %q", err.Error(), want)
	}
}
