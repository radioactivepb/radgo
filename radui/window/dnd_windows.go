//go:build windows

package window

import (
	"errors"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// OLE drag and drop, in pure Go: the IDropTarget and IDropSource objects
// are built here, their vtables from syscall.NewCallback.
//
// Threads: OleInitialize runs on the App's UI thread (setupWin32), which
// is a single-threaded apartment. Every OLE call, and every callback OLE
// makes into these objects, happens on that thread: cross-process drags
// reach the target through OLE's messages, which the UI thread
// dispatches in pump. If the thread already has a multithreaded
// apartment (OleInitialize returns RPC_E_CHANGED_MODE), drag and drop is
// off for that App: nothing is dropped and StartDrag reports false.
//
// Drop target: each window (popups too) registers an IDropTarget. A drag
// is offered as text/uri-list (CF_HDROP, files) and
// text/plain;charset=utf-8 (CF_UNICODETEXT, or CF_TEXT from sources
// that offer only ANSI text); a drag with neither never
// reaches the app and shows the no-drop cursor. OLE wants the effect
// from DragEnter and DragOver at once, while the app says what it takes
// in AcceptDrop after it has seen the event, so the target pushes the
// DropEnter or DropMove and, when the app is waiting in Poll, lets it run
// until it polls again (uiThread.yield) before answering: the answer is
// the app's answer for this position, not the previous one. When the app
// is not waiting (a file dialog's loop is running), the answer is the
// last one. The effect is a copy where the source allows one, and never
// a move of files (dropEffect);
// the data is read in Drop, before Drop returns, as OLE requires.
//
// Drag source: StartDrag builds a shell data object (SHCreateDataObject,
// which takes any format through SetData) with CF_UNICODETEXT and
// CF_HDROP from the app's text and text/uri-list. DoDragDrop runs a modal
// loop until the drop, so it does not run inside StartDrag: it starts
// when the app next waits in Poll (pump), and while it runs a timer on the
// source window lets the app draw, as during a live resize (modalTick).
// The DragEndEvent follows when DoDragDrop returns.
//
// Lifetimes: the COM objects live in CoTaskMemAlloc memory holding only
// the vtable pointer, so no Go pointer is handed to OLE; their state and
// reference counts are in comObjects, keyed by the object's address, so
// the Go state stays reachable for as long as OLE holds a reference. The
// object is freed when its count reaches zero.

// Local declarations: radlib's sys/win32 has none of these.
var (
	ole32DnD                = win32.NewDLL("ole32.dll")
	procOleInitialize       = ole32DnD.Proc("OleInitialize")
	procOleUninitialize     = ole32DnD.Proc("OleUninitialize")
	procRegisterDragDrop    = ole32DnD.Proc("RegisterDragDrop")
	procRevokeDragDrop      = ole32DnD.Proc("RevokeDragDrop")
	procDoDragDrop          = ole32DnD.Proc("DoDragDrop")
	procReleaseStgMedium    = ole32DnD.Proc("ReleaseStgMedium")
	procCoTaskMemAlloc      = ole32DnD.Proc("CoTaskMemAlloc")
	procCoTaskMemFree       = ole32DnD.Proc("CoTaskMemFree")
	procSHCreateDataObject  = win32.NewDLL("shell32.dll").Proc("SHCreateDataObject")
	procMultiByteToWideChar = win32.NewDLL("kernel32.dll").Proc("MultiByteToWideChar")
	// procRegisterClipboardFormatW is in winclip_windows.go.
)

// The registered clipboard formats of a link drag (shlobj.h
// CFSTR_INETURLW and CFSTR_INETURLA), set by oleInit; 0 when they could
// not be registered.
var (
	cfURLOnce      sync.Once
	cfURLW, cfURLA uint16
)

// registerFormat returns the clipboard format registered under name, or
// 0.
func registerFormat(name string) uint16 {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil || procRegisterClipboardFormatW.Find() != nil {
		return 0
	}
	r, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(p)))
	return uint16(r) // formats are 0xC000 to 0xFFFF
}

// dragTimer drives the app while DoDragDrop's modal loop runs.
const dragTimer = 2

// --- COM objects ---

// comObject is the Go side of an IDropTarget or IDropSource.
type comObject struct {
	refs   int32
	target *dropTarget
	source *dropSource
}

var (
	comMu      sync.Mutex
	comObjects = map[uintptr]*comObject{} // object address -> state

	comOnce        sync.Once
	dropTargetVtbl [dropTargetMethods]uintptr
	dropSourceVtbl [dropSourceMethods]uintptr
)

// initDnDCallbacks makes the vtables once per process: callbacks made
// by syscall.NewCallback are never freed and are limited in number.
func initDnDCallbacks() {
	comOnce.Do(func() {
		enter, over, drop := dropTargetPointCallbacks() // dnd_cb_*_windows.go
		dropTargetVtbl = [dropTargetMethods]uintptr{
			syscall.NewCallback(func(this, riid, ppv uintptr) uintptr { return comQueryInterface(this, riid, ppv, iidIDropTarget) }),
			syscall.NewCallback(comAddRef),
			syscall.NewCallback(comRelease),
			enter,
			over,
			syscall.NewCallback(targetLeave),
			drop,
		}
		dropSourceVtbl = [dropSourceMethods]uintptr{
			syscall.NewCallback(func(this, riid, ppv uintptr) uintptr { return comQueryInterface(this, riid, ppv, iidIDropSource) }),
			syscall.NewCallback(comAddRef),
			syscall.NewCallback(comRelease),
			syscall.NewCallback(sourceQueryContinue),
			syscall.NewCallback(sourceGiveFeedback),
		}
	})
}

// newCOMObject makes an object whose vtable is vtbl, with one reference
// (the caller's).
func newCOMObject(vtbl *uintptr, o *comObject) (uintptr, error) {
	p, _, _ := procCoTaskMemAlloc.Call(unsafe.Sizeof(uintptr(0)))
	if p == 0 {
		return 0, errors.New("window: CoTaskMemAlloc failed")
	}
	*win32.FromLParam[uintptr](p) = uintptr(unsafe.Pointer(vtbl))
	o.refs = 1
	comMu.Lock()
	comObjects[p] = o
	comMu.Unlock()
	return p, nil
}

func comLookup(this uintptr) *comObject {
	comMu.Lock()
	defer comMu.Unlock()
	return comObjects[this]
}

func comAddRef(this uintptr) uintptr {
	comMu.Lock()
	defer comMu.Unlock()
	o := comObjects[this]
	if o == nil {
		return 0
	}
	o.refs++
	return uintptr(o.refs)
}

func comRelease(this uintptr) uintptr {
	comMu.Lock()
	o := comObjects[this]
	if o == nil {
		comMu.Unlock()
		return 0
	}
	o.refs--
	n := o.refs
	if n == 0 {
		delete(comObjects, this)
	}
	comMu.Unlock()
	if n == 0 {
		procCoTaskMemFree.Call(this)
	}
	return uintptr(max(n, 0))
}

func comQueryInterface(this, riid, ppv uintptr, iid comGUID) uintptr {
	if ppv == 0 {
		return hrPointer
	}
	out := win32.FromLParam[uintptr](ppv)
	*out = 0
	if riid == 0 {
		return hrNoInterface
	}
	if g := *win32.FromLParam[comGUID](riid); g != iidIUnknown && g != iid {
		return hrNoInterface
	}
	if comAddRef(this) == 0 { // not one of our live objects
		return hrNoInterface
	}
	*out = this
	return hrOK
}

// comCall calls method slot of the COM object obj. Pointer arguments
// must be converted in the call itself (uintptr(unsafe.Pointer(&x))), so
// that //go:uintptrescapes moves x to the heap: OLE may pump messages
// inside the call, and Go code running on this stack then could move it.
//
//go:uintptrescapes
func comCall(obj uintptr, slot int, args ...uintptr) uint32 {
	vtbl := *win32.FromLParam[uintptr](obj)
	fn := *win32.FromLParam[uintptr](vtbl + uintptr(slot)*unsafe.Sizeof(uintptr(0)))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return uint32(r)
}

// --- OLE on the UI thread ---

// oleInit initialises OLE on the UI thread and reports whether drag and
// drop can be used.
func oleInit() bool {
	initDnDCallbacks()
	// Once per process: two Apps' UI threads run oleInit at the same
	// time (a data race found by TestWindowsTwoAppsCreate under -race).
	cfURLOnce.Do(func() {
		cfURLW = registerFormat("UniformResourceLocatorW")
		cfURLA = registerFormat("UniformResourceLocator")
	})
	hr, _, _ := procOleInitialize.Call(0)
	// S_OK and S_FALSE (already initialised) both need OleUninitialize;
	// RPC_E_CHANGED_MODE (a multithreaded apartment) and failures don't.
	return int32(hr) >= 0
}

func oleUninit() { procOleUninitialize.Call() }

// oleEnter and oleExit bracket code during which OLE must stay
// initialised although the app may close (DoDragDrop, and yields inside
// OLE's calls into the drop target). oleExit never uninitialises: when
// it runs inside one of OLE's calls into the drop target, OLE is still
// on the stack. close leaves OLE to oleDone then, which pump calls when
// it returns on quit, after OLE's call has returned.
func (b *winBackend) oleEnter() { b.oleDepth++ }

func (b *winBackend) oleExit() { b.oleDepth-- }

// oleDone uninitialises OLE, then COM, once the backend is closed and no OLE code
// is on the UI thread's stack. Call it only where the UI thread is at
// its top level: close (outside any OLE bracket) and pump's return on
// quit.
//
// COM (comInit) is uninitialised after OLE, as OleUninitialize must come
// before the thread's last CoUninitialize (review 2, D2).
func (b *winBackend) oleDone() {
	if !b.closed || b.oleDepth > 0 {
		return
	}
	if b.ole {
		b.ole = false
		oleUninit()
	}
	if b.com {
		b.com = false
		comUninit()
	}
}

// --- drop target ---

// dropTarget is a window's IDropTarget state. UI thread only.
type dropTarget struct {
	ww       *winWindow
	obj      uintptr
	active   bool     // a drag the app was told about is over the window
	mimes    []string // what it offers
	accepted string   // what the app takes, "" for nothing
	x, y     float64
}

// registerDrop makes the window a drop target.
func (ww *winWindow) registerDrop() {
	if !ww.b.ole || ww.drop != nil {
		return
	}
	t := &dropTarget{ww: ww}
	obj, err := newCOMObject(&dropTargetVtbl[0], &comObject{target: t})
	if err != nil {
		return
	}
	if hr, _, _ := procRegisterDragDrop.Call(uintptr(ww.hwnd), obj); int32(hr) < 0 {
		comRelease(obj)
		return
	}
	t.obj = obj
	ww.drop = t
}

// revokeDrop stops the window being a drop target; the window must still
// exist (WM_DESTROY or before DestroyWindow).
func (ww *winWindow) revokeDrop() {
	t := ww.drop
	if t == nil {
		return
	}
	ww.drop = nil
	t.active = false
	procRevokeDragDrop.Call(uintptr(ww.hwnd))
	comRelease(t.obj) // OLE keeps the object alive while it still holds it
}

func targetOf(this uintptr) *dropTarget {
	if o := comLookup(this); o != nil && o.target != nil && !o.target.ww.destroyed && o.target.ww.drop == o.target {
		return o.target
	}
	return nil
}

// at converts a screen position in device pixels to the window's
// logical coordinates.
func (t *dropTarget) at(x, y int32) (float64, float64) {
	p := win32.ScreenToClient(t.ww.hwnd, win32.Point{X: x, Y: y})
	return t.ww.pos(p.X, p.Y)
}

// effect answers OLE from the app's answer.
func (t *dropTarget) effect(allowed uint32) uint32 {
	if !t.active {
		return dropEffectNone
	}
	return dropEffect(t.accepted, allowed)
}

// letAppAnswer lets a waiting app take the events just pushed, so that
// its AcceptDrop is in before OLE gets its answer.
func (b *winBackend) letAppAnswer() {
	if b.ui.waiting {
		if _, ok := b.ready(); ok {
			b.oleEnter()
			b.ui.yield()
			b.oleExit()
		}
	}
}

func targetEnter(this, data uintptr, _ uint32, x, y int32, pEffect uintptr) uintptr {
	if pEffect == 0 {
		return hrPointer
	}
	eff := win32.FromLParam[uint32](pEffect)
	t := targetOf(this)
	if t == nil || data == 0 {
		*eff = dropEffectNone
		return hrOK
	}
	ww := t.ww
	t.mimes = dropMimes(dataHas(data, win32.CF_HDROP) || dataHas(data, cfURLW) || dataHas(data, cfURLA),
		dataHas(data, win32.CF_UNICODETEXT) || dataHas(data, win32.CF_TEXT))
	t.accepted = ""
	t.active = len(t.mimes) > 0
	if !t.active {
		*eff = dropEffectNone
		return hrOK
	}
	t.x, t.y = t.at(x, y)
	ww.b.app.push(DropEvent{Window: ww.w, Kind: DropEnter, X: t.x, Y: t.y, Mimes: append([]string(nil), t.mimes...)})
	// Hold the object across the yield: the app may close the window
	// there, and revokeDrop drops both references we know of.
	comAddRef(this)
	ww.b.letAppAnswer()
	gone := targetOf(this) != t // the app closed the window
	comRelease(this)
	if gone {
		*eff = dropEffectNone
		return hrOK
	}
	*eff = t.effect(*eff)
	return hrOK
}

func targetOver(this uintptr, _ uint32, x, y int32, pEffect uintptr) uintptr {
	if pEffect == 0 {
		return hrPointer
	}
	eff := win32.FromLParam[uint32](pEffect)
	t := targetOf(this)
	if t == nil || !t.active {
		*eff = dropEffectNone
		return hrOK
	}
	if nx, ny := t.at(x, y); nx != t.x || ny != t.y {
		t.x, t.y = nx, ny
		t.ww.b.app.push(DropEvent{Window: t.ww.w, Kind: DropMove, X: nx, Y: ny})
		comAddRef(this) // as in targetEnter
		t.ww.b.letAppAnswer()
		gone := targetOf(this) != t
		comRelease(this)
		if gone {
			*eff = dropEffectNone
			return hrOK
		}
	}
	*eff = t.effect(*eff)
	return hrOK
}

func targetLeave(this uintptr) uintptr {
	if t := targetOf(this); t != nil && t.active {
		t.active = false
		t.ww.b.app.push(DropEvent{Window: t.ww.w, Kind: DropLeave, X: t.x, Y: t.y})
	}
	return hrOK
}

func targetDrop(this, data uintptr, _ uint32, x, y int32, pEffect uintptr) uintptr {
	if pEffect == 0 {
		return hrPointer
	}
	eff := win32.FromLParam[uint32](pEffect)
	t := targetOf(this)
	if t == nil || !t.active {
		*eff = dropEffectNone
		return hrOK
	}
	t.x, t.y = t.at(x, y)
	allowed := *eff
	*eff = t.effect(allowed)
	t.active = false
	ww := t.ww
	if *eff != dropEffectNone && data != 0 {
		if b, ok := readDrop(data, t.accepted); ok {
			ww.b.app.push(DropEvent{Window: ww.w, Kind: DropDrop, X: t.x, Y: t.y, Mime: t.accepted, Data: b})
			return hrOK
		}
	}
	*eff = dropEffectNone
	ww.b.app.push(DropEvent{Window: ww.w, Kind: DropLeave, X: t.x, Y: t.y})
	return hrOK
}

// acceptDrop records which offered type the app takes. UI thread.
func (ww *winWindow) acceptDrop(mime string) {
	t := ww.drop
	if t == nil || !t.active {
		return
	}
	ok := false
	for _, m := range t.mimes {
		ok = ok || m == mime
	}
	if !ok {
		mime = ""
	}
	t.accepted = mime
}

// dataHas reports whether a data object has a clipboard format in global
// memory.
func dataHas(data uintptr, cf uint16) bool {
	if cf == 0 {
		return false
	}
	fe := hglobalFormat(cf)
	return comCall(data, dataObjQueryGetData, uintptr(unsafe.Pointer(&fe))) == hrOK
}

// readDrop reads the accepted type from a dropped data object. Text is
// CF_UNICODETEXT, or CF_TEXT (ANSI code page) from sources that offer
// only that. A text/uri-list is the files of CF_HDROP or, from a link
// drag, the one URL of UniformResourceLocatorW (or its ANSI form).
func readDrop(data uintptr, mime string) ([]byte, bool) {
	if mime == mimeURIList {
		if b, ok := readDropURL(data); ok {
			return b, true
		}
		return readHGlobal(data, win32.CF_HDROP, func(mem []byte) ([]byte, bool) {
			names, err := parseDropFiles(mem, ansiString)
			if err != nil || len(names) == 0 {
				return nil, false
			}
			list, ok := dropFilesURIList(names)
			if !ok {
				return nil, false
			}
			return []byte(list), true
		})
	}
	if b, ok := readHGlobal(data, win32.CF_UNICODETEXT, func(mem []byte) ([]byte, bool) {
		return dropText(utf16Text(mem))
	}); ok {
		return b, true
	}
	return readHGlobal(data, win32.CF_TEXT, func(mem []byte) ([]byte, bool) {
		return dropText(ansiString(cString(mem)))
	})
}

// readDropURL reads a link drag's URL as a one-line text/uri-list, when
// the data object has no files (Explorer offers both for a .url file).
func readDropURL(data uintptr) ([]byte, bool) {
	if dataHas(data, win32.CF_HDROP) {
		return nil, false
	}
	asURIList := func(text string) ([]byte, bool) {
		u, ok := dropURL(text)
		if !ok {
			return nil, false
		}
		return []byte(dropURIList([]string{u})), true
	}
	if dataHas(data, cfURLW) {
		return readHGlobal(data, cfURLW, func(mem []byte) ([]byte, bool) { return asURIList(utf16Text(mem)) })
	}
	if dataHas(data, cfURLA) {
		return readHGlobal(data, cfURLA, func(mem []byte) ([]byte, bool) { return asURIList(ansiString(cString(mem))) })
	}
	return nil, false
}

// readHGlobal gets format cf from a data object in global memory and
// hands the locked memory to parse.
func readHGlobal(data uintptr, cf uint16, parse func([]byte) ([]byte, bool)) ([]byte, bool) {
	fe := hglobalFormat(cf)
	m := new(stgMedium)
	if hr := comCall(data, dataObjGetData, uintptr(unsafe.Pointer(&fe)), uintptr(unsafe.Pointer(m))); int32(hr) < 0 {
		return nil, false
	}
	defer procReleaseStgMedium.Call(uintptr(unsafe.Pointer(m)))
	if m.tymed != tymedHGlobal || m.handle == 0 {
		return nil, false
	}
	h := win32.Handle(m.handle)
	n, ok := dropMemLen(win32.GlobalSize(h))
	if !ok {
		return nil, false // a panic in unsafe.Slice would end the process
	}
	p, err := win32.GlobalLock(h)
	if err != nil {
		return nil, false
	}
	defer win32.GlobalUnlock(h)
	return parse(unsafe.Slice((*byte)(p), n))
}

// ansiString decodes text in the ANSI code page (CP_ACP).
func ansiString(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	n, _, _ := procMultiByteToWideChar.Call(0, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0, 0)
	if n == 0 {
		return string(b)
	}
	u := make([]uint16, n)
	n, _, _ = procMultiByteToWideChar.Call(0, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)),
		uintptr(unsafe.Pointer(&u[0])), n)
	return string(utf16.Decode(u[:n]))
}

// --- drag source ---

// winDrag is a drag the app started, waiting for pump to run it.
type winDrag struct {
	ww      *winWindow
	data    uintptr // IDataObject, one reference
	allowed uint32
	buttons uint32
}

// dropSource is IDropSource's state.
type dropSource struct {
	b       *winBackend
	ww      *winWindow
	buttons uint32
}

// startDrag prepares a drag of data from a press in this window; pump
// runs it. UI thread.
func (ww *winWindow) startDrag(data map[string][]byte) bool {
	b := ww.b
	if !b.ole || ww.destroyed || b.drag != nil || b.dragging || len(data) == 0 {
		return false
	}
	buttons := dragButtons(ww.held)
	if buttons == 0 {
		return false // DoDragDrop would drop at once
	}
	offer := dragSourceData(data)
	if offer.allowed == 0 {
		return false
	}
	var obj uintptr
	if procSHCreateDataObject.Find() != nil {
		return false
	}
	if hr, _, _ := procSHCreateDataObject.Call(0, 0, 0, 0,
		uintptr(unsafe.Pointer(&iidIDataObject)), uintptr(unsafe.Pointer(&obj))); int32(hr) < 0 || obj == 0 {
		return false
	}
	ok := true
	if offer.hasText {
		ok = setHGlobal(obj, win32.CF_UNICODETEXT, utf16Bytes(offer.text))
	}
	if ok && len(offer.paths) > 0 {
		ok = setHGlobal(obj, win32.CF_HDROP, buildDropFiles(offer.paths))
	}
	if ok && offer.url != "" && cfURLW != 0 {
		ok = setHGlobal(obj, cfURLW, utf16Bytes(offer.url))
	}
	if !ok {
		comCall(obj, dataObjRelease)
		return false
	}
	b.drag = &winDrag{ww: ww, data: obj, allowed: offer.allowed, buttons: buttons}
	return true
}

// setHGlobal hands a copy of mem to the data object as format cf.
func setHGlobal(obj uintptr, cf uint16, mem []byte) bool {
	h, err := win32.GlobalAlloc(win32.GMEM_MOVEABLE, uintptr(len(mem)))
	if err != nil {
		return false
	}
	p, err := win32.GlobalLock(h)
	if err != nil {
		win32.GlobalFree(h)
		return false
	}
	copy(unsafe.Slice((*byte)(p), len(mem)), mem)
	win32.GlobalUnlock(h)
	fe := hglobalFormat(cf)
	m := stgMedium{tymed: tymedHGlobal, handle: uintptr(h)}
	// fRelease TRUE: on success the data object owns the memory.
	if hr := comCall(obj, dataObjSetData, uintptr(unsafe.Pointer(&fe)), uintptr(unsafe.Pointer(&m)), 1); int32(hr) < 0 {
		win32.GlobalFree(h)
		return false
	}
	return true
}

// runDrag runs a drag the app started, from pump, with the app's wait
// outstanding: DoDragDrop's modal loop dispatches the thread's messages,
// and dragTimer lets the app draw meanwhile.
func (b *winBackend) runDrag() {
	d := b.drag
	b.drag = nil
	if d.ww.destroyed {
		comCall(d.data, dataObjRelease)
		return
	}
	src, err := newCOMObject(&dropSourceVtbl[0], &comObject{source: &dropSource{b: b, ww: d.ww, buttons: d.buttons}})
	if err != nil {
		comCall(d.data, dataObjRelease)
		b.app.push(DragEndEvent{Window: d.ww.w, Action: DragNone})
		return
	}
	b.oleEnter()
	b.dragging = true
	b.modal++
	_ = win32.SetTimer(d.ww.hwnd, dragTimer, uint32(max(d.ww.interval.Milliseconds(), 1)))
	var effect uint32
	hr, _, _ := procDoDragDrop.Call(d.data, src, uintptr(d.allowed), uintptr(unsafe.Pointer(&effect)))
	if !d.ww.destroyed {
		_ = win32.KillTimer(d.ww.hwnd, dragTimer)
	}
	b.modal--
	b.dragging = false
	comRelease(src)
	comCall(d.data, dataObjRelease)
	b.oleExit()
	if !b.closed && !d.ww.destroyed {
		// Some targets report effects that were not offered.
		b.app.push(DragEndEvent{Window: d.ww.w, Action: dragAction(uint32(hr), effect&d.allowed)})
	}
}

// cancelDrag drops a drag that never ran.
func (b *winBackend) cancelDrag() {
	if d := b.drag; d != nil {
		b.drag = nil
		comCall(d.data, dataObjRelease)
	}
}

func sourceQueryContinue(this, escape, keyState uintptr) uintptr {
	o := comLookup(this)
	if o == nil || o.source == nil || o.source.b.closed || o.source.ww.destroyed {
		return hrDragDropSCancel
	}
	return uintptr(queryContinue(uint32(escape) != 0, uint32(keyState), o.source.buttons))
}

func sourceGiveFeedback(this, effect uintptr) uintptr { return hrDragDropSDefaultCursors }
