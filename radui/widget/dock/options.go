package dock

import "git.radon.win/radon/radgo/radui/widget"

// Options are the settings of New. A nil *Options means the zero
// Options: no center widget, no documents, no auto-hiding, no linked
// docks, floating allowed, the Default limits.
type Options struct {
	// Center is the central widget, such as the editor or the drawing,
	// which the panels dock around; it fills the room they leave. Nil
	// means none: the panels fill the dock.
	Center widget.Widget
	// Floating says where panels may float. The zero value, FloatWindows,
	// floats them in windows of their own where the host can open one.
	// Panel.NoFloat keeps a single panel docked. Experimental: new in
	// 0.6, in place of 0.5's NoFloat.
	Floating FloatMode
	// AutoHide lets panels be unpinned to a narrow strip on the start,
	// end or bottom side of the dock, from which they slide out over the
	// content while in use (see "Auto-hide" in the package
	// documentation). It adds "Auto-hide" to the group menus. Without it
	// no panel is auto-hidden, and a Layout's unpinned panels are docked
	// where they were. Experimental: new in 0.6.
	AutoHide bool
	// Link links the Dock with the others given the same Link, so that
	// panels move between them (see Link). Nil means none: the Dock
	// takes no other Dock's panels and gives none. Experimental: new in
	// 0.6.
	Link *Link
	// MaxDepth, MaxNodes and MaxFloats bound a Layout given to
	// SetLayout, and the one the user and the app make by moving and
	// floating panels: a move that would go over them does nothing, so
	// SetLayout takes what Dock.Layout returns. Zero or negative means
	// DefaultMaxDepth, DefaultMaxNodes and DefaultMaxFloats, or what the
	// default layout given to New needs when that is more.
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

// FloatMode says where a Dock's panels may float (Options.Floating).
//
// Experimental: new in 0.6.
type FloatMode uint8

const (
	// FloatWindows floats a panel in a window of its own. Where the host
	// cannot open windows (a host that is not a *window.Window, such as
	// a framebuffer app or a test host) no panel floats: Float reports
	// false and a Layout's floating panels are docked. It is the zero
	// value.
	FloatWindows FloatMode = iota
	// FloatWindowsOrInside is FloatWindows, and where the host cannot
	// open windows floats a panel inside the dock's window: it is drawn
	// over the dock, with a title bar to move it by and a corner to
	// resize it, and stays inside the dock. On a window.Window host it
	// is the same as FloatWindows.
	FloatWindowsOrInside
	// FloatNone keeps every panel docked (a kiosk, an app with one
	// window). A Layout's floating groups are then docked at the dock's
	// End, their documents (Options.Documents) opened in the center.
	FloatNone
)
