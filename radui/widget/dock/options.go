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
	// Group links the Dock with the others given the same Group, so that
	// panels move between them (see Group). Nil means none: the Dock
	// takes no other Dock's panels and gives none. Experimental: new in
	// 0.6.
	Group *Group
	// MaxDepth, MaxNodes and MaxFloats bound a Layout given to
	// SetLayout; zero or negative means DefaultMaxDepth, DefaultMaxNodes
	// and DefaultMaxFloats.
	MaxDepth, MaxNodes, MaxFloats int
}
