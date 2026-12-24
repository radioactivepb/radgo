//go:build linux

package window

import (
	"errors"
	"maps"
	"slices"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// errDropAction is a drop with an action the app did not agree to.
var errDropAction = errors.New("window: drop without an accepted action")

// errDropEmpty is a move of nothing.
var errDropEmpty = errors.New("window: the source of a move sent no data")

type dndState struct {
	offer    *wayland.DataOffer
	serial   uint32
	win      *wlWindow
	accepted string
	move     bool // accepted with AcceptDropMove
	x, y     float64

	src     *wayland.DataSource // our own drag, if any
	srcWin  *wlWindow
	srcDone bool
}

func (b *wlBackend) setupDnD(dev *wayland.DataDevice) {
	d := &b.clip.dnd
	pos := func(ww *wlWindow, x, y wayland.Fixed) (float64, float64) {
		m, t := float64(ww.marginW()), float64(ww.titleH())
		return x.Float() - m, y.Float() - m - t
	}
	dev.OnEnter = func(serial, surf uint32, x, y wayland.Fixed, o *wayland.DataOffer) {
		ww := b.windows[surf]
		if ww == nil || o == nil {
			return
		}
		if d.offer != nil && d.offer != o && d.offer != b.clip.offer {
			d.offer.Destroy()
		}
		d.offer, d.serial, d.win, d.accepted, d.move = o, serial, ww, "", false
		d.x, d.y = pos(ww, x, y)
		o.Accept(serial, "")
		b.app.push(DropEvent{Window: ww.w, Kind: DropEnter, X: d.x, Y: d.y, Mimes: append([]string(nil), o.Mimes...)})
	}
	dev.OnMotion = func(_ uint32, x, y wayland.Fixed) {
		if d.win == nil {
			return
		}
		d.x, d.y = pos(d.win, x, y)
		b.app.push(DropEvent{Window: d.win.w, Kind: DropMove, X: d.x, Y: d.y})
	}
	dev.OnLeave = func() {
		if d.win != nil {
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
		if o == nil || ww == nil {
			return
		}
		if mime == "" {
			b.app.push(DropEvent{Window: ww.w, Kind: DropLeave, X: d.x, Y: d.y})
			o.Destroy()
			return
		}
		data, err := b.receive(func(fd int) error { return o.Receive(mime, fd) })
		// The compositor sends no drop without an action, and to finish one
		// would be a protocol error. It may have chosen a move just before
		// the app took back its word that it takes one.
		if o.Version() >= 3 && (o.Action == wayland.DndNone || o.Action == wayland.DndMove && !move) {
			err = errDropAction
		}
		if err == nil && len(data) == 0 && o.Action == wayland.DndMove {
			err = errDropEmpty // the source may have failed; it keeps what it has
		}
		if err != nil {
			// No finish: it says that the drop worked, and the source of a
			// move then deletes its data. Destroy alone cancels the drag.
			b.app.push(DropEvent{Window: ww.w, Kind: DropLeave, X: d.x, Y: d.y})
			o.Destroy()
			return
		}
		ev := DropEvent{Window: ww.w, Kind: DropDrop, X: d.x, Y: d.y, Mime: mime, Data: data, Action: DragCopy}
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
}

// dndClosed forgets ww's part in drag and drop when it closes (#162), as
// the X11 and macOS backends do: a drag over it is dropped, so that no
// DropEvent comes for the closed window, and the app's own drag out of
// it is cancelled with no DragEndEvent. Destroying the source makes the
// compositor cancel the drag.
func (b *wlBackend) dndClosed(ww *wlWindow) {
	d := &b.clip.dnd
	if d.win == ww {
		if d.offer != nil && d.offer != b.clip.offer {
			d.offer.Destroy()
		}
		d.offer, d.win, d.accepted = nil, nil, ""
	}
	if d.srcWin == ww {
		if d.src != nil {
			d.src.Destroy()
		}
		d.src, d.srcWin = nil, nil
	}
}

// acceptDrop tells the drag source which type the window would take, and
// whether it may be moved. The compositor may choose any action named
// here, and the source of a move deletes its data, so a move is named only
// when the app asked for it (#285).
func (ww *wlWindow) acceptDrop(mime string, move bool) {
	d := &ww.b.clip.dnd
	if d.offer == nil || d.win != ww {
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
	d.src, d.srcWin = src, ww
	// The pointer grab ends with the drag; whatever the app thought was
	// held is released from its point of view.
	// start_drag needs the press serial: Mutter ignores any other without
	// cancelling the source, and DragEndEvent would never come (#215).
	b.clip.dev.StartDrag(src, ww.surface, nil, b.pressSerial)
	return true
}
