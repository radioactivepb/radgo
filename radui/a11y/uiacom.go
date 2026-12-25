package a11y

// The COM core of the Windows UI Automation provider (UIA_DESIGN.md
// sections 8, 9.2 and 11; slice 2 of section 13). No build tag: on
// Windows the vtable slots hold syscall.NewCallback thunks
// (uiavtbl_windows.go), elsewhere they hold tokens that the tests' fake
// client resolves, so everything here runs under go test on Linux.
//
// Layout. A COM interface pointer points at a word that holds the
// address of the interface's vtable. Each object gets one block of
// nIfaces such words in memory outside the Go heap (uiamem_*.go), one
// word per interface it can serve, zero for the others, and nothing
// else: no Go pointer is ever handed to Windows, so nothing needs
// pinning. The Go side of the object lives in the live map, keyed by the
// block's address, which also keeps it reachable for the collector. A
// thunk knows its interface index, so the block is this - index*ptrSize.
//
// References (section 8.3). Only out-parameters carry a new reference.
// A new object starts with one reference, owned by its creator. At zero
// it leaves live and its block is reused.
//
// Locks (section 9.2). Nothing calls out of Go with one of our locks
// held, Release of our own objects included; every call out goes
// through callOut. liveMu is a leaf: while it is held the code touches
// only live and the block free list. It is the only lock ever taken
// while another of ours is held (creating an object under rootsMu or the
// adapter mutex inserts it into live).
//
// Dead objects. A node gone from the tree, a destroyed window's root,
// and a removed window's objects once the adapter thread reaches them
// (after Remove or Close, uiaadapter.go) are marked dead; until then
// they answer from the last tree, and action methods refuse at once
// through the closed and removed flags. An element is disconnected
// first and marked dead after (retire), so a core that looks at more
// than the identity calls while it disconnects still finds it alive.
// A dead object still answers IUnknown, get_ProviderOptions,
// GetRuntimeId and get_FragmentRoot from values frozen when it was
// created, because a UIA core must identify a provider to disconnect
// it (Wine also follows get_FragmentRoot for an ID that starts with
// UiaAppendRuntimeId); every other method returns
// UIA_E_ELEMENTNOTAVAILABLE. An element holds a reference on its root
// from creation until it is freed, so the frozen root stays valid.
// The runtime ID is {UiaAppendRuntimeId, high 32 bits of the node ID,
// low 32 bits, role}: it equals the element cache's key, so an element
// whose role changed (a new object with a new interface set) never
// shares a runtime ID with the object it replaces.

import (
	"fmt"
	"os"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"unsafe"
)

// ifaceIndex numbers the interfaces the provider implements. The order is
// the layout of an object's block and never matters to Windows.
type ifaceIndex uint8

const (
	uiSimple ifaceIndex = iota
	uiFragment
	uiFragmentRoot
	uiInvoke
	uiToggle
	uiValue
	uiRangeValue
	uiExpandCollapse
	uiSelectionItem
	uiSelection
	uiText
	uiTextRange
	uiScroll
	uiScrollItem
	uiGrid
	uiGridItem
	uiTable
	uiTableItem
	uiAdvise // trace only
	nIfaces
)

// maxSlots is the longest vtable: ITextRangeProvider, IUnknown's three
// methods and its own eighteen.
const maxSlots = 21

// comMethod is one vtable slot.
type comMethod struct {
	name string
	ps   []param
	// identity methods are answered by dead objects too.
	identity bool
	// fn returns an HRESULT, or a reference count for AddRef and Release.
	// Out parameters are non-NULL and zeroed when it runs.
	fn func(o *comObject, a *callArgs) uintptr
}

// comIface is one interface: its IID and its vtable, IUnknown first.
type comIface struct {
	name    string
	iid     *guid
	methods []comMethod
}

// comIfaces is the method table. uia_test.go compares it with the golden
// table typed from the SDK header: names, IIDs, slot order and, for each
// architecture, word counts and trampoline marks.
var comIfaces [nIfaces]comIface

func init() {
	unk := []comMethod{
		{"QueryInterface", []param{pWord, oPtr}, true, queryInterface},
		{"AddRef", nil, true, addRef},
		{"Release", nil, true, release},
	}
	m := func(name string, ps ...param) comMethod { return comMethod{name, ps, false, notImpl} }
	def := func(i ifaceIndex, name string, iid *guid, ms ...comMethod) {
		comIfaces[i] = comIface{name, iid, append(append([]comMethod(nil), unk...), ms...)}
	}
	def(uiAdvise, "IRawElementProviderAdviseEvents", &iidAdvise,
		comMethod{"AdviseEventAdded", []param{pWord, pWord}, true, zzAdvise("added")},
		comMethod{"AdviseEventRemoved", []param{pWord, pWord}, true, zzAdvise("removed")},
	)
	def(uiSimple, "IRawElementProviderSimple", &iidIRawElementProviderSimple,
		comMethod{"get_ProviderOptions", []param{oI4}, true, providerOptions},
		m("GetPatternProvider", pWord, oPtr),
		m("GetPropertyValue", pWord, oVariant),
		comMethod{"get_HostRawElementProvider", []param{oPtr}, false, hostRawElementProvider},
	)
	def(uiFragment, "IRawElementProviderFragment", &iidIRawElementProviderFragment,
		m("Navigate", pWord, oPtr),
		comMethod{"GetRuntimeId", []param{oPtr}, true, runtimeID},
		m("get_BoundingRectangle", oRect),
		m("GetEmbeddedFragmentRoots", oPtr),
		m("SetFocus"),
		comMethod{"get_FragmentRoot", []param{oPtr}, true, fragmentRoot},
	)
	def(uiFragmentRoot, "IRawElementProviderFragmentRoot", &iidIRawElementProviderFragmentRoot,
		m("ElementProviderFromPoint", pF64, pF64, oPtr),
		m("GetFocus", oPtr),
	)
	def(uiInvoke, "IInvokeProvider", &iidIInvokeProvider,
		m("Invoke"),
	)
	def(uiToggle, "IToggleProvider", &iidIToggleProvider,
		m("Toggle"),
		m("get_ToggleState", oI4),
	)
	def(uiValue, "IValueProvider", &iidIValueProvider,
		m("SetValue", pWord),
		m("get_Value", oPtr),
		m("get_IsReadOnly", oI4),
	)
	def(uiRangeValue, "IRangeValueProvider", &iidIRangeValueProvider,
		m("SetValue", pF64),
		m("get_Value", oF64),
		m("get_IsReadOnly", oI4),
		m("get_Maximum", oF64),
		m("get_Minimum", oF64),
		m("get_LargeChange", oF64),
		m("get_SmallChange", oF64),
	)
	def(uiExpandCollapse, "IExpandCollapseProvider", &iidIExpandCollapseProvider,
		m("Expand"),
		m("Collapse"),
		m("get_ExpandCollapseState", oI4),
	)
	def(uiSelectionItem, "ISelectionItemProvider", &iidISelectionItemProvider,
		m("Select"),
		m("AddToSelection"),
		m("RemoveFromSelection"),
		m("get_IsSelected", oI4),
		m("get_SelectionContainer", oPtr),
	)
	def(uiSelection, "ISelectionProvider", &iidISelectionProvider,
		m("GetSelection", oPtr),
		m("get_CanSelectMultiple", oI4),
		m("get_IsSelectionRequired", oI4),
	)
	def(uiText, "ITextProvider", &iidITextProvider,
		m("GetSelection", oPtr),
		m("GetVisibleRanges", oPtr),
		m("RangeFromChild", pWord, oPtr),
		m("RangeFromPoint", pPoint, oPtr),
		m("get_DocumentRange", oPtr),
		m("get_SupportedTextSelection", oI4),
	)
	def(uiTextRange, "ITextRangeProvider", &iidITextRangeProvider,
		m("Clone", oPtr),
		m("Compare", pWord, oI4),
		m("CompareEndpoints", pWord, pWord, pWord, oI4),
		m("ExpandToEnclosingUnit", pWord),
		m("FindAttribute", pWord, pVariant, pWord, oPtr),
		m("FindText", pWord, pWord, pWord, oPtr),
		m("GetAttributeValue", pWord, oVariant),
		m("GetBoundingRectangles", oPtr),
		m("GetEnclosingElement", oPtr),
		m("GetText", pWord, oPtr),
		m("Move", pWord, pWord, oI4),
		m("MoveEndpointByUnit", pWord, pWord, pWord, oI4),
		m("MoveEndpointByRange", pWord, pWord, pWord),
		m("Select"),
		m("AddToSelection"),
		m("RemoveFromSelection"),
		m("ScrollIntoView", pWord),
		m("GetChildren", oPtr),
	)
	def(uiScroll, "IScrollProvider", &iidIScrollProvider,
		m("Scroll", pWord, pWord),
		m("SetScrollPercent", pF64, pF64),
		m("get_HorizontalScrollPercent", oF64),
		m("get_VerticalScrollPercent", oF64),
		m("get_HorizontalViewSize", oF64),
		m("get_VerticalViewSize", oF64),
		m("get_HorizontallyScrollable", oI4),
		m("get_VerticallyScrollable", oI4),
	)
	def(uiScrollItem, "IScrollItemProvider", &iidIScrollItemProvider,
		m("ScrollIntoView"),
	)
	def(uiGrid, "IGridProvider", &iidIGridProvider,
		m("GetItem", pWord, pWord, oPtr),
		m("get_RowCount", oI4),
		m("get_ColumnCount", oI4),
	)
	def(uiGridItem, "IGridItemProvider", &iidIGridItemProvider,
		m("get_Row", oI4),
		m("get_Column", oI4),
		m("get_RowSpan", oI4),
		m("get_ColumnSpan", oI4),
		m("get_ContainingGrid", oPtr),
	)
	def(uiTable, "ITableProvider", &iidITableProvider,
		m("GetRowHeaders", oPtr),
		m("GetColumnHeaders", oPtr),
		m("get_RowOrColumnMajor", oI4),
	)
	def(uiTableItem, "ITableItemProvider", &iidITableItemProvider,
		m("GetRowHeaderItems", oPtr),
		m("GetColumnHeaderItems", oPtr),
	)
	bindMethods()
}

// wordsOf is the number of argument words, this included, that method m
// takes in form a: the arity of its callback, and on 386 the number of
// stack words the callee pops.
func wordsOf(m *comMethod, a abi) int {
	n := 1
	for _, p := range m.ps {
		n += p.words(a)
	}
	return n
}

// comObject is the Go side of one COM object.
type comObject struct {
	base    uintptr    // the block outside the Go heap; see the file comment
	ifaces  ifaceSet   // what QueryInterface answers, fixed at creation
	primary ifaceIndex // what IUnknown maps to, for COM identity
	refs    atomic.Int32
	dead    atomic.Bool

	// Frozen at creation, answered even when dead.
	opts int32
	rid  []int32    // runtime ID; nil for a window's root
	key  elemKey    // for a root, hwnd is its window
	root *comObject // an element's fragment root, with a reference; nil for a root

	impl any // the element or text range behind the object (slice 4 on)
}

// elemKey identifies an element: the element cache's key and, through
// the runtime ID, its identity in UIA. A role change makes a new key.
type elemKey struct {
	hwnd uintptr
	id   uint64
	role Role
}

// providerOpts is what get_ProviderOptions answers, frozen into each
// object at creation: ServerSideProvider and UseComThreading, which asks
// UIA to call a window's providers on its UI thread (section 9.2).
// Without UseComThreading, Narrator often read nothing back after a text
// field changed, and said no finished word and no deleted letter (#317).
var providerOpts int32 = zzOpts()

func zzOpts() int32 {
	if os.Getenv("ZZ_V") == "nocom" {
		return providerOptionsServerSide
	}
	return providerOptionsServerSide | providerOptionsUseComThreading
}

var (
	liveMu     sync.Mutex // leaf: guards live and freeBlocks, calls nothing
	live       = map[uintptr]*comObject{}
	freeBlocks []uintptr

	vtables     [nIfaces][maxSlots]uintptr // filled once by fillVtables, never freed
	vtablesOnce sync.Once

	// Counters for tests: calls on an address that is no live object of
	// ours, Release calls that would take a count below zero, AddRef
	// calls on an object already at zero, and frees of an object that is
	// not (or no longer) the one live holds for its block.
	badThisCalls  atomic.Int64
	refUnderflows atomic.Int64
	refFromZero   atomic.Int64
	staleFrees    atomic.Int64

	// callTrace, if set, is told of every call that reaches dispatch,
	// before anything else happens. Gate A0 records the calling thread
	// with it (UIA_DESIGN.md section 13.1).
	callTrace atomic.Pointer[func(i ifaceIndex, slot int)]
)

const (
	blockSize = uintptr(nIfaces) * ptrSize
	chunkSize = 64 << 10 // Windows maps views in 64 KiB units anyway
)

// allocBlock returns a zeroed block outside the Go heap, or 0 when the
// system has no memory. Mapping a new chunk is a system call that cannot
// call back into Go, so unlike the calls in callOut it is allowed while
// a caller holds rootsMu or the adapter mutex (but never under liveMu).
func allocBlock() uintptr {
	liveMu.Lock()
	if n := len(freeBlocks); n > 0 {
		b := freeBlocks[n-1]
		freeBlocks = freeBlocks[:n-1]
		liveMu.Unlock()
		return b
	}
	liveMu.Unlock()
	c := mapChunk(chunkSize)
	if c == 0 {
		return 0
	}
	liveMu.Lock()
	for off := blockSize; off+blockSize <= chunkSize; off += blockSize {
		freeBlocks = append(freeBlocks, c+off)
	}
	liveMu.Unlock()
	return c
}

// newObject gives o a block serving the interfaces in o.ifaces and one
// reference owned by the caller, and publishes it in live; or returns
// nil when out of memory. Every other field of o is set before, so a
// thread that finds o through live sees it complete.
func newObject(o *comObject) *comObject {
	vtablesOnce.Do(fillVtables)
	b := allocBlock()
	if b == 0 {
		return nil
	}
	for i := range nIfaces {
		if o.ifaces.has(i) {
			writeWord(b+uintptr(i)*ptrSize, uintptr(unsafe.Pointer(&vtables[i])))
		}
	}
	o.base = b
	o.opts = providerOpts
	o.refs.Store(1)
	liveMu.Lock()
	live[b] = o
	liveMu.Unlock()
	return o
}

// newRoot makes the provider object of a window's root, which also
// serves FragmentRoot and has no runtime ID. k.hwnd is its window.
func newRoot(k elemKey, impl any) *comObject {
	return newObject(&comObject{ifaces: ifacesOf(k.role, true), primary: uiSimple, key: k, impl: impl})
}

// newElement makes the provider object of an element under root, the
// window's root object. The element takes a reference on root and keeps
// it until the element is freed, so get_FragmentRoot can answer from a
// frozen value even when the element is dead. root may be nil only in
// tests of the core itself; get_FragmentRoot then answers NULL.
func newElement(k elemKey, root *comObject, impl any) *comObject {
	o := &comObject{ifaces: ifacesOf(k.role, false), primary: uiSimple, key: k, impl: impl}
	o.rid = []int32{uiaAppendRuntimeID, int32(uint32(k.id >> 32)), int32(uint32(k.id)), int32(k.role)}
	if g := zzGen.Load(); g != 0 {
		o.rid = append(o.rid, g)
	}
	if zzV == "rid" {
		o.rid = []int32{7777, int32(os.Getpid()), int32(uint32(k.id)), int32(k.role)}
	}
	if root != nil && !root.addRef() {
		return nil // root already at zero: a caller's bug, counted by addRef
	}
	o.root = root
	if newObject(o) == nil {
		if root != nil {
			root.release()
		}
		return nil
	}
	return o
}

// newTextRange makes a text range object (slice 8 fills in its methods).
func newTextRange(impl any) *comObject {
	return newObject(&comObject{ifaces: setOf(uiTextRange), primary: uiTextRange, impl: impl})
}

// ptr is the object's interface pointer for i, which it must serve.
func (o *comObject) ptr(i ifaceIndex) uintptr { return o.base + uintptr(i)*ptrSize }

// unknown is the object's IUnknown pointer, the same for every query.
func (o *comObject) unknown() uintptr { return o.ptr(o.primary) }

// addRef takes a reference. It is an atomic operation, not a call out,
// and so is allowed under any lock: the temporary-reference pattern of
// section 8.3 depends on that. An object whose count is already zero is
// being freed: addRef refuses, counts it, and reports false. Only a
// caller holding no reference can get there, which is a bug in that
// caller; refusing keeps it from freeing the block a second time.
func (o *comObject) addRef() bool { return o.incRef() != 0 }

func (o *comObject) incRef() int32 {
	for {
		r := o.refs.Load()
		if r <= 0 {
			refFromZero.Add(1)
			return 0
		}
		if o.refs.CompareAndSwap(r, r+1) {
			return r + 1
		}
	}
}

// release drops a reference held by our own code. It counts as a call
// out (it may be the last reference, and then takes liveMu), so it goes
// through callOut and must not run with any of our locks held.
func (o *comObject) release() {
	callOut("Release", func(uiaOS) struct{} { o.decRef(); return struct{}{} })
}

// markDead makes every non-identity method return
// UIA_E_ELEMENTNOTAVAILABLE from now on. An element that UIA may know is
// retired instead, which disconnects it first.
func (o *comObject) markDead() { o.dead.Store(true) }

// retire disconnects an element from UIA and then marks it dead, in that
// order (the lead's decision for slice 3, #51): while UiaDisconnectProvider
// runs, the element and its root still answer every call, so a core
// that checks more than the identity calls can still identify it. A
// window's root is never retired: roots are not passed to
// UiaDisconnectProvider (UIA_DESIGN.md section 8.4). Like every call
// out, it runs with no lock of ours held; the caller still owns its
// reference and drops it afterwards.
func retire(o *comObject) hresult {
	hr := disconnect(o)
	o.markDead()
	return hr
}

func (o *comObject) decRef() uintptr {
	for {
		r := o.refs.Load()
		if r <= 0 {
			refUnderflows.Add(1)
			return 0
		}
		if o.refs.CompareAndSwap(r, r-1) {
			if r == 1 {
				o.free()
			}
			return uintptr(r - 1)
		}
	}
}

// free returns the block of an object whose count reached zero. It does
// nothing, and counts it, unless live still holds o for its block: a
// second free of the same object (or of a stale copy after the block was
// reused) must not put the block on the free list twice or remove the
// object that now owns it. It then drops the element's reference on its
// root, with liveMu released: the caller holds none of our locks
// (Release reaches here from a client, release through callOut).
func (o *comObject) free() {
	liveMu.Lock()
	if live[o.base] != o {
		liveMu.Unlock()
		staleFrees.Add(1)
		return
	}
	delete(live, o.base)
	clear(unsafe.Slice((*uintptr)(ptrAt(o.base)), nIfaces))
	freeBlocks = append(freeBlocks, o.base)
	liveMu.Unlock()
	if r := o.root; r != nil {
		r.decRef()
	}
}

// liveCount is the number of objects not yet released to zero.
func liveCount() int {
	liveMu.Lock()
	defer liveMu.Unlock()
	return len(live)
}

// lookup finds the object whose interface i is at this.
func lookup(this uintptr, i ifaceIndex) *comObject {
	liveMu.Lock()
	o := live[this-uintptr(i)*ptrSize]
	liveMu.Unlock()
	if o == nil || !o.ifaces.has(i) {
		return nil
	}
	return o
}

// uiaLoadError is the error of a failed UIA load: it wraps ErrUnsupported
// (and so matches errors.ErrUnsupported too), like Open's errors on
// Linux and macOS, with the cause in the text. No build tag, so its
// shape is tested on every platform.
func uiaLoadError(cause error) error { return fmt.Errorf("%w: %v", ErrUnsupported, cause) }

// callbackPanic receives a panic recovered in a callback (section 8.5).
// The adapter (slice 4) re-raises it on its own goroutine; until one is
// open, it is re-raised on a new goroutine, which stops the program with
// the callback's stack in the message.
var callbackPanic = func(v any, stack []byte) {
	go panic(fmt.Sprintf("a11y: panic in a UI Automation callback: %v\n\n%s", v, stack))
}

// dispatch runs slot of interface i for the object at this, with the
// argument words its thunk received. Every vtable slot ends here.
func dispatch(i ifaceIndex, slot int, this uintptr, words []uintptr) (r uintptr) {
	m := &comIfaces[i].methods[slot]
	counting := slot == 1 || slot == 2 // AddRef, Release: no HRESULT
	fail := func(h hresult) uintptr {
		if counting {
			return 0
		}
		return uintptr(h)
	}
	if len(words) != wordsOf(m, hostABI)-1 {
		return fail(eFail)
	}
	// Deferred first, so it is the last to run: a panic must not unwind
	// into Windows. Out parameters are emptied again before E_FAIL.
	outsChecked := false
	a := callArgs{hostABI, m.ps, words}
	defer func() {
		if v := recover(); v != nil {
			if outsChecked {
				for k, p := range m.ps {
					if p.isOut() {
						zeroOut(a.out(k), p.outSize())
					}
				}
			}
			r = fail(eFail)
			callbackPanic(v, debug.Stack())
		}
	}()
	if f := callTrace.Load(); f != nil {
		(*f)(i, slot)
	}
	o := lookup(this, i)
	if o == nil {
		badThisCalls.Add(1)
		return fail(uiaEElementNotAvailable)
	}
	// Out parameters first: checked for NULL and set to their empty
	// values before any work, so no error return leaves garbage.
	for k, p := range m.ps {
		if p.isOut() && a.out(k) == 0 {
			return uintptr(eInvalidArg)
		}
	}
	for k, p := range m.ps {
		if p.isOut() {
			zeroOut(a.out(k), p.outSize())
		}
	}
	outsChecked = true
	if o.dead.Load() && !m.identity {
		return uintptr(uiaEElementNotAvailable)
	}
	if (zzV == "calls" || zzV == "advise") && m.name != "QueryInterface" && m.name != "AddRef" && m.name != "Release" {
		arg := ""
		if (m.name == "GetPropertyValue" || m.name == "GetPatternProvider" || m.name == "Navigate" || m.name == "GetAttributeValue") && len(words) > 0 {
			arg = fmt.Sprint(int32(words[0]))
		}
		zzLog("call %d.%s role %d %s", i, m.name, o.key.role, arg)
	}
	if zzV == "text" && (i == uiText || i == uiTextRange) && m.name != "QueryInterface" && m.name != "AddRef" && m.name != "Release" {
		span := func() string {
			if q, ok := o.impl.(*uiaRange); ok {
				q.mu.Lock()
				defer q.mu.Unlock()
				return fmt.Sprintf("[%d,%d]", q.start, q.end)
			}
			return ""
		}
		before := span()
		ret := m.fn(o, &a)
		zzLog("text %p %s %s %v -> %s %#x", o, m.name, before, words, span(), ret)
		return ret
	}
	return m.fn(o, &a)
}

func notImpl(*comObject, *callArgs) uintptr { return uintptr(eNotImpl) }

func queryInterface(o *comObject, a *callArgs) uintptr {
	p := a.word(0)
	if p == 0 {
		return uintptr(eInvalidArg)
	}
	iid := *(*guid)(ptrAt(p))
	var i ifaceIndex
	switch {
	case iid == iidIUnknown:
		i = o.primary
	default:
		for i = 0; i < nIfaces; i++ {
			if o.ifaces.has(i) && *comIfaces[i].iid == iid {
				break
			}
		}
		if i == nIfaces {
			return uintptr(eNoInterface)
		}
	}
	if !o.addRef() {
		return uintptr(uiaEElementNotAvailable) // the caller holds no reference
	}
	writeWord(a.out(1), o.ptr(i))
	return uintptr(sOK)
}

func addRef(o *comObject, _ *callArgs) uintptr { return uintptr(o.incRef()) }

func release(o *comObject, _ *callArgs) uintptr { return o.decRef() }

func providerOptions(o *comObject, a *callArgs) uintptr {
	*(*int32)(ptrAt(a.out(0))) = o.opts
	return uintptr(sOK)
}

// runtimeID answers GetRuntimeId from the frozen ID: a new VT_I4
// SAFEARRAY for the caller, or NULL for a root.
func runtimeID(o *comObject, a *callArgs) uintptr {
	if o.rid == nil {
		return uintptr(sOK)
	}
	sa := newInt32Array(o.rid)
	if sa == 0 {
		return uintptr(eOutOfMemory)
	}
	writeWord(a.out(0), sa)
	return uintptr(sOK)
}

// fragmentRoot answers get_FragmentRoot from the frozen root: the root
// itself for a root, the root captured at creation for an element. It
// is an identity method (dead objects answer it too), because Wine's
// UiaDisconnectProvider follows it for a runtime ID that starts with
// UiaAppendRuntimeId (#51 review 5920, finding 1).
func fragmentRoot(o *comObject, a *callArgs) uintptr {
	r := o.root
	if o.ifaces.has(uiFragmentRoot) {
		r = o
	}
	if r == nil || !r.addRef() {
		return uintptr(sOK)
	}
	writeWord(a.out(0), r.ptr(uiFragmentRoot))
	return uintptr(sOK)
}

// hostRawElementProvider answers get_HostRawElementProvider: a root
// returns UiaHostProviderFromHwnd for its window, whose one reference
// moves to our caller unchanged (section 8.3); every other element
// returns NULL, as the provider overview requires.
func hostRawElementProvider(o *comObject, a *callArgs) uintptr {
	if !o.ifaces.has(uiFragmentRoot) {
		return uintptr(sOK)
	}
	p, hr := hostProvider(o.key.hwnd)
	if hr != sOK {
		return uintptr(hr)
	}
	writeWord(a.out(0), p)
	return uintptr(sOK)
}

// oleAlloc is OLE Automation's allocator (section 11): memory that UIA
// frees must come from it. The real one (slice 3) calls oleaut32.dll; the
// tests use a counting fake.
type oleAlloc interface {
	bstr(s string) uintptr            // SysAllocStringLen of the UTF-16 form; 0 when out of memory
	freeBSTR(b uintptr)               // SysFreeString
	int32Array(v []int32) uintptr     // SafeArrayCreateVector(VT_I4) and fill; 0 on failure
	float64Array(v []float64) uintptr // VT_R8
	unknownArray(p []uintptr) uintptr // VT_UNKNOWN; SafeArrayPutElement takes its own reference on each
	destroyArray(sa uintptr)          // SafeArrayDestroy; releases the references of a VT_UNKNOWN array
	clearVariant(v *variant)          // VariantClear: frees a BSTR, releases an interface
}

// uiaOS is everything outside Go that the provider calls: OLE Automation
// and UIAutomationCore. Every pointer passed in is borrowed by the callee
// for the length of the call (section 8.3).
type uiaOS interface {
	oleAlloc
	returnRawElementProvider(hwnd, wp, lp, p uintptr) uintptr
	hostProviderFromHwnd(hwnd uintptr) (p uintptr, hr hresult) // p carries one reference
	disconnectProvider(p uintptr) hresult
	raiseAutomationEvent(p uintptr, id int32) hresult
	raiseStructureChangedEvent(p uintptr, kind int32, rid []int32) hresult
	// raisePropertyChangedEvent borrows p and both VARIANTs, which it
	// receives by value.
	raisePropertyChangedEvent(p uintptr, id int32, old, new *variant) hresult
	// raiseNotificationEvent borrows p and both BSTRs. It returns
	// UIA_E_NOTSUPPORTED where the system lacks it (before Windows 10
	// 1709).
	raiseNotificationEvent(p uintptr, kind, processing int32, text, activity uintptr) hresult
	clientsAreListening() bool
	// windowOrigin is the client area's top-left in physical screen
	// pixels and the window's DPI scale (DPI/96), section 5.3.
	windowOrigin(hwnd uintptr) (x, y, scale float64)
	// notSupportedValue is UiaGetReservedNotSupportedValue: the reserved
	// IUnknown, whose reference moves to our caller.
	notSupportedValue() uintptr
	// mixedValue is UiaGetReservedMixedAttributeValue: what a text
	// attribute with more than one value in a range answers.
	mixedValue() uintptr
}

// outside is the system the provider calls. Slice 3 sets the real one on
// Windows; the tests set a fake. Nil until then: nothing in a shipped
// build reaches this code before the adapter is switched on (slice 4).
var outside uiaOS

// callOutHook, if set, runs before every call out. The tests use it to
// re-enter the provider on the calling goroutine, so that a lock held
// across a call out deadlocks or fails at once (section 12.1 item 10).
var callOutHook func(name string)

// callOut is the one way the provider calls out of Go. No lock of ours
// may be held when it runs.
func callOut[T any](name string, f func(uiaOS) T) T {
	if h := callOutHook; h != nil {
		h(name)
	}
	return f(outside)
}

func newBSTR(s string) uintptr {
	return callOut("SysAllocStringLen", func(s2 uiaOS) uintptr { return s2.bstr(s) })
}

func newInt32Array(v []int32) uintptr {
	return callOut("SafeArrayCreateVector(VT_I4)", func(s uiaOS) uintptr { return s.int32Array(v) })
}

func newFloat64Array(v []float64) uintptr {
	return callOut("SafeArrayCreateVector(VT_R8)", func(s uiaOS) uintptr { return s.float64Array(v) })
}

// newUnknownArray builds a VT_UNKNOWN array of the objects' IUnknown
// pointers. The array takes its own reference on each; the caller's
// references stay the caller's to drop, after this returns.
func newUnknownArray(objs []*comObject) uintptr {
	ps := make([]uintptr, len(objs))
	for k, o := range objs {
		ps[k] = o.unknown()
	}
	return callOut("SafeArrayCreateVector(VT_UNKNOWN)", func(s uiaOS) uintptr { return s.unknownArray(ps) })
}

// clearVariant frees what a VARIANT we own holds. It may release the
// last reference to one of our objects.
func clearVariant(v *variant) {
	callOut("VariantClear", func(s uiaOS) struct{} { s.clearVariant(v); return struct{}{} })
}

// setUnknown moves one new reference to o into v: the caller of the COM
// method that receives v releases it. It reports false, and leaves v
// empty, when o is already at zero (a caller's bug, see addRef).
func (v *variant) setUnknown(o *comObject) bool {
	if !o.addRef() {
		v.setEmpty()
		return false
	}
	v.setPtr(vtUnknown, o.unknown())
	return true
}

// provideRoot answers WM_GETOBJECT with UiaReturnRawElementProvider. The
// provider is borrowed: no AddRef for UIA's sake (section 8.3). The
// caller holds its own temporary reference on root, takes it under its
// lock and drops it after this returns, with no lock held: UIA calls the
// root back on this thread before returning. A nil root is the
// WM_DESTROY call that drops UIA's map for the window.
func provideRoot(hwnd, wp, lp uintptr, root *comObject) uintptr {
	var p uintptr
	if root != nil {
		p = root.ptr(uiSimple)
	}
	return callOut("UiaReturnRawElementProvider", func(s uiaOS) uintptr { return s.returnRawElementProvider(hwnd, wp, lp, p) })
}

// disconnect tells UIA that o is gone (UiaDisconnectProvider). o is
// borrowed; the caller still owns its reference and drops it afterwards.
// UIA identifies o through its identity methods, which o answers even
// when dead.
func disconnect(o *comObject) hresult {
	p := o.ptr(uiSimple)
	return callOut("UiaDisconnectProvider", func(s uiaOS) hresult { return s.disconnectProvider(p) })
}

// hostProvider gets the host provider of a window
// (UiaHostProviderFromHwnd) with one reference for the caller.
func hostProvider(hwnd uintptr) (uintptr, hresult) {
	type res struct {
		p  uintptr
		hr hresult
	}
	r := callOut("UiaHostProviderFromHwnd", func(s uiaOS) res {
		p, hr := s.hostProviderFromHwnd(hwnd)
		return res{p, hr}
	})
	return r.p, r.hr
}

// raiseStructureChanged raises a structure-changed event on o
// (UiaRaiseStructureChangedEvent), which borrows o and the runtime ID.
// For ChildRemoved, o is the parent and rid the removed child's ID.
func raiseStructureChanged(o *comObject, kind int32, rid []int32) hresult {
	p := o.ptr(uiSimple)
	return callOut("UiaRaiseStructureChangedEvent", func(s uiaOS) hresult { return s.raiseStructureChangedEvent(p, kind, rid) })
}

// raiseProperty raises a property-changed event on o with val as the
// new value and an empty old value, as Chromium does. A string is copied
// into a BSTR for the call and freed after it.
func raiseProperty(o *comObject, id int32, val propValue) hresult {
	var nv variant
	if !setVariant(&nv, val) {
		return eOutOfMemory
	}
	var ov variant
	p := o.ptr(uiSimple)
	hr := callOut("UiaRaiseAutomationPropertyChangedEvent", func(s uiaOS) hresult {
		return s.raisePropertyChangedEvent(p, id, &ov, &nv)
	})
	if nv.vt == vtBSTR {
		freeBSTR(nv.ptr())
	}
	return hr
}

// raiseNotification raises an alert's notification (kind Other,
// processing All) on o, or returns UIA_E_NOTSUPPORTED where the system
// has none.
func raiseNotification(o *comObject, text string) hresult {
	return raiseNotificationAs(o, text, notificationKindOther, notificationProcessingAll, alertActivity)
}

// raiseNotificationAs raises a notification of the given kind and
// processing on o (UiaRaiseNotificationEvent), or returns
// UIA_E_NOTSUPPORTED where the system has none (before Windows 10 1709).
func raiseNotificationAs(o *comObject, text string, kind, processing int32, activity string) hresult {
	t, a := newBSTR(text), newBSTR(activity)
	defer freeBSTR(t)
	defer freeBSTR(a)
	if t == 0 || a == 0 {
		return eOutOfMemory
	}
	p := o.ptr(uiSimple)
	return callOut("UiaRaiseNotificationEvent", func(s uiaOS) hresult {
		return s.raiseNotificationEvent(p, kind, processing, t, a)
	})
}

func freeBSTR(b uintptr) {
	if b != 0 {
		callOut("SysFreeString", func(s uiaOS) struct{} { s.freeBSTR(b); return struct{}{} })
	}
}

// screenOf is the coordinate map of window hwnd, asked of the system on
// every call so a moved or rescaled window needs no bookkeeping.
func screenOf(hwnd uintptr) screenMap {
	return callOut("ClientToScreen", func(s uiaOS) screenMap {
		x, y, sc := s.windowOrigin(hwnd)
		return screenMap{x, y, sc}
	})
}

// setVariant stores val in v for a caller that will own it: a string
// becomes a new BSTR. It reports false when out of memory.
func setVariant(v *variant, val propValue) bool {
	switch val.vt {
	case vtI4:
		v.setI4(val.i)
	case vtBool:
		v.setBool(val.b)
	case vtR8:
		v.setR8(val.f)
	case vtBSTR:
		b := newBSTR(val.s)
		if b == 0 {
			return false
		}
		v.setPtr(vtBSTR, b)
	default:
		v.setEmpty()
	}
	return true
}

// raiseEvent raises an automation event on o (UiaRaiseAutomationEvent),
// which borrows it.
func raiseEvent(o *comObject, id int32) hresult {
	p := o.ptr(uiSimple)
	return callOut("UiaRaiseAutomationEvent", func(s uiaOS) hresult { return s.raiseAutomationEvent(p, id) })
}
