package widget

// FocusWithinWatcher is implemented by widgets that act when the
// keyboard focus comes into them or leaves them, such as a panel that
// slides away when the focus leaves it. A FocusEvent tells only the
// focused widget itself; this tells the widgets around it.
//
// FocusWithinChanged(true) is called when the focus came to the widget
// or one inside it, and FocusWithinChanged(false) when it then left, for
// another widget or for none (a click on something that cannot take the
// focus). Both are called at the Root's next Frame, not during the move,
// so a handler may change the tree; a widget that got and lost the focus
// between two frames is told false only. A menu, popover or dialog that
// takes the focus above the widget does not count as leaving it: the
// widget hears of it only if the focus is elsewhere once that layer is
// gone. Removing the focused widget from the tree does not count either,
// until the focus moves again, and a widget that is itself removed is
// told nothing. A window that loses the desktop's focus keeps its focused
// widget, so nothing is called.
type FocusWithinWatcher interface {
	// FocusWithinChanged tells whether the focus is within the widget now.
	FocusWithinChanged(within bool)
}

// focusWatch is a FocusWithinWatcher that has had the focus: within is
// whether it was told so.
type focusWatch struct {
	w      Widget
	within bool
}

// noteFocus remembers the watchers around w, which now has the focus, so
// that syncFocusWithin tells them when it leaves, and has the
// InnerWindows around w return to it.
func (r *Root) noteFocus(w Widget) {
	focused, from := w, w
	for ; w != nil; from, w = w, w.WidgetBase().parent {
		if o, ok := w.(*InnerWindow); ok && from == o.content {
			o.last = focused
		}
		if _, ok := w.(FocusWithinWatcher); !ok {
			continue
		}
		known := false
		for _, e := range r.focusWatched {
			known = known || e.w == w
		}
		if !known {
			r.focusWatched = append(r.focusWatched, focusWatch{w: w})
		}
	}
}

// syncFocusWithin tells the watchers where the focus is now. Frame calls
// it.
func (r *Root) syncFocusWithin() {
	if len(r.focusWatched) == 0 || r.focus == nil && r.focusLost {
		return
	}
	// The layer that has the keyboard: watchers below it wait.
	at := -1
	switch {
	case r.focus != nil:
		at = r.layerIndex(r.focus)
	case r.keyLayer() != nil:
		at = len(r.layers)
	}
	var keep []focusWatch
	type call struct {
		w      FocusWithinWatcher
		within bool
	}
	var calls []call
	for _, e := range r.focusWatched {
		if e.w.WidgetBase().root != r {
			continue
		}
		within := r.focusWithin(e.w)
		switch {
		case within:
			if !e.within {
				e.within = true
				calls = append(calls, call{e.w.(FocusWithinWatcher), true})
			}
			keep = append(keep, e)
		case r.layerIndex(e.w) < at:
			keep = append(keep, e)
		default:
			calls = append(calls, call{e.w.(FocusWithinWatcher), false})
		}
	}
	// Set before the calls: a handler that moves the focus adds to it.
	r.focusWatched = keep
	if len(calls) == 0 {
		return
	}
	r.hold()
	defer r.release()
	for _, c := range calls {
		// The handler before may have removed this one.
		if c.w.(Widget).WidgetBase().root == r {
			c.w.FocusWithinChanged(c.within)
		}
	}
}

// layerIndex returns the index of the layer w is in, or -1 for the
// content (and a detached widget).
func (r *Root) layerIndex(w Widget) int {
	c := chain(w)
	if len(c) == 0 {
		return -1
	}
	for i, l := range r.layers {
		if l.Widget == c[0] {
			return i
		}
	}
	return -1
}
