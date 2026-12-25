//go:build darwin

package window

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/internal/droparea"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Drag and drop on macOS. The content view (see ime_darwin.go) also
// implements NSDraggingDestination and NSDraggingSource through the stub:
// AppKit's questions (which operation a drag would get, whether to take
// a drop) are answered from replies set beforehand, and its notices
// (entered, updated, exited, dropped, a drag ended) are recorded and turned
// into DropEvents and DragEndEvents by drainStub.
//
// The app only says what it accepts once it has seen the DropEnter. Until
// then a drag is answered "copy": told "no operation", AppKit would not
// drop at all if the button went up before the app's answer (#231).
// AppKit asks again with draggingUpdated: as the pointer moves and
// periodically while it rests, which picks up the app's answer, so over a
// window that takes nothing the pointer shows the copy sign for about a
// frame. A drop waits until the app has handled the drag's last event
// (settleDrop); when it does not accept, the drop is a DropLeave, though
// the source was told of a copy.
//
// The answer for a place the drag has just reached is thus the app's for
// the place before. Where that was "none" and the new one takes the drag, a
// drop let go before AppKit asks again would be lost. package widget
// therefore says beforehand where a drop may be taken (setDropAreas), and
// the method that answers draggingUpdated: goes by the place of the drag
// (installDropAreas): "copy" there, until the app has answered (#273).
// That answer counts only if AppKit asks: a drop let go within a few
// milliseconds of reaching the place can still be lost on a slow Mac.
//
// That works for drags from other applications. While a drag session of
// our own runs (beginDraggingSessionWithItems:event:source:), AppKit
// stays inside nextEventMatchingMask until the button is released, so
// the app neither draws nor sees a DropEnter. A drag from this app is
// therefore given to AppKit only while it is outside the app; over this
// app's windows the backend runs it itself (owndrag_darwin.go).

var dndMethods = []darwin.Method{
	{Sel: "draggingEntered:", Types: "Q@:@"},
	{Sel: "draggingUpdated:", Types: "Q@:@"},
	{Sel: "draggingExited:", Types: "v@:@"},
	{Sel: "prepareForDragOperation:", Types: "B@:@"},
	{Sel: "performDragOperation:", Types: "B@:@"},
	{Sel: "wantsPeriodicDraggingUpdates", Types: "B@:"},
	{Sel: "draggingSession:sourceOperationMaskForDraggingContext:", Types: "Q@:@q"},
	{Sel: "draggingSession:endedAtPoint:operation:", Types: "v@:@{CGPoint=dd}Q"},
}

const (
	dragOpNone = 0
	dragOpCopy = 1
	dragOpMove = 16
)

// dragTypes are the pasteboard types windows register for. A drag that
// carries none of them doesn't reach the window.
var dragTypes = []string{
	"public.file-url", "public.url", "public.utf8-plain-text", "public.utf16-external-plain-text",
	"public.html", "public.rtf", "public.png", "public.jpeg", "public.tiff", "public.svg-image",
	"com.adobe.pdf", "public.json", "public.xml", "public.vcard", utiOurDrag,
}

// utiOurDrag is on every drag this package gives to AppKit, so that the
// app's windows see it come back whatever else it carries. It has no MIME
// type and is offered to no one.
const utiOurDrag = "win.radon.radgo.drag"

// installDropAreas makes droparea's method the draggingUpdated: of the
// content view's class cls, in front of the stub: where the reply set for
// the stub is "none", it says "copy" in an area that may take the drop. No
// Go code runs in it. The stub's reply is one for all windows: after a drag
// goes from a refusing part of one window straight to another window, this can
// say "none" there until the loop has read draggingEntered:.
func installDropAreas(cls darwin.ID) {
	const sel, types = "draggingUpdated:", "Q@:@"
	stub, err := ffi.Stub()
	if err != nil {
		return // the class has no stub methods either
	}
	imp := droparea.Method(stub, darwin.Func("objc_msgSend"), uintptr(darwin.Sel("draggingLocation")))
	ty := ffi.CString(types)
	ffi.Call(darwin.Func("class_replaceMethod"), uintptr(cls), uintptr(darwin.Sel(sel)), imp, uintptr(unsafe.Pointer(&ty[0])))
	runtime.KeepAlive(ty)
	droparea.Set = func(host any, areas []droparea.Area) {
		if w, ok := host.(*Window); ok && !w.closed {
			if cw, ok := w.be.(*cocoaWindow); ok {
				cw.setDropAreas(areas)
			}
		}
	}
}

// setDropAreas sets where in the window the drag from another application
// that is over it may be taken, until the next call or the end of the drag
// there.
func (cw *cocoaWindow) setDropAreas(areas []droparea.Area) {
	d := &cw.b.dnd
	if d.own != nil || d.win != cw || cw.b.app.unseen(d.entered) {
		return // no drag, or an answer to one that is gone
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	// The inverse of dragPos.
	top := cw.view.SendPoint("convertPoint:toView:", darwin.Point{Y: cw.view.SendRect("bounds").Size.H}, darwin.ID(0))
	droparea.Show(uintptr(cw.view), top.X, top.Y, areas, dragOpCopy)
}

func setDnDDefaults() {
	setDropReplies(dragOpCopy)
	darwin.SetReply("draggingExited:", darwin.Reply{Record: true})
	darwin.SetReply("prepareForDragOperation:", darwin.Reply{R0: 1})
	darwin.SetReply("performDragOperation:", darwin.Reply{R0: 1, Record: true, Retain: 1 << 2})
	darwin.SetReply("wantsPeriodicDraggingUpdates", darwin.Reply{R0: 1})
	setSourceMask(false)
	// Retained, so that no later session gets this one's address meanwhile.
	darwin.SetReply("draggingSession:endedAtPoint:operation:", darwin.Reply{Record: true, Retain: 1 << 2})
}

func registerDragTypes(view darwin.ID) {
	arr := darwin.Class("NSMutableArray").Send("array")
	for _, t := range dragTypes {
		arr.Send("addObject:", darwin.String(t))
	}
	view.Send("registerForDraggedTypes:", arr)
}

// dndState follows the drag over this app's windows, if any.
type dndState struct {
	win      *cocoaWindow
	accepted string // MIME type the app accepted, "" for none
	types    map[string]string
	x, y     float64
	mods     Mods         // held at x, y
	seq      uint64       // the app has seen the drag's last event when it has handled this many
	entered  uint64       // the number of the DropEnter (App.unseen)
	asked    bool         // the app has not dealt with the DropEnter yet
	pb       darwin.ID    // retained: the pasteboard once the drag was dropped on win
	pbCount  uint64       // its change count then
	early    string       // the type accepted then, "" for none or no data
	data     []byte       // what the pasteboard had for early
	srcWin   *cocoaWindow // window a drag of ours that AppKit runs started from
	out      *ownDrag     // that drag
	session  darwin.ID    // retained: AppKit's session for it
	escape   darwin.ID    // retained: the press that ends the session (armEscape)
	unwatch  func()       // ends watchRelease for it
	watched  atomic.Int32 // the mouse-ups watchRelease has posted, for tests
	sessions int          // how many have started, for tests
	inEvent  bool         // ownDragEvent looks for a drag that is back
	lastSeq  darwin.ID    // the draggingSequenceNumber of the session before
	back     bool         // it came back over a window of ours
	backOver *cocoaWindow // the window it is over now, as AppKit said
	own      *ownDrag     // a drag inside the app, without AppKit
	escHeld  bool         // the Escape press that cancelled own is held
	imageDir string       // holds the image file of that drag, "" for none
}

func isDnDCall(sel darwin.SEL) bool {
	switch sel {
	case darwin.Sel("draggingEntered:"), darwin.Sel("draggingUpdated:"), darwin.Sel("draggingExited:"),
		darwin.Sel("performDragOperation:"), darwin.Sel("draggingSession:endedAtPoint:operation:"):
		return true
	}
	return false
}

func (b *cocoaBackend) dndCalls(calls []darwin.Call) {
	d := &b.dnd
	for _, c := range calls {
		cw := b.windowForView(c.Self)
		if cocoaDebug {
			println("radui dnd:", darwin.SelName(c.Sel), cw != nil, d.win != nil, d.accepted)
		}
		switch c.Sel {
		case darwin.Sel("draggingEntered:"):
			sender := c.Arg(2)
			if n := sender.Send("draggingSequenceNumber"); n != 0 && n == d.lastSeq {
				sender.Release() // of a session that is over: the app has that drag
				break
			}
			if d.out != nil && !b.isOurSession(sender) {
				b.abandonSession()
			}
			if d.out != nil {
				if cw != nil {
					d.back, d.backOver = true, cw
				}
			} else if cw != nil {
				b.dropOwnDrag()
				if d.pb != 0 {
					b.finishDrop() // the app is slower than the user
				}
				d.win, d.accepted, d.asked = cw, "", true
				droparea.Clear()
				setDragReply(dragOpCopy)
				d.types = map[string]string{}
				var mimes []string
				types := sender.Send("draggingPasteboard").Send("types")
				for i := range int(types.SendUint("count")) {
					t := types.Send("objectAtIndex:", i).GoString()
					if m := pasteboardMime(t); m != "" {
						if _, dup := d.types[m]; !dup {
							d.types[m] = t
							mimes = append(mimes, m)
						}
					}
				}
				d.x, d.y = cw.dragPos(sender)
				d.mods = currentMods()
				b.app.push(DropEvent{Window: cw.w, Kind: DropEnter, X: d.x, Y: d.y, Mimes: mimes, Mods: d.mods, ModsKnown: true})
				d.seq, d.entered = b.app.pushed, b.app.pushed
			}
			sender.Release()
		case darwin.Sel("draggingUpdated:"):
			sender := c.Arg(2)
			if cw != nil && cw == d.win && d.pb == 0 {
				b.moveDrop(sender)
			}
			sender.Release()
		case darwin.Sel("draggingExited:"):
			if cw != nil && cw == d.win && d.pb == 0 {
				b.app.push(DropEvent{Window: cw.w, Kind: DropLeave, X: d.x, Y: d.y})
				b.forgetDrop()
			}
			if cw == d.backOver {
				d.backOver = nil
			}
		case darwin.Sel("performDragOperation:"):
			sender := c.Arg(2)
			if cw != nil && d.out != nil {
				x, y := cw.dragPos(sender)
				b.droppedBack(cw, cw.win.SendPoint("convertPointToScreen:", sender.SendPoint("draggingLocation")), x, y)
			} else if cw != nil && cw == d.win && d.pb == 0 {
				// A key held at the last place, or still held, was held
				// at the release: the app may get here after it went up,
				// and a copy taken for a move loses the original.
				last := d.mods
				b.moveDrop(sender)
				d.mods |= last
				d.pb = sender.Send("draggingPasteboard").Retain()
				d.pbCount = d.pb.SendUint("changeCount")
				// The source may take its data back when its drag has
				// ended, so what the app will probably want is read now.
				if data, ok := readDrop(d.pb, d.accepted, d.types[d.accepted]); ok {
					d.early, d.data = d.accepted, data
				}
			}
			sender.Release()
		case darwin.Sel("draggingSession:endedAtPoint:operation:"):
			if cocoaDebug {
				println("radui dnd: ended, operation", c.Ints[3])
			}
			c.Arg(2).Release() // only compared from here on
			if d.out == nil || c.Arg(2) != d.session || d.back && c.Ints[3] == dragOpNone {
				break // the app has that drag back, or dealt with its drop
			}
			at := darwin.Point{X: c.Floats[0], Y: c.Floats[1]}
			if over := d.backOver; over != nil && c.Ints[3] != dragOpNone {
				// The end told before the drop on a window of ours, or
				// without it: it is the app's, as in performDragOperation:.
				// Without an entry another app took it, whatever is at
				// that point.
				x, y, _ := over.screenPos(at)
				b.droppedBack(over, at, x, y)
				break
			}
			if c.Ints[3] == dragOpNone {
				d.removeImage()
			}
			d.imageDir = "" // a target may read the file later
			if _, src := b.endSession(); src != nil {
				action := DragNone
				switch op := c.Ints[3]; {
				case op&dragOpMove != 0:
					action = DragMove
				case op != dragOpNone:
					action = DragCopy
				}
				end := DragEndEvent{Window: src.w, Action: action, Kind: DragEndDropped}
				if action == DragNone {
					end.Kind = dragEndKindNone()
				}
				// The point is in screen coordinates from the bottom left
				// of the primary screen, in the float registers.
				pool := darwin.PoolPush()
				if ph, ok := primaryScreenHeight(); ok {
					end.ScreenX = int(math.Round(at.X))
					end.ScreenY = int(math.Round(ph - at.Y))
					end.ScreenKnown = true
				}
				darwin.PoolPop(pool)
				b.app.push(end)
			}
		}
	}
	if d.back {
		b.takeBack()
	}
}

// isOurSession reports whether sender, an NSDraggingInfo, is of the
// session that runs a drag of ours.
func (b *cocoaBackend) isOurSession(sender darwin.ID) bool {
	ours, its := b.dnd.session.Send("draggingSequenceNumber"), sender.Send("draggingSequenceNumber")
	if cocoaDebug {
		println("radui dnd: session", int(ours), "sees", int(its))
	}
	return ours == its
}

// abandonSession ends a drag of ours whose session is over without
// AppKit having said so.
func (b *cocoaBackend) abandonSession() {
	b.dnd.imageDir = "" // a target may have taken the file
	if _, src := b.endSession(); src != nil {
		b.app.push(DragEndEvent{Window: src.w})
	}
}

// setSourceMask sets what a target may do with a drag of ours. A file made
// for the drag may only be copied: Finder moves a file on the same volume
// when it may, and the app would take the DragMove as leave to delete its
// own image.
func setSourceMask(copyOnly bool) {
	mask := uintptr(dragOpCopy | dragOpMove)
	if copyOnly {
		mask = dragOpCopy
	}
	darwin.SetReply("draggingSession:sourceOperationMaskForDraggingContext:", darwin.Reply{R0: mask})
}

// setDropReplies sets what AppKit is told of a drag that comes over a
// window of ours, and while it moves there.
func setDropReplies(op uintptr) {
	darwin.SetReply("draggingEntered:", darwin.Reply{R0: op, Record: true, Retain: 1 << 2})
	setDragReply(op)
}

// setDragReply sets what AppKit is told while a drag moves over a window of
// ours. The reply holds for all of them, so it is "copy" again when the
// drag is gone: the next one may be dropped before the app hears of it.
func setDragReply(op uintptr) {
	darwin.SetReply("draggingUpdated:", darwin.Reply{R0: op, Record: true, Retain: 1 << 2})
}

// currentMods are the modifiers held now. The app gets no key events for a
// drag from another application, so they are asked for.
func currentMods() Mods {
	return modsFromFlags(darwin.Class("NSEvent").SendUint("modifierFlags"))
}

// moveDrop tells the app of a new place of the drag from another
// application, or new modifiers there.
func (b *cocoaBackend) moveDrop(sender darwin.ID) {
	d := &b.dnd
	mods := currentMods()
	if x, y := d.win.dragPos(sender); x != d.x || y != d.y || mods != d.mods {
		d.x, d.y, d.mods = x, y, mods
		b.app.push(DropEvent{Window: d.win.w, Kind: DropMove, X: x, Y: y, Mods: mods, ModsKnown: true})
		d.seq = b.app.pushed
	}
}

// settleDrop goes by the app's answer to a drag from another application
// once the app has handled the drag's events: AppKit is told when the
// window takes nothing, and a drop is finished. It reports whether it
// queued events.
func (b *cocoaBackend) settleDrop() bool {
	d := &b.dnd
	if d.win == nil || b.app.handled < d.seq {
		return false
	}
	if d.asked {
		d.asked = false
		if d.accepted == "" { // it need not have called AcceptDrop
			setDragReply(dragOpNone)
		}
	}
	if d.pb == 0 {
		return false
	}
	b.finishDrop()
	return true
}

// finishDrop gives the app the drop of a drag from another application, or
// a DropLeave if it has not accepted it.
func (b *cocoaBackend) finishDrop() {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	d := &b.dnd
	ev := DropEvent{Window: d.win.w, Kind: DropLeave, X: d.x, Y: d.y}
	if d.accepted != "" && d.accepted == d.early {
		ev.Kind, ev.Mime, ev.Data, ev.Action = DropDrop, d.early, d.data, DragCopy
		ev.Mods, ev.ModsKnown = d.mods, true
	} else if d.accepted != "" && d.pb.SendUint("changeCount") == d.pbCount { // else it holds another drag by now
		if data, ok := readDrop(d.pb, d.accepted, d.types[d.accepted]); ok {
			ev.Kind, ev.Mime, ev.Data, ev.Action = DropDrop, d.accepted, data, DragCopy
			ev.Mods, ev.ModsKnown = d.mods, true
		}
	}
	if cocoaDebug {
		println("radui dnd: drop", d.accepted, d.types[d.accepted], ev.Kind == DropDrop, len(ev.Data))
	}
	b.forgetDrop()
	b.app.push(ev)
}

// forgetDrop ends the drag from another application for its window.
func (b *cocoaBackend) forgetDrop() {
	d := &b.dnd
	if d.pb != 0 {
		d.pb.Release()
		d.pb = 0
	}
	d.win, d.asked, d.early, d.data = nil, false, "", nil
	droparea.Clear()
	setDragReply(dragOpCopy)
}

func (b *cocoaBackend) windowForView(v darwin.ID) *cocoaWindow {
	for _, cw := range b.windows {
		if cw.view == v {
			return cw
		}
	}
	return nil
}

// dragPos is the drag's location in content coordinates.
func (cw *cocoaWindow) dragPos(sender darwin.ID) (float64, float64) {
	loc := sender.SendPoint("draggingLocation")
	p := cw.view.SendPoint("convertPoint:fromView:", loc, darwin.ID(0))
	h := cw.view.SendRect("bounds").Size.H
	return p.X, h - p.Y
}

// acceptDrop sets what the next draggingUpdated: answers.
func (cw *cocoaWindow) acceptDrop(mime string, _ bool) {
	defer darwin.PoolPop(darwin.PoolPush())
	d := &cw.b.dnd
	if d.own != nil {
		d.own.accept(cw, mime)
		return
	}
	if d.win != cw || cw.b.app.unseen(d.entered) {
		return // no drag, or an answer to one that is gone
	}
	if _, offered := d.types[mime]; !offered {
		mime = ""
	}
	d.accepted = mime
	if mime == "" {
		setDragReply(dragOpNone)
	} else {
		setDragReply(dragOpCopy)
	}
}

// dragPicture is what follows the pointer in a drag that offers the
// image bs: the image itself, small. 0 when AppKit cannot read it.
func dragPicture(bs []byte) (img darwin.ID, w, h float64) {
	data := darwin.Class("NSData").Send("dataWithBytes:length:", unsafe.Pointer(&bs[0]), len(bs))
	img = darwin.Class("NSImage").Send("alloc").Send("initWithData:", data)
	if img == 0 {
		return 0, 0, 0
	}
	img.Send("autorelease")
	size := img.SendSize("size")
	if !(size.W > 0 && size.H > 0) {
		return 0, 0, 0
	}
	w, h = dragPictureSize(size.W, size.H)
	return img, w, h
}

// filePicture is the icon of the file at url, 0 when url is no file's.
func filePicture(url string) (img darwin.ID, w, h float64) {
	u := darwin.Class("NSURL").Send("URLWithString:", darwin.String(url))
	if u == 0 || !u.SendBool("isFileURL") {
		return 0, 0, 0
	}
	img = darwin.Class("NSWorkspace").Send("sharedWorkspace").Send("iconForFile:", u.Send("path"))
	return img, 32, 32
}

// textPicture is a picture of text (dragLine), in the colours of the
// system's selection so that it can be read on anything.
func textPicture(text string) (img darwin.ID, w, h float64) {
	const padX, padY = 6, 3
	attrs := darwin.Class("NSMutableDictionary").Send("dictionary")
	for name, v := range map[string]darwin.ID{
		"NSFontAttributeName":            darwin.Class("NSFont").Send("systemFontOfSize:", 13.0),
		"NSForegroundColorAttributeName": darwin.Class("NSColor").Send("selectedTextColor"),
	} {
		if key := darwin.Global(name); key != 0 && v != 0 {
			attrs.Send("setObject:forKey:", v, key)
		}
	}
	str := darwin.Class("NSAttributedString").Send("alloc").
		Send("initWithString:attributes:", darwin.String(text), attrs).Send("autorelease")
	size := str.SendSize("size")
	if !(size.W > 0 && size.H > 0) {
		return 0, 0, 0
	}
	w, h = math.Ceil(size.W)+2*padX, math.Ceil(size.H)+2*padY
	img = darwin.Class("NSImage").Send("alloc").Send("initWithSize:", darwin.Size{W: w, H: h})
	if img == 0 {
		return 0, 0, 0
	}
	img.Send("autorelease")
	img.Send("lockFocus")
	darwin.Class("NSColor").Send("selectedTextBackgroundColor").Send("setFill")
	darwin.Class("NSBezierPath").Send("bezierPathWithRoundedRect:xRadius:yRadius:",
		darwin.Rect{Size: darwin.Size{W: w, H: h}}, 5.0, 5.0).Send("fill")
	str.Send("drawAtPoint:", darwin.Point{X: padX, Y: padY})
	img.Send("unlockFocus")
	return img, w, h
}

// itemPicture is what follows the pointer for one item of a drag: its
// image, its file's icon, its text or the icon of its type, 0 for none.
func itemPicture(it dragItem) (img darwin.ID, w, h float64) {
	if mime := dragImage(it.data); mime != "" {
		if img, w, h = dragPicture(it.data[mime]); img != 0 {
			return img, w, h
		}
	}
	if it.url != "" {
		if img, w, h = filePicture(it.url); img != 0 {
			return img, w, h
		}
	}
	if text := dragLine(it); text != "" {
		return textPicture(text)
	}
	for _, mime := range byCanonicalName(it.data) {
		// Types only this app knows are the app's to show.
		if t := mimePasteboardType(mime); t != "" && !strings.HasPrefix(t, "dyn.") {
			img = darwin.Class("NSWorkspace").Send("sharedWorkspace").Send("iconForFileType:", darwin.String(t))
			return img, 32, 32
		}
	}
	return 0, 0, 0
}

// writeImage writes the image of a drag to a file of its own and returns
// the file's URL, "" if that fails. Finder, browsers and mail apps take a
// dropped file, and most of them no bare image data. The file stays when
// the drag was dropped, since a web page may read it as late as when its
// form is sent; macOS clears the temporary folder.
func (d *dndState) writeImage(mime string, bs []byte) string {
	base, _, _ := strings.Cut(mime, ";")
	ext := ""
	if ut := utType("typeWithMIMEType:", strings.TrimSpace(base)); ut != 0 {
		ext = ut.Send("preferredFilenameExtension").GoString()
	}
	if ext == "" {
		return ""
	}
	dir, err := os.MkdirTemp("", "radui-drag-")
	if err != nil {
		return ""
	}
	d.imageDir = dir
	name := filepath.Join(dir, "image."+ext)
	if os.WriteFile(name, bs, 0o600) != nil {
		d.removeImage()
		return ""
	}
	return darwin.Class("NSURL").Send("fileURLWithPath:", darwin.String(name)).Send("absoluteString").GoString()
}

// removeImage deletes the file writeImage wrote for a drag that nothing
// took.
func (d *dndState) removeImage() {
	if d.imageDir != "" {
		os.RemoveAll(d.imageDir)
		d.imageDir = ""
	}
}

// draggingItems makes an NSArray with one dragging item, and one
// pasteboard item in it, for each URI of a text/uri-list (dragItems); the
// other types ride on the first. loc is the pointer in the view. Each has
// its picture that follows the pointer (itemPicture). An image is offered
// as a file too when the drag has no URI.
func (d *dndState) draggingItems(data map[string][]byte, loc darwin.Point) darwin.ID {
	// frameOf is where a picture of w by h starts: around the pointer.
	frameOf := func(w, h float64) darwin.Rect {
		return darwin.Rect{Origin: darwin.Point{X: loc.X - w/2, Y: loc.Y - h/2}, Size: darwin.Size{W: w, H: h}}
	}
	items := darwin.Class("NSMutableArray").Send("array")
	const pictures = 10 // more only pile up, and icons take time to read
	for i, it := range dragItems(data) {
		item := darwin.Class("NSPasteboardItem").Send("alloc").Send("init").Send("autorelease")
		n := 0
		if it.url != "" && item.SendBool("setString:forType:", darwin.String(it.url), darwin.String(urlPasteboardType(it.url))) {
			n++
		}
		written := map[string]bool{}
		for _, mime := range byCanonicalName(it.data) {
			bs := it.data[mime]
			t := mimePasteboardType(mime)
			if t == "" || written[t] {
				continue // or the same type under another name
			}
			written[t] = true
			var nsdata darwin.ID
			if len(bs) == 0 {
				nsdata = darwin.Class("NSData").Send("data")
			} else {
				nsdata = darwin.Class("NSData").Send("dataWithBytes:length:", unsafe.Pointer(&bs[0]), len(bs))
			}
			if item.SendBool("setData:forType:", nsdata, darwin.String(t)) {
				n++
			}
		}
		var picture darwin.ID
		frame := frameOf(32, 32)
		if n == 0 {
			continue
		}
		item.SendBool("setString:forType:", darwin.String(""), darwin.String(utiOurDrag))
		if i < pictures {
			if img, w, h := itemPicture(it); img != 0 {
				picture, frame = img, frameOf(w, h)
			}
		}
		if mime := dragImage(it.data); mime != "" && it.url == "" {
			if u := d.writeImage(mime, it.data[mime]); u != "" {
				item.SendBool("setString:forType:", darwin.String(u), darwin.String(utiFileURL))
			}
		}
		di := darwin.Class("NSDraggingItem").Send("alloc").Send("initWithPasteboardWriter:", item).Send("autorelease")
		di.Send("setDraggingFrame:contents:", frame, picture)
		items.Send("addObject:", di)
	}
	return items
}

// startDrag starts a drag of data from the window, where the left button
// is held.
func (cw *cocoaWindow) startDrag(data map[string][]byte) bool {
	b := cw.b
	if len(dragItems(data)) == 0 {
		return false
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	if up := cw.ups.next(b.app); up != nil {
		return up.drag && b.startLateDrag(cw, data, up)
	}
	if ev := b.lastMouse; ev == 0 || b.windowFor(ev.Send("window")) != cw {
		return false
	}
	return b.startOwnDrag(cw, data)
}

// giveToAppKit starts a drag session of AppKit's for the drag inside the
// app, which then takes it to other applications, from the drag's last
// mouse event. It reports false, with the drag as it was, when that event
// or the button is gone, a later move waits or AppKit does not start one.
func (b *cocoaBackend) giveToAppKit() bool {
	d := &b.dnd
	o, ev := d.own, b.lastMouse
	if ev == 0 || b.windowFor(ev.Send("window")) != o.src || b.buttonsDown(0)&1 == 0 {
		return false
	}
	if next := b.nsapp.Send("nextEventMatchingMask:untilDate:inMode:dequeue:", uint64(1)<<evLeftDragged|uint64(1)<<evLeftUp,
		darwin.Class("NSDate").Send("distantPast"), b.mode, false); next != 0 && next.SendUint("type") == evLeftDragged {
		return false // AppKit would lose it (dragRest)
	}
	if d.out != nil {
		b.abandonSession()
	}
	view := o.src.view
	loc := view.SendPoint("convertPoint:fromView:", ev.SendPoint("locationInWindow"), darwin.ID(0))
	d.removeImage() // of a drag whose end never came
	items := d.draggingItems(o.data, loc)
	var session darwin.ID
	if items.SendUint("count") > 0 {
		setSourceMask(d.imageDir != "")
		session = view.Send("beginDraggingSessionWithItems:event:source:", items, ev, view)
	}
	if cocoaDebug {
		println("radui dnd: AppKit's drag started", session != 0)
	}
	if session == 0 {
		d.removeImage()
		o.private = true // do not ask at every move
		return false
	}
	// The slide back to where the drag began would show while the drag
	// goes on in the app (takeBack).
	session.Send("setAnimatesToStartingPositionsOnCancelOrFail:", false)
	o.leave()
	b.clearOwnDrag()
	d.srcWin, d.out, d.session, d.back, d.backOver = o.src, o, session.Retain(), false, nil
	d.sessions++
	// The session holds up the app until the button is released, also
	// when the drag comes back over a window of ours. The stub then
	// presses Escape for it, which ends the session with the button still
	// held, and takeBack goes on.
	b.armEscape()
	d.unwatch = b.watchRelease()
	// Nobody reads the recorded calls until then, so the screen's
	// refreshes would fill the table.
	for _, cw := range b.windows {
		cw.clock.rest()
	}
	// If the button is released before that, the drop is taken and
	// droppedBack asks the app afterwards whether it accepts it.
	b.forgetDrop()
	return true
}

// endSession forgets AppKit's part of a drag of ours and returns the
// drag and its window, nil when that was closed.
func (b *cocoaBackend) endSession() (*ownDrag, *cocoaWindow) {
	d := &b.dnd
	if d.unwatch != nil {
		d.unwatch()
		d.unwatch = nil
		b.dropWatchedUps()
	}
	o, src := d.out, d.srcWin
	d.lastSeq = d.session.Send("draggingSequenceNumber")
	d.session.Release()
	d.srcWin, d.out, d.session, d.back, d.backOver = nil, nil, 0, false, nil
	b.disarmEscape()
	return o, src
}

// takeBack goes on with a drag of ours that AppKit ran and that came back
// over a window of ours, as a drag inside the app.
func (b *cocoaBackend) takeBack() {
	d := &b.dnd
	d.removeImage() // made again if the drag leaves again
	o, src := b.endSession()
	if src == nil {
		return // closed meanwhile, as in ownDragClosed
	}
	if cocoaDebug {
		println("radui dnd: the app has the drag back")
	}
	d.own = o
	sp := darwin.Class("NSEvent").SendPoint("mouseLocation")
	for _, cw := range b.windows {
		if cw.inContent {
			cw.leave() // the drag has the pointer
		}
	}
	o.picture.open(o.data, sp)
	b.moveOwnDrag(sp, currentMods())
	if !d.inEvent && b.buttonsDown(0)&1 == 0 {
		b.endOwnDrag(DragEndDropped) // the session took the release
	}
}

// droppedBack handles the drop on cw, at screen point at and content
// point x, y, of a drag of ours that AppKit ran: it ends as a drag inside
// the app, so that the app sees it enter, says whether it accepts it, and
// then gets the drop (finishOwnDrag).
func (b *cocoaBackend) droppedBack(cw *cocoaWindow, at darwin.Point, x, y float64) {
	b.dnd.removeImage() // it was for other apps
	o, src := b.endSession()
	o.src = src
	b.dnd.own = o
	o.at, o.mods = at, currentMods()
	o.enter(cw, x, y)
	b.endOwnDrag(DragEndDropped)
}

// escapeTime is the timestamp of the Escape press armEscape makes, in
// seconds after the system started: no key is that early.
const escapeTime = 0.001

// isOurEscape reports whether ev is the press that armEscape made. The app
// must not see it if the session was over before it came.
func isOurEscape(ev darwin.ID) bool {
	t := ev.SendFloat("timestamp")
	return t > 0 && t < 2*escapeTime
}

// armEscape has the stub post an Escape press when it is next told that a
// drag entered a window of ours.
func (b *cocoaBackend) armEscape() {
	b.disarmEscape()
	f := new(ffi.Frame)
	esc := uintptr(darwin.String("\x1b"))
	f.Int(uintptr(darwin.Class("NSEvent"))).
		Int(uintptr(darwin.Sel("keyEventWithType:location:modifierFlags:timestamp:windowNumber:context:characters:charactersIgnoringModifiers:isARepeat:keyCode:"))).
		Int(evKeyDown).Float(0).Float(0).Int(0).Float(escapeTime).
		Int(uintptr(b.dnd.srcWin.win.SendUint("windowNumber"))).Int(0).Int(esc).Int(esc)
	if runtime.GOARCH == "arm64" {
		f.Stack(keyEscape << 16) // isARepeat and keyCode share a slot in Apple's ABI
	} else {
		f.Int(0).Int(keyEscape)
	}
	if f.Call(darwin.Func("objc_msgSend")) != nil || f.R0 == 0 {
		return
	}
	b.dnd.escape = darwin.ID(f.R0).Retain()
	darwin.TriggerRecorded("draggingEntered:", b.nsapp, "postEvent:atStart:", b.dnd.escape)
}

func (b *cocoaBackend) disarmEscape() {
	darwin.TriggerRecorded("", 0, "", 0)
	if ev := b.dnd.escape; ev != 0 {
		ev.Release()
		b.dnd.escape = 0
	}
}

// pasteboardMime maps a pasteboard type (a UTI) to a MIME type.
func pasteboardMime(t string) string {
	switch t {
	case "public.utf8-plain-text":
		return "text/plain;charset=utf-8"
	case "public.file-url":
		return "text/uri-list"
	case "public.utf16-external-plain-text", "public.url":
		return ""
	}
	if ut := utType("typeWithIdentifier:", t); ut != 0 {
		return ut.Send("preferredMIMEType").GoString()
	}
	return ""
}

// mimePasteboardType maps a MIME type to a pasteboard type.
func mimePasteboardType(m string) string {
	base, _, _ := strings.Cut(m, ";")
	switch strings.TrimSpace(base) {
	case "text/plain", "UTF8_STRING", "STRING", "TEXT":
		return "public.utf8-plain-text"
	case "text/uri-list":
		return utiFileURL
	}
	if ut := utType("typeWithMIMEType:", base); ut != 0 {
		return ut.Send("identifier").GoString()
	}
	return ""
}

// utType asks UniformTypeIdentifiers (macOS 11 and later) for a type.
func utType(sel, arg string) darwin.ID {
	cls := darwin.Class("UTType")
	if cls == 0 {
		return 0
	}
	return cls.Send(sel, darwin.String(arg))
}

// readDrop reads the accepted type from a drag pasteboard. File URLs
// become a text/uri-list of every dragged file.
func readDrop(pb darwin.ID, mime, typ string) ([]byte, bool) {
	if mime == "" || typ == "" {
		return nil, false
	}
	if typ == "public.file-url" {
		var lines []string
		items := pb.Send("pasteboardItems")
		for i := range int(items.SendUint("count")) {
			s := items.Send("objectAtIndex:", i).Send("stringForType:", darwin.String(typ))
			if s == 0 {
				continue
			}
			// Finder offers file reference URLs (file:///.file/id=...);
			// filePathURL turns them into ordinary path URLs.
			if u := darwin.Class("NSURL").Send("URLWithString:", s); u != 0 {
				if p := u.Send("filePathURL"); p != 0 {
					s = p.Send("absoluteString")
				}
			}
			lines = append(lines, s.GoString())
		}
		if len(lines) == 0 {
			return nil, false
		}
		return []byte(strings.Join(lines, "\r\n") + "\r\n"), true
	}
	data := pb.Send("dataForType:", darwin.String(typ))
	if data == 0 {
		return nil, false
	}
	n := int(data.SendUint("length"))
	if n == 0 {
		return []byte{}, true
	}
	p := uintptr(data.Send("bytes"))
	return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), p)), n)...), true
}

// dragEndKindNone tells a drop that no target took from a cancelled
// drag, for a drag session that ended with no operation. AppKit does not
// say which event ended it, and the stub cannot call back into Go, so
// it compares how long ago the last left button release and the last
// key press were (CGEventSourceSecondsSinceLastEventType, combined
// session state): a release after the last key press is a drop, else
// Escape cancelled it. A key pressed during the drag can make a drop
// look cancelled. DragEndUnknown when the function is missing.
func dragEndKindNone() DragEndKind {
	fn := darwin.Func("CGEventSourceSecondsSinceLastEventType")
	if fn == 0 {
		return DragEndUnknown
	}
	const (
		combinedSessionState = 0  // kCGEventSourceStateCombinedSessionState
		leftMouseUp          = 2  // kCGEventLeftMouseUp
		keyDown              = 10 // kCGEventKeyDown
	)
	since := func(typ uintptr) float64 {
		var f ffi.Frame
		f.Int(combinedSessionState).Int(typ)
		if f.Call(fn) != nil {
			return math.Inf(1)
		}
		return f.F[0]
	}
	up, key := since(leftMouseUp), since(keyDown)
	if math.IsInf(up, 1) {
		return DragEndUnknown
	}
	if up < key {
		return DragEndDropped
	}
	return DragEndCancelled
}
