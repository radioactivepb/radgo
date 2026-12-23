// Package screenpos lets package widget's StateKeeper put a window at a
// position on a given monitor through package window, without an
// exported API on either side.
//
// On Windows each monitor's logical Bounds are its device pixels
// divided by its own scale, so with monitors of different scales the
// logical rectangles can overlap or leave gaps and a logical point alone
// may not say which monitor, and so which scale, it is on. StateKeeper
// knows the monitor it is restoring to and passes it here.
package screenpos

// SetOn is set by package window when it is initialised. It calls
// w.(*window.Window)'s SetScreenPosition for x, y on monitor m (a
// window.Monitor), converting with m's scale where that matters, and
// returns its result; false if w or m has the wrong type.
var SetOn func(w, m any, x, y int) bool
