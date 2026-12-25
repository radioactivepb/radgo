// Package droparea lets package widget tell package window, without an
// exported API on either side, where in a window a drag from another
// application may be taken. AppKit wants its answer for a new place of the
// drag before the app has heard of that place; package window then goes by
// these areas (#273).
//
// On amd64 and arm64 the package also has the method that gives AppKit
// that answer (Method). It is assembly for the C calling convention that
// macOS and Linux share, so its test runs on both.
package droparea

import "git.radon.win/radon/radgo/radui/gfx"

// An Area is a part of a window, in the window's logical pixels.
type Area struct {
	Rect gfx.Rect
	// Takes is set when a drop there may be taken; the app has the last
	// word when it hears of the drag there. Without it the area covers
	// those listed before it.
	Takes bool
}

// Set is set by package window on a platform that uses the areas, and nil
// elsewhere. It gives the areas for the drag that is over host, from the
// bottom one to the top one, in place of the ones before; what is in none
// takes nothing. A host that is no *window.Window is ignored. Call it on
// the UI goroutine.
var Set func(host any, areas []Area)

// InApp is set by package widget/dock. It reports whether w is a widget
// that takes no drag from another application, whatever it carries.
var InApp func(w any) bool
