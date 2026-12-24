package widget

import "slices"

// closeHook is a function waiting for its Root's window to close.
type closeHook struct{ fn func() }

// AfterClose arranges for fn to run once r's window has closed, however
// it closed: in the Root's next Step(nil), which Run and RunApp's loops
// call, and for a Host that only has a Close method, inside Root.Close.
// Once App.Quit was called nothing runs, whether the window closed in
// that turn of the loop or RunApp closes it as it returns: the app is
// ending. It returns a function that drops fn. A widget that keeps state across
// windows, such as dock.Dock, uses it: a closed window's widgets are
// not detached, so Detacher tells them nothing. Call it on the UI
// goroutine.
//
// Experimental: new in 0.6.
func (r *Root) AfterClose(fn func()) (stop func()) {
	h := &closeHook{fn}
	r.closeHooks = append(r.closeHooks, h)
	return func() {
		h.fn = nil // it may be dropped by one that runs before it
		r.closeHooks = slices.DeleteFunc(r.closeHooks, func(x *closeHook) bool { return x == h })
	}
}

// runAfterClose runs the functions given to AfterClose, once, or drops
// them when the app is quitting.
func (r *Root) runAfterClose() {
	hooks := r.closeHooks
	r.closeHooks = nil
	top := r
	for o := top.ownerRoot(); o != nil; o = top.ownerRoot() {
		top = o
	}
	if top.set != nil && top.set.quit {
		return
	}
	for _, h := range hooks {
		if h.fn != nil {
			h.fn()
		}
	}
}
