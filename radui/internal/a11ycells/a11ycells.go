// Package a11ycells lets the accessibility adapter tell package widget
// that it wants a node for every table cell in view, without an exported
// API on either side (radgo #65). Only the Windows adapter does: UI
// Automation's grid patterns need cells, while what Orca and VoiceOver
// read from a table with cells has not been checked, so elsewhere Want
// stays nil and a row stays one node.
//
// The package has no platform code and builds everywhere.
package a11ycells

// Want is set by package a11y on Windows. It reports whether adapter ad
// (an *a11y.Adapter) wants cell nodes.
var Want func(ad any) bool
