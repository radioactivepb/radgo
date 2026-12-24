package widget

import (
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// Code lenses: small text on a row of its own above a line, such as "3
// references" or "Run test", which can be clicked. codeview.go makes the
// room for it.

const (
	// codeLineLenses is the most lenses shown above one line.
	codeLineLenses = 32
	// codeLensTitle is the longest title of a lens, in bytes.
	codeLensTitle = 256
)

// CodeLens is a line of text shown above a line of a CodeEditor
// (CodeEditor.SetCodeLenses), such as the number of uses of what the line
// declares, or a command to run a test.
//
// Experimental: new in 0.6.
type CodeLens struct {
	// Line is the zero-based line it is above.
	Line int
	// Title is what it says. Line breaks show as spaces, and more than
	// 256 bytes are cut.
	Title string
	// OnClick, if set, is called when the lens is clicked, on the UI
	// goroutine; nil makes it text that cannot be clicked.
	OnClick func()
}

// codeLens is a CodeLens at the offset off of its line's start, which
// follows edits.
type codeLens struct {
	off  int
	l    CodeLens
	lay  *text.Layout // of the title, in face
	face *text.Face
}

// SetCodeLenses replaces the code lenses; nil or none removes them. A
// line with lenses gets a row above it, where they stand side by side in
// the order given, from the line's indentation. They stay with their
// lines as the text is edited, until replaced; those of a deleted line go
// with it, and SetText removes them all.
// The view keeps its place as rows come and go above it.
//
// Lenses on lines outside the text and those with no Title are dropped,
// as are those past the 100 000th; a line shows its first 32. Assistive
// technology finds those in view as buttons.
//
// Experimental: new in 0.6.
func (c *CodeEditor) SetCodeLenses(lenses []CodeLens) {
	c.flush()
	n := c.buf.LineCount()
	var out []*codeLens
	start := c.lineStarts(len(lenses))
	for _, l := range lenses {
		if len(out) == codeMarkLimit {
			break
		}
		l.Title = codeHintText(l.Title)
		if l.Title == "" || l.Line < 0 || l.Line >= n {
			continue
		}
		out = append(out, &codeLens{off: start(l.Line), l: l})
	}
	slices.SortStableFunc(out, func(a, b *codeLens) int { return a.off - b.off })
	at := -1
	if c.Theme() != nil && !c.rect.Empty() {
		// Keep the caret's line where it is, if it is in view.
		ln := c.buf.LineOf(c.caret.Offset())
		if y := c.lineTop(ln) - c.s.off.Y; y >= 0 && y < c.rect.H {
			at = ln
		}
	}
	// A press on a lens outlasts a new list that has it too: a language
	// server's lenses come again after each pause in typing.
	var down *codeLens
	if d := c.lensDown; d != nil {
		for _, l := range out {
			if l.off == d.off && l.l.Title == d.l.Title && l.l.OnClick != nil {
				down = l
				break
			}
		}
	}
	c.keepPlace(at, func() {
		c.lenses, c.lensRight = out, 0
		c.lensHot, c.lensDown = nil, down
		c.viewOK = false
	})
	c.Invalidate()
}

// CodeLenses returns the lenses with their Line where it is now, moved by
// the edits since SetCodeLenses, in line order.
//
// Experimental: new in 0.6.
func (c *CodeEditor) CodeLenses() []CodeLens {
	c.flush()
	var out []CodeLens
	for _, l := range c.lenses {
		x := l.l
		x.Line = c.buf.LineOf(l.off)
		out = append(out, x)
	}
	return out
}

// adjustLenses moves the lenses through changes to the buffer. Those of
// a line that is deleted go with it: on the next line, "Run test" would
// run another test than the one below it.
func (c *CodeEditor) adjustLenses(runs []codeRun) {
	gone := false
	for _, l := range c.lenses {
		for k := 0; k < len(runs) && l.off >= 0; k++ {
			y, lost := runs[k].move(l.off, true)
			if lost {
				y, gone = -1, true
			}
			l.off = y
		}
	}
	if gone {
		c.lenses = slices.DeleteFunc(c.lenses, func(l *codeLens) bool { return l.off < 0 })
	}
}

// lensFace is the face of the lenses: the text face, smaller.
func (c *CodeEditor) lensFace() *text.Face {
	t := c.Theme()
	return t.Face(Regular, math.Round(t.FontSize*0.85))
}

// lensH is the height of a row of lenses.
func (c *CodeEditor) lensH() float64 { return math.Ceil(c.lensFace().Metrics().LineHeight()) }

// lensesAt returns the lenses above line ln, the indexes [i, j) of
// c.lenses.
func (c *CodeEditor) lensesAt(ln int) (i, j int) {
	if len(c.lenses) == 0 {
		return 0, 0
	}
	ls, next := c.buf.LineStart(ln), c.nextLineStart(ln)
	i = sort.Search(len(c.lenses), func(k int) bool { return c.lenses[k].off >= ls })
	for j = i; j < len(c.lenses) && j-i < codeLineLenses && c.lenses[j].off < next; j++ {
	}
	return i, j
}

func (l *codeLens) layout(f *text.Face) *text.Layout {
	if l.lay == nil || l.face != f {
		t := l.l.Title
		if !utf8.ValidString(t) {
			t = strings.ToValidUTF8(t, "�")
		}
		l.lay, l.face = f.Layout(t, text.Options{Align: text.AlignLeft}), f
	}
	return l.lay
}

// lensRects returns the lenses above the shown line ln and their boxes,
// in the editor's coordinates.
func (c *CodeEditor) lensRects(ln int) (lenses []*codeLens, boxes []gfx.Rect) {
	i, j := c.lensesAt(ln)
	if i == j {
		return nil, nil
	}
	ox, oy := c.origin()
	ls := c.buf.LineStart(ln)
	r := c.row(ln)
	x := ox + r.caretAt(r.leftEdge(c.indentEnd(ls, c.buf.LineEnd(ln))-ls))
	h := c.lensH()
	y := oy + c.lineTop(ln) - h
	f := c.lensFace()
	gap := c.lensGap()
	for _, l := range c.lenses[i:j] {
		w := l.layout(f).Width
		boxes = append(boxes, gfx.Rect{X: x, Y: y, W: w, H: h})
		x += w + gap
	}
	return c.lenses[i:j], boxes
}

// lensGap is the space between two lenses, which holds a "|".
func (c *CodeEditor) lensGap() float64 { return math.Round(c.cellW() * 2) }

// paintLenses draws the lenses above line ln.
func (c *CodeEditor) paintLenses(p *Painter, ln int) {
	lenses, boxes := c.lensRects(ln)
	if lenses == nil {
		return
	}
	t := p.Theme
	f := c.lensFace()
	for k, l := range lenses {
		b := boxes[k]
		lay := l.layout(f)
		col := t.TextMuted
		if l == c.lensHot {
			col = t.Accent
		}
		ty := b.Y + (b.H-lay.Height)/2
		p.DrawLayout(lay, b.X, ty, col)
		if l == c.lensHot {
			p.Fill(gfx.Rect{X: b.X, Y: b.Y + b.H - 2, W: b.W, H: 1}, col)
		}
		if k > 0 {
			p.Fill(gfx.Rect{X: math.Round(b.X - c.lensGap()/2), Y: b.Y + 3, W: 1, H: b.H - 6}, t.TextMuted.WithAlpha(110))
		}
	}
	// Let a sideways scroll reach the end of the lenses seen.
	ox, _ := c.origin()
	last := boxes[len(boxes)-1]
	c.lensRight = max(c.lensRight, last.X+last.W-ox)
}

// lensHit returns the lens that can be clicked at p, in the editor's
// coordinates.
func (c *CodeEditor) lensHit(p gfx.Point) *codeLens {
	if len(c.lenses) == 0 || c.Theme() == nil || p.X < c.gutterW() || p.Y < 0 || p.Y >= c.rect.H {
		return nil
	}
	ln := c.lineAtY(p.Y)
	lenses, boxes := c.lensRects(ln)
	for k, b := range boxes {
		if p.X >= b.X && p.X < b.X+b.W && p.Y >= b.Y && p.Y < b.Y+b.H && lenses[k].l.OnClick != nil {
			return lenses[k]
		}
	}
	return nil
}

// lensEvent gives a click on a lens to it, and reports whether e was part
// of one.
func (c *CodeEditor) lensEvent(e *PointerEvent) bool {
	switch e.Kind {
	case PointerDown:
		if l := c.lensHit(e.Pos); l != nil {
			if e.Button == window.ButtonLeft {
				c.dragUnit, c.lensDown = 0, l
				return true
			}
		}
		c.lensDown = nil
	case PointerMove:
		return c.lensDown != nil && c.pressed
	case PointerUp:
		if l := c.lensDown; l != nil && e.Button == window.ButtonLeft {
			c.lensDown = nil
			if c.lensHit(e.Pos) == l {
				l.l.OnClick()
			}
			return true
		}
	case PointerCancel:
		c.lensDown = nil
	}
	return false
}

// lensAccess adds a node for each lens above the lines in view.
func (c *CodeEditor) lensAccess(ac *AccessContext, first, last int) {
	if len(c.lenses) == 0 {
		return
	}
	for ln := first; ln <= last; ln = c.nextLine(ln) {
		i, _ := c.lensesAt(ln)
		lenses, boxes := c.lensRects(ln)
		for k, l := range lenses {
			n := ac.Virtual(i+k, boxes[k])
			n.Name = l.l.Title
			if l.l.OnClick != nil {
				n.Role = a11y.RoleButton
				n.Actions = []a11y.Action{a11y.Click}
			} else {
				n.Role = a11y.RoleLabel
			}
		}
	}
}

// lensRequest clicks the lens of node key for assistive technology.
func (c *CodeEditor) lensRequest(key int, r a11y.Request) bool {
	if key < 0 || key >= len(c.lenses) || r.Kind != a11y.DoAction || r.Action != a11y.Click {
		return false
	}
	if f := c.lenses[key].l.OnClick; f != nil {
		f()
	}
	return true
}

// accReveal scrolls the lens of node key into view, for assistive
// technology.
func (c *CodeEditor) accReveal(key int) {
	if key < 0 || key >= len(c.lenses) || c.Theme() == nil {
		return
	}
	c.flush()
	ln := c.buf.LineOf(c.lenses[key].off)
	if c.lineHidden(ln) {
		return
	}
	c.s.reveal(gfx.Rect{X: c.s.physX(), Y: c.lineTop(ln) - c.lensH(), W: 1, H: c.lensH() + c.lineH() + 2*c.pad()})
}
