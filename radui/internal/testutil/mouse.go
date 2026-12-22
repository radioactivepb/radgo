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
// small steps, rests at the last one and releases there. After each
// event it calls pump, which runs the app's loop for about d.
func DragMouse(pump func(d time.Duration), points ...[2]float64) {
	const step = 20 * time.Millisecond
	p := points[0]
	PostMouse(MouseMove, p[0], p[1])
	pump(5 * step)
	PostMouse(MouseDown, p[0], p[1])
	pump(5 * step)
	for _, q := range points[1:] {
		const n = 15
		for k := 1.0; k <= n; k++ {
			PostMouse(MouseDrag, p[0]+(q[0]-p[0])*k/n, p[1]+(q[1]-p[1])*k/n)
			pump(step)
		}
		p = q
	}
	// The target answers a drag after it has seen it, so give AppKit
	// time to ask again.
	for i := range 10 {
		PostMouse(MouseDrag, p[0]+float64(i%2), p[1])
		pump(2 * step)
	}
	PostMouse(MouseUp, p[0], p[1])
	pump(5 * step)
}
