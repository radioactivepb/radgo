//go:build darwin

package a11y

import (
	"sync"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// axSettables says what can be set on an element: the element
// (darwin.ID) -> settable. As with axTexts, a handler needs neither the
// main thread nor an Adapter.
var axSettables sync.Map

// settableMethod makes, once, the method that tells which attributes can
// be set. NSAccessibilityElement says none. VoiceOver then cannot give an
// element the keyboard (#244), and takes a field for text that is only
// shown: it reads no letter as the caret moves and calls the field
// "text", not "edit text"; and it does not say that a row of a tree is
// expanded or collapsed (#246).
var settableMethod = sync.OnceValue(func() []axMethod {
	const allowed = "isAccessibilitySelectorAllowed:"
	focus, selection, value, disclosed := uintptr(darwin.Sel(focusedSel)), uintptr(darwin.Sel(selectSel)), uintptr(darwin.Sel(valueSel)), uintptr(darwin.Sel(discloseSel))
	super := ffi.Call(darwin.Func("class_getMethodImplementation"), uintptr(darwin.Class("NSAccessibilityElement")), uintptr(darwin.Sel(allowed)))
	cb, err := ffi.NewCallback(func(a *ffi.CallbackArgs) {
		v, ok := axSettables.Load(darwin.ID(a.Ints[0]))
		if !ok {
			return // released: nothing
		}
		s := v.(settable)
		switch a.Ints[2] {
		case focus:
			a.R0 = b2u(s.focus)
		case selection:
			a.R0 = b2u(s.selection)
		case value:
			a.R0 = b2u(s.text)
		case disclosed:
			a.R0 = b2u(s.disclosed)
		default:
			pool := darwin.PoolPush()
			defer darwin.PoolPop(pool)
			a.R0 = ffi.Call(super, a.Ints[0], a.Ints[1], a.Ints[2])
		}
	})
	if err != nil {
		return nil // as NSAccessibilityElement: nothing can be set
	}
	return []axMethod{{allowed, boolType + "@::", cb}}
})

// actionMethods makes, once, the methods that offer an element's actions
// by name, for elements with axReveal: NSAccessibility derives the actions
// an element offers from the accessibilityPerform methods it has, and
// knows none for AXScrollToVisible.
var actionMethods = sync.OnceValue(func() []axMethod {
	perform, err := ffi.NewCallback(func(a *ffi.CallbackArgs) {
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		self := darwin.ID(a.Ints[0])
		v, ok := axSettables.Load(self)
		if !ok {
			return // released
		}
		// Sending these only records them, on any thread.
		name, mask := darwin.ID(a.Ints[2]).GoString(), v.(settable).mask
		if name == revealAction && mask&axReveal != 0 {
			self.Send(revealSel)
		}
		for _, act := range axActions {
			if name == act.name && mask&act.bit != 0 {
				self.Send(act.sel)
			}
		}
	})
	if err != nil {
		return nil // no AXScrollToVisible
	}
	names, err := ffi.NewCallback(func(a *ffi.CallbackArgs) {
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		out := darwin.Class("NSMutableArray").Send("array")
		if v, ok := axSettables.Load(darwin.ID(a.Ints[0])); ok {
			for _, act := range axActions {
				if v.(settable).mask&act.bit != 0 {
					out.Send("addObject:", darwin.String(act.name))
				}
			}
			out.Send("addObject:", darwin.String(revealAction))
		}
		a.R0 = uintptr(axReturned.keep(out.Retain()))
	})
	if err != nil {
		return nil
	}
	return []axMethod{{"accessibilityActionNames", "@@:", names}, {"accessibilityPerformAction:", "v@:@", perform}}
})

const revealAction = "AXScrollToVisible"
