package window

import "git.radon.win/radon/radgo/radlib/sys/win32"

// Windows and the work area on Windows: a new window is made no larger
// than the work area of its monitor, and the smallest size the app asks
// for is no larger either, since what lies outside can't be reached. All
// in device pixels, frame included. No Win32 calls, as in winpicture.go.

// fitWork returns r, shrunk to the size of the work area where it is
// larger and moved inside it. An r inside work is returned as it is, and
// so is any when the work area is empty.
func fitWork(r, work win32.Rect) win32.Rect {
	if work.Width() <= 0 || work.Height() <= 0 {
		return r
	}
	w, h := min(r.Width(), work.Width()), min(r.Height(), work.Height())
	x := max(min(r.Left, work.Right-w), work.Left)
	y := max(min(r.Top, work.Bottom-h), work.Top)
	return win32.Rect{Left: x, Top: y, Right: x + w, Bottom: y + h}
}

// limitMin returns the smallest size a window may have when the app asks
// for size.
func limitMin(size win32.Point, work win32.Rect) win32.Point {
	if work.Width() <= 0 || work.Height() <= 0 {
		return size
	}
	return win32.Point{X: min(size.X, work.Width()), Y: min(size.Y, work.Height())}
}
