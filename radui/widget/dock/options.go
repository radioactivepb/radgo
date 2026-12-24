package dock

import "git.radon.win/radon/radgo/radui/widget"

// Options are the settings of New. A nil *Options means the zero
// Options: no center widget, no documents, floating allowed, the
// Default limits.
type Options struct {
	// Center is the central widget, such as the editor or the drawing,
	// which the panels dock around; it fills the room they leave. Nil
	// means none: the panels fill the dock.
	Center widget.Widget
	// NoFloat keeps every panel docked: none floats in a window of its
	// own (a kiosk, an app with one window). A Layout's floating
	// groups are then docked at the dock's End.
	NoFloat bool
	// MaxDepth, MaxNodes and MaxFloats bound a Layout given to
	// SetLayout; zero or negative means DefaultMaxDepth, DefaultMaxNodes
	// and DefaultMaxFloats. With Documents, or once AddPanel added a
	// panel, moves stay within them too, so that what Layout returns can
	// be restored: a split or a float that would pass one is refused.
	MaxDepth, MaxNodes, MaxFloats int

	// Documents lets the center area hold panels, as an IDE's editor
	// area does: documents opened with Dock.AddPanel, in tab groups that
	// the user can split, and panels dragged in and out of it. Center,
	// if set, shows while the area is empty. See the package's
	// "Documents" section. Experimental: new in 0.6.
	Documents bool
	// NewPanel, if set, is called by SetLayout for each panel ID in the
	// layout's docked and floating groups that the Dock does not have,
	// such as a document that was open when the layout was saved: it
	// returns the Panel to add, or nil to drop the ID. The Panel's ID
	// must be id (SetLayout panics otherwise). It must not call the
	// Dock. Nil means unknown IDs are dropped. New and ResetLayout do
	// not call it. Experimental: new in 0.6.
	NewPanel func(id string) *Panel
	// MaxPanels is how many panels unknown to the Dock a layout may name
	// when NewPanel is set; zero or negative means DefaultMaxPanels.
	// SetLayout refuses a layout with more (ErrTooLarge) before it
	// calls NewPanel; an app whose users may open more documents than
	// that needs a higher one. Experimental: new in 0.6.
	MaxPanels int
}
