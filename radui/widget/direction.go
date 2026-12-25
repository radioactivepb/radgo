package widget

import (
	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// Direction is the horizontal layout direction of a widget subtree:
// which side its rows start from. It mirrors layout, not text: the
// order of glyphs inside a string is set by the Unicode bidirectional
// algorithm from the text itself, whatever the layout direction.
type Direction uint8

// Direction values.
const (
	// DirInherit, the zero value, takes the parent's direction (for a
	// popup or menu, the direction of the widget that opened it), and
	// at the top of the tree the Root's.
	DirInherit Direction = iota
	// DirLTR lays rows out from left to right.
	DirLTR
	// DirRTL mirrors the layout for right-to-left scripts such as
	// Arabic and Hebrew.
	DirRTL
)

// String returns "inherit", "ltr" or "rtl".
func (d Direction) String() string {
	switch d {
	case DirLTR:
		return "ltr"
	case DirRTL:
		return "rtl"
	}
	return "inherit"
}

// LocaleDirection returns DirRTL for a locale written right to left
// (Arabic, Hebrew, Persian, Urdu and other locales whose likely script
// is right to left) and DirLTR otherwise. An app translated into such a
// language passes it to Root.SetDirection; the Root does not do so by
// itself, so an untranslated app keeps its left-to-right layout under
// any locale:
//
//	root.SetDirection(widget.LocaleDirection(root.Locale()))
func LocaleDirection(t locale.Tag) Direction {
	if t.IsRightToLeft() {
		return DirRTL
	}
	return DirLTR
}

// Direction returns the Root's layout direction: DirLTR unless
// SetDirection chose DirRTL.
func (r *Root) Direction() Direction {
	if r.dir == DirRTL {
		return DirRTL
	}
	return DirLTR
}

// SetDirection sets the layout direction of the whole window; widgets
// with a direction of their own (Base.SetDirection) keep it. DirInherit
// means DirLTR here. When the resulting direction changes it lays
// everything out again.
func (r *Root) SetDirection(d Direction) {
	before := r.Direction()
	r.dir = d
	if r.Direction() != before {
		r.relayoutAll()
	}
}

// Direction returns the widget's layout direction, DirLTR or DirRTL:
// its own if SetDirection gave it one, else the nearest ancestor's (for
// a popup, its opener's), else the Root's. A detached widget with no
// direction of its own reports DirLTR.
func (b *Base) Direction() Direction {
	for w := b; w != nil; {
		if w.dir != DirInherit {
			return w.dir
		}
		switch {
		case w.parent != nil:
			w = w.parent.WidgetBase()
		case w.owner != nil && w.owner.WidgetBase().root == w.root:
			w = w.owner.WidgetBase()
		default:
			if w.root != nil {
				return w.root.Direction()
			}
			return DirLTR
		}
	}
	return DirLTR
}

// SetDirection gives the widget and its descendants a layout direction
// of their own, such as a left-to-right block of numbers or a media
// player bar inside a right-to-left window. DirInherit goes back to the
// inherited direction. When the resulting direction changes it lays the
// subtree out again, with the open layers whose Owner is in it.
//
// In a right-to-left subtree the containers (Flex and so Row, Column,
// Toolbar and StatusBar, Grid and so Form, Stack, Padding) and Tabs
// place their children as the mirror image of the left-to-right layout,
// about their own vertical centre line: the first child of a Row is at
// the right, Form labels are on the right of their fields, AlignStart
// and JustifyStart mean the right edge, and an inset or margin's Left
// is kept on the right (it acts as the start side). Labels with
// text.AlignStart align to the right. Left and Right arrows in Tabs,
// Toolbars and radio groups follow the visual order. Tab still moves
// focus in tree order, which is reading order: right to left along a
// mirrored row.
func (b *Base) SetDirection(d Direction) {
	if d == b.dir {
		return
	}
	before := b.Direction()
	b.dir = d
	if b.Direction() == before {
		return // the subtree's layout is unchanged
	}
	if b.self == nil {
		b.Relayout()
		return
	}
	themeChanged(b.self)
	b.Relayout()
	if b.root != nil {
		b.root.ownedLayersChanged(b.self)
	}
}

// ownedLayersChanged tells the open layers that inherit their direction
// from top's subtree (through their owner, also through a layer opened
// from such a layer, like a submenu) that it changed, and repaints
// them: a popup label whose alignment flips without a rect change would
// otherwise not be repainted. It follows the owner Base.Direction
// resolves through (the one Push recorded, in the same Root), and loops
// until no more layers join, so the order of the layers does not
// matter.
func (r *Root) ownedLayersChanged(top Widget) {
	changed := []Widget{top}
	done := map[*Layer]bool{}
	for grew := true; grew; {
		grew = false
		for _, l := range r.layers {
			if done[l] || l.Widget == nil {
				continue
			}
			lb := l.Widget.WidgetBase()
			if lb.dir != DirInherit || lb.owner == nil || lb.owner.WidgetBase().root != lb.root || !underAny(lb.owner, changed) {
				continue // a direction of its own, or not from this subtree
			}
			done[l] = true
			themeChanged(l.Widget)
			lb.Relayout()
			changed = append(changed, l.Widget)
			grew = true
		}
	}
}

// underAny reports whether w is one of tops or a descendant of one.
func underAny(w Widget, tops []Widget) bool {
	for ; w != nil; w = w.WidgetBase().parent {
		if containsWidget(tops, w) {
			return true
		}
	}
	return false
}

// rtl reports whether b lays out right to left.
func (b *Base) rtl() bool { return b.Direction() == DirRTL }

// mirrorX returns r reflected about the vertical centre line of a
// container of width w: the right-to-left placement of a rectangle laid
// out left to right.
func mirrorX(r gfx.Rect, w float64) gfx.Rect {
	r.X = w - r.X - r.W
	return r
}

// visualKey swaps Left and Right in a right-to-left subtree, so key
// handlers written for left-to-right order ("Right is next") follow the
// visual order.
func (b *Base) visualKey(k window.Key) window.Key {
	if b.rtl() {
		return mirrorKey(k)
	}
	return k
}

// mirrorKey swaps Left and Right.
func mirrorKey(k window.Key) window.Key {
	switch k {
	case window.KeyLeft:
		return window.KeyRight
	case window.KeyRight:
		return window.KeyLeft
	}
	return k
}

// visualAlign returns a with start and end resolved to the right and
// left in a right-to-left subtree. Left to right it is a unchanged, so
// a right-to-left paragraph there still aligns by its own direction.
func (b *Base) visualAlign(a text.Align) text.Align {
	if b.rtl() {
		switch a {
		case text.AlignStart:
			return text.AlignRight
		case text.AlignEnd:
			return text.AlignLeft
		}
	}
	return a
}
