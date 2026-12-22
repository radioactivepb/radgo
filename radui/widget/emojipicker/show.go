package emojipicker

import (
	"git.radon.win/radon/radgo/radlib/unicode/emoji"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// ShowFor opens the picker in a popover at target's caret (below target
// when it has no caret) and returns a function that closes it. For a
// target made of parts, such as RichEditor, the caret and the focus are
// those of its first part that edits text. A pick
// closes it, puts the focus back on target and inserts the emoji there
// with widget.InsertText, then calls OnPick; Shift+click or Shift+Enter
// inserts and keeps it open. If target has left its window by then,
// nothing is inserted and OnPick is still called.
//
// It does nothing, and returns a function that does nothing, for a nil
// target, one not in a Root, a disabled one, or a read-only one (a
// ReadOnly method that reports true). Showing the picker again first closes it where it was.
func (p *Picker) ShowFor(target widget.Widget) (close func()) {
	if target == nil {
		return func() {}
	}
	r := target.WidgetBase().Root()
	if r == nil {
		return func() {}
	}
	if ro, ok := target.(interface{ ReadOnly() bool }); ok && ro.ReadOnly() || target.WidgetBase().Disabled() {
		return func() {}
	}
	p.prepare()
	// The part that takes the keys: the target itself, or for an editor
	// made of parts (RichEditor) the text area inside it.
	editor := focusable(target)
	if editor != nil {
		// The popover gives the focus back to what had it when it
		// opened: the target, not the button that opened the picker.
		r.SetFocus(editor)
		if target.WidgetBase().Root() == nil {
			return func() {} // the focus change took it away
		}
	} else {
		editor = target
	}
	p.target = target
	if tc, ok := editor.(widget.TextInputClient); ok {
		s := tc.TextInputSpec()
		if s.CaretH > 0 {
			anchor := gfx.Rect{X: s.CaretX, Y: s.CaretY, W: max(1, s.CaretW), H: s.CaretH}
			return p.shown(r, editor.WidgetBase().ShowPopoverNear(p, anchor, window.PopupBelow, p.closed))
		}
	}
	return p.shown(r, target.WidgetBase().ShowPopover(p, window.PopupBelow, p.closed))
}

// focusable returns the part of w that takes the keys: the first of w
// and its descendants, in tree order, that can take the focus and edits
// text (a TextInserter or TextInputClient that is not read-only), else
// the first that can take the focus, or nil.
func focusable(w widget.Widget) widget.Widget {
	if f := findFocusable(w, true); f != nil {
		return f
	}
	return findFocusable(w, false)
}

// findFocusable returns the first focusable widget under w, one that
// edits text if text is set.
func findFocusable(w widget.Widget, text bool) widget.Widget {
	b := w.WidgetBase()
	if b.Hidden() {
		return nil
	}
	if b.Focusable() && (!text || editsText(w)) {
		return w
	}
	for _, c := range b.Children() {
		if f := findFocusable(c, text); f != nil {
			return f
		}
	}
	return nil
}

// editsText reports whether w is a text widget that takes edits.
func editsText(w widget.Widget) bool {
	if ro, ok := w.(interface{ ReadOnly() bool }); ok && ro.ReadOnly() {
		return false
	}
	_, ins := w.(widget.TextInserter)
	_, tic := w.(widget.TextInputClient)
	return ins || tic
}

// ShowAt opens the picker in a popover on side of owner and returns a
// function that closes it. Picks only call OnPick, for reactions and
// other uses that insert nothing. A pick closes it unless Shift was
// held. It does nothing for a nil owner or one not in a Root.
func (p *Picker) ShowAt(owner widget.Widget, side window.PopupSide) (close func()) {
	if owner == nil {
		return func() {}
	}
	r := owner.WidgetBase().Root()
	if r == nil {
		return func() {}
	}
	p.prepare()
	return p.shown(r, owner.WidgetBase().ShowPopover(p, side, p.closed))
}

// prepare readies the picker for a new showing: it closes the last one,
// clears the search and takes in recent changes.
func (p *Picker) prepare() {
	p.close()
	p.target = nil
	if p.recentUp {
		// Before the search is cleared, so the place it began at is
		// found in the new sections.
		p.recentUp = false
		p.stale = true
	}
	p.SetQuery("") // back to the section the search began in
	p.Relayout()
}

// shown records the popover's close function, puts the focus in the
// search field, and returns a function that closes this showing only.
func (p *Picker) shown(r *widget.Root, c func()) func() {
	p.closeFn = c
	p.showGen++
	gen := p.showGen
	r.SetFocus(p.search)
	return func() {
		if p.showGen == gen {
			p.close()
		}
	}
}

// close closes the picker's popover and its variants or tone popover.
func (p *Picker) close() {
	p.closeSub()
	if c := p.closeFn; c != nil {
		p.closeFn = nil
		c()
	}
}

// closed runs when the popover closes, however it was closed.
func (p *Picker) closed() {
	p.closeSub()
	p.closeFn = nil
	p.target = nil
	p.showGen++
}

// under reports whether w is target or inside it.
func under(w, target widget.Widget) bool {
	for ; w != nil; w = w.WidgetBase().Parent() {
		if w == target {
			return true
		}
	}
	return false
}

// rootOf returns w's Root, or nil for a nil w or one not in a Root.
func rootOf(w widget.Widget) *widget.Root {
	if w == nil {
		return nil
	}
	return w.WidgetBase().Root()
}

// insert puts s into target. A target that takes no inserts itself (a
// widget made of parts) gets it through editor, its part that edits
// text. With no such part, s goes to target as typed text, and only if
// target does not take it to editor, the part that had the focus, as
// the user's typing would.
func insert(target, editor widget.Widget, s string) {
	if _, ok := target.(widget.TextInserter); ok || editor == nil || editor == target {
		widget.InsertText(target, s)
		return
	}
	if editsText(editor) {
		widget.InsertText(editor, s) // refused whole, or in whole
		return
	}
	if !widget.InsertText(target, s) {
		widget.InsertText(editor, s)
	}
}

// shiftHeld reports whether Shift is held now.
func (p *Picker) shiftHeld() bool {
	r := p.Root()
	return r != nil && r.Mods().Has(window.ModShift)
}

// activate picks grid tile i, for a click or Enter.
func (p *Picker) activate(i int) {
	if i >= 0 && i < len(p.items) {
		p.pick(p.items[i], p.shiftHeld())
	}
}

// pick is the user's choice of e: it goes to the recent list, the
// popover closes unless keep is set, ShowFor's target gets e, and
// OnPick is called.
func (p *Picker) pick(e *emoji.Emoji, keep bool) {
	if e == nil {
		return
	}
	target := p.target
	p.addRecent(e)
	if !keep && p.closeFn != nil {
		p.close() // the focus goes back to target first
	}
	if r := rootOf(target); r != nil {
		// The part that takes the text: the one the focus went back
		// to, or, when that is gone (the target rebuilt its parts while
		// the picker was open), the one found now.
		editor := r.Focus()
		if keep || !under(editor, target) {
			editor = focusable(target)
			if !keep && editor != nil {
				r.SetFocus(editor)
			}
		}
		if editor != nil && rootOf(editor) != r {
			editor = nil // a focus handler took it away
		}
		if rootOf(target) == r {
			insert(target, editor, e.String())
		}
	}
	if p.OnPick != nil {
		p.OnPick(Pick{Emoji: e, KeepOpen: keep})
	}
}
