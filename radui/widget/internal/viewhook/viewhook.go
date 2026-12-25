// Package viewhook lets package widget/lspedit learn that other lines of a
// widget.CodeEditor have come into view, by a scroll or anything else, and
// which of them closed folds hide, without exported API in widget. Package
// widget fills the variables in when it is initialised; nothing else may
// set them.
package viewhook

// Swap sets the function that editor (a *widget.CodeEditor) calls when
// other lines are in view than before, and returns the one set before, nil
// for none; a nil f takes it off.
//
// The editor calls f during layout and painting, on the UI goroutine, so f
// must not change widgets or take long: it starts a timer or posts.
var Swap func(editor any, f func()) (old func())

// Shown returns the lines among first to last of editor (a
// *widget.CodeEditor) that no closed fold hides, as runs of [first, last]
// pairs in order.
var Shown func(editor any, first, last int) (runs [][2]int)
