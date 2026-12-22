//go:build darwin

package window

import (
	"math"
	"slices"
	"strings"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Drag and drop on macOS. The content view (see ime_darwin.go) also
// implements NSDraggingDestination and NSDraggingSource through the stub:
// AppKit's questions (which operation a drag would get, whether to take
// a drop) are answered from replies set beforehand, and its notices
// (entered, updated, exited, dropped, a drag ended) are recorded and turned
// into DropEvents and DragEndEvents by drainStub.
//
// A drag's first draggingEntered: is answered "no operation", because the
// app only says what it accepts once it has seen the DropEnter. AppKit
// asks again with draggingUpdated: as the pointer moves and periodically
// while it rests, which picks up AcceptDrop.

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

// dragTypes are the pasteboard types every window registers for. A drag
// that carries no registered type doesn't reach the window, so startDrag
// adds the types of this app's own drags (registerOwnTypes): a drag of
// widgets between two windows may carry only a private type (#107).
var dragTypes = []string{
	"public.file-url", "public.url", "public.utf8-plain-text", "public.utf16-external-plain-text",
	"public.html", "public.rtf", "public.png", "public.jpeg", "public.tiff", "public.svg-image",
	"com.adobe.pdf", "public.json", "public.xml", "public.vcard",
}

func setDnDDefaults() {
	darwin.SetReply("draggingEntered:", darwin.Reply{R0: dragOpNone, Record: true, Retain: 1 << 2})
	darwin.SetReply("draggingUpdated:", darwin.Reply{R0: dragOpNone, Record: true, Retain: 1 << 2})
	darwin.SetReply("draggingExited:", darwin.Reply{Record: true})
	darwin.SetReply("prepareForDragOperation:", darwin.Reply{R0: 1})
	darwin.SetReply("performDragOperation:", darwin.Reply{R0: 1, Record: true, Retain: 1 << 2})
	darwin.SetReply("wantsPeriodicDraggingUpdates", darwin.Reply{R0: 1})
	darwin.SetReply("draggingSession:sourceOperationMaskForDraggingContext:", darwin.Reply{R0: dragOpCopy | dragOpMove})
	darwin.SetReply("draggingSession:endedAtPoint:operation:", darwin.Reply{Record: true})
}

// registerDragTypes makes view a target for drags of dragTypes and of
// the types of this app's own drags so far.
func (b *cocoaBackend) registerDragTypes(view darwin.ID) {
	arr := darwin.Class("NSMutableArray").Send("array")
	for _, t := range dragTypes {
		arr.Send("addObject:", darwin.String(t))
	}
	for t := range b.dnd.own {
		arr.Send("addObject:", darwin.String(t))
	}
	view.Send("registerForDraggedTypes:", arr)
}

// registerOwnTypes makes every window, those opened later too, a target
// for a drag of ours that carries types (pasteboard type to MIME type).
func (b *cocoaBackend) registerOwnTypes(types map[string]string) {
	added := false
	for t, m := range types {
		if slices.Contains(dragTypes, t) {
			continue
		}
		if b.dnd.own == nil {
			b.dnd.own = map[string]string{}
		}
		if _, ok := b.dnd.own[t]; !ok {
			added = true
		}
		b.dnd.own[t] = m
	}
	if !added {
		return
	}
	for _, cw := range b.windows {
		b.registerDragTypes(cw.view)
	}
}

// dragMimeOf is the MIME type of pasteboard type t of a drag, "" for
// none.
func (b *cocoaBackend) dragMimeOf(t string) string {
	if m := b.dnd.own[t]; m != "" {
		return m
	}
	return pasteboardMime(t)
}

// dndState follows the drag over this app's windows, if any.
type dndState struct {
	win      *cocoaWindow
	accepted string // MIME type the app accepted, "" for none
	types    map[string]string
	x, y     float64
	srcWin   *cocoaWindow // window a drag of ours started from
	// srcView is that window's view, retained until the drag ends: a
	// drop may close the window first (a floating panel docked by its
	// only tab), and AppKit still tells the view how the drag ended.
	srcView darwin.ID
	// own holds the pasteboard types this app's drags carried that
	// dragTypes lacks, and their MIME types.
	own map[string]string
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
			if cw != nil {
				d.win, d.accepted = cw, ""
				setDragReply(dragOpNone)
				d.types = map[string]string{}
				var mimes []string
				types := sender.Send("draggingPasteboard").Send("types")
				for i := range int(types.SendUint("count")) {
					t := types.Send("objectAtIndex:", i).GoString()
					if m := b.dragMimeOf(t); m != "" {
						if _, dup := d.types[m]; !dup {
							d.types[m] = t
							mimes = append(mimes, m)
						}
					}
				}
				if cocoaDebug {
					println("radui dnd: entered with", strings.Join(mimes, " "))
				}
				d.x, d.y = cw.dragPos(sender)
				b.app.push(DropEvent{Window: cw.w, Kind: DropEnter, X: d.x, Y: d.y, Mimes: mimes})
			}
			sender.Release()
		case darwin.Sel("draggingUpdated:"):
			sender := c.Arg(2)
			if cw != nil && cw == d.win {
				if x, y := cw.dragPos(sender); x != d.x || y != d.y {
					d.x, d.y = x, y
					b.app.push(DropEvent{Window: cw.w, Kind: DropMove, X: x, Y: y})
				}
			}
			sender.Release()
		case darwin.Sel("draggingExited:"):
			if cw != nil && cw == d.win {
				b.app.push(DropEvent{Window: cw.w, Kind: DropLeave, X: d.x, Y: d.y})
				d.win = nil
				setDragReply(dragOpNone)
			}
		case darwin.Sel("performDragOperation:"):
			sender := c.Arg(2)
			if cw != nil && cw == d.win {
				d.x, d.y = cw.dragPos(sender)
				data, ok := readDrop(sender.Send("draggingPasteboard"), d.accepted, d.types[d.accepted])
				if d.accepted != "" && ok {
					b.app.push(DropEvent{Window: cw.w, Kind: DropDrop, X: d.x, Y: d.y, Mime: d.accepted, Data: data})
				} else {
					b.app.push(DropEvent{Window: cw.w, Kind: DropLeave, X: d.x, Y: d.y})
				}
				if cocoaDebug {
					println("radui dnd: drop", d.accepted, d.types[d.accepted], ok, len(data))
				}
				d.win = nil
				setDragReply(dragOpNone)
			}
			sender.Release()
		case darwin.Sel("draggingSession:endedAtPoint:operation:"):
			if cocoaDebug {
				println("radui dnd: ended, operation", c.Ints[3], "source open", d.srcWin != nil)
			}
			if d.srcView != 0 && c.Self == d.srcView {
				d.srcView.Release()
				d.srcView = 0
			}
			if src := d.srcWin; src != nil {
				d.srcWin = nil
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
					end.ScreenX = int(math.Round(c.Floats[0]))
					end.ScreenY = int(math.Round(ph - c.Floats[1]))
					end.ScreenKnown = true
				}
				darwin.PoolPop(pool)
				b.app.push(end)
			}
		}
	}
}

func setDragReply(op uintptr) {
	darwin.SetReply("draggingEntered:", darwin.Reply{R0: op, Record: true, Retain: 1 << 2})
	darwin.SetReply("draggingUpdated:", darwin.Reply{R0: op, Record: true, Retain: 1 << 2})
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
func (cw *cocoaWindow) acceptDrop(mime string) {
	d := &cw.b.dnd
	if d.win != cw {
		return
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

// startDrag drags data out of the window, starting from the mouse event
// that pressed or dragged last.
func (cw *cocoaWindow) startDrag(data map[string][]byte) bool {
	b := cw.b
	ev := b.lastMouse
	if ev == 0 || b.windowFor(ev.Send("window")) != cw || len(data) == 0 {
		if cocoaDebug {
			println("radui dnd: no drag: no mouse event of this window, or no data")
		}
		return false
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	// One pasteboard item, and one dragging item, for each URI of a
	// text/uri-list (dragItems); the other types ride on the first.
	loc := cw.view.SendPoint("convertPoint:fromView:", ev.SendPoint("locationInWindow"), darwin.ID(0))
	frame := darwin.Rect{Origin: darwin.Point{X: loc.X - 16, Y: loc.Y - 16}, Size: darwin.Size{W: 32, H: 32}}
	items := darwin.Class("NSMutableArray").Send("array")
	types := map[string]string{} // pasteboard type to MIME type
	for _, it := range dragItems(data) {
		item := darwin.Class("NSPasteboardItem").Send("alloc").Send("init").Send("autorelease")
		n := 0
		if it.url != "" && item.SendBool("setString:forType:", darwin.String(it.url), darwin.String(urlPasteboardType(it.url))) {
			n++
		}
		for mime, bs := range it.data {
			t := mimePasteboardType(mime)
			if t == "" {
				continue
			}
			var nsdata darwin.ID
			if len(bs) == 0 {
				nsdata = darwin.Class("NSData").Send("data")
			} else {
				nsdata = darwin.Class("NSData").Send("dataWithBytes:length:", unsafe.Pointer(&bs[0]), len(bs))
			}
			if item.SendBool("setData:forType:", nsdata, darwin.String(t)) {
				n++
				types[t] = mime
			}
			if cocoaDebug {
				println("radui dnd: carries", mime, "as", t, types[t] != "")
			}
		}
		if n == 0 {
			continue
		}
		di := darwin.Class("NSDraggingItem").Send("alloc").Send("initWithPasteboardWriter:", item).Send("autorelease")
		di.Send("setDraggingFrame:contents:", frame, darwin.ID(0))
		items.Send("addObject:", di)
	}
	if items.SendUint("count") == 0 {
		return false
	}
	b.registerOwnTypes(types)
	session := cw.view.Send("beginDraggingSessionWithItems:event:source:", items, ev, cw.view)
	if cocoaDebug {
		println("radui dnd: drag started", session != 0)
	}
	if session == 0 {
		return false
	}
	if old := b.dnd.srcView; old != 0 {
		old.Release() // its end never came
	}
	b.dnd.srcWin, b.dnd.srcView = cw, cw.view.Retain()
	return true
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
