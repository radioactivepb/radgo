package render

type platform struct {
	// Cocoa readies the renderer for the windows of a window.App. The
	// function wake is called from any goroutine.
	Cocoa func(wake func()) Display
}

// Display draws the windows of a window.App. Its methods and those of its
// windows belong on the main thread.
type Display interface {
	// NewWindow makes what draws a window, which is shown in the layer.
	//
	// It returns nil without an error while the graphics card is being
	// opened, which goes on in the background.
	NewWindow(l Layer, o WindowOptions) (Window, error)
	// Card tells of the graphics card once it is known.
	Card() Card
	Close()
}

// Layer is the layer of a window, for what draws it.
type Layer interface {
	// Show shows a frame, inside of the Window's End. The IOSurfaceRef
	// becomes the contents of the layer. It is only the window's until the next
	// frame or Close, unless it retains it, as a layer does.
	Show(surface uintptr)
	// Headroom returns how many times as bright as white the window's screen
	// can show something: now, and at most once a layer wants that
	// (SetBright). Both are 1 on a screen that can't. They are 0 if the layer
	// can't show more than white. The display is asked for a frame
	// (ChangingWindow) when they change.
	Headroom() (now, most float64)
	// SetBright says whether the layer wants to show what is brighter than
	// white. The screen takes more power meanwhile.
	SetBright(on bool)
}
