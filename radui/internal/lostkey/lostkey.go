// Package lostkey lets package widget tell a key release that package
// window made up, because the window lost the keyboard with the key down,
// from one by the user, without an exported API on either side. Such a
// release ends a press and must not act on it, as a click would.
//
// The package has no platform code and builds everywhere.
package lostkey

// Is is set by package window. It reports whether ev is a
// window.KeyEvent with such a release. It may be called from any
// goroutine.
var Is func(ev any) bool
