// Package testhook lets package widgettest reach parts of a widget.Root
// that are not exported API: the clock and the widget behind an
// accessibility node. Package widget fills the variables in when it is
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
)
