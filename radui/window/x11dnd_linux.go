//go:build linux

package window

import (
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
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

// The waits of the app's drags; variables so that tests can shorten
// them.
var (
	// x11DndStatusWait is how long a drag waits after the button is
	// released for the target's answer to its last position.
	x11DndStatusWait = 2 * time.Second
	// x11DndFinishWait is how long a drag waits for XdndFinished after
	// the drop before it ends for the app with DragNone. The offer
	// stays served after that, until the next drag, for a target still
	// reading a large transfer or asking the user.
	x11DndFinishWait = 10 * time.Second
	// x11DropGoneWait is how long another client's drag over the app
	// lives after a pointer event reached one of the app's windows
	// without any XDND message from the source since (dropPointer).
	x11DropGoneWait = time.Second
)

const (
	// x11MaxAtomNames bounds the atom name cache.
	x11MaxAtomNames = 4096
	x11MimeUTF8     = "text/plain;charset=utf-8"
)

// x11Release is what a late StartDrag needs to know of a release
// (dnd_late.go): the event, and the time of the press it ended.
type x11Release struct {
	ie        x11.InputEvent
	pressTime uint32
}

// x11Dnd is the backend's drag-and-drop state.
type x11Dnd struct {
	ok    bool // set up; needs the selection window
	atoms x11.DndAtoms
	names map[uint32]string
	in    x11DropIn
	out   *x11Drag

	// The latest button press: drags start from it.
	pressTime              uint32
	pressButton            uint8
	pressRootX, pressRootY int16
	pressWin               *x11Window
	// pressGrabbed: an active pointer grab (a popup's) was held when
	// the implicit grab of the buttons now down would have begun, or was
	// taken since. The server then has no implicit grab to end at the
	// release, even once the popup's grab is gone (N20 of #76 comment
	// 6486).
	pressGrabbed bool

	// escKey is the key code of the Escape press that cancelled a drag,
	// whose auto-repeat presses and release are not reported either; 0
	// when none. See escKeymap.
	escKey uint8
}

// escKeymap runs at every KeymapNotify, which the server sends right
// after each FocusIn (and EnterNotify) on the app's top-level windows.
// The release of the Escape that cancelled a drag may have gone to
// another client with the focus, and without it the next Escape would be
// taken for it and swallowed (N10 of #47 comment 6430). The key may also
// still be held, with the focus moved to another of the app's windows,
// and then its auto-repeat presses must still be swallowed (N16 of #47
// comment 6444). So escKey is cleared only when the server says the key
// is up. The KeymapNotify holds the key state of when the focus came,
// not of when the app gets to the event: a QueryKeymap then, as before,
// saw a new Escape pressed while the app was busy as the old one still
// held, and swallowed it (N19 of #76 comment 6486). If the key was up
// then, its release came before, so it was either reported to the app
// (which cleared escKey) or went elsewhere.
func (b *x11Backend) escKeymap(keys [32]byte) {
	if kc := b.dnd.escKey; kc != 0 && keys[kc/8]&(1<<(kc%8)) == 0 {
		b.dnd.escKey = 0
	}
}

// x11DropIn is a drag from any client over one of the app's windows.
type x11DropIn struct {
	win      *x11Window // nil when no drag is over the app
	src      uint32
	mimes    []string
	conv     map[string]uint32 // MIME type to the target to ask for
	entered  bool              // DropEnter was pushed
	accepted string
	move     bool   // accepted with AcceptDropMove
	action   uint32 // the action the source asked for last
	x, y     float64
	// mods are the modifiers held at the last position, when modsKnown.
	mods      Mods
	modsKnown bool

	statusDue  bool // a position has had no XdndStatus yet
	sent       bool // a status was sent for this drag
	sentAccept bool
	sentAction uint32

	// goneAt, when set, is when the drag ends unless its source sends
	// an XDND message first (dropPointer).
	goneAt time.Time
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
	byButton     bool // the drag's press was of button 1 to 3: the state bits tell whether it is up
	moved        bool // the pointer moved since the target was looked up
	posDue       bool // a position is to be sent
	waiting      bool // a position is out without its XdndStatus
	accept       bool
	action       uint32

	// released: the button is up. From then on the pointer is the
	// app's again and the drag only waits for the target. relX and relY
	// are where it went up, for DragEndEvent.
	released   bool
	relX, relY int16
	relTime    uint32
	dropped    bool
	deadline   time.Time
	// ungrabDue: the button went up outside win with no popup grab
	// held, so the server sends win one LeaveNotify for the end of the
	// press's implicit grab; it is not the app's (it had its
	// PointerLeave at the start).
	ungrabDue bool
	inside    bool // the pointer is in win, from its crossing events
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
func (b *x11Backend) dndPress(ww *x11Window, ie x11.InputEvent) {
	d := &b.dnd
	d.pressTime, d.pressButton, d.pressRootX, d.pressRootY = ie.Time, ie.Detail, ie.RootX, ie.RootY
	d.pressWin = ww
	if ie.State&x11ButtonMask == 0 && !b.extraHeld(ie.Detail) {
		// No button was down before this one: its implicit grab begins
		// now, unless the app holds the pointer.
		d.pressGrabbed = b.ptrGrab
	} else if b.ptrGrab {
		d.pressGrabbed = true
	}
}

// dndUp records the release of the last button held in ww, whose
// ButtonEvent was just queued.
func (b *x11Backend) dndUp(ww *x11Window, ie x11.InputEvent) {
	ww.ups.add(b.app, true, x11Release{ie, b.dnd.pressTime})
}

// extraHeld reports whether a button the core state does not carry
// (8 and up: back, forward and others) is held in one of the app's
// windows, other than the press of button just recorded. The core state,
// and XI2's CoreState, hold buttons 1 to 5 only, so without this a press
// of button 1 while button 8 is held would look like the start of the
// implicit grab (N23 of #76 comment 6520).
func (b *x11Backend) extraHeld(button uint8) bool {
	n := 0
	for _, ww := range b.windows {
		for _, h := range ww.held {
			if h == ButtonBack || h == ButtonForward || h == ButtonOther {
				n++
			}
		}
	}
	if button >= 8 {
		n-- // the press being recorded, already in held
	}
	return n > 0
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
	b.dnd.in = x11DropIn{win: ww, src: m.From, mimes: mimes, conv: conv}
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
	in.goneAt = time.Time{} // the source is alive
	in.mods, in.modsKnown = b.pointerMods()
	ev := DropEvent{Window: ww.w, Kind: DropMove, X: in.x, Y: in.y, Mods: in.mods, ModsKnown: in.modsKnown}
	if !in.entered {
		in.entered = true
		ev.Kind, ev.Mimes = DropEnter, slices.Clone(in.mimes)
	}
	b.app.push(ev)
}

// pointerMods asks the server which modifiers are held: a drag's source
// does not say, and the window under it has no keyboard.
func (b *x11Backend) pointerMods() (Mods, bool) {
	_, _, state, err := b.c.QueryPointer(b.scr.Root)
	if err != nil {
		return 0, false
	}
	return b.keys.mods(state), true
}

// dropPointer notes a pointer event that reached one of the app's
// windows while another client's drag is over the app. A source that
// holds an explicit pointer grab for the whole drag (GTK, Qt) lets none
// through, so the event may mean the source is gone without an
// XdndLeave (it died, or lost its grab). It is no proof, though: a
// source that rides the implicit grab of its press (the app's own
// StartDrag does) loses the grab in the server when the button goes up,
// and motion reaches the window under the pointer before the source has
// read its release and sent XdndDrop (B3 of #47 comment 6430). So the
// event only starts a wait of x11DropGoneWait, which any XdndPosition,
// XdndDrop, XdndLeave or XdndEnter from the source ends; dropExpired ends
// the drag with a DropLeave when the wait runs out. Later pointer events
// do not push the deadline back. Crossing events that come with a grab
// or an ungrab are not taken as a sign at all.
//
// The source window's DestroyNotify is not used: selecting it would
// replace the event mask the selection code may hold on that same
// window (PropertyChange on a requestor during an INCR transfer).
func (b *x11Backend) dropPointer(code uint8, ie x11.InputEvent) {
	in := &b.dnd.in
	if in.win == nil || in.src == b.sel.Window() || !in.goneAt.IsZero() {
		return // none, the app's own drag (which has the pointer), or waiting already
	}
	switch code {
	case x11.EvMotionNotify, x11.EvButtonPress:
	case x11.EvEnterNotify:
		if ie.Mode != 0 {
			return
		}
	default:
		return
	}
	in.goneAt = time.Now().Add(x11DropGoneWait)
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
// for one and the app lets it, else a copy. The source of a move deletes
// its data (#285).
func (b *x11Backend) dropAction(in *x11DropIn) uint32 {
	if in.move && in.action == b.dnd.atoms.ActionMove {
		return in.action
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
		action = b.dropAction(in)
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
	finish := func(ok bool, action uint32) {
		b.c.SendEvent(false, m.From, 0, b.dnd.atoms.FinishedMsg(m.From, ww.id, ok, action))
		b.c.Flush()
	}
	if in.win != ww || in.src != m.From {
		// A drop of a drag the app is not following (it gave it up, see
		// dropPointer): refuse it, so the source does not wait.
		finish(false, 0)
		return
	}
	b.dnd.in = x11DropIn{}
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
	// A key held at the last position, or still held, was held at the
	// release: a source need not send a position when only the keys
	// change, and a copy taken for a move loses the original. Asked
	// before the wait below.
	mods, known := b.pointerMods()
	mods, known = mods|in.mods, known || in.modsKnown
	// This waits on the UI thread like reading the clipboard, under one
	// clock: Timeout (2 s) after the source's last answer, Limit (10 s)
	// in all. Meanwhile x11.Selections serves selection requests (the
	// app's own drag, when it drops on itself) and pumpWaiting answers
	// pings and repaints; everything else, input and XDND messages too,
	// stays queued in order for the next dispatch.
	_, data, err := b.sel.ConvertAt(b.dnd.atoms.Selection, target, m.Time)
	if err != nil {
		b.app.push(DropEvent{Window: ww.w, Kind: DropLeave, X: in.x, Y: in.y})
		finish(false, 0)
		return
	}
	ev := DropEvent{Window: ww.w, Kind: DropDrop, X: in.x, Y: in.y, Mime: in.accepted, Data: data, Action: DragCopy, Mods: mods, ModsKnown: known}
	action := b.dropAction(&in)
	if action == b.dnd.atoms.ActionMove {
		ev.Action = DragMove
		b.app.finishMove(ev, func(ok bool) {
			if !ok {
				action = 0
			}
			finish(ok, action)
		})
		return
	}
	b.app.push(ev)
	finish(true, action)
}

// acceptDrop tells the drag source which type the window would take, and
// whether it may be moved.
func (ww *x11Window) acceptDrop(mime string, move bool) {
	b := ww.b
	in := &b.dnd.in
	if in.win != ww || !in.entered {
		return
	}
	in.accepted, in.move = mime, move
	b.sendStatus()
}

// --- drags out of the app ---

// startDrag offers data from a drag that began with a button press in
// this window: the one still held, or the one whose release the app was
// not given yet.
func (ww *x11Window) startDrag(data map[string][]byte) bool {
	b := ww.b
	d := &b.dnd
	if !d.ok || len(data) == 0 {
		return false
	}
	// up: the button went up before the app was given the move it starts
	// the drag from (dnd_late.go), and may be down again. The drag is
	// dropped where it went up.
	up, pressTime := ww.ups.next(b.app), d.pressTime
	switch {
	case up == nil:
		if d.pressWin != ww || len(ww.held) == 0 {
			return false
		}
	case !up.drag:
		return false
	default:
		pressTime = up.at.pressTime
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
	if err := b.sel.Offer(d.atoms.Selection, pressTime, byAtom); err != nil {
		return false
	}
	src := b.sel.Window()
	if len(types) > 3 {
		b.c.ChangeProperty32(src, d.atoms.TypeList, x11.AtomAtom, types...)
	} else {
		b.c.DeleteProperty(src, d.atoms.TypeList)
	}
	if up != nil {
		// The pointer is the app's again, and its release and leave are
		// queued: only the target is still to be asked.
		up.drag = false
		ie := up.at.ie
		d.out = &x11Drag{win: ww, types: types, rootX: ie.RootX, rootY: ie.RootY, time: ie.Time,
			state: ie.State, moved: true}
		b.dragReleased(ie)
		b.dragUpdate()
		return true
	}
	// The drag starts where the pointer is now, which may be past the
	// press (N4 of #47 comment 6411); the press is the fallback.
	rx, ry, state := d.pressRootX, d.pressRootY, b.state
	if qx, qy, qs, err := b.c.QueryPointer(b.scr.Root); err == nil {
		rx, ry, state = qx, qy, qs
	}
	// The drag takes the pointer: what the app thought was held is
	// released, and the pointer leaves, as on Wayland.
	x, y := ww.fromRoot(rx, ry)
	mods := b.keys.mods(state)
	for j := len(ww.held) - 1; j >= 0; j-- {
		b.app.push(ButtonEvent{ww.w, ww.held[j], false, x, y, mods})
	}
	ww.held = ww.held[:0]
	ww.ups.add(b.app, false, x11Release{})
	b.app.push(PointerEvent{ww.w, PointerLeave, x, y, mods})
	if b.ptrFocus == ww {
		b.ptrFocus = nil
	}
	d.out = &x11Drag{win: ww, types: types, rootX: rx, rootY: ry, time: pressTime,
		state: state, byButton: d.pressButton >= 1 && d.pressButton <= 3, moved: true, inside: ww.inside}
	ww.inside = false
	b.dragUpdate()
	return true
}

// fromRoot turns a root position into the window's logical position,
// from the window's root origin as last seen.
func (ww *x11Window) fromRoot(rx, ry int16) (float64, float64) {
	return ww.pos(x11.InputEvent{X: int16(int(rx) - ww.orgX), Y: int16(int(ry) - ww.orgY)})
}

const (
	// x11ButtonMask is the state bits of buttons 1 to 5.
	x11ButtonMask = 0x1f00
	// x11Buttons123 is the state bits of buttons 1 to 3.
	x11Buttons123 = 0x700
)

// dndPointer handles what drag and drop does with a pointer event that
// reached ww, and reports whether the event is done with. It runs before
// the popup grab's rules (skipPointer), so a drag started in a popup
// that holds the pointer grab sees the motion outside the popup too.
func (b *x11Backend) dndPointer(ww *x11Window, code uint8, ie x11.InputEvent) bool {
	if !b.dnd.ok {
		return false
	}
	b.dropPointer(code, ie)
	return b.dragging(ww, code, ie)
}

// dragging handles a pointer event during the app's drag, and reports
// whether it did. Until the button is up, the drag takes the motion and
// the release from any of the app's windows (the source window has the
// pointer through the press's implicit grab, a grabbing popup through
// its own grab) and the source window's crossing events. After the
// release, the pointer is the app's again; only the crossing events of
// the implicit grab's end are dropped.
func (b *x11Backend) dragging(ww *x11Window, code uint8, ie x11.InputEvent) bool {
	d := b.dnd.out
	if d == nil {
		return false
	}
	ww.orgX, ww.orgY = int(ie.RootX)-int(ie.X), int(ie.RootY)-int(ie.Y)
	crossing := code == x11.EvEnterNotify || code == x11.EvLeaveNotify
	if d.released {
		// The end of the press's grab, when the button went up outside
		// the window: the app already had a PointerLeave at the start.
		// Only that one event: a later ungrab crossing (one of the
		// app's popups closing) is the app's.
		if d.ungrabDue && ww == d.win && crossing && ie.Mode == 2 {
			d.ungrabDue = false
			return true
		}
		return false
	}
	if crossing && ww != d.win {
		return false
	}
	switch code {
	case x11.EvMotionNotify, x11.EvEnterNotify, x11.EvLeaveNotify:
		if code == x11.EvEnterNotify {
			d.inside = true
		} else if code == x11.EvLeaveNotify {
			d.inside = false
		}
		if d.byButton && ie.State&x11ButtonMask == 0 {
			// The button is up, yet no release came: the grab ended
			// without one (a VT switch, or the window was unmapped for
			// a moment). Take it as the release.
			b.dragReleased(ie)
			break
		}
		if code == x11.EvMotionNotify {
			d.rootX, d.rootY, d.time, d.state, d.moved = ie.RootX, ie.RootY, ie.Time, ie.State, true
		}
	case x11.EvButtonRelease:
		if ie.Detail >= 4 && ie.Detail <= 7 {
			break
		}
		if ie.State&^(0x80<<ie.Detail)&x11Buttons123 != 0 {
			// Another of buttons 1 to 3 is still down, so the implicit
			// grab goes on. This does not use the drag's own button,
			// which is the latest press and may be one released before
			// the drag started (N15 of #47 comment 6444).
			break
		}
		// A popup's pointer grab (an active grab) leaves no implicit
		// grab to end, so no ungrab crossing comes for the release
		// (N17 of #47 comment 6444). Nor does one that was held at the
		// press or taken since and has ended during the drag (a popup
		// dismissed on a FocusOut): the server does not give the
		// implicit grab back (N20 of #76 comment 6486).
		d.ungrabDue = !d.inside && !b.ptrGrab && !b.dnd.pressGrabbed
		// The drop is where the last motion said: motion comes before
		// the release, and none after it moves the drag (dragging no
		// longer takes it).
		b.dragReleased(ie)
	case x11.EvButtonPress:
		// Another button while dragging: not the app's.
	}
	return true
}

// dragReleased ends the pointer's part of the drag: the app gets the
// pointer back now, as on Wayland, and the drag goes on only to wait for
// the target (dragUpdate, dragReply).
func (b *x11Backend) dragReleased(ie x11.InputEvent) {
	d := b.dnd.out
	d.released, d.relTime = true, ie.Time
	d.relX, d.relY = ie.RootX, ie.RootY
	ww := d.win
	b.endHeldGrab(ww)
	if !d.inside || b.windows[ww.id] != ww {
		return
	}
	x, y := ww.fromRoot(ie.RootX, ie.RootY)
	ww.inside = true
	b.ptrFocus = ww
	b.applyCursor(ww)
	b.app.push(PointerEvent{ww.w, PointerEnter, x, y, b.keys.mods(ie.State)})
}

// dndUnmapped cancels the app's drag when the window it started from is
// unmapped before the button is up: the press's grab ends with it, and
// the release goes to another client.
func (b *x11Backend) dndUnmapped(ww *x11Window) {
	if d := b.dnd.out; d != nil && d.win == ww && !d.released {
		d.inside = false
		b.dragCancel()
	}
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
			b.dragEnd(DragNone, false)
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
			b.dragEnd(DragNone, false)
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
		b.dragEnd(DragNone, false)
	case action == b.dnd.atoms.ActionMove:
		b.dragEnd(DragMove, false)
	default:
		b.dragEnd(DragCopy, false)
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
	b.dragEnd(DragNone, false)
}

// dragEnd ends the app's drag and reports how. The offer is withdrawn
// unless keep is set.
func (b *x11Backend) dragEnd(a DragAction, keep bool) {
	d := b.dnd.out
	if d == nil {
		return
	}
	b.dnd.out = nil
	if !keep {
		b.sel.Withdraw()
	}
	ww := d.win
	if b.windows[ww.id] != ww {
		return // closed meanwhile
	}
	// A drag the user let go of was dropped, even when the target then
	// stopped answering; one that ends with the button held was
	// cancelled (Escape, or the window unmapped).
	end := DragEndEvent{Window: ww.w, Action: a, Kind: DragEndCancelled, ScreenKnown: true}
	px, py := d.rootX, d.rootY // the pointer's last root position
	if d.released {
		end.Kind, px, py = DragEndDropped, d.relX, d.relY
	}
	s := ww.w.scale
	end.ScreenX = int(math.Round(float64(px) / s))
	end.ScreenY = int(math.Round(float64(py) / s))
	b.app.push(end)
	if d.inside && !d.released {
		// Cancelled with the button still held, over the window it left
		// at the start.
		x, y := ww.fromRoot(d.rootX, d.rootY)
		ww.inside = true
		b.ptrFocus = ww
		b.app.push(PointerEvent{ww.w, PointerEnter, x, y, b.keys.mods(d.state)})
	}
}

// dndIdle does what waits for the app or for time: the status of a
// drop the app has now seen, the next step of the app's drag, and the
// end of a drag whose target stopped answering. The end of another
// client's drag whose source stopped sending is dropExpired.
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
			// The target may still be reading a large transfer or
			// asking the user: it can go on reading until the next drag
			// (N5 of #47 comment 6411).
			b.dragEnd(DragNone, true)
		} else {
			b.dragCancel()
		}
	}
}

// dropExpired ends another client's drag over the app when no XDND
// message came from its source within x11DropGoneWait of a pointer
// event (dropPointer). The backend calls it only after it has read and
// dispatched what is queued in the socket, so a source message that
// came in while the app was busy for longer than the wait (a slow event
// handler or frame) still counts (S4 of #47 comment 6444).
//
// What was read is not always all that is queued: Conn.Wait stops once
// its packet channel is empty for a moment, and after a backlog larger
// than the channel (a fast mouse's motion during a stall) the reader
// refills it one packet at a time, so the source's message may still be
// in the socket. So once the deadline has passed, a round trip reads
// every event the server sent before its reply, they are dispatched,
// and only then is the deadline checked again (S5 of #76 comment 6486).
// It costs one round trip, only when the deadline has run out.
func (b *x11Backend) dropExpired() {
	expired := func() bool {
		in := &b.dnd.in
		return in.win != nil && !in.goneAt.IsZero() && !time.Now().Before(in.goneAt)
	}
	if !expired() {
		return
	}
	if b.c.Sync() == nil && b.c.Pending() {
		b.dispatch(b.c.Events())
	}
	if expired() {
		b.dropGone()
	}
}

// dndDeadline is when dndIdle must run next: for the app's drag, or for
// another client's drag whose source may be gone.
func (b *x11Backend) dndDeadline() (time.Time, bool) {
	var t time.Time
	if d := b.dnd.out; d != nil {
		t = d.deadline
	}
	if in := &b.dnd.in; in.win != nil && !in.goneAt.IsZero() && (t.IsZero() || in.goneAt.Before(t)) {
		t = in.goneAt
	}
	return t, !t.IsZero()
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
	ww.ups = nil
}
