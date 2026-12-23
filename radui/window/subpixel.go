package window

// Subpixel is the order of the color stripes in the pixels of the
// screens a window is on, as far as subpixel antialiasing can use it
// (Window.Subpixel).
//
// Experimental: new in 0.4.
type Subpixel uint8

// The answers of Window.Subpixel.
//
// Experimental: new in 0.4.
const (
	// SubpixelUnknown means the platform does not say, so the desktop's
	// text settings are the only guide. It is the zero value.
	SubpixelUnknown Subpixel = iota
	// SubpixelNone means subpixel antialiasing should not be used.
	SubpixelNone
	// SubpixelRGB means red, green and blue stripes from left to right.
	SubpixelRGB
	// SubpixelBGR means blue, green and red stripes from left to right.
	SubpixelBGR
)

// Subpixel reports the subpixel order of the screens the window is on,
// for text drawn with subpixel antialiasing.
//
// On Wayland it follows what the compositor says of the outputs the
// window's surface is on (a popup that is on none yet takes its
// parent's). The order is as seen in the window: an output turned by 180
// degrees, or mirrored, swaps RGB and BGR (both together do not). It is
// SubpixelNone when the outputs disagree or differ in
// their (whole) scale, when one has no subpixels or
// stripes it in vertical order, when one is turned by 90 or 270 degrees,
// or when the compositor may resample the window (it has no
// fractional-scale protocol and the window's scale is not 1). It is
// SubpixelUnknown when the compositor says it does not know, and before
// the window is first on an output; a window that leaves them all, such
// as a minimized one, keeps its last answer. When the answer changes, as the window
// moves between outputs or an output changes, the app is woken to redraw
// (Poll returns).
//
// On X11 it is always SubpixelUnknown. On Windows it is the order set for
// ClearType, swapped on a screen turned by 180 degrees, and SubpixelNone
// where ClearType is off or the screen stands on its side. On macOS it is
// always SubpixelNone. It is SubpixelUnknown for a closed window and where
// there is no backend.
//
// Experimental: new in 0.4.
func (w *Window) Subpixel() Subpixel {
	if w.closed || w.be == nil {
		return SubpixelUnknown
	}
	return w.be.subpixel()
}
