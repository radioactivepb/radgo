package widget

import (
	"git.radon.win/radon/radlib-go/intl/locale"
	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/window"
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
// means DirLTR here. It lays everything out again.
func (r *Root) SetDirection(d Direction) {
	if d != r.dir {
		r.dir = d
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
// inherited direction. It lays the subtree out again.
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
	b.dir = d
	if b.self != nil {
		themeChanged(b.self)
	}
	b.Relayout()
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
		switch k {
		case window.KeyLeft:
			return window.KeyRight
		case window.KeyRight:
			return window.KeyLeft
		}
	}
	return k
}
