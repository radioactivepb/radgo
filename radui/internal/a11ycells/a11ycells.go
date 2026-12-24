// Package a11ycells lets the accessibility adapter tell package widget
// that it wants a node for every table cell in view, and nodes for the
// rows just out of view, without an exported API on either side (radgo
// #65, #249). UI Automation's grid patterns need cells, and VoiceOver
// reads a table by them; its cursor goes from row to row, so it needs the
// next one before that shows, also of a list whose rows are widgets (#272). What Orca reads from a table with cells has
// not been checked, so on Linux Want stays nil: a row is one node there.
//
// The package has no platform code and builds everywhere.
package a11ycells

// Want is set by package a11y on Windows and macOS. It reports whether
// adapter ad (an *a11y.Adapter) wants cell nodes, and whether it wants
// more rows than those in view.
var Want func(ad any) (cells, more bool)
