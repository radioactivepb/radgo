// Package treehook lets the packages under widget, such as dock and
// terminal, reach parts of package widget's tree that are not exported
// API. Package widget fills Park, WorkRoot, Move, Outlive and Focus when it is
// initialised; nothing else may set them.
//
// A container that takes a widget out of its tree only because the user
// is not looking at it (a dock's background tab) parks it: the widget
// stays out of the tree, but one that has to go on working there, as a
// terminal reading a program's output does, is told the Root to work on.
// A widget the app took out of the tree is not parked.
package treehook

// Park has w (a widget.Widget out of any tree) parked by the container
// by on root (a *widget.Root); a nil root ends it, if by is the one that
// parked w. A widget that joins a tree or another widget is no longer
// parked.
var Park func(w, by, root any)

// WorkRoot returns the *widget.Root that w, a widget.Widget, works on:
// its own, else the one it or a widget around it is parked on, else a
// nil *widget.Root.
var WorkRoot func(w any) any

// OnPark has w (a widget.Widget) call changed whenever its WorkRoot may
// have changed while it is out of a tree: it or a widget around it was
// parked or no longer is, or it joined or left a parked one. One
// function is kept for a widget: a second call replaces the first.
var OnPark func(w any, changed func())

// Move runs fn, which builds new containers around the widgets ws (each
// a widget.Widget). They leave their parents before fn runs; those that
// fn puts under a parent in the same Root's tree never left the tree:
// they are not detached and attached again, so their focus, popups,
// composition and pointer capture stay. Those fn leaves out are detached
// when it returns.
var Move func(ws []any, fn func())

// Outlive has a popover showing w (a widget.Widget) stay open when the
// widget it belongs to leaves the tree, as the emoji picker does: its
// picks are still reported.
var Outlive func(w any)

// Focus is root.SetFocus(w) (a *widget.Root and a widget.Widget) without
// scrolling the views around w to it.
var Focus func(root, w any)
