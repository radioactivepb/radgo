//go:build darwin

package a11y

import "git.radon.win/radon/radgo/radui/platform/darwin"

// Hearing that VoiceOver or Switch Control starts or stops (#550), so that
// OnActive is called also while the app waits for events and asks nothing.
//
// AppKit lets voiceOverEnabled and switchControlEnabled of the shared
// NSWorkspace be observed with key-value observing. The observer is an
// object of a class with stub methods (platform/darwin): a change is
// recorded, which ends the wait in nextEventMatchingMask, and the window
// package hands the call to the adapter while it polls. Open may run on
// any goroutine and does not touch AppKit, so it only has the main
// thread's run loop send the observer a first message, and observing
// starts at the first poll.

const (
	watchClass = "RaduiAXActivity"
	watchSel   = "raduiWatchActive:"
	observeSel = "observeValueForKeyPath:ofObject:change:context:"
)

// axWatch is an adapter's observer.
type axWatch struct {
	obj    darwin.ID // retained; 0 without one
	remove func()    // unregisters activity
	keys   []string  // of NSWorkspace, observed
}

// watchActive makes the observer and has the first poll start it. Where
// the runtime refuses the class, Active is all that calls OnActive, as
// before.
func (a *Adapter) watchActive() {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	cls, err := darwin.DefineClass(watchClass, "NSObject", nil, []darwin.Method{
		{Sel: watchSel, Types: "v@:@"},
		{Sel: observeSel, Types: "v@:@@@^v"}, // void (NSString *, id, NSDictionary *, void *)
	})
	if err != nil {
		return
	}
	for _, sel := range []string{watchSel, observeSel} {
		if darwin.SetReply(sel, darwin.Reply{Record: true}) != nil {
			return
		}
	}
	w := &a.watch
	w.obj = cls.Send("alloc").Send("init")
	w.remove = darwin.HandleRecorded(a.activity)
	// NSObject's, not AppKit's: safe on any thread.
	w.obj.Send("performSelectorOnMainThread:withObject:waitUntilDone:", darwin.Sel(watchSel), darwin.ID(0), false)
}

// activity takes the calls to the observer, on the main thread.
func (a *Adapter) activity(c darwin.Call) bool {
	w := &a.watch
	if a.closed || w.obj == 0 || c.Self != w.obj {
		return false
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	if c.Sel == darwin.Sel(watchSel) && !a.force {
		// Before Active reads the state, so that no change is missed.
		a.observeWorkspace()
	}
	a.Active()
	return true
}

func (a *Adapter) observeWorkspace() {
	ws := darwin.Class("NSWorkspace").Send("sharedWorkspace")
	for _, k := range []struct{ key, getter string }{
		{"voiceOverEnabled", "isVoiceOverEnabled"},
		{"switchControlEnabled", "isSwitchControlEnabled"},
	} {
		if ws.SendBool("respondsToSelector:", darwin.Sel(k.getter)) {
			ws.Send("addObserver:forKeyPath:options:context:", a.watch.obj, darwin.String(k.key), 0, 0)
			a.watch.keys = append(a.watch.keys, k.key)
		}
	}
}

// unwatch ends watchActive. The workspace does not retain its observers,
// so this comes before the release; removing one that is not observing
// raises an exception, so only the keys observed are removed. A first
// message still waiting keeps the object alive and then finds no handler.
func (a *Adapter) unwatch() {
	w := &a.watch
	if w.obj == 0 {
		return
	}
	if len(w.keys) > 0 {
		ws := darwin.Class("NSWorkspace").Send("sharedWorkspace")
		for _, k := range w.keys {
			ws.Send("removeObserver:forKeyPath:", w.obj, darwin.String(k))
		}
	}
	w.remove()
	w.obj.Release()
	*w = axWatch{}
}

// running reports whether macOS says VoiceOver or Switch Control runs.
func running() bool {
	ws := darwin.Class("NSWorkspace").Send("sharedWorkspace")
	return ws.SendBool("isVoiceOverEnabled") ||
		(ws.SendBool("respondsToSelector:", darwin.Sel("isSwitchControlEnabled")) && ws.SendBool("isSwitchControlEnabled"))
}
