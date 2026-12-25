//go:build linux

package window

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// errDropAction is a drop with an action the app did not agree to.
var errDropAction = errors.New("window: drop without an accepted action")

// errDropEmpty is a move of nothing.
var errDropEmpty = errors.New("window: the source of a move sent no data")

// dropStall is how long the source of a drop may send nothing before the
// drop fails, as for RequestClipboard. Tests shorten it.
var dropStall = DefaultClipboardStall

type dndState struct {
	offer    *wayland.DataOffer
	serial   uint32
	win      *wlWindow
	entered  bool // DropEnter was pushed; not while win waits for a drop
	accepted string
	move     bool // accepted with AcceptDropMove
	x, y     float64

	drops []*wlDrop // let go, with data still to come: one per window

	src    *wayland.DataSource // our own drag, if any
	srcWin *wlWindow
	// srcSerial is the serial of the press that src began with.
	srcSerial uint32
}

// wlDrop is a drop whose data a goroutine is reading, so that the app
// goes on whatever the source does (#392). The rest is as it was when the
// user let go, and belongs to the app's goroutine.
type wlDrop struct {
	offer *wayland.DataOffer
	win   *wlWindow
	mime  string
	move  bool
	x, y  float64
	// mods were held at the release, when modsKnown.
	mods      Mods
	modsKnown bool
	since     time.Time
	cancel    context.CancelFunc
	// settled is set once the compositor has seen all we sent before the
	// drop, so that offer.Action is its last word.
	settled bool

	// data and err may be read once done is set.
	data []byte
	err  error
	done atomic.Bool
}

func (b *wlBackend) setupDnD(dev *wayland.DataDevice) {
	d := &b.clip.dnd
	pos := func(ww *wlWindow, x, y wayland.Fixed) (float64, float64) {
		m, t := float64(ww.marginW()), float64(ww.titleH())
		return x.Float() - m, y.Float() - m - t
	}
	dev.OnEnter = func(serial, surf uint32, x, y wayland.Fixed, o *wayland.DataOffer) {
		if d.offer != nil && d.offer != o && d.offer != b.clip.offer {
			d.offer.Destroy()
		}
		ww := b.windows[surf]
		if o == nil {
			d.offer, d.win = nil, nil
			return
		}
		if ww == nil || ww.roleless() {
			// Sent before the compositor knew that the window is gone.
			d.offer, d.win = o, nil
			o.Accept(serial, "")
			return
		}
		d.offer, d.serial, d.win, d.accepted, d.move = o, serial, ww, "", false
		d.entered = false
		d.x, d.y = pos(ww, x, y)
		o.Accept(serial, "")
		b.dropEnter()
	}
	dev.OnMotion = func(_ uint32, x, y wayland.Fixed) {
		if d.win == nil {
			return
		}
		d.x, d.y = pos(d.win, x, y)
		if !d.entered {
			b.dropEnter()
			return
		}
		b.pushDropMove()
	}
	dev.OnLeave = func() {
		if d.win != nil && d.entered {
			b.app.push(DropEvent{Window: d.win.w, Kind: DropLeave, X: d.x, Y: d.y})
		}
		if d.offer != nil && d.offer != b.clip.offer {
			d.offer.Destroy()
		}
		d.offer, d.win = nil, nil
	}
	dev.OnDrop = func() {
		o, ww, mime, move := d.offer, d.win, d.accepted, d.move
		d.offer, d.win = nil, nil
		if o == nil {
			return
		}
		if ww == nil { // closed under the drag (dndClosed)
			if o != b.clip.offer {
				o.Destroy()
			}
			return
		}
		if mime == "" {
			if d.entered {
				b.app.push(DropEvent{Window: ww.w, Kind: DropLeave, X: d.x, Y: d.y})
			}
			o.Destroy()
			return
		}
		l := &wlDrop{offer: o, win: ww, mime: mime, move: move, x: d.x, y: d.y}
		l.mods, l.modsKnown = b.dropMods()
		b.readDrop(l)
	}
}

// dropMods returns the modifiers held, known only while the keyboard is on
// one of the app's windows: the compositor tells nobody else.
func (b *wlBackend) dropMods() (Mods, bool) {
	if b.kbFocus == nil {
		return 0, false
	}
	return b.mods, true
}

// pushDropMove tells the window under the drag where it is and what is held.
func (b *wlBackend) pushDropMove() {
	d := &b.clip.dnd
	ev := DropEvent{Window: d.win.w, Kind: DropMove, X: d.x, Y: d.y}
	ev.Mods, ev.ModsKnown = b.dropMods()
	b.app.push(ev)
}

// dropEnter tells the app of the drag over d.win, unless a drop on that
// window still waits for its data: the app could not tell the two apart.
// The drag is then kept from the app, and refused, until the wait ends;
// one that has lasted for lateDropHold is given up for it, as on Windows.
func (b *wlBackend) dropEnter() {
	d := &b.clip.dnd
	if d.win == nil || d.offer == nil || d.entered {
		return
	}
	if i := slices.IndexFunc(d.drops, func(l *wlDrop) bool { return l.win == d.win }); i >= 0 {
		l := d.drops[i]
		if time.Since(l.since) < lateDropHold {
			return
		}
		d.drops = slices.Delete(d.drops, i, i+1)
		b.dropFailed(l)
	}
	d.entered = true
	ev := DropEvent{Window: d.win.w, Kind: DropEnter, X: d.x, Y: d.y, Mimes: slices.Clone(d.offer.Mimes)}
	ev.Mods, ev.ModsKnown = b.dropMods()
	b.app.push(ev)
}

// readDrop asks for l's data and has a goroutine read it. dropsDone takes
// it from there.
func (b *wlBackend) readDrop(l *wlDrop) {
	f, err := receivePipe(func(fd int) error { return l.offer.Receive(l.mime, fd) })
	if err != nil {
		b.dropFailed(l)
		return
	}
	cb, err := b.display.Sync()
	if err != nil {
		f.Close()
		b.dropFailed(l)
		return
	}
	cb.OnDone = func(uint32) { l.settled = true }
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel, l.since = cancel, time.Now()
	b.clip.dnd.drops = append(b.clip.dnd.drops, l)
	b.app.push(DropEvent{Window: l.win.w, Kind: DropMove, X: l.x, Y: l.y, Released: true, Mods: l.mods, ModsKnown: l.modsKnown})
	stall := dropStall // read here, not in the goroutine: tests set it
	go func() {
		l.data, l.err = readStalling(ctx, f, maxReceive, stall)
		l.done.Store(true)
		b.wake()
	}()
}

// dropFailed ends a drop that gives the app nothing. There is no finish:
// it says that the drop worked, and the source of a move then deletes its
// data. Destroy alone cancels the drag.
func (b *wlBackend) dropFailed(l *wlDrop) {
	if l.cancel != nil {
		l.cancel()
	}
	b.app.push(DropEvent{Window: l.win.w, Kind: DropLeave, X: l.x, Y: l.y})
	l.offer.Destroy()
}

// dropsDone gives the app the drops whose data has come.
func (b *wlBackend) dropsDone() {
	d := &b.clip.dnd
	for i := 0; i < len(d.drops); {
		l := d.drops[i]
		if !l.settled || !l.done.Load() {
			i++
			continue
		}
		d.drops = slices.Delete(d.drops, i, i+1)
		b.dropDone(l)
		if d.win == l.win {
			b.dropEnter() // a drag that came over the window meanwhile
		}
	}
}

// dropDone ends a drop whose data was read, or failed to come.
func (b *wlBackend) dropDone(l *wlDrop) {
	o, err := l.offer, l.err
	// The compositor sends no drop without an action, and to finish one
	// would be a protocol error. It may have chosen a move just before
	// the app took back its word that it takes one.
	if o.Version() >= 3 && (o.Action == wayland.DndNone || o.Action == wayland.DndMove && !l.move) {
		err = errDropAction
	}
	if err == nil && len(l.data) == 0 && o.Action == wayland.DndMove {
		err = errDropEmpty // the source may have failed; it keeps what it has
	}
	if err != nil {
		b.dropFailed(l)
		return
	}
	l.cancel()
	ev := DropEvent{Window: l.win.w, Kind: DropDrop, X: l.x, Y: l.y, Mime: l.mime, Data: l.data, Action: DragCopy, Mods: l.mods, ModsKnown: l.modsKnown}
	if o.Action == wayland.DndMove {
		ev.Action = DragMove
		b.app.finishMove(ev, func(ok bool) {
			if ok {
				o.Finish()
			}
			o.Destroy()
		})
		return
	}
	b.app.push(ev)
	o.Finish()
	o.Destroy()
}

// dndClosed forgets ww's part in drag and drop when it closes (#162), as
// the X11 and macOS backends do: a drag over it is dropped, so that no
// DropEvent comes for the closed window, and the app's own drag out of
// it is cancelled with no DragEndEvent. A drop on it that waits for its
// data fails, so that its source keeps what it has. Destroying the
// source makes the compositor cancel the drag.
func (b *wlBackend) dndClosed(ww *wlWindow) {
	d := &b.clip.dnd
	b.dndRefuse(ww)
	d.drops = slices.DeleteFunc(d.drops, func(l *wlDrop) bool {
		if l.win != ww {
			return false
		}
		l.cancel()
		l.offer.Destroy() // unfinished: the source is told that it failed
		return true
	})
	if d.srcWin == ww {
		if d.src != nil {
			d.src.Destroy()
		}
		d.src, d.srcWin = nil, nil
	}
}

// dndRefuse ends a drag's stay over ww, which goes off the screen. The offer
// stays until the drag leaves or is dropped: with it destroyed, KWin took
// what the window had accepted last as the answer to a drop there, and the
// source never heard of the end.
func (b *wlBackend) dndRefuse(ww *wlWindow) {
	d := &b.clip.dnd
	if d.win != ww {
		return
	}
	if d.offer != nil {
		d.offer.Accept(d.serial, "")
		d.offer.SetActions(wayland.DndNone, wayland.DndNone)
	}
	d.win, d.accepted, d.entered = nil, "", false
}

// letGo ends what the pointer does in ww, which is about to be hidden or
// dismissed, as a leave does. KWin may send neither a leave nor the release
// of a button held there, and it gives a window it has hidden the drop of a
// drag that was over it.
func (ww *wlWindow) letGo() {
	b := ww.b
	if b.finger.win == ww {
		b.endFingerScroll()
	}
	ww.pointerLeft()
	if d := &b.clip.dnd; d.win == ww && d.entered {
		b.app.push(DropEvent{Window: ww.w, Kind: DropLeave, X: d.x, Y: d.y})
	}
	b.dndRefuse(ww)
}

// acceptDrop tells the drag source which type the window would take, and
// whether it may be moved. The compositor may choose any action named
// here, and the source of a move deletes its data, so a move is named only
// when the app asked for it (#285).
func (ww *wlWindow) acceptDrop(mime string, move bool) {
	d := &ww.b.clip.dnd
	if d.offer == nil || d.win != ww || !d.entered {
		return
	}
	if !slices.Contains(d.offer.Mimes, mime) {
		mime = "" // it would come empty, and a move would delete the original (#339)
	}
	move = move && mime != ""
	if d.accepted == mime && d.move == move {
		return
	}
	d.accepted, d.move = mime, move
	d.offer.Accept(d.serial, mime)
	switch {
	case mime == "":
		d.offer.SetActions(wayland.DndNone, wayland.DndNone)
	case move:
		d.offer.SetActions(wayland.DndCopy|wayland.DndMove, wayland.DndCopy)
	default:
		d.offer.SetActions(wayland.DndCopy, wayland.DndCopy)
	}
}

// dragging reports whether the drag of the last button press goes on, as far
// as the app knows. The pointer is the compositor's then. A popup must not
// grab it with that press: wlroots gives it the grab, forgets the drag and
// tells its source nothing, so that DragEndEvent never came.
func (b *wlBackend) dragging() bool {
	d := &b.clip.dnd
	return d.src != nil && d.srcSerial == b.pressSerial
}

// startDrag offers data from a drag that began with the last button
// press in this window. The button must be held still: the compositor
// ignores start_drag for a press that is over, without cancelling the
// source, and the DragEndEvent would never come (#172). Unlike on X11 and
// Windows the drop cannot be made up for: only the compositor knows
// which surface is under the pointer.
func (ww *wlWindow) startDrag(data map[string][]byte) bool {
	b := ww.b
	if b.dataMgr == nil || b.clip.dev == nil || len(data) == 0 || b.pressSerial == 0 || ww.grab == 0 {
		return false
	}
	d := &b.clip.dnd
	if d.src != nil {
		// The old drag ends with DragNone, as on X11: its target never
		// answered the drop, or the compositor never began it.
		d.src.OnCancelled()
	}
	src, err := b.dataMgr.CreateDataSource()
	if err != nil {
		return false
	}
	// Sorted, as on the other platforms: a target that knows none of the
	// types takes the first (#313).
	for _, m := range slices.Sorted(maps.Keys(data)) {
		src.Offer(m)
	}
	src.SetActions(wayland.DndCopy | wayland.DndMove)
	var action uint32
	// dropped: the compositor sent dnd_drop_performed, so the user let
	// go of the drag. A cancel without it may be Escape or a drop that
	// no client took (compositors differ), so it is DragEndUnknown.
	dropped := false
	end := func(done bool) {
		if d.src != src {
			return
		}
		d.src = nil
		src.Destroy()
		a := DragNone
		if done {
			switch action {
			case wayland.DndMove:
				a = DragMove
			default:
				a = DragCopy
			}
		}
		k := DragEndUnknown
		if done || dropped {
			k = DragEndDropped
		}
		b.app.push(DragEndEvent{Window: ww.w, Action: a, Kind: k})
	}
	src.OnSend = func(mime string, fd int) { serve(fd, string(data[mime])) }
	src.OnAction = func(a uint32) { action = a }
	src.OnCancelled = func() { end(false) }
	src.OnFinished = func() { end(true) }
	src.OnDropped = func() {
		dropped = true
		if src.Version() < 3 {
			end(true)
		}
	}
	d.src, d.srcWin, d.srcSerial = src, ww, b.pressSerial
	// start_drag needs the press serial: Mutter ignores any other without
	// cancelling the source, and DragEndEvent would never come (#215).
	b.clip.dev.StartDrag(src, ww.surface, nil, b.pressSerial)
	// The drag takes the pointer, and the button's release is the drag's.
	// The app hears of that here: wlroots and Mutter also send a leave for
	// it, but KWin doesn't, and the button stayed held for the app, and
	// everything after it part of that press.
	ww.pointerLeft()
	return true
}
