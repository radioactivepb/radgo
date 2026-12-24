package render

type platform struct {
	// Windows readies the renderer for the windows of a window.App. The
	// function wake is called from any goroutine.
	Windows func(wake func()) Display
}

// Display draws the windows of a window.App. Its methods and those of its
// windows belong on the App's UI thread.
type Display interface {
	// NewWindow makes what draws the window with the handle, on which GDI
	// may draw between two frames. It is nil without an error while the
	// graphics card is being opened, which goes on in the background.
	NewWindow(hwnd uintptr, o WindowOptions) (Window, error)
	// Card returns the graphics card's name once it is known.
	Card() string
	Close()
}
