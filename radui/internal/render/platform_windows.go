package render

import "time"

type platform struct {
	// Windows readies the renderer for the windows of a window.App. The
	// function wake is called from any goroutine.
	Windows func(wake func()) Display
}

// Display draws the windows of a window.App. Its methods and those of its
// windows belong on the App's UI thread.
type Display interface {
	// NewWindow makes what draws the window with the handle. GDI may draw
	// on the window between two frames. It returns nil without an error
	// while the graphics card is being opened, which goes on in the
	// background.
	NewWindow(hwnd uintptr, o WindowOptions) (WindowsWindow, error)
	// Card tells of the graphics card once it is known.
	Card() Card
	Close()
}

// WindowsWindow is a Window of a Display.
type WindowsWindow interface {
	Window
	// Repaint shows the last frame again, for WM_PAINT. It reports false
	// if that is gone.
	Repaint() (bool, error)
	// Missed reports whether Windows left the last frame out, since the
	// screen is locked, for example. Repaint tries it again.
	Missed() bool
	// Finish waits until the last frame has come to the window.
	Finish(timeout time.Duration) error
	// Gone returns a channel that is closed after Close, once the driver has
	// let go of the window. The display's wake function is called if that
	// comes later than Close. Until then GDI would wait for the driver, which
	// may hang.
	Gone() <-chan struct{}
	// Late reports whether the driver may hang. It is no use then to draw on
	// the window with GDI, which would wait for it.
	Late() bool
}
