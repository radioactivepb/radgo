package widget

import (
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// codeRestDelay is how long the pointer rests before OnRest, as for tips.
const codeRestDelay = 600 * time.Millisecond

// codeInfo is one info box shown with ShowInfo.
type codeInfo struct {
	root  *Root
	name  string
	mark  *buffer.Mark
	layer *Layer
	box   *codeInfoBox
	hover bool
}

// codeInfoBox holds an info's widget and notes when the pointer is over
// it.
type codeInfoBox struct {
	Base
	child   Widget
	hovered bool
	onLeave func()
}

func newCodeInfoBox(w Widget) *codeInfoBox {
	b := &codeInfoBox{child: w}
	b.SetChildren(w)
	return b
}

// Measure is the info's widget's size.
func (b *codeInfoBox) Measure(cs Constraints) Size { return MeasureChild(b.child, cs) }

// Arrange gives the info's widget the whole box.
func (b *codeInfoBox) Arrange() { b.child.WidgetBase().SetRect(b.Bounds()) }

// Paint draws nothing: the info's widget draws itself.
func (b *codeInfoBox) Paint(*Painter) {}

// keepsFocus leaves the keyboard in the editor when the box is clicked.
func (b *codeInfoBox) keepsFocus() bool { return true }

// Event notes whether the pointer is over the box.
func (b *codeInfoBox) Event(e Event) bool {
	if pe, ok := e.(*PointerEvent); ok {
		switch pe.Kind {
		case PointerEnter, PointerMove:
			b.hovered = true
		case PointerLeave:
			b.hovered = false
			if b.onLeave != nil {
				b.onLeave()
			}
		}
	}
	return false
}

// OffsetAt returns the text offset nearest p, a point in the editor's
// coordinates (as PointerEvent.Pos gives them). OffsetRect answers in
// window coordinates: subtract WindowRect's X and Y from a point of its
// rectangle before passing it here.
func (c *CodeEditor) OffsetAt(p gfx.Point) int {
	if c.Theme() == nil {
		return 0
	}
	c.flush()
	return c.offsetAt(p)
}

// OffsetRect returns the rectangle of the character at off, in window
// coordinates (not the editor's, which OffsetAt takes), one line high; at
// the end of a line it is one cell wide.
// It is empty while the editor has no theme (is not in a Root). For an
// offset in folded lines it is the fold's "…".
func (c *CodeEditor) OffsetRect(off int) gfx.Rect {
	if c.Theme() == nil {
		return gfx.Rect{}
	}
	c.flush()
	off = c.runeOff(c.clampOff(off))
	ln := c.buf.LineOf(off)
	if c.lineHidden(ln) {
		m := c.foldMark(c.shownLine(ln))
		wr := c.WindowRect()
		return gfx.Rect{X: wr.X + m.X, Y: wr.Y + m.Y - 2, W: m.W, H: c.lineH()}
	}
	ox, oy := c.origin()
	x := c.caretX(ln, off)
	w := c.cellW()
	if end := c.buf.LineEnd(ln); off < end {
		_, n := c.buf.RuneAt(off)
		r := c.row(ln)
		x1, x2 := c.spanX(r, ln, off, off+n) // the character, without hints
		if x2 != x1 {
			w, x = math.Abs(x2-x1), min(x1, x2)
		}
	}
	wr := c.WindowRect()
	return gfx.Rect{X: wr.X + ox + x, Y: wr.Y + oy + c.lineTop(ln), W: w, H: c.lineH()}
}

// textAt returns the offset of the character under p, in the editor's
// coordinates; ok is false over the gutter, below the last line or past
// the end of a line.
func (c *CodeEditor) textAt(p gfx.Point) (off int, ok bool) {
	if c.Theme() == nil || p.X < c.gutterW() {
		return 0, false
	}
	_, oy := c.origin()
	ln, ok := c.rowAt(p.Y - oy)
	if !ok {
		return 0, false
	}
	if _, ok := c.hintUnder(p); ok {
		return 0, false
	}
	off = c.offsetAt(p)
	r := c.OffsetRect(off)
	wr := c.WindowRect()
	if wx := p.X + wr.X; off >= c.buf.LineEnd(ln) && wx > r.X {
		return 0, false // past the end of the line
	} else if wx < r.X && off > c.buf.LineStart(ln) {
		// offsetAt rounds to the nearest edge: the character is the one
		// before.
		off = c.runeOff(off - 1)
	}
	return off, true
}

// restMove restarts the rest timer as the pointer moves over the editor.
func (c *CodeEditor) restMove(p gfx.Point) {
	if c.restCancel != nil {
		c.restCancel()
		c.restCancel = nil
	}
	if c.resting && math.Hypot(p.X-c.restAt.X, p.Y-c.restAt.Y) > c.lineH()/2 {
		c.resting = false
		c.closeInfos(true)
	}
	r := c.root
	if r == nil || c.OnRest == nil {
		return
	}
	c.restCancel = r.After(codeRestDelay, func() {
		c.restCancel = nil
		if c.root != r || c.pressed || c.OnRest == nil {
			return
		}
		if off, ok := c.textAt(p); ok {
			c.restAt, c.resting = p, true
			c.OnRest(off)
		}
	})
}

// restStop cancels a pending OnRest.
func (c *CodeEditor) restStop() {
	if c.restCancel != nil {
		c.restCancel()
		c.restCancel = nil
	}
}

// InfoOptions are the options of CodeEditor.ShowInfo. A nil
// *InfoOptions, and the zero value, show the info below its text, where
// it takes no input.
type InfoOptions struct {
	// Above puts the info above the text, where there is room for it,
	// and below it otherwise. False puts it below, where there is room.
	Above bool
	// Hover marks a hover info, shown for the text under a resting
	// pointer (CodeEditor.OnRest). It also closes when the pointer moves
	// away from where it rested and does not go onto the info, and it
	// takes pointer input (to scroll or select its text). One that comes
	// after the pointer moved on (an answer from a slow server) is not
	// shown; a caller that asks a server drops answers to an earlier
	// OnRest itself. False means an info such as a signature shown while
	// typing, which never takes input.
	Hover bool
}

// ShowInfo shows w in a small layer at the text at offset (InfoOptions
// say on which side; nil means the defaults), replacing the info of the
// same name; the layer follows the text as it is edited.
// The keyboard stays in the editor. The editor closes every info on
// Escape, when it scrolls, when it loses the keyboard and on a click in
// it; CloseInfo closes one. A hover info (InfoOptions.Hover) closes in
// more cases.
func (c *CodeEditor) ShowInfo(name string, offset int, w Widget, opt *InfoOptions) {
	r := c.root
	if r == nil || w == nil {
		return
	}
	var o InfoOptions
	if opt != nil {
		o = *opt
	}
	hover := o.Hover
	c.CloseInfo(name)
	if hover && !c.resting {
		return
	}
	in := &codeInfo{root: r, name: name, mark: c.buf.NewMark(c.runeOff(c.clampOff(offset)), buffer.Before), hover: hover}
	in.box = newCodeInfoBox(w)
	side := window.PopupBelow
	if o.Above {
		side = window.PopupAbove
	}
	in.layer = &Layer{Widget: in.box, Side: side, Owner: c, passive: !hover, Overlay: hover}
	in.layer.Anchor = c.OffsetRect(in.mark.Offset())
	in.layer.follow = func() gfx.Rect { return c.OffsetRect(in.mark.Offset()) }
	if hover {
		in.box.onLeave = func() {
			r.After(50*time.Millisecond, func() {
				// Back over the rest point keeps it.
				if c.root == r && !c.resting && !in.box.hovered {
					c.dropInfoOf(in)
				}
			})
		}
	}
	c.infos = append(c.infos, in)
	r.Push(in.layer)
}

// CloseInfo closes the info of the given name, if it shows.
func (c *CodeEditor) CloseInfo(name string) {
	for i, in := range c.infos {
		if in.name == name {
			c.infos = append(c.infos[:i:i], c.infos[i+1:]...)
			c.dropInfo(in)
			return
		}
	}
}

// InfoShown reports whether the info of the given name shows: the
// editor closes infos on its own (Escape, scrolling, a click), so a
// caller that refreshes one asks here first.
func (c *CodeEditor) InfoShown(name string) bool {
	return slices.ContainsFunc(c.infos, func(in *codeInfo) bool { return in.name == name })
}

// dropInfoOf closes in if it still shows.
func (c *CodeEditor) dropInfoOf(in *codeInfo) {
	if i := slices.Index(c.infos, in); i >= 0 {
		c.infos = slices.Delete(c.infos, i, i+1)
		c.dropInfo(in)
	}
}

// detachHook closes the completion list, which cannot be drawn without
// the editor's theme (#435), and the infos while their Root is known,
// and stops the rest timer: the editor left the tree.
func (c *CodeEditor) detachHook() {
	c.CloseCompletions()
	c.restStop()
	c.resting = false
	c.closeInfos(false)
}

// closeInfos closes every info, or only the hover ones.
func (c *CodeEditor) closeInfos(hoverOnly bool) {
	keep := c.infos[:0]
	var drop []*codeInfo
	for _, in := range c.infos {
		if hoverOnly && !in.hover {
			keep = append(keep, in)
		} else {
			drop = append(drop, in)
		}
	}
	clear(c.infos[len(keep):])
	c.infos = keep
	for _, in := range drop {
		c.dropInfo(in)
	}
}

func (c *CodeEditor) dropInfo(in *codeInfo) {
	in.mark.Remove()
	in.root.Pop(in.layer)
}

// infoEvent applies the editor's close rules for infos to an event, and
// reports whether it consumed the event (an Escape that closed them).
func (c *CodeEditor) infoEvent(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerMove:
			if !c.pressed {
				c.restMove(e.Pos)
			}
		case PointerLeave:
			c.restStop()
			if len(c.infos) > 0 && c.root != nil {
				r := c.root
				r.After(50*time.Millisecond, func() {
					if c.root != r {
						return
					}
					for _, in := range slices.Clone(c.infos) {
						if in.hover && !in.box.hovered {
							c.dropInfoOf(in)
						}
					}
				})
			}
			c.resting = false
		case PointerDown:
			c.restStop()
			c.closeInfos(false)
		case PointerScroll:
			c.restStop()
		}
	case *KeyEvent:
		c.restStop()
		if e.Pressed && e.Key == window.KeyEscape && len(c.infos) > 0 && c.comp == nil {
			c.closeInfos(false)
			return true
		}
	case *FocusEvent:
		if !e.Focused {
			c.restStop()
			c.closeInfos(false)
		}
	}
	return false
}
