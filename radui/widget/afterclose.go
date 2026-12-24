package widget

import "slices"

// closeHook is a function waiting for its Root's window to close.
type closeHook struct{ fn func() }

// AfterClose arranges for fn to run once r's window has closed, however
// it closed: in the Root's next Step(nil), which Run and RunApp's loops
// call, and for a Host that only has a Close method, inside Root.Close.
// The windows RunApp closes as it returns (App.Quit) run nothing. It
// returns a function that drops fn. A widget that keeps state across
// windows, such as dock.Dock, uses it: a closed window's widgets are
// not detached, so Detacher tells them nothing. Call it on the UI
// goroutine.
//
// Experimental: new in 0.6.
func (r *Root) AfterClose(fn func()) (stop func()) {
	h := &closeHook{fn}
	r.closeHooks = append(r.closeHooks, h)
	return func() {
		r.closeHooks = slices.DeleteFunc(r.closeHooks, func(x *closeHook) bool { return x == h })
	}
}

// runAfterClose runs the functions given to AfterClose, once.
func (r *Root) runAfterClose() {
	hooks := r.closeHooks
	r.closeHooks = nil
	for _, h := range hooks {
		h.fn()
	}
}
