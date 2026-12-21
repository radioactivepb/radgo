// Package dock lays out panels the user can move, as IDE-style editors
// and CAD apps do: tab groups and splits around an optional central
// widget, with the layout saved and restored as plain data.
//
// A Layout says where every panel is: a tree of Nodes (tab groups and
// splits) docked in the window, floating windows, and closed panels.
// It has toml and json tags, so an app keeps it with its settings, next
// to its widget.SavedState, and gives it back at the next start. A
// Layout read from a settings file is checked before use: a damaged or
// hand-edited one is cleaned up (unknown panels dropped, sizes made
// sane) or refused with ErrBadLayout, and one over the limits
// (DefaultMaxDepth, DefaultMaxNodes, DefaultMaxFloats) with ErrTooLarge.
//
// # Status
//
// Experimental: new in 0.3 (radgo #42); the API may change before it is
// marked stable. This first part has the layout model only.
package dock
