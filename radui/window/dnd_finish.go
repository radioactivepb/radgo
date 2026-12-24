package window

// moveDrop is a drop that the app takes as a move (AcceptDropMove). Its
// source may delete what was dragged as soon as it hears that the move is
// done, so it is told only when the app has handled the DropDrop (#285):
// when the app comes back to Poll, or closes the window.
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

// finishDrops ends the drags whose DropDrop the app has handled, and with
// closing set all of those over that window.
func (a *App) finishDrops(closing *Window) {
	if len(a.moveDrops) == 0 {
		return
	}
	var left []*moveDrop
	for _, d := range a.moveDrops {
		if d.given || d.lost || d.win == closing {
			d.finish(d.given && !d.refused)
		} else {
			left = append(left, d)
		}
	}
	a.moveDrops = left
}

// refuseDrop is AcceptDrop("") while the app handles a move over w; it
// reports whether there is one.
func (a *App) refuseDrop(w *Window) bool {
	found := false
	for _, d := range a.moveDrops {
		if d.given && d.win == w {
			d.refused, found = true, true
		}
	}
	return found
}
