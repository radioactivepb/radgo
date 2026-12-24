// Package fonthook lets the widgets of packages under widget, such as
// widget/chart, let go of laid-out text as widget's own do: package
// widget has no exported API for it. Package widget fills the variable
// when it is initialised; nothing else may set it.
package fonthook

// OnRelease has w (a widget.Widget) call release when its theme may
// have changed and when it leaves its Root's tree. A widget that keeps a
// layout, a face or a theme, each of which holds its fonts, drops them in
// release and makes them again when next needed; a widget that is not
// shown would otherwise keep the fonts of a theme no longer shown. One
// function is kept for a widget: a second call replaces the first.
var OnRelease func(w any, release func())
