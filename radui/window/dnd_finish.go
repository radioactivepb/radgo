package window

// moveDrop is a drop that the app takes as a move (AcceptDropMove). Its
// source may delete what was dragged as soon as it hears that the move is
// done, so it is told only when the app has handled the DropDrop (#285):
// when the app comes back to Poll, or closes the App.
type moveDrop struct {
	win     *Window
	given   bool // the app was given the DropDrop
	lost    bool // the DropDrop was held back from the app
	refused bool // the app said that it did not take it after all
	// finish tells the source; ok is false when nothing was moved.
	finish func(ok bool)
}

// finishMove leaves the end of e's drag to finish, and queues e.
func (a *App) finishMove(e DropEvent, finish func(ok bool)) {
	e.late = &moveDrop{win: e.Window, finish: finish}
	a.moveDrops = append(a.moveDrops, e.late)
	a.push(e)
}

// finishDrops ends the drags whose DropDrop the app has handled. With
// closing set, in the middle of handling events, it ends only those over
// that window that the app has yet to be given.
func (a *App) finishDrops(closing *Window) {
	if len(a.moveDrops) == 0 {
		return
	}
	var left []*moveDrop
	for _, d := range a.moveDrops {
		if closing == nil && (d.given || d.lost) || closing != nil && d.win == closing && !d.given {
			d.finish(d.given && !d.refused)
		} else {
			left = append(left, d)
		}
	}
	a.moveDrops = left
}

// MoveFailed says, while the app handles a DropDrop whose Action is
// DragMove, that it could not take what was dropped after all, so the
// source keeps it. It does nothing for any other event, or later.
//
// Only Wayland and X11 wait for it (X11 from version 5 of the source's
// XDND). On Windows a source that offers only a move has been told
// already when the DropDrop comes, so there the app must keep the Data.
//
// Experimental: see AcceptDropMove.
func (e DropEvent) MoveFailed() {
	if e.late != nil {
		e.late.refused = true
	}
}
