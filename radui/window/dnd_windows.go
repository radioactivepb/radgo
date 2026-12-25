//go:build windows

package window

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/internal/dragpic"
)

// OLE drag and drop, in pure Go: the IDropTarget and IDropSource objects
// are built here, their vtables from syscall.NewCallback.
//
// Threads: OleInitialize runs on the App's UI thread (setupWin32), which
// is a single-threaded apartment. Every OLE call, and every callback OLE
// makes into these objects, happens on that thread: cross-process drags
// reach the target through OLE's messages, which the UI thread
// dispatches in pump. Only a source's download is waited for elsewhere
// (dnd_async_windows.go). If the thread already has a multithreaded
// apartment (OleInitialize returns RPC_E_CHANGED_MODE), drag and drop is
// off for that App: nothing is dropped and StartDrag reports false.
//
// Drop target: each window (popups too) registers an IDropTarget. A drag
// is offered as the MIME types of the formats the source lists
// (IDataObject::EnumFormatEtc, at most maxDropFormats), mapped through
// the table in winformats.go: text/uri-list (CF_HDROP files, or a link),
// text/plain;charset=utf-8, text/html, image/png, text/rtf and
// registered formats named by a MIME type, one picture that is a
// virtual file (winpicture.go), and virtual files as text/uri-list
// (winfiles.go; dnd_files_windows.go writes them to disk). A drag with
// none of them never reaches the app and shows the no-drop cursor. Only
// the accepted type is read, in Drop, from global memory or a stream, at
// most maxDropMem bytes (virtual files have their own bounds). An
// IDropTargetHelper shows the source's drag image (Explorer's) over the
// window, as over Explorer's own. OLE wants the effect
// from DragEnter and DragOver at once, while the app says what it takes
// in AcceptDrop after it has seen the event, so the target pushes the
// DropEnter or DropMove and, when the app is waiting in Poll, lets it run
// until it polls again (uiThread.yield) before answering: the answer is
// the app's answer for this position, not the previous one. When the app
// is not waiting (a file dialog's loop is running), the answer is the
// last one. Drop asks the same way when its point is not the last
// DragOver's. The effect is a copy where the source allows one, and never
// a move of files (dropEffect);
// the data is read in Drop, before Drop returns, as OLE requires, but for
// files that the source has yet to download, which a thread of their own
// waits for (dnd_async_windows.go).
//
// Drag source: StartDrag builds a shell data object (SHCreateDataObject,
// which takes any format through SetData) with CF_UNICODETEXT and
// CF_HDROP from the app's text and text/uri-list, and every other type
// in the formats the clipboard writes it as (writeFormats). An image
// with no text/uri-list is written to a file too, and offered as
// CF_HDROP, since Explorer and web pages take no bare bitmap; the app's
// own windows are offered the image alone. DoDragDrop runs a modal
// loop until the drop, so it does not run inside StartDrag: it starts
// when the app next waits in Poll (pump), and while it runs a timer on the
// source window lets the app draw, as during a live resize (modalTick).
// The loop serves no timer before its first mouse message, so it is given one
// (dragNudge). The DragEndEvent follows when DoDragDrop returns.
//
// One pass of pump can take a drag's last move and its release together,
// when the app was busy. The button is then up when the app answers the
// move with StartDrag, and DoDragDrop, which asks where the pointer is
// now, would come too late. Such a drag is dropped where the button went
// up (dropLate): on the window of this App there, through the same
// IDropTarget code, or on nothing. Another program's window there does
// not get it.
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
	procCoCreateInstance    = ole32DnD.Proc("CoCreateInstance")
	procSHCreateDataObject  = win32.NewDLL("shell32.dll").Proc("SHCreateDataObject")
	procMultiByteToWideChar = win32.NewDLL("kernel32.dll").Proc("MultiByteToWideChar")
	// procRegisterClipboardFormatW is in winclip_windows.go.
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
	// Again: close could not remove what a drop then had open.
	b.drops.remove()
	if b.ole {
		b.ole = false
		b.releaseDropHelper()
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
	active   bool        // a drag the app was told about is over the window
	mimes    []string    // what it offers
	accepted string      // what the app takes, "" for nothing
	picture  virtualFile // a picture offered as a virtual file; its name is "" for none
	files    []dropNode  // virtual files offered as text/uri-list; nil for none
	x, y     float64
	mods     Mods      // held at x, y, from grfKeyState
	late     *lateDrop // a drop whose files the source is fetching; nil for none
	helperIn bool      // the drop helper was told of a drag over the window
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
	t.helperLeave()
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

func targetEnter(this, data uintptr, keys uint32, x, y int32, pEffect uintptr) uintptr {
	if pEffect == 0 {
		return hrPointer
	}
	eff := win32.FromLParam[uint32](pEffect)
	t := targetOf(this)
	if t == nil || data == 0 {
		*eff = dropEffectNone
		return hrOK
	}
	if t.busy() { // dnd_async_windows.go
		t.active = false
		*eff = dropEffectNone
		t.helperEnter(data, x, y, *eff)
		return hrOK
	}
	ww := t.ww
	offered := offeredFormats(data)
	if d := ww.b.running; d != nil && d.dir != "" {
		// The file is for other apps; this one gets its image.
		offered = slices.DeleteFunc(offered, func(f winFmt) bool { return f.id == cfHDrop })
	}
	mimes := dropTypes(offered)
	t.picture = virtualPicture(data)
	t.files = virtualFiles(data, offered)
	if t.files != nil {
		// A CF_HDROP that gives nothing may have listed it already.
		mimes = slices.DeleteFunc(mimes, func(m string) bool { return m == mimeURIList })
	}
	t.mimes = addPictureTypes(mimes, t.picture.mime())
	if t.files != nil {
		t.mimes = addFileList(t.mimes, t.picture.mime())
	}
	t.accepted = ""
	t.active = len(t.mimes) > 0
	if !t.active {
		*eff = dropEffectNone
		t.helperEnter(data, x, y, *eff)
		return hrOK
	}
	t.x, t.y = t.at(x, y)
	t.mods = keyStateMods(keys)
	ww.b.app.push(DropEvent{Window: ww.w, Kind: DropEnter, X: t.x, Y: t.y, Mimes: append([]string(nil), t.mimes...), Mods: t.mods, ModsKnown: true})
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
	t.helperEnter(data, x, y, *eff)
	return hrOK
}

func targetOver(this uintptr, keys uint32, x, y int32, pEffect uintptr) uintptr {
	if pEffect == 0 {
		return hrPointer
	}
	eff := win32.FromLParam[uint32](pEffect)
	t := targetOf(this)
	if t == nil || !t.active {
		*eff = dropEffectNone
		if t != nil {
			t.helperOver(x, y, *eff)
		}
		return hrOK
	}
	if !t.moveTo(this, keys, x, y) {
		*eff = dropEffectNone
		return hrOK
	}
	*eff = t.effect(*eff)
	t.helperOver(x, y, *eff)
	return hrOK
}

// moveTo tells the app about a new position of the drag, at the screen
// point x, y, or new modifiers there, and lets it answer. It reports
// false when the app closed the window meanwhile.
func (t *dropTarget) moveTo(this uintptr, keys uint32, x, y int32) bool {
	nx, ny := t.at(x, y)
	mods := keyStateMods(keys)
	if nx == t.x && ny == t.y && mods == t.mods {
		return true
	}
	t.x, t.y, t.mods = nx, ny, mods
	t.ww.b.app.push(DropEvent{Window: t.ww.w, Kind: DropMove, X: nx, Y: ny, Mods: mods, ModsKnown: true})
	comAddRef(this) // as in targetEnter
	t.ww.b.letAppAnswer()
	gone := targetOf(this) != t
	comRelease(this)
	return !gone
}

func targetLeave(this uintptr) uintptr {
	t := targetOf(this)
	if t == nil {
		return hrOK
	}
	t.helperLeave()
	if t.active {
		t.active = false
		t.ww.b.app.push(DropEvent{Window: t.ww.w, Kind: DropLeave, X: t.x, Y: t.y})
	}
	return hrOK
}

func targetDrop(this, data uintptr, keys uint32, x, y int32, pEffect uintptr) uintptr {
	if pEffect == 0 {
		return hrPointer
	}
	eff := win32.FromLParam[uint32](pEffect)
	t := targetOf(this)
	if t == nil || !t.active {
		*eff = dropEffectNone
		if t != nil {
			t.helperDrop(data, x, y, *eff)
		}
		return hrOK
	}
	// OLE calls Drop on the release without a DragOver there first, so the
	// pointer may have moved since the app last answered. Ask it about
	// this point, or the drop goes to what was under the last one.
	if !t.moveTo(this, keys, x, y) {
		*eff = dropEffectNone
		return hrOK
	}
	allowed := *eff
	*eff = t.effect(allowed)
	t.active = false
	t.helperDrop(data, x, y, *eff)
	ww := t.ww
	if *eff != dropEffectNone && data != 0 {
		var b []byte
		var ok, late bool
		// Held as across a yield: reading may run OLE's message loop.
		comAddRef(this)
		ww.b.oleEnter()
		if t.accepted == mimeURIList && t.files != nil {
			b, ok = ww.b.saveDrop(data, t.files, newDropBudget())
		} else {
			files := t.accepted == mimeURIList && ww.b.running == nil
			if files {
				b, ok = readFiles(data)
			}
			if !ok {
				b, ok = readDrop(data, t.accepted, t.picture)
				// A source that has yet to fetch its files gave none, at
				// most a link to them.
				late = files && targetOf(this) == t && t.fetchLate(data, *eff, b, ok)
			}
		}
		ww.b.oleExit()
		comRelease(this)
		if d := ww.b.running; d != nil {
			d.discard() // dropped on this app, which took no file
		}
		if late {
			// The DropDrop comes with the files.
			ww.b.app.push(DropEvent{Window: ww.w, Kind: DropMove, X: t.x, Y: t.y, Released: true, Mods: t.mods, ModsKnown: true})
			return hrOK
		}
		if ok {
			ww.b.app.push(DropEvent{Window: ww.w, Kind: DropDrop, X: t.x, Y: t.y, Mime: t.accepted, Data: b, Action: dragAction(hrDragDropSDrop, *eff), Mods: t.mods, ModsKnown: true})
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

// offeredFormats lists the formats a data object offers in global
// memory or a stream, at most maxDropFormats of them. A source whose
// EnumFormatEtc fails, or lists nothing with a MIME type, is asked for
// the formats of the table instead (dataHas), as some delay-rendering
// sources answer QueryGetData for formats they do not enumerate.
func offeredFormats(data uintptr) []winFmt {
	if f := enumFormats(data); len(offeredTypes(f)) > 0 {
		return f
	}
	return probeFormats(data)
}

// enumFormats lists a data object's formats with EnumFormatEtc.
func enumFormats(data uintptr) []winFmt {
	var enum uintptr
	if hr := comCall(data, dataObjEnumFormatEtc, dataDirGet, uintptr(unsafe.Pointer(&enum))); int32(hr) < 0 || enum == 0 {
		return nil
	}
	defer comCall(enum, enumRelease)
	var out []winFmt
	for range maxDropFormats {
		fe := new(formatEtc)
		var n uint32
		if hr := comCall(enum, enumNext, 1, uintptr(unsafe.Pointer(fe)), uintptr(unsafe.Pointer(&n))); hr != hrOK || n != 1 {
			break
		}
		if fe.ptd != 0 {
			procCoTaskMemFree.Call(fe.ptd) // the caller frees a target device
		}
		if fe.aspect != dvAspectContent || fe.tymed&(tymedHGlobal|tymedIStream) == 0 {
			continue
		}
		out = append(out, winFmt{id: fe.cfFormat, name: clipFormatName(uint32(fe.cfFormat))})
	}
	return out
}

// probeFormats asks a data object for each format of the table.
func probeFormats(data uintptr) []winFmt {
	var out []winFmt
	for _, m := range []string{MimeURIList, MimeText, MimeHTML, MimePNG, mimeRTF} {
		for _, f := range readFormats(m) {
			if id := winFormatID(f); dataHas(data, uint16(id)) {
				out = append(out, winFmt{id: uint16(id), name: f.name})
			}
		}
	}
	return out
}

// virtualPicture is the one picture a data object offers as a virtual
// file (winpicture.go), or the zero virtualFile. Only the file's name and
// size are read; the source is asked for its bytes in readDrop.
//
// A source that has the file on disk (CF_HDROP) is not one: Explorer
// describes its files in both ways, and they are dropped as files.
func virtualPicture(data uintptr) virtualFile {
	group := registerFormat(fmtFileGroup)
	if !dataHas(data, group) || givesFiles(data) {
		return virtualFile{}
	}
	fe := contentsFormat()
	if fe.cfFormat == 0 || comCall(data, dataObjQueryGetData, uintptr(unsafe.Pointer(&fe))) != hrOK {
		return virtualFile{}
	}
	var f virtualFile
	readMedium(data, hglobalFormat(group), func(mem []byte) ([]byte, bool) {
		v, ok := parseVirtualFile(mem)
		if ok && v.mime() != "" {
			f = v
		}
		return nil, ok
	})
	return f
}

// givesFiles reports whether a data object has files on disk. The shell's
// zip folders say they have CF_HDROP and then give none, so it is asked
// for, as Chromium does.
func givesFiles(data uintptr) bool {
	if !dataHas(data, cfHDrop) {
		return false
	}
	_, ok := readMedium(data, hglobalFormat(cfHDrop), func([]byte) ([]byte, bool) { return nil, true })
	return ok
}

// virtualFiles is what to write for the virtual files a data object
// offers as text/uri-list, or nil: none, files that are on disk, or a
// link, which gives the list itself (a browser's picture). FileContents is
// not asked about here: classic Outlook does not answer for it before it
// is read.
func virtualFiles(data uintptr, offered []winFmt) []dropNode {
	group := registerFormat(fmtFileGroup)
	if !dataHas(data, group) || givesFiles(data) {
		return nil
	}
	for _, f := range offered {
		if f.id != cfHDrop && formatMime(f.id, f.name) == mimeURIList {
			return nil
		}
	}
	var nodes []dropNode
	readMedium(data, hglobalFormat(group), func(mem []byte) ([]byte, bool) {
		v, ok := planDrop(mem)
		nodes = v
		return nil, ok
	})
	return nodes
}

// contentsFormat is the FORMATETC of the first virtual file's bytes.
func contentsFormat() formatEtc {
	fe := hglobalFormat(registerFormat(fmtFileContents))
	fe.lindex = 0
	fe.tymed = tymedHGlobal | tymedIStream
	return fe
}

// readDrop reads the accepted type from a dropped data object, from the
// first of its formats (readFormats) that the source gives and that
// decodes, or else from the virtual picture it offered.
func readDrop(data uintptr, mime string, picture virtualFile) ([]byte, bool) {
	for _, f := range readFormats(mime) {
		id := winFormatID(f)
		if id == 0 {
			continue
		}
		fe := hglobalFormat(uint16(id))
		fe.tymed = tymedHGlobal | tymedIStream
		if b, ok := readMedium(data, fe, func(mem []byte) ([]byte, bool) {
			return decodeFormat(f, mem, ansiString)
		}); ok {
			return b, true
		}
	}
	if !slices.Contains(addPictureTypes(nil, picture.mime()), mime) {
		return nil, false
	}
	return readMedium(data, contentsFormat(), func(mem []byte) ([]byte, bool) {
		return decodePicture(picture.mime(), mime, picture.contents(mem), dragpic.Decode)
	})
}

// readMedium gets format fe from a data object, in global memory or a
// stream, and hands at most maxDropMem bytes of it to parse; a larger
// block or stream is refused, not cut.
func readMedium(data uintptr, fe formatEtc, parse func([]byte) ([]byte, bool)) ([]byte, bool) {
	m := new(stgMedium)
	if hr := comCall(data, dataObjGetData, uintptr(unsafe.Pointer(&fe)), uintptr(unsafe.Pointer(m))); int32(hr) < 0 {
		return nil, false
	}
	defer procReleaseStgMedium.Call(uintptr(unsafe.Pointer(m)))
	if m.handle == 0 {
		return nil, false
	}
	switch m.tymed {
	case tymedIStream:
		b, ok := readStream(m.handle)
		if !ok {
			return nil, false
		}
		return parse(b)
	case tymedHGlobal:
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
	return nil, false
}

// readStream reads an IStream from its start to its end, and false
// when it holds more than maxDropMem bytes, a read fails, or
// it takes more than maxStreamReads reads (a hostile source handing
// out a byte at a time would hold the UI thread for minutes).
func readStream(stream uintptr) ([]byte, bool) {
	seekStart(stream)
	var out []byte
	buf := make([]byte, streamChunk)
	for range maxStreamReads {
		n, end, err := readChunk(stream, buf)
		if err != nil || len(out)+n > maxDropMem {
			return nil, false
		}
		out = append(out, buf[:n]...)
		if end || n == 0 { // S_FALSE or nothing read: the end
			if out == nil {
				out = []byte{} // empty, as an empty global block reads
			}
			return out, true
		}
	}
	return nil, false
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
	dir     string // holds the image written for the drag, "" for none

	// late: the button was up before StartDrag. over is the App's window
	// at pt, where it went up, or nil, and effect is what it did.
	late   bool
	over   *winWindow
	pt     win32.Point
	effect uint32

	nudge dragNudge
}

// winRelease is what a late StartDrag needs to know of a release
// (dnd_late.go): where on the screen it was, and the App's window there,
// or nil. The window is looked up at the release: a click that waits
// behind it can raise another one over that point.
type winRelease struct {
	pt   win32.Point
	over *winWindow
}

// released records the release of btn, the last button held, whose
// ButtonEvent was just queued, at the client position lp.
func (ww *winWindow) released(btn Button, lp uintptr) {
	drag := dragButtons([]Button{btn}) != 0
	var at winRelease
	if drag {
		at.pt = win32.ClientToScreen(ww.hwnd, win32.Point{X: win32.XLParam(lp), Y: win32.YLParam(lp)})
		at.over = ww.b.windowAt(at.pt)
	}
	ww.ups.add(ww.b.app, drag, at)
}

var (
	user32DnD         = win32.NewDLL("user32.dll")
	procDropWindowAt  = user32DnD.Proc("WindowFromPoint")
	procDropWindowTop = user32DnD.Proc("GetAncestor")
)

// windowAt returns the App's window that is topmost at screen point p, or
// nil when there is none or another program's window covers it.
func (b *winBackend) windowAt(p win32.Point) *winWindow {
	var h uintptr
	if unsafe.Sizeof(uintptr(0)) == 4 { // POINT by value: two stack words
		h, _, _ = procDropWindowAt.Call(uintptr(p.X), uintptr(p.Y))
	} else {
		h, _, _ = procDropWindowAt.Call(uintptr(uint64(uint32(p.X)) | uint64(uint32(p.Y))<<32))
	}
	if h == 0 {
		return nil
	}
	const gaRoot = 2
	if top, _, _ := procDropWindowTop.Call(h, gaRoot); top != 0 {
		h = top
	}
	for _, ww := range b.windows {
		if ww.hwnd == win32.HWND(h) {
			return ww
		}
	}
	return nil
}

// discard removes the image file of a drag that no other app can have
// taken.
func (d *winDrag) discard() {
	if d.dir != "" {
		os.RemoveAll(d.dir)
		d.dir = ""
	}
}

// dropSource is IDropSource's state.
type dropSource struct {
	b       *winBackend
	ww      *winWindow
	buttons uint32
	// kind is how QueryContinueDrag saw the drag end, and pt, with
	// ptOK, where the cursor was then, in device pixels.
	kind DragEndKind
	pt   win32.Point
	ptOK bool
}

// ended records how the drag ends from QueryContinueDrag's answer hr.
func (s *dropSource) ended(hr uint32) {
	switch hr {
	case hrDragDropSDrop:
		s.kind = DragEndDropped
	case hrDragDropSCancel:
		s.kind = DragEndCancelled
	default:
		return
	}
	if pt, err := win32.GetCursorPos(); err == nil {
		s.pt, s.ptOK = pt, true
	}
}

// endEvent is the DragEndEvent of the drag, with action a.
func (s *dropSource) endEvent(a DragAction) DragEndEvent {
	e := DragEndEvent{Window: s.ww.w, Action: a, Kind: s.kind}
	if s.ptOK {
		sc := s.ww.w.scale
		if ms, ok := monitorScale(win32.MonitorFromPoint(s.pt, win32.MONITOR_DEFAULTTONEAREST)); ok {
			sc = ms
		}
		e.ScreenX = int(math.Round(float64(s.pt.X) / sc))
		e.ScreenY = int(math.Round(float64(s.pt.Y) / sc))
		e.ScreenKnown = true
	}
	return e
}

// writeImage writes the image of a drag to a file in a folder of its own.
func (b *winBackend) writeImage(name string, data []byte) (dir, path string, ok bool) {
	dir, err := b.drops.next()
	if err != nil {
		return "", "", false
	}
	path = filepath.Join(dir, name)
	if os.WriteFile(path, data, 0o600) != nil {
		os.RemoveAll(dir)
		return "", "", false
	}
	return dir, path, true
}

// startDrag prepares a drag of data from a press in this window; pump
// runs it. UI thread.
func (ww *winWindow) startDrag(data map[string][]byte) bool {
	b := ww.b
	if !b.ole || ww.destroyed || b.drag != nil || b.dragging || len(data) == 0 {
		return false
	}
	if b.dialog != nil {
		return false // pump runs it only after the file dialog, long after the button is up
	}
	buttons := dragButtons(ww.held)
	// up: the button went up before the app was given the move it starts
	// the drag from (dnd_late.go), and may be down again.
	up := ww.ups.next(b.app)
	if up != nil && !up.drag || up == nil && buttons == 0 {
		return false // DoDragDrop would drop at once
	}
	offer := dragSourceData(data)
	rich := dragRichTypes(data)
	if offer.allowed == 0 && len(rich) == 0 {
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
	drag := &winDrag{ww: ww, data: obj, buttons: buttons}
	if mime, ext := dragImageFile(data); mime != "" {
		// Without the file, the drag goes on with the image alone.
		if dir, path, ok := b.writeImage("image."+ext, data[mime]); ok {
			drag.dir = dir
			// Copy only, as for any files (dragSourceData).
			offer.paths, offer.allowed = []string{path}, dropEffectCopy
		}
	}
	ok := true
	if offer.hasText {
		ok = setHGlobal(obj, win32.CF_UNICODETEXT, utf16Bytes(offer.text))
	}
	if ok && len(offer.paths) > 0 {
		ok = setHGlobal(obj, win32.CF_HDROP, buildDropFiles(offer.paths))
	}
	if ok && offer.url != "" {
		if cf := registerFormat(fmtURLW); cf != 0 {
			ok = setHGlobal(obj, cf, utf16Bytes(offer.url))
		}
	}
	wroteRich := false
	for _, m := range rich {
		for _, fd := range writeFormats(m, data[m]) {
			if cf := winFormatID(fd.f); ok && cf != 0 && setHGlobal(obj, uint16(cf), fd.data) {
				wroteRich = true
			}
		}
	}
	allowed := offer.allowed
	if allowed == 0 && wroteRich {
		allowed = dropEffectCopy
	}
	if !ok || allowed == 0 {
		comCall(obj, dataObjRelease)
		drag.discard()
		return false
	}
	drag.allowed = allowed
	b.drag = drag
	if up != nil {
		b.drag.late, b.drag.pt, b.drag.over = true, up.at.pt, up.at.over
		up.drag = false
	}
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
		d.discard()
		return
	}
	if d.late {
		b.dropLate(d)
		return
	}
	ds := &dropSource{b: b, ww: d.ww, buttons: d.buttons}
	src, err := newCOMObject(&dropSourceVtbl[0], &comObject{source: ds})
	if err != nil {
		comCall(d.data, dataObjRelease)
		d.discard()
		b.app.push(DragEndEvent{Window: d.ww.w, Action: DragNone})
		return
	}
	b.oleEnter()
	b.dragging, b.running = true, d
	b.modal++
	_ = win32.SetTimer(d.ww.hwnd, dragTimer, uint32(max(d.ww.pace.interval.Milliseconds(), 1)))
	keys := d.buttons
	mods := b.mods()
	if mods.Has(ModCtrl) {
		keys |= win32.MK_CONTROL
	}
	if mods.Has(ModShift) {
		keys |= win32.MK_SHIFT
	}
	d.nudge.start(d.ww.hwnd, keys)
	var effect uint32
	hr, _, _ := procDoDragDrop.Call(d.data, src, uintptr(d.allowed), uintptr(unsafe.Pointer(&effect)))
	d.nudge.stop()
	if !d.ww.destroyed {
		_ = win32.KillTimer(d.ww.hwnd, dragTimer)
	}
	b.modal--
	b.dragging, b.running = false, nil
	comRelease(src)
	comCall(d.data, dataObjRelease)
	b.oleExit()
	// Once dropped, the file stays until the App closes, whatever effect
	// was reported: a target may read it after DoDragDrop returned, and
	// some take it and report none.
	if uint32(hr) != hrDragDropSDrop {
		d.discard()
	}
	if !b.closed && !d.ww.destroyed {
		// Some targets report effects that were not offered.
		b.app.push(ds.endEvent(dragAction(uint32(hr), effect&d.allowed)))
	}
}

// dropLate ends a drag whose button was up before it started: it takes
// the window under the release through DragEnter and Drop (or DragLeave,
// when the app takes nothing there), as DoDragDrop would have. Called
// from pump with the app's wait outstanding, so the app answers in
// between, and may close any window or itself then.
func (b *winBackend) dropLate(d *winDrag) {
	b.oleEnter()
	b.dragging, b.running = true, d
	if o := d.over; o != nil && !o.destroyed && o.drop != nil {
		obj := o.drop.obj
		comAddRef(obj)
		eff := uintptr(unsafe.Pointer(&d.effect)) // d is on the heap: it was in b.drag
		d.effect = d.allowed
		keys := modsKeyState(b.mods()) // as of the last message taken
		targetEnter(obj, d.data, keys, d.pt.X, d.pt.Y, eff)
		if d.effect == dropEffectNone {
			targetLeave(obj)
		} else {
			d.effect = d.allowed
			targetDrop(obj, d.data, keys, d.pt.X, d.pt.Y, eff)
		}
		runtime.KeepAlive(d)
		comRelease(obj)
	}
	b.dragging, b.running = false, nil
	comCall(d.data, dataObjRelease)
	d.discard() // only a window of this App can have taken it
	b.oleExit()
	if !b.closed && !d.ww.destroyed {
		ds := &dropSource{b: b, ww: d.ww, kind: DragEndDropped, pt: d.pt, ptOK: true}
		b.app.push(ds.endEvent(dragAction(hrDragDropSDrop, d.effect&d.allowed)))
	}
}

// cancelDrag drops a drag that never ran.
func (b *winBackend) cancelDrag() {
	if d := b.drag; d != nil {
		b.drag = nil
		comCall(d.data, dataObjRelease)
		d.discard()
	}
}

func sourceQueryContinue(this, escape, keyState uintptr) uintptr {
	o := comLookup(this)
	if o == nil || o.source == nil {
		return hrDragDropSCancel
	}
	if o.source.b.closed || o.source.ww.destroyed {
		o.source.ended(hrDragDropSCancel)
		return hrDragDropSCancel
	}
	hr := queryContinue(uint32(escape) != 0, uint32(keyState), o.source.buttons)
	o.source.ended(hr)
	return uintptr(hr)
}

func sourceGiveFeedback(this, effect uintptr) uintptr { return hrDragDropSDefaultCursors }

// --- drop helper ---

// The drop helper (IDropTargetHelper, CLSID_DragDropHelper) draws the
// drag image a shell source such as Explorer attaches to its data
// object over our window, as over Explorer's own. One per backend,
// made on the first drag; without it drops work the same, with no
// image.
var (
	clsidDragDropHelper  = comGUID{0x4657278A, 0x411B, 0x11D2, [8]byte{0x83, 0x9A, 0x00, 0xC0, 0x4F, 0xD9, 0x18, 0xD0}}
	iidIDropTargetHelper = comGUID{0x4657278B, 0x411B, 0x11D2, [8]byte{0x83, 0x9A, 0x00, 0xC0, 0x4F, 0xD9, 0x18, 0xD0}}
)

// IDropTargetHelper's methods after IUnknown's.
const (
	helperRelease   = 2
	helperDragEnter = 3
	helperDragLeave = 4
	helperDragOver  = 5
	helperDrop      = 6
)

const clsctxInprocServer = 1

// dropHelper returns the backend's drop helper, making it the first
// time; 0 when there is none.
func (b *winBackend) dropHelper() uintptr {
	if !b.dropHelperTried {
		b.dropHelperTried = true
		var obj uintptr
		if procCoCreateInstance.Find() == nil {
			hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidDragDropHelper)), 0, clsctxInprocServer,
				uintptr(unsafe.Pointer(&iidIDropTargetHelper)), uintptr(unsafe.Pointer(&obj)))
			if int32(hr) >= 0 {
				b.dropHelperObj = obj
			}
		}
	}
	return b.dropHelperObj
}

// releaseDropHelper releases the drop helper, before OLE is
// uninitialised.
func (b *winBackend) releaseDropHelper() {
	if h := b.dropHelperObj; h != 0 {
		b.dropHelperObj = 0
		comCall(h, helperRelease)
	}
}

// helperEnter tells the drop helper a drag entered the window.
func (t *dropTarget) helperEnter(data uintptr, x, y int32, effect uint32) {
	h := t.ww.b.dropHelper()
	if h == 0 || data == 0 || t.helperIn {
		return
	}
	pt := &win32.Point{X: x, Y: y}
	comCall(h, helperDragEnter, uintptr(t.ww.hwnd), data, uintptr(unsafe.Pointer(pt)), uintptr(effect))
	t.helperIn = true
}

func (t *dropTarget) helperOver(x, y int32, effect uint32) {
	if h := t.ww.b.dropHelperObj; h != 0 && t.helperIn {
		pt := &win32.Point{X: x, Y: y}
		comCall(h, helperDragOver, uintptr(unsafe.Pointer(pt)), uintptr(effect))
	}
}

func (t *dropTarget) helperLeave() {
	if h := t.ww.b.dropHelperObj; h != 0 && t.helperIn {
		t.helperIn = false
		comCall(h, helperDragLeave)
	}
}

func (t *dropTarget) helperDrop(data uintptr, x, y int32, effect uint32) {
	if h := t.ww.b.dropHelperObj; h != 0 && t.helperIn {
		t.helperIn = false
		pt := &win32.Point{X: x, Y: y}
		comCall(h, helperDrop, data, uintptr(unsafe.Pointer(pt)), uintptr(effect))
	}
}
