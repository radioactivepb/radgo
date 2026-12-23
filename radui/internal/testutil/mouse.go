//go:build darwin || windows

package testutil

import "time"

// MouseType is what PostMouse does with the pointer.
type MouseType int

// The events PostMouse posts.
const (
	MouseMove MouseType = iota // with no button held
	MouseDown                  // presses the left button
	MouseDrag                  // moves with the left button held
	MouseUp                    // releases the left button
)

// DragMouse presses at the first of points, moves through the others in
// small steps, rests at the last one and releases there, as a person
// would. The events come from another goroutine, as the desktop may hold
// up the app's loop during a drag (macOS does until the release). Until
// it is done, DragMouse calls pump, which runs the app's loop for about
// d.
func DragMouse(pump func(d time.Duration), points ...[2]float64) {
	DragMouseWatched(pump, nil, points...)
}

// DragMouseWatched is DragMouse with release, if not nil, called just
// before the button goes up, to see what is under the pointer then. It
// runs on the pointer's goroutine while pump runs, so it may ask the
// app's windows about themselves, which the app's own goroutine must
// not on Windows.
func DragMouseWatched(pump func(d time.Duration), release func(), points ...[2]float64) {
	const step = 20 * time.Millisecond
	done := make(chan struct{})
	go func() {
		defer close(done)
		p := points[0]
		PostMouse(MouseMove, p[0], p[1])
		time.Sleep(5 * step)
		PostMouse(MouseDown, p[0], p[1])
		time.Sleep(5 * step)
		for _, q := range points[1:] {
			const n = 15
			for k := 1.0; k <= n; k++ {
				PostMouse(MouseDrag, p[0]+(q[0]-p[0])*k/n, p[1]+(q[1]-p[1])*k/n)
				time.Sleep(step)
			}
			p = q
		}
		time.Sleep(10 * step)
		if release != nil {
			release()
		}
		PostMouse(MouseUp, p[0], p[1])
		time.Sleep(5 * step)
	}()
	for {
		select {
		case <-done:
			pump(5 * step)
			return
		default:
			pump(step)
		}
	}
}
