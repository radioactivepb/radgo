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
	was := r.actingIn
	r.actingIn = nil
	if len(r.layers) > 0 {
		r.actingIn = r.layersOf(w)
	}
	return func() { r.actingIn = was }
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

// closeOrphans dismisses the layers whose owner was shown when they were
// pushed and has since left the tree or been hidden, such as the context
// menu of a row that is gone or the calendar of a closed dialog.
func (r *Root) closeOrphans() {
	for _, l := range slices.Clone(r.layers) {
		if !l.ownerShown || l.Dismiss == nil || l.passive || !r.hasLayer(l) {
			continue
		}
		if l.Owner.WidgetBase().root == r && shownInTree(l.Owner) {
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
