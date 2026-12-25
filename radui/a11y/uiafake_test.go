package a11y

// A fake UIA for the COM core's tests (UIA_DESIGN.md section 12.1): an
// OLE Automation allocator that counts what it hands out, a UIA core
// that borrows or keeps the providers it is given, and a client that
// calls providers only through their vtables (comCall), as a COM client
// does. All memory the fake hands to the provider, and all out-parameter
// memory the client passes, is outside the Go heap, as it would be on
// Windows.

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf16"
	"unsafe"
)

// arena hands out zeroed memory outside the Go heap and never frees it.
type arena struct {
	mu       sync.Mutex
	cur, end uintptr
}

var testMem arena

func (a *arena) alloc(n uintptr) uintptr {
	n = (n + 15) &^ 15
	a.mu.Lock()
	if a.cur == 0 || a.cur+n > a.end {
		size := uintptr(1 << 20)
		for size < n {
			size *= 2
		}
		c := mapChunk(int(size))
		if c == 0 {
			a.mu.Unlock()
			panic("arena: out of memory")
		}
		a.cur, a.end = c, c+size
	}
	p := a.cur
	a.cur += n
	a.mu.Unlock()
	return p
}

// fakeOLE is a counting oleAlloc. It builds real BSTR and SAFEARRAY
// layouts, so the client reads them as it would on Windows.
type fakeOLE struct {
	mu      sync.Mutex
	bstrs   map[uintptr]bool
	arrays  map[uintptr]uint16 // array -> VARTYPE
	misfree int                // frees of something not outstanding
}

func newFakeOLE() *fakeOLE {
	return &fakeOLE{bstrs: map[uintptr]bool{}, arrays: map[uintptr]uint16{}}
}

func (f *fakeOLE) outstanding() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bstrs) + len(f.arrays)
}

func (f *fakeOLE) bstr(s string) uintptr {
	u := utf16.Encode([]rune(s))
	m := testMem.alloc(4 + uintptr(len(u))*2 + 2)
	*(*uint32)(ptrAt(m)) = uint32(len(u) * 2)
	copy(unsafe.Slice((*uint16)(ptrAt(m+4)), len(u)), u)
	b := m + 4
	f.mu.Lock()
	f.bstrs[b] = true
	f.mu.Unlock()
	return b
}

func (f *fakeOLE) freeBSTR(b uintptr) {
	if b == 0 {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.bstrs[b] {
		f.misfree++
		return
	}
	delete(f.bstrs, b)
}

func (f *fakeOLE) array(vt uint16, elemSize uintptr, n int) (sa uintptr, data uintptr) {
	sa = testMem.alloc(unsafe.Sizeof(safeArray{}))
	data = testMem.alloc(elemSize*uintptr(n) + 1)
	*(*safeArray)(ptrAt(sa)) = safeArray{dims: 1, elemSize: uint32(elemSize), data: data, count: uint32(n)}
	f.mu.Lock()
	f.arrays[sa] = vt
	f.mu.Unlock()
	return sa, data
}

func (f *fakeOLE) int32Array(v []int32) uintptr {
	sa, data := f.array(vtI4, 4, len(v))
	copy(unsafe.Slice((*int32)(ptrAt(data)), len(v)), v)
	return sa
}

func (f *fakeOLE) float64Array(v []float64) uintptr {
	sa, data := f.array(vtR8, 8, len(v))
	copy(unsafe.Slice((*float64)(ptrAt(data)), len(v)), v)
	return sa
}

// unknownArray takes its own reference on every element, as
// SafeArrayPutElement does for VT_UNKNOWN.
func (f *fakeOLE) unknownArray(ps []uintptr) uintptr {
	sa, data := f.array(vtUnknown, ptrSize, len(ps))
	for k, p := range ps {
		comCall(p, 1) // AddRef
		writeWord(data+uintptr(k)*ptrSize, p)
	}
	return sa
}

func (f *fakeOLE) destroyArray(sa uintptr) {
	if sa == 0 {
		return
	}
	f.mu.Lock()
	vt, ok := f.arrays[sa]
	if !ok {
		f.misfree++
		f.mu.Unlock()
		return
	}
	delete(f.arrays, sa)
	f.mu.Unlock()
	if vt == vtUnknown {
		for _, p := range arrayWords(sa) {
			comCall(p, 2) // Release
		}
	}
}

func (f *fakeOLE) clearVariant(v *variant) {
	switch v.vt {
	case vtBSTR:
		f.freeBSTR(v.ptr())
	case vtUnknown:
		if v.ptr() != 0 {
			comCall(v.ptr(), 2) // Release
		}
	}
	v.setEmpty()
}

func arrayHeader(sa uintptr) safeArray { return *(*safeArray)(ptrAt(sa)) }

func arrayInt32s(sa uintptr) []int32 {
	h := arrayHeader(sa)
	return append([]int32(nil), unsafe.Slice((*int32)(ptrAt(h.data)), h.count)...)
}

func arrayWords(sa uintptr) []uintptr {
	h := arrayHeader(sa)
	return append([]uintptr(nil), unsafe.Slice((*uintptr)(ptrAt(h.data)), h.count)...)
}

// fakeUIA is a UIA core. A borrowing core only calls the providers it is
// given; a keeping core also takes its own reference on each (by
// QueryInterface, as a client would) and keeps it until WM_DESTROY's
// UiaReturnRawElementProvider(hwnd, 0, 0, NULL) or until the provider is
// disconnected. Like a real core, it identifies a provider by
// get_ProviderOptions and GetRuntimeId and fails when they fail; for a
// runtime ID that starts with UiaAppendRuntimeId it also follows
// get_FragmentRoot, as Wine does (#51 review 5920, finding 1), and fails
// when that fails or gives NULL. Kept references are filed by window
// (the fragment root's IUnknown pointer) and runtime ID, so two windows
// with the same node ID and role stay apart (nit 6).
type fakeUIA struct {
	*fakeOLE
	keep bool

	mu       sync.Mutex
	kept     []keptRef
	roots    map[uintptr]uintptr // hwnd -> the root's IUnknown, from UiaReturnRawElementProvider
	events   []int32
	structs  []string // "kind rid" of each structure-changed event
	calls    map[string]int
	disconns int
	// deadDisconns counts disconnects of a provider that was already dead
	// (it refused a non-identity method during the call). retire must
	// never cause one.
	deadDisconns int
	// props are "id value" of each property-changed event, notes the
	// texts of notifications; quiet makes UiaClientsAreListening false;
	// noNotify makes UiaRaiseNotificationEvent unsupported.
	props    []string
	notes    []string
	noteHow  []string // "kind processing activity" of each notification
	noteBy   string   // the runtime ID of the provider of the last one
	quiet    bool
	noNotify bool
	// origin and scale are what windowOrigin answers for every window
	// but those in perWin, whose values are {x, y, scale}.
	originX, originY, scale float64
	perWin                  map[uintptr][3]float64
}

type keptRef struct {
	hwnd uintptr // the window, read from our root object (a test's shortcut: a real core asks the host provider)
	win  uintptr // the window's root, as its IUnknown pointer
	p    uintptr // our IRawElementProviderSimple, holding the core's reference
	rid  string
}

func newFakeUIA(keep bool) *fakeUIA {
	return &fakeUIA{fakeOLE: newFakeOLE(), keep: keep, calls: map[string]int{}, roots: map[uintptr]uintptr{}}
}

func (u *fakeUIA) count(name string) {
	u.mu.Lock()
	u.calls[name]++
	u.mu.Unlock()
}

// identify does what a core does with a provider it is handed: it
// returns the window the provider belongs to and its runtime ID.
func (u *fakeUIA) identify(p uintptr) (win uintptr, rid string, hr hresult) {
	if _, hr := clientOptions(p); hr != sOK {
		return 0, "", hr
	}
	ids, hr := clientRuntimeID(p)
	if hr != sOK {
		return 0, "", hr
	}
	if len(ids) == 0 { // a root: it is its own window
		win, hr = clientUnknown(p)
		return win, "[]", hr
	}
	if ids[0] == uiaAppendRuntimeID {
		r, hr := clientFragmentRoot(p)
		if hr != sOK {
			return 0, "", hr
		}
		if r == 0 {
			return 0, "", eFail
		}
		win, hr = clientUnknown(r)
		clientRelease(r)
		if hr != sOK {
			return 0, "", hr
		}
	}
	return win, fmt.Sprint(ids), sOK
}

func (u *fakeUIA) hold(win, p uintptr, rid string) {
	if !u.keep {
		return
	}
	q, hr := clientQI(p, &iidIRawElementProviderSimple)
	if hr != sOK {
		panic("fakeUIA: provider refused its own Simple interface")
	}
	var hwnd uintptr
	if o := lookup(win, uiSimple); o != nil {
		hwnd = o.key.hwnd
	}
	u.mu.Lock()
	u.kept = append(u.kept, keptRef{hwnd, win, q, rid})
	u.mu.Unlock()
}

// drop releases, with no fake lock held, the kept references that match.
func (u *fakeUIA) drop(match func(keptRef) bool) {
	u.mu.Lock()
	var gone []uintptr
	k := u.kept[:0]
	for _, r := range u.kept {
		if match(r) {
			gone = append(gone, r.p)
		} else {
			k = append(k, r)
		}
	}
	u.kept = k
	u.mu.Unlock()
	for _, p := range gone {
		comCall(p, 2)
	}
}

func (u *fakeUIA) keptCount(rid string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := 0
	for _, r := range u.kept {
		if r.rid == rid {
			n++
		}
	}
	return n
}

func (u *fakeUIA) returnRawElementProvider(hwnd, wp, lp, p uintptr) uintptr {
	u.count("UiaReturnRawElementProvider")
	if p == 0 {
		// WM_DESTROY: everything kept for the window goes, whichever
		// root (of whichever adapter generation) it came through.
		u.mu.Lock()
		win, ok := u.roots[hwnd]
		delete(u.roots, hwnd)
		u.mu.Unlock()
		u.drop(func(r keptRef) bool { return ok && r.win == win || r.hwnd == hwnd && hwnd != 0 })
		return 0
	}
	// A real core reads the provider options before it returns.
	if _, hr := clientOptions(p); hr != sOK {
		return 0
	}
	win, hr := clientUnknown(p)
	if hr != sOK {
		return 0
	}
	u.mu.Lock()
	u.roots[hwnd] = win
	u.mu.Unlock()
	u.hold(win, p, "root")
	return 1
}

// hostProviderFromHwnd: the fake has no host providers.
func (u *fakeUIA) hostProviderFromHwnd(hwnd uintptr) (uintptr, hresult) {
	u.count("UiaHostProviderFromHwnd")
	return 0, sOK
}

func (u *fakeUIA) disconnectProvider(p uintptr) hresult {
	u.count("UiaDisconnectProvider")
	win, rid, hr := u.identify(p)
	if hr != sOK {
		return hr
	}
	// A core may check more than the identity calls (retire's reason for
	// disconnecting before it marks dead): ask one non-identity method
	// too and count the disconnects where it was refused. The fake itself
	// goes on like Wine, which needs only the identity calls.
	if clientHost(p) == uiaEElementNotAvailable {
		u.mu.Lock()
		u.deadDisconns++
		u.mu.Unlock()
	}
	if rid == "[]" {
		return eInvalidArg // a NULL runtime ID cannot be disconnected
	}
	u.mu.Lock()
	u.disconns++
	u.mu.Unlock()
	u.drop(func(r keptRef) bool { return r.win == win && r.rid == rid })
	return sOK
}

func (u *fakeUIA) raiseAutomationEvent(p uintptr, id int32) hresult {
	u.count("UiaRaiseAutomationEvent")
	win, rid, hr := u.identify(p)
	if hr != sOK {
		return hr
	}
	u.mu.Lock()
	u.events = append(u.events, id)
	u.mu.Unlock()
	u.hold(win, p, rid)
	return sOK
}

func (u *fakeUIA) raiseStructureChangedEvent(p uintptr, kind int32, rid []int32) hresult {
	u.count("UiaRaiseStructureChangedEvent")
	win, prid, hr := u.identify(p)
	if hr != sOK {
		return hr
	}
	u.mu.Lock()
	u.structs = append(u.structs, fmt.Sprint(kind, rid))
	u.mu.Unlock()
	u.hold(win, p, prid)
	return sOK
}

func (u *fakeUIA) raisePropertyChangedEvent(p uintptr, id int32, old, nv *variant) hresult {
	u.count("UiaRaiseAutomationPropertyChangedEvent")
	win, rid, hr := u.identify(p)
	if hr != sOK {
		return hr
	}
	var val any
	switch nv.vt {
	case vtI4:
		val = nv.i4()
	case vtBool:
		val = nv.boolean()
	case vtR8:
		val = nv.r8()
	case vtBSTR:
		s, _ := bstrString(nv.ptr(), maxInUnits)
		val = fmt.Sprintf("%q", s)
	}
	u.mu.Lock()
	u.props = append(u.props, fmt.Sprint(id, " ", val))
	u.mu.Unlock()
	u.hold(win, p, rid)
	return sOK
}

func (u *fakeUIA) raiseNotificationEvent(p uintptr, kind, processing int32, text, activity uintptr) hresult {
	u.count("UiaRaiseNotificationEvent")
	if u.noNotify {
		return uiaENotSupported
	}
	_, rid, hr := u.identify(p)
	if hr != sOK {
		return hr
	}
	s, _ := bstrString(text, maxInUnits)
	act, _ := bstrString(activity, maxInUnits)
	u.mu.Lock()
	u.notes = append(u.notes, s)
	u.noteBy = rid
	u.noteHow = append(u.noteHow, fmt.Sprint(kind, " ", processing, " ", act))
	u.mu.Unlock()
	return sOK
}

func (u *fakeUIA) clientsAreListening() bool { return !u.quiet }

func (u *fakeUIA) windowOrigin(hwnd uintptr) (x, y, scale float64) {
	if v, ok := u.perWin[hwnd]; ok {
		return v[0], v[1], v[2]
	}
	if u.scale == 0 {
		return u.originX, u.originY, 1
	}
	return u.originX, u.originY, u.scale
}

func (u *fakeUIA) notSupportedValue() uintptr { return 0 }
func (u *fakeUIA) mixedValue() uintptr        { return fakeMixed }

// fakeMixed stands for UIA's reserved "mixed value" object.
const fakeMixed = 0x6d69

// useFake installs u as the system for one test.
func useFake(t *testing.T, u *fakeUIA) {
	t.Helper()
	old := outside
	outside = u
	t.Cleanup(func() { outside = old })
}

// The client. Every call goes through the object's vtable.

func clientQI(p uintptr, iid *guid) (uintptr, hresult) {
	g := testMem.alloc(16)
	*(*guid)(ptrAt(g)) = *iid
	out := testMem.alloc(ptrSize)
	hr := hresult(comCall(p, 0, g, out))
	return readWord(out), hr
}

func clientAddRef(p uintptr) uint32 { return uint32(comCall(p, 1)) }

// clientUnknown is p's IUnknown pointer, which names the object; the
// reference QueryInterface took is dropped again.
func clientUnknown(p uintptr) (uintptr, hresult) {
	q, hr := clientQI(p, &iidIUnknown)
	if hr != sOK {
		return 0, hr
	}
	clientRelease(q)
	return q, sOK
}

// clientFragmentRoot calls get_FragmentRoot through p's Fragment
// interface; the caller releases the root it returns.
func clientFragmentRoot(p uintptr) (uintptr, hresult) {
	f, hr := clientQI(p, &iidIRawElementProviderFragment)
	if hr != sOK {
		return 0, hr
	}
	defer clientRelease(f)
	out := testMem.alloc(ptrSize)
	hr = hresult(comCall(f, 8, out))
	return readWord(out), hr
}
func clientRelease(p uintptr) uint32 { return uint32(comCall(p, 2)) }

// clientHost calls get_HostRawElementProvider, a non-identity method, on
// a Simple pointer, and releases what it gets.
func clientHost(p uintptr) hresult {
	out := testMem.alloc(ptrSize)
	hr := hresult(comCall(p, 6, out))
	if h := readWord(out); hr == sOK && h != 0 {
		clientRelease(h)
	}
	return hr
}

// clientOptions calls get_ProviderOptions on a Simple pointer.
func clientOptions(p uintptr) (int32, hresult) {
	out := testMem.alloc(4)
	hr := hresult(comCall(p, 3, out))
	return *(*int32)(ptrAt(out)), hr
}

// clientRuntimeID asks any interface of an element for its Fragment
// interface and calls GetRuntimeId; it frees the array it gets.
func clientRuntimeID(p uintptr) ([]int32, hresult) {
	f, hr := clientQI(p, &iidIRawElementProviderFragment)
	if hr != sOK {
		return nil, hr
	}
	defer clientRelease(f)
	out := testMem.alloc(ptrSize)
	hr = hresult(comCall(f, 4, out))
	sa := readWord(out)
	if hr != sOK || sa == 0 {
		return nil, hr
	}
	ids := arrayInt32s(sa)
	outside.destroyArray(sa)
	return ids, sOK
}

// lockCheck is the re-entering side of callOutHook (section 12.1 item
// 10). During every call out it checks that none of our locks is held
// (TryLock fails at once instead of deadlocking) and calls into the
// provider through a probe object: reads its options and takes and
// drops a reference.
type lockCheck struct {
	probe      uintptr // a Simple pointer of a live object
	depth      atomic.Int32
	mu         sync.Mutex
	violations []string
	calls      map[string]int
}

// checkedAdapter, if set, adds that adapter's mutex to the locks the
// check looks at (the adapter tests set it).
var checkedAdapter *uiaAdapter

func ourLocks() map[string]*sync.Mutex {
	m := map[string]*sync.Mutex{"liveMu": &liveMu, "rootsMu": &rootsMu}
	if a := checkedAdapter; a != nil {
		m["adapter mu"] = &a.mu
	}
	return m
}

func installLockCheck(t *testing.T, probe uintptr) *lockCheck {
	t.Helper()
	c := &lockCheck{probe: probe, calls: map[string]int{}}
	callOutHook = c.hook
	t.Cleanup(func() {
		callOutHook = nil
		for _, v := range c.violations {
			t.Error(v)
		}
	})
	return c
}

func (c *lockCheck) hook(name string) {
	c.mu.Lock()
	c.calls[name]++
	c.mu.Unlock()
	violated := false
	for lname, m := range ourLocks() {
		if !m.TryLock() {
			c.mu.Lock()
			c.violations = append(c.violations, fmt.Sprintf("%s held across call out %s", lname, name))
			c.mu.Unlock()
			violated = true
			continue
		}
		m.Unlock()
	}
	// Re-entering now would block on the held lock and hang the test
	// until its deadline (#51 review 5920, nit 4): the violation is
	// recorded, which fails the test.
	if violated || c.probe == 0 {
		return
	}
	defer c.depth.Add(-1)
	if c.depth.Add(1) > 1 { // no re-entry from re-entry
		return
	}
	clientOptions(c.probe)
	clientAddRef(c.probe)
	clientRelease(c.probe)
}
