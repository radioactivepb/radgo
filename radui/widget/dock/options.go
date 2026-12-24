package dock

import "git.radon.win/radon/radgo/radui/widget"

// Options are the settings of New. A nil *Options means the zero
// Options: no center widget, floating allowed, the Default limits.
type Options struct {
	// Center is the central widget, such as the editor or the drawing,
	// which the panels dock around; it fills the room they leave. Nil
	// means none: the panels fill the dock.
	Center widget.Widget
	// NoFloat keeps every panel docked: none floats in a window of its
	// own (a kiosk, an app with one window). A Layout's floating
	// groups are then docked at the dock's End.
	NoFloat bool
	// InWindowFloat lets panels float inside the dock's window where
	// the host cannot open windows of its own (a host that is not a
	// *window.Window, such as a framebuffer app or a test host): a
	// floating panel is then drawn over the dock, with a title bar to
	// move it by and a corner to resize it, and stays inside the dock.
	// Without it such a host has no floating panels: Float reports false
	// and a Layout's floating panels are docked. It changes nothing on a
	// window.Window host. NoFloat wins over it. Experimental.
	InWindowFloat bool
	// MaxDepth, MaxNodes and MaxFloats bound a Layout given to
	// SetLayout, and the one the user and the app make by moving and
	// floating panels: a move that would go over them does nothing, so
	// SetLayout takes what Dock.Layout returns. Zero or negative means
	// DefaultMaxDepth, DefaultMaxNodes and DefaultMaxFloats, or what the
	// default layout given to New needs when that is more.
	MaxDepth, MaxNodes, MaxFloats int
}
