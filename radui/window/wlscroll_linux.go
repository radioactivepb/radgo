//go:build linux

package window

import "time"

// wlFinger is a scroll by fingers on a touchpad that the app has been
// told of and has had no End for. wl_pointer.axis_stop ends it, one axis
// at a time.
type wlFinger struct {
	win  *wlWindow     // nil: none
	axes [2]bool       // by wl_pointer axis: moved and not stopped
	at   time.Duration // ScrollEvent.Time of its latest movement
	seen time.Time     // when that came here
}

// fingerMoved notes a finger scroll by d that ww is about to be told of.
func (b *wlBackend) fingerMoved(ww *wlWindow, d [2]float64, at time.Duration) {
	if b.finger.win != ww {
		b.endFingerScroll()
		b.finger.win = ww
	}
	for i := range d {
		b.finger.axes[i] = b.finger.axes[i] || d[i] != 0
	}
	b.finger.at, b.finger.seen = at, time.Now()
}

// fingerStopped takes an axis_stop, and reports whether with it every
// axis of the scroll has stopped.
func (b *wlBackend) fingerStopped(stop [2]bool) bool {
	if b.finger.win == nil || stop == [2]bool{} {
		return false
	}
	for i := range stop {
		b.finger.axes[i] = b.finger.axes[i] && !stop[i]
	}
	return b.finger.axes == [2]bool{}
}

// endFingerScroll ends the scroll when the compositor will not: the
// pointer leaves the window, and the axis_stop goes to what is under it
// then.
func (b *wlBackend) endFingerScroll() {
	f := b.finger
	if f.win == nil {
		return
	}
	b.finger = wlFinger{}
	// wl_pointer.leave has no time: as long after the last movement here
	// as it was.
	at := f.at + time.Since(f.seen)
	if b.scroll.stop != [2]bool{} {
		at = b.clock.at(b.scroll.time) // a stop in the same frame
	}
	x, y := f.win.contentPos()
	b.app.push(ScrollEvent{Window: f.win.w, Precise: true, X: x, Y: y, Mods: b.mods, Time: at, End: true})
}
