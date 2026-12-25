package widget

import (
	"slices"

	"git.radon.win/radon/radgo/radui/window"
)

// The lives of popups: one whose owner is gone closes, and a modal layer
// dismisses the popovers it would cover, except those it was opened from.

// layersOf returns the layers that w is part of: the layer its tree is
// shown in, those that layer was opened from, and so on through the
// layers' owners.
func (r *Root) layersOf(w Widget) []*Layer {
	var out []*Layer
	for depth := 0; w != nil && depth < 64; depth++ {
		for w.WidgetBase().parent != nil {
			w = w.WidgetBase().parent
		}
		i := slices.IndexFunc(r.layers, func(l *Layer) bool { return l.Widget == w })
		if i < 0 {
			break
		}
		l := r.layers[i]
		out = append(append(out, l), l.from...)
		w = l.Owner
	}
	return out
}

// actOn notes that the user's input is going to w, until the returned
// function is called.
func (r *Root) actOn(w Widget) func() {
	var in []*Layer
	if len(r.layers) > 0 {
		in = r.layersOf(w)
	}
	return r.actIn(in)
}

// actIn makes in the layers that the user's input is going to, until the
// returned function is called. Input to a dialog window counts in its
// owner as input to the layers that the dialog was opened from.
func (r *Root) actIn(in []*Layer) func() {
	was := r.actingIn
	r.actingIn = in
	var up func()
	if d := r.dlg; d != nil && d.owner != nil {
		up = d.owner.actIn(d.from)
	}
	return func() {
		r.actingIn = was
		if up != nil {
			up()
		}
	}
}

// later returns fn for work that the input being handled starts and that
// calls back when it is done: a dialog that fn shows then ("Could not
// save") comes from the same layers.
func (r *Root) later(fn func()) func() {
	in := r.actingIn
	if len(in) == 0 {
		return fn
	}
	return func() {
		defer r.actIn(in)()
		fn()
	}
}

// dismissLayer calls l's Dismiss. While it runs, what it shows comes
// from l: a Dismiss that asks first ("discard changes?") is not
// dismissed again by its own dialog.
func (r *Root) dismissLayer(l *Layer) {
	was := r.actingIn
	r.actingIn = append(slices.Clip(was), l)
	defer func() { r.actingIn = was }()
	l.Dismiss()
}

// dismissUnderModal dismisses the popovers that a modal layer or a
// dialog window is about to cover, as menus are closed. One that the
// dialog is opened from stays below it, inside the window, as a popup
// window of its own would lie over the dialog.
func (r *Root) dismissUnderModal() {
	start := 0 // what is below an earlier modal layer was kept by it
	for i, l := range r.layers {
		if l.Modal {
			start = i + 1
		}
	}
	for _, l := range slices.Backward(slices.Clone(r.layers[start:])) {
		// Only popovers: what a layer made by hand does under a dialog is
		// its owner's choice.
		if _, ok := l.Widget.(*popover); !ok || l.Dismiss == nil || !r.hasLayer(l) {
			continue
		}
		if !slices.Contains(r.actingIn, l) {
			r.dismissLayer(l)
			continue
		}
		if l.native {
			r.closePopup(l)
			l.native = false
			r.needLayout = true
		}
	}
}

// ownerThere reports whether w is in r's tree and shown, or hidden only
// because the pointer or the keyboard left it (Base.hidByLeave).
func (r *Root) ownerThere(w Widget) bool {
	if w == nil || w.WidgetBase().root != r {
		return false
	}
	for ; w != nil; w = w.WidgetBase().parent {
		if b := w.WidgetBase(); b.hidden && !b.hidByLeave {
			return false
		}
	}
	return true
}

// heir makes to, a list or grid, answer for the layers that belong to
// something in its row widget w, which it is about to drop because the
// row was scrolled away or is built anew: the item is still there, and
// its menu stays open while the user reads it.
func (r *Root) heir(w, to Widget) {
	if r == nil || to == nil {
		return
	}
	for _, l := range r.layers {
		if !l.ownerShown {
			continue
		}
		switch l.Owner.(type) {
		case *Dropdown, *DatePicker, *ColorButton:
			continue // a pick goes through the widget, which is dropped
		}
		o := l.Owner
		if l.heir != nil {
			o = l.heir
		}
		for ; o != nil; o = o.WidgetBase().parent {
			if o == w {
				l.heir = to
				break
			}
		}
	}
}

// closeOrphans dismisses the layers whose owner was shown when they were
// pushed and has since left the tree or been hidden, such as the context
// menu of a row that is gone or the calendar of a closed dialog. A button
// that shows only while the pointer is on its row keeps its menu
// (ownerThere), as does a row that a list scrolls away or rebuilds
// (heir).
func (r *Root) closeOrphans() {
	for _, l := range slices.Clone(r.layers) {
		if !l.ownerShown || l.Dismiss == nil || l.passive || !r.hasLayer(l) {
			continue
		}
		if r.ownerThere(l.Owner) || r.ownerThere(l.heir) {
			continue
		}
		if p, ok := l.Widget.(*popover); ok && p.content.WidgetBase().outlives {
			continue
		}
		l.ownerShown = false // once, also for a Dismiss that keeps the layer
		r.dismissLayer(l)
	}
}

// pressKeepsFocus reports whether a press on target, f being the nearest
// focusable widget there (nil for none), leaves the keyboard where it
// is: on a toast, except in a text field of its Content, and on the
// panel of the dialog that has the keyboard.
func (r *Root) pressKeepsFocus(target, f Widget) bool {
	for w := target; w != nil; w = w.WidgetBase().parent {
		switch w := w.(type) {
		case *toastCard:
			_, text := f.(TextInputClient)
			return !text
		case *Dialog:
			return f == nil && r.focus != nil && r.focusWithin(w)
		}
	}
	return false
}

// typesText reports whether the key press e types a character into f, a
// text widget that can be edited: no shortcut may take it then. The
// character itself follows as a TextEvent.
func typesText(f Widget, e *KeyEvent) bool {
	if _, ok := f.(TextInputClient); !ok {
		return false
	}
	if ro, ok := f.(interface{ ReadOnly() bool }); ok && ro.ReadOnly() {
		return false
	}
	// AltGr (Ctrl+Alt on Windows) and the Mac's Option are used up by
	// the character they type, and make no shortcut then.
	if (e.Mods&^e.Layout.Consumed)&(window.ModCtrl|window.ModAlt|window.ModSuper) != 0 {
		return false
	}
	switch {
	case e.Key >= window.KeyA && e.Key <= window.KeyGrave:
		return true
	case e.Key >= window.KeyKP0 && e.Key <= window.KeyKPEqual && e.Key != window.KeyKPEnter:
		return e.NavKey() == e.Key // with Num Lock off it navigates
	}
	return false
}
