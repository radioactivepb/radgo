package render

type platform struct {
	// Cocoa readies the renderer for the windows of a window.App. The
	// function wake is called from any goroutine.
	Cocoa func(wake func()) Display
}

// Display draws the windows of a window.App. Its methods and those of its
// windows belong on the main thread.
type Display interface {
	// NewWindow makes what draws a window. A frame is shown by a call of
	// show, inside of the Window's End, with the IOSurfaceRef that is to be
	// the contents of the window's layer. That one is only the window's until
	// the next frame or Close, unless it retains it, as a layer does.
	//
	// It returns nil without an error while the graphics card is being
	// opened, which goes on in the background.
	NewWindow(show func(surface uintptr), o WindowOptions) (Window, error)
	// Card returns the graphics card's name once it is known.
	Card() string
	Close()
}
