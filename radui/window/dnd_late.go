package window

import (
	"slices"
	"time"
)

// Late drags (#172, #187).
//
// A busy app is given a drag's move and its release in one go, so when it
// answers the move with StartDrag, the button is up already and the app
// does not know it. The drag is then dropped where the button went up. A
// click can wait behind the drag, with a press and a release of its own,
// so a backend keeps every release the app was not given yet: the first
// of them ended the press the app is dragging from.

// release is one that left no button held in a window.
type release[P any] struct {
	seq uint64 // the number of its ButtonEvent (App.unseen)
	// drag: a late StartDrag may use it. Not for a button that does not
	// drag, for a press that ended without its release, and for one whose
	// drag was started: there is one drag for one press.
	drag bool
	at   P // what the backend needs to know of it
}

// releases are the releases of one window, oldest first.
type releases[P any] []release[P]

// add records a release whose ButtonEvent was just queued, and forgets
// those the app was given.
func (r *releases[P]) add(a *App, drag bool, at P) {
	*r = slices.DeleteFunc(*r, func(up release[P]) bool { return !a.unseen(up.seq) })
	*r = append(*r, release[P]{seq: a.pushed, drag: drag, at: at})
}

// next returns the first release the app was not given yet, or nil. It
// comes before a button that is down now.
func (r releases[P]) next(a *App) *release[P] {
	for i := range r {
		if a.unseen(r[i].seq) {
			return &r[i]
		}
	}
	return nil
}

// lateDropHold is how long a drop that waits for its data (Windows: files
// that the source fetches) keeps other drags off its window. After that a
// new drag takes its place, so a source that never ends does not end drops
// for good.
const lateDropHold = 30 * time.Second
