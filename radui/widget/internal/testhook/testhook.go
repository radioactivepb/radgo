// Package testhook lets package widgettest, and tests under widget, reach
// parts of a widget.Root that are not exported API: the clock, the widget
// behind an accessibility node and the type a drop would be taken in. Package widget fills the variables in when it is
// initialised; nothing else may set them.
package testhook

import "time"

var (
	// SetClock sets the time source of root (a *widget.Root) for
	// timers, animations and click counting; nil means time.Now.
	SetClock func(root any, now func() time.Time)
	// AccessWidget returns the widget.Widget that made node id of the
	// tree root (a *widget.Root) last built, or nil.
	AccessWidget func(root any, id uint64) any
	// DropMime returns the type root (a *widget.Root) accepts of the
	// drag over its window, "" for none.
	DropMime func(root any) string
	// Animating reports whether animations run in root (a *widget.Root)
	// or a window of its.
	Animating func(root any) bool
)
