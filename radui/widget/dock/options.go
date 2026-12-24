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
	// AutoHide lets panels be unpinned to a narrow strip on the start,
	// end or bottom side of the dock, from which they slide out over the
	// content while in use (see "Auto-hide" in the package
	// documentation). It adds "Auto-hide" to the group menus. Without it
	// no panel is auto-hidden, and a Layout's unpinned panels are docked
	// where they were.
	AutoHide bool
	// MaxDepth, MaxNodes and MaxFloats bound a Layout given to
	// SetLayout; zero or negative means DefaultMaxDepth, DefaultMaxNodes
	// and DefaultMaxFloats.
	MaxDepth, MaxNodes, MaxFloats int
}
