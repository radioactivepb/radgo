//go:build linux

package window

import (
	"slices"
	"time"

	"git.radon.win/radon/radui-go/internal/x11"
)

// XDND drag and drop (version 5) for the X11 backend. Every window,
// popups too, is XdndAware. The data moves through XdndSelection with
// the clipboard's selection machinery (x11.Selections), so INCR and the
// limits there apply. The selection window is also the source window of
// the app's own drags, so a drop from one of the app's windows onto
// another (or the same) goes through the server like any other.
//
// Types are the atom names, which are MIME types for every toolkit in
// use, plus the X names UTF8_STRING, STRING and TEXT. As Xwayland does
// between X11 and Wayland, a source offering UTF8_STRING without
// text/plain;charset=utf-8 has the MIME type listed as well (read as
// UTF8_STRING), and the app's own drag of text/plain;charset=utf-8 is
// offered as UTF8_STRING too. text/uri-list is the same on both.

const (
	// x11DndStatusWait is how long a drag waits after the button is
	// released for the target's answer to its last position.
	x11DndStatusWait = 2 * time.Second
	// x11DndFinishWait is how long a drag waits for XdndFinished after
	// the drop.
	x11DndFinishWait = 10 * time.Second
	// x11MaxAtomNames bounds the atom name cache.
	x11MaxAtomNames = 4096
	x11MimeUTF8     = "text/plain;charset=utf-8"
)

// x11Dnd is the backend's drag-and-drop state.
type x11Dnd struct {
	ok    bool // set up; needs the selection window
	atoms x11.DndAtoms
	names map[uint32]string
	in    x11DropIn
	out   *x11Drag

	// The latest button press: drags start from it.
	pressTime            uint32
	pressRootX, pressRoY int16
	pressX, pressY       float64 // logical, in pressWin
	pressWin             *x11Window
}

// x11DropIn is a drag from any client over one of the app's windows.
type x11DropIn struct {
	win      *x11Window // nil when no drag is over the app
	src      uint32
	version  uint8
	mimes    []string
	conv     map[string]uint32 // MIME type to the target to ask for
	entered  bool              // DropEnter was pushed
	accepted string
	action   uint32 // the action the source asked for last
	x, y     float64

	statusDue  bool // a position has had no XdndStatus yet
	sent       bool // a status was sent for this drag
	sentAccept bool
	sentAction uint32
}

// x11Drag is a drag the app started.
type x11Drag struct {
	win   *x11Window
	types []uint32
	tgt   x11.DndTarget
	ver   uint8

	rootX, rootY int16
	time         uint32
	state        uint16
	moved        bool // the pointer moved since the target was looked up
	posDue       bool // a position is to be sent
	waiting      bool // a position is out without its XdndStatus
	accept       bool
	action       uint32

	released bool
	relTime  uint32
	dropped  bool
	deadline time.Time
	inside   bool // the pointer is in win, from its crossing events
}

func (b *x11Backend) initDnd() {
	if b.sel == nil {
		return
	}
	as, err := b.c.InternDndAtoms()
	if err != nil {
		return
	}
	b.dnd = x11Dnd{ok: true, atoms: as, names: map[uint32]string{}}
}

// dndAware marks a new window as a drop target.
func (b *x11Backend) dndAware(id uint32) {
	if b.dnd.ok {
		b.c.ChangeProperty32(id, b.dnd.atoms.Aware, x11.AtomAtom, x11.DndVersion)
	}
}

// atomName returns an atom's name, cached, or "" when it has none.
func (b *x11Backend) atomName(a uint32) string {
	if n, ok := b.dnd.names[a]; ok {
		return n
	}
	n, err := b.c.GetAtomName(a)
	if err != nil {
		n = "" // no such atom, or a name over the limit: remembered too
	}
	if len(b.dnd.names) >= x11MaxAtomNames {
		clear(b.dnd.names)
	}
	b.dnd.names[a] = n
	return n
}

// dndPress records a button press that a drag may start from.
func (b *x11Backend) dndPress(ww *x11Window, ie x11.InputEvent, x, y float64) {
	d := &b.dnd
	d.pressTime, d.pressRootX, d.pressRoY = ie.Time, ie.RootX, ie.RootY
	d.pressWin, d.pressX, d.pressY = ww, x, y
}

// dndMessage handles ev if it is an XDND message to one of the app's
// windows or to its drag source window, and reports whether it was.
func (b *x11Backend) dndMessage(ev []byte) bool {
	if !b.dnd.ok || x11.Code(ev) != x11.EvClientMessage {
		return false
	}
	m, ok := b.dnd.atoms.Decode(ev)
	if !ok {
		return false
	}
	switch m.Kind {
	case x11.DndStatus, x11.DndFinished:
		if m.Window == b.sel.Window() {
			b.dragReply(m)
		}
		return true
	}
	ww := b.windows[m.Window]
	if ww == nil {
		return true
	}
	switch m.Kind {
	case x11.DndEnter:
		b.dropEnter(ww, m)
	case x11.DndPosition:
		b.dropPosition(ww, m)
	case x11.DndLeave:
		if in := &b.dnd.in; in.win == ww && in.src == m.From {
			b.dropGone()
		}
	case x11.DndDrop:
		b.dropDrop(ww, m)
	}
	return true
}

// --- drops onto the app ---

// dropMimes lists the MIME types for a source's types, and the target
// atom each is read as.
func (b *x11Backend) dropMimes(types []uint32) ([]string, map[string]uint32) {
	var mimes []string
	conv := map[string]uint32{}
	for _, t := range types {
		n := b.atomName(t)
		if n == "" {
			continue
		}
		if _, dup := conv[n]; dup {
			continue
		}
		mimes = append(mimes, n)
		conv[n] = t
	}
	if t, ok := conv["UTF8_STRING"]; ok {
		if _, has := conv[x11MimeUTF8]; !has {
			i := slices.Index(mimes, "UTF8_STRING")
			mimes = slices.Insert(mimes, i+1, x11MimeUTF8)
			conv[x11MimeUTF8] = t
		}
	}
	return mimes, conv
}

func (b *x11Backend) dropEnter(ww *x11Window, m x11.DndMessage) {
	if m.Version < 3 {
		return // versions before 3 have other messages; nothing still uses them
	}
	b.dropGone() // a drag that never sent XdndLeave
	types := m.Types
	if m.MoreTypes {
		if list, err := b.c.DndTypeList(m.From, &b.dnd.atoms); err == nil {
			types = list
		}
	}
	mimes, conv := b.dropMimes(types)
	b.dnd.in = x11DropIn{win: ww, src: m.From, version: min(m.Version, x11.DndVersion), mimes: mimes, conv: conv}
}

func (b *x11Backend) dropPosition(ww *x11Window, m x11.DndMessage) {
	in := &b.dnd.in
	if in.win != ww || in.src != m.From {
		return
	}
	// The position is on the root; translate it, as the window may have
	// moved since the last pointer event.
	tx, ty, err := b.c.TranslateCoordinates(b.scr.Root, ww.id, m.RootX, m.RootY)
	if err != nil {
		return
	}
	x, y := int(tx), int(ty)
	if p := ww.pop; p != nil {
		x, y = x+p.offX, y+p.offY
	}
	s := ww.w.scale
	in.x, in.y = float64(x)/s, float64(y)/s
	in.action = m.Action
	in.statusDue = true
	if !in.entered {
		in.entered = true
		b.app.push(DropEvent{Window: ww.w, Kind: DropEnter, X: in.x, Y: in.y, Mimes: slices.Clone(in.mimes)})
	} else {
		b.app.push(DropEvent{Window: ww.w, Kind: DropMove, X: in.x, Y: in.y})
	}
}

// dropGone ends the drag over the app, if any, with a DropLeave.
func (b *x11Backend) dropGone() {
	in := &b.dnd.in
	if in.win != nil && in.entered {
		b.app.push(DropEvent{Window: in.win.w, Kind: DropLeave, X: in.x, Y: in.y})
	}
	*in = x11DropIn{}
}

// dropAction is the action the app takes: a move when the source asks
// for one, else a copy (the app's API does not choose).
func (b *x11Backend) dropAction(asked uint32) uint32 {
	if asked == b.dnd.atoms.ActionMove {
		return asked
	}
	return b.dnd.atoms.ActionCopy
}

// sendStatus answers the drag's last position, or tells the source the
// app's choice changed. The answer waits until the app has seen the
// DropEnter or DropMove (the next wait), so AcceptDrop from its handler
// is in it.
func (b *x11Backend) sendStatus() {
	in := &b.dnd.in
	if in.win == nil || !in.entered {
		return
	}
	_, offered := in.conv[in.accepted]
	accept := in.accepted != "" && offered
	action := uint32(0)
	if accept {
		action = b.dropAction(in.action)
	}
	if !in.statusDue && in.sent && accept == in.sentAccept && action == in.sentAction {
		return
	}
	in.statusDue, in.sent, in.sentAccept, in.sentAction = false, true, accept, action
	b.c.SendEvent(false, in.src, 0, b.dnd.atoms.StatusMsg(in.src, in.win.id, accept, action))
	b.c.Flush()
}

func (b *x11Backend) dropDrop(ww *x11Window, m x11.DndMessage) {
	in := b.dnd.in
	if in.win != ww || in.src != m.From {
		return
	}
	b.dnd.in = x11DropIn{}
	finish := func(ok bool, action uint32) {
		b.c.SendEvent(false, in.src, 0, b.dnd.atoms.FinishedMsg(in.src, ww.id, ok, action))
		b.c.Flush()
	}
	target, offered := in.conv[in.accepted]
	if !in.entered {
		finish(false, 0)
		return
	}
	if in.accepted == "" || !offered {
		b.app.push(DropEvent{Window: ww.w, Kind: DropLeave, X: in.x, Y: in.y})
		finish(false, 0)
		return
	}
	// This blocks the UI thread like reading the clipboard: Timeout
	// (2 s) for the answer, and Limit (10 s) for a large transfer.
	_, data, err := b.sel.ConvertAt(b.dnd.atoms.Selection, target, m.Time)
	if err != nil {
		b.app.push(DropEvent{Window: ww.w, Kind: DropLeave, X: in.x, Y: in.y})
		finish(false, 0)
		return
	}
	b.app.push(DropEvent{Window: ww.w, Kind: DropDrop, X: in.x, Y: in.y, Mime: in.accepted, Data: data})
	finish(true, b.dropAction(in.action))
}

// acceptDrop tells the drag source which type the window would take.
func (ww *x11Window) acceptDrop(mime string) {
	b := ww.b
	in := &b.dnd.in
	if in.win != ww || !in.entered {
		return
	}
	in.accepted = mime
	b.sendStatus()
}

// --- drags out of the app ---

// startDrag offers data from a drag that began with the button press
// still held in this window.
func (ww *x11Window) startDrag(data map[string][]byte) bool {
	b := ww.b
	d := &b.dnd
	if !d.ok || len(data) == 0 || len(ww.held) == 0 || d.pressWin != ww {
		return false
	}
	if d.out != nil {
		b.dragCancel() // the old drag ends with DragNone
	}
	names := slices.Sorted(func(yield func(string) bool) {
		for m := range data {
			if !yield(m) {
				return
			}
		}
	})
	atoms, err := b.c.InternAtoms(names...)
	if err != nil {
		return false
	}
	byAtom := make(map[uint32][]byte, len(names)+1)
	types := slices.Clone(atoms)
	for i, a := range atoms {
		byAtom[a] = data[names[i]]
	}
	if text, ok := data[x11MimeUTF8]; ok {
		if _, has := data["UTF8_STRING"]; !has {
			if a, err := b.c.InternAtom("UTF8_STRING", false); err == nil {
				byAtom[a] = text
				types = append(types, a)
			}
		}
	}
	if err := b.sel.Offer(d.atoms.Selection, d.pressTime, byAtom); err != nil {
		return false
	}
	src := b.sel.Window()
	if len(types) > 3 {
		b.c.ChangeProperty32(src, d.atoms.TypeList, x11.AtomAtom, types...)
	} else {
		b.c.DeleteProperty(src, d.atoms.TypeList)
	}
	// The drag takes the pointer: what the app thought was held is
	// released, and the pointer leaves, as on Wayland.
	mods := b.keys.mods(b.state)
	for j := len(ww.held) - 1; j >= 0; j-- {
		b.app.push(ButtonEvent{ww.w, ww.held[j], false, d.pressX, d.pressY, mods})
	}
	ww.held = ww.held[:0]
	b.app.push(PointerEvent{ww.w, PointerLeave, d.pressX, d.pressY, mods})
	if b.ptrFocus == ww {
		b.ptrFocus = nil
	}
	d.out = &x11Drag{win: ww, types: types, rootX: d.pressRootX, rootY: d.pressRoY, time: d.pressTime,
		state: b.state, moved: true, inside: ww.inside}
	ww.inside = false
	b.dragUpdate()
	return true
}

// dragging handles a pointer event for the window a drag started from,
// and reports whether it did.
func (b *x11Backend) dragging(ww *x11Window, code uint8, ie x11.InputEvent) bool {
	d := b.dnd.out
	if d == nil || d.win != ww {
		return false
	}
	switch code {
	case x11.EvMotionNotify:
		d.rootX, d.rootY, d.time, d.state, d.moved = ie.RootX, ie.RootY, ie.Time, ie.State, true
	case x11.EvButtonRelease:
		if ie.Detail >= 4 && ie.Detail <= 7 {
			break
		}
		// The drop is where the last position said: motion comes before
		// the release, and a new position now would only wait for
		// another status.
		d.released, d.relTime = true, ie.Time
	case x11.EvEnterNotify:
		d.inside = true
	case x11.EvLeaveNotify:
		d.inside = false
	}
	return true
}

// dragUpdate moves the drag along: it finds the target under the
// pointer, sends positions as the target answers them, and drops when
// the button is up.
func (b *x11Backend) dragUpdate() {
	d := b.dnd.out
	if d == nil || d.dropped {
		return
	}
	a := &b.dnd.atoms
	src := b.sel.Window()
	if d.moved {
		d.moved = false
		tgt, err := b.c.FindDndTarget(d.rootX, d.rootY, a)
		if err != nil {
			tgt = x11.DndTarget{}
		}
		if tgt.Version < 3 {
			tgt = x11.DndTarget{}
		}
		if tgt.Window != d.tgt.Window {
			if d.tgt.Window != 0 {
				b.c.SendEvent(false, d.tgt.Dest, 0, a.LeaveMsg(d.tgt.Window, src))
			}
			d.tgt, d.ver = tgt, min(tgt.Version, x11.DndVersion)
			d.waiting, d.accept, d.action = false, false, 0
			if tgt.Window != 0 {
				b.c.SendEvent(false, tgt.Dest, 0, a.EnterMsg(tgt.Window, src, d.ver, d.types))
			}
		}
		d.posDue = d.tgt.Window != 0
	}
	if d.posDue && !d.waiting {
		action := a.ActionCopy
		if d.state&1 != 0 { // Shift asks for a move
			action = a.ActionMove
		}
		b.c.SendEvent(false, d.tgt.Dest, 0, a.PositionMsg(d.tgt.Window, src, d.rootX, d.rootY, d.time, action))
		d.posDue, d.waiting = false, true
	}
	if d.released {
		switch {
		case d.tgt.Window == 0:
			b.dragEnd(DragNone)
			return
		case d.waiting || d.posDue:
			if d.deadline.IsZero() {
				d.deadline = time.Now().Add(x11DndStatusWait)
			}
		case d.accept:
			b.c.SendEvent(false, d.tgt.Dest, 0, a.DropMsg(d.tgt.Window, src, d.relTime))
			d.dropped = true
			d.deadline = time.Now().Add(x11DndFinishWait)
		default:
			b.c.SendEvent(false, d.tgt.Dest, 0, a.LeaveMsg(d.tgt.Window, src))
			b.dragEnd(DragNone)
			return
		}
	}
	b.c.Flush()
}

// dragReply handles the target's XdndStatus and XdndFinished.
func (b *x11Backend) dragReply(m x11.DndMessage) {
	d := b.dnd.out
	if d == nil || m.From != d.tgt.Window {
		return
	}
	if m.Kind == x11.DndStatus {
		if d.dropped {
			return
		}
		d.waiting, d.accept, d.action = false, m.Accept, m.Action
		b.dragUpdate()
		return
	}
	if !d.dropped {
		return
	}
	ok, action := m.Accept, m.Action
	if d.ver < 5 { // no result in XdndFinished before version 5
		ok, action = d.accept, d.action
	}
	switch {
	case !ok:
		b.dragEnd(DragNone)
	case action == b.dnd.atoms.ActionMove:
		b.dragEnd(DragMove)
	default:
		b.dragEnd(DragCopy)
	}
}

// dragCancel ends the drag without a drop (Escape).
func (b *x11Backend) dragCancel() {
	d := b.dnd.out
	if d == nil {
		return
	}
	if d.tgt.Window != 0 && !d.dropped {
		b.c.SendEvent(false, d.tgt.Dest, 0, b.dnd.atoms.LeaveMsg(d.tgt.Window, b.sel.Window()))
		b.c.Flush()
	}
	b.dragEnd(DragNone)
}

// dragEnd ends the app's drag and reports how.
func (b *x11Backend) dragEnd(a DragAction) {
	d := b.dnd.out
	if d == nil {
		return
	}
	b.dnd.out = nil
	b.sel.Withdraw()
	ww := d.win
	if b.windows[ww.id] != ww {
		return // closed meanwhile
	}
	b.app.push(DragEndEvent{Window: ww.w, Action: a})
	if d.inside {
		// The pointer is back over the window it left at the start.
		s := ww.w.scale
		x, y := float64(int(d.rootX)-ww.orgX)/s, float64(int(d.rootY)-ww.orgY)/s
		ww.inside = true
		b.ptrFocus = ww
		b.app.push(PointerEvent{ww.w, PointerEnter, x, y, b.keys.mods(d.state)})
	}
}

// dndIdle does what waits for the app or for time: the status of a
// drop the app has now seen, the next step of the app's drag, and the
// end of a drag whose target stopped answering.
func (b *x11Backend) dndIdle() {
	if !b.dnd.ok {
		return
	}
	if b.dnd.in.statusDue {
		b.sendStatus()
	}
	d := b.dnd.out
	if d == nil {
		return
	}
	b.dragUpdate()
	if d = b.dnd.out; d != nil && !d.deadline.IsZero() && !time.Now().Before(d.deadline) {
		if d.dropped {
			b.dragEnd(DragNone)
		} else {
			b.dragCancel()
		}
	}
}

// dndDeadline is when dndIdle must run next for the app's drag.
func (b *x11Backend) dndDeadline() (time.Time, bool) {
	if d := b.dnd.out; d != nil && !d.deadline.IsZero() {
		return d.deadline, true
	}
	return time.Time{}, false
}

// dndClosed forgets drags that involve a window being closed.
func (b *x11Backend) dndClosed(ww *x11Window) {
	if b.dnd.in.win == ww {
		b.dnd.in = x11DropIn{}
	}
	if d := b.dnd.out; d != nil && d.win == ww {
		b.dragCancel() // dragEnd sends nothing for a closed window
	}
	if b.dnd.pressWin == ww {
		b.dnd.pressWin = nil
	}
}
