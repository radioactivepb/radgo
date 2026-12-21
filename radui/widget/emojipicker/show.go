package emojipicker

import (
	"git.radon.win/radon/radgo/radlib/unicode/emoji"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// ShowFor opens the picker in a popover at target's caret (below target
// when it has no caret) and returns a function that closes it. A pick
// closes it, puts the focus back on target and inserts the emoji there
// with widget.InsertText, then calls OnPick; Shift+click or Shift+Enter
// inserts and keeps it open. If target has left its window by then,
// nothing is inserted and OnPick is still called.
//
// It does nothing, and returns a function that does nothing, for a nil
// target, one not in a Root, or a read-only one (a ReadOnly method that
// reports true). Showing the picker again first closes it where it was.
func (p *Picker) ShowFor(target widget.Widget) (close func()) {
	if target == nil {
		return func() {}
	}
	r := target.WidgetBase().Root()
	if r == nil {
		return func() {}
	}
	if ro, ok := target.(interface{ ReadOnly() bool }); ok && ro.ReadOnly() {
		return func() {}
	}
	p.prepare()
	p.follow(target)
	if target.WidgetBase().Focusable() {
		// The popover gives the focus back to what had it when it
		// opened: the target, not the button that opened the picker.
		r.SetFocus(target)
	}
	p.target = target
	if tc, ok := target.(widget.TextInputClient); ok {
		s := tc.TextInputSpec()
		if s.CaretH > 0 {
			anchor := gfx.Rect{X: s.CaretX, Y: s.CaretY, W: max(1, s.CaretW), H: s.CaretH}
			return p.shown(r, r.ShowPopoverAt(p, anchor, window.PopupBelow, p.closed))
		}
	}
	return p.shown(r, target.WidgetBase().ShowPopover(p, window.PopupBelow, p.closed))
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
	p.follow(owner)
	return p.shown(r, owner.WidgetBase().ShowPopover(p, side, p.closed))
}

// prepare readies the picker for a new showing: it closes the last one,
// clears the search and takes in recent changes.
func (p *Picker) prepare() {
	p.close()
	p.target = nil
	p.topSec = -1
	p.SetQuery("")
	if p.recentUp {
		p.recentUp = false
		p.stale = true
	}
	p.Relayout()
}

// follow makes the picker take w's theme and direction: a popover at
// a caret belongs to no widget, so it would take the window's.
func (p *Picker) follow(w widget.Widget) {
	b := w.WidgetBase()
	p.SetThemeFunc(func(*widget.Theme) *widget.Theme { return b.Theme() })
	p.SetDirection(b.Direction())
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
	if target != nil && target.WidgetBase().Root() != nil {
		widget.InsertText(target, e.String())
	}
	if p.OnPick != nil {
		p.OnPick(Pick{Emoji: e, KeepOpen: keep})
	}
}
