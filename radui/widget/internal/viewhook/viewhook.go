// Package viewhook lets package widget/lspedit learn that other lines of a
// widget.CodeEditor have come into view, by a scroll or anything else,
// without exported API in widget. Package widget fills Swap in when it is
// initialised; nothing else may set it.
package viewhook

// Swap sets the function that editor (a *widget.CodeEditor) calls when
// other lines are in view than before, and returns the one set before, nil
// for none; a nil f takes it off.
//
// The editor calls f during layout and painting, on the UI goroutine, so f
// must not change widgets or take long: it starts a timer or posts.
var Swap func(editor any, f func()) (old func())
