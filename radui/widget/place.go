package widget

import (
	"math"
	"sort"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// A scrolled text keeps its reader's place when it is laid out anew at
// another wrap width or line height (a resize, the UI scale, a font
// change): the line at the top of the view stays there, and a caret or
// text that was in view stays in view, rather than the offset in pixels
// staying while other text moves under it.
//
// The place is taken from the old layout and kept until the view or the
// caret moves, so that a run of changes (dragging a window's edge) does
// not creep, and going back to the old width goes back to the old view.

// readPlace is where a TextArea's or CodeEditor's reader is.
type readPlace struct {
	ok    bool
	rev   uint64 // TextArea: the text it is of; CodeEditor: its length
	lines int    // CodeEditor's line count
	caret int
	off   gfx.Point // the offset it was taken at, or last put at

	atTop, atEnd bool
	log          bool    // read-only: at its end the end matters, not the caret
	top          int     // offset (CodeEditor: line) of the first line in view
	frac         float64 // how far into that line the view starts, of its height
	caretIn      bool
	rel          float64 // the caret line's top below the view's, of the view's height
	x            float64 // the sideways offset, in the font's widths
}

// caretAt puts y, the offset that keeps the top of the view, where it
// keeps a caret that was in view too: its line is at content height top,
// h tall, in a view viewH tall. limit is the largest offset.
func (p *readPlace) caretAt(y, top, h, pad, viewH, limit float64) float64 {
	seen := func(off float64) bool { return top >= off && top+h+pad <= off+viewH }
	switch {
	case !p.caretIn:
		return y
	case p.atTop && seen(0):
		return 0
	case p.atEnd && (p.log || seen(limit)):
		return limit
	}
	y = top - p.rel*viewH
	// All of the caret's line in view, its top first in a view too
	// small for it.
	return min(max(y, top+h+2*pad-viewH), top)
}

// startY is the offset that keeps the top of the view, the top line now
// being at content height top, h tall.
func (p *readPlace) startY(top, h float64) float64 {
	switch {
	case p.atTop:
		return 0
	case p.atEnd:
		return math.MaxInt32
	}
	return top + p.frac*h
}

// textPlace is a TextArea's readPlace with the layout the offset
// belongs to and what that was made with.
type textPlace struct {
	lay     *paraLayout // nil once the place has been taken from it
	rev     uint64
	preedit string
	key     placeKey
	held    readPlace
}

// placeKey is what a change of moves the text under the offset.
type placeKey struct {
	wrap, lineH, lensH, adv, pad float64
}

// holdPlace takes the reader's place from the layout the offset belongs
// to, before the area is laid out another way or lets go of its fonts.
func (a *TextArea) holdPlace() {
	p := &a.place
	l := p.lay
	p.lay = nil
	if l == nil || p.rev != a.ed.rev || p.preedit != a.ed.preedit || a.s.view.H <= 0 {
		return
	}
	off, caret := a.s.off, a.ed.caret
	if h := &p.held; h.ok && h.rev == p.rev && h.off == off && h.caret == caret {
		return // nothing moved since it was taken
	}
	pad, view := p.key.pad, a.s.view.H
	ln := l.lineNear(off.Y - pad)
	h := max(1, ln.Ascent+ln.Descent)
	_, top, bot := a.ed.cursorIn(l)
	p.held = readPlace{
		ok: true, rev: p.rev, caret: caret, off: off,
		atTop: off.Y <= 0, atEnd: off.Y > 0 && off.Y >= a.s.content.H-view-1,
		log: a.ed.readOnly,
		top: ln.Start, frac: (off.Y - pad - (ln.Y - ln.Ascent)) / h,
		caretIn: pad+bot > off.Y && pad+top < off.Y+view,
		rel:     (pad + top - off.Y) / view,
		x:       off.X / max(1, p.key.adv),
	}
}

func (a *TextArea) placeKey() placeKey {
	f := a.ed.face()
	return placeKey{wrap: a.textWidth(), lineH: f.Metrics().LineHeight(), adv: f.Advance("0"), pad: a.pad()}
}

// leavePlace is called by sync before the scroll state takes the new
// layout: it holds the place if the text is laid out another way now.
func (a *TextArea) leavePlace() {
	if a.place.lay != nil && a.place.key != a.placeKey() {
		a.holdPlace()
	}
}

// restorePlace is called by sync once l, the text laid out now, is in the
// scroll state. It reports the offset that keeps a held place.
func (a *TextArea) restorePlace(l *paraLayout) (gfx.Point, bool) {
	p := &a.place
	key := a.placeKey()
	taken := p.lay == nil && p.held.ok && p.key != key
	p.lay, p.rev, p.preedit, p.key = l, a.ed.rev, a.ed.preedit, key
	h := &p.held
	if !taken || h.rev != a.ed.rev || h.caret != a.ed.caret || h.off != a.s.off {
		return gfx.Point{}, false
	}
	pad, view := key.pad, a.s.view.H
	ln := l.lineAt(min(h.top, len(l.Text)))
	y := h.startY(pad+ln.Y-ln.Ascent, ln.Ascent+ln.Descent)
	_, top, bot := a.ed.cursorIn(l)
	y = h.caretAt(y, pad+top, bot-top, pad, view, a.s.max().Y)
	return gfx.Point{X: h.x * key.adv, Y: y}, true
}

// lineNear returns the first line that ends below height y, or the last.
func (l *paraLayout) lineNear(y float64) (ln text.Line) {
	p := l.paraAtY(y)
	for k := range l.paras[p].lay.Lines {
		if ln = l.line(p, k); ln.Y+ln.Descent > y {
			break
		}
	}
	return ln
}

// codePlace is what a CodeEditor's offset was last laid out with: its
// lines move under the offset when the line height changes.
type codePlace struct {
	key  placeKey
	held readPlace
}

// restorePlace is called by sync once the content's new size is set, was
// being the view before. It reports the offset that keeps the reader's
// place when the lines are not as tall as they were.
func (c *CodeEditor) restorePlace(was Size) (gfx.Point, bool) {
	p := &c.place
	key := placeKey{lineH: c.lineH(), lensH: c.lensH(), adv: c.cellW(), pad: c.pad()}
	old := p.key
	p.key = key
	if old == key || old.lineH <= 0 || was.H <= 0 {
		return gfx.Point{}, false
	}
	off, view := c.s.off, was.H
	at := c.caret.Offset()
	cl := c.buf.LineOf(at)
	h := &p.held
	if !h.ok || h.rev != uint64(c.buf.Len()) || h.lines != c.buf.LineCount() || h.off != off || h.caret != at {
		// The top of shown line ln as the lines were.
		oldTop := func(ln int) float64 {
			y := float64(c.lineIndex(ln)) * old.lineH
			if v := c.view(); v != nil && len(v.lens) > 0 {
				y += float64(v.lensBefore(ln)) * old.lensH
			}
			return y
		}
		// The first shown line that ends below the top of the view.
		n := c.shownCount()
		k := min(n-1, sort.Search(n, func(k int) bool { return oldTop(c.indexLine(k))+old.lineH > off.Y-old.pad }))
		top := c.indexLine(max(0, k))
		ct := old.pad + oldTop(c.shownLine(cl))
		oldMax := oldTop(c.indexLine(n-1)) + old.lineH + 2*old.pad + barWide - view
		*h = readPlace{
			ok: true, rev: uint64(c.buf.Len()), lines: c.buf.LineCount(), caret: at, off: off,
			atTop: off.Y <= 0, atEnd: off.Y > 0 && off.Y >= oldMax-1,
			log: c.readOnly,
			top: top, frac: (off.Y - old.pad - oldTop(top)) / old.lineH,
			caretIn: ct+old.lineH > off.Y && ct < off.Y+view,
			rel:     (ct - off.Y) / view,
			x:       off.X / max(1, old.adv),
		}
	}
	top := c.buf.LineStart(min(h.top, c.buf.LineCount()-1))
	y := h.startY(key.pad+c.lineTop(c.buf.LineOf(top)), key.lineH)
	y = h.caretAt(y, key.pad+c.lineTop(cl), key.lineH, key.pad, c.s.view.H, c.s.max().Y)
	return gfx.Point{X: h.x * key.adv, Y: y}, true
}

// viewPlace is where the reader of a document in a ScrollView is: the
// widget at the top of the view, by its place in the tree (a theme may
// build the document's widgets anew), and how far into it the view
// starts.
type viewPlace struct {
	pending      bool // held for the layout going on
	ok           bool
	path         []int // child indexes from the ScrollView's content
	y, h         float64
	at           float64 // the held point, below the top of the view
	atTop, atEnd bool
	off, content float64 // the offset and content height it belongs to
	clamped      float64 // the offset Arrange left, for arranged to move
}

// document marks DocView and MarkdownView.
func (d *DocView) document() {}

// holdPlace takes the place of the reader of a document from the
// widgets as they are laid out, before they are laid out anew.
func (sv *ScrollView) holdPlace() { sv.holdPlaceAt(0) }

// holdPlaceAt is holdPlace for the point of the document at below the
// top of the view, which the new layout keeps there.
func (sv *ScrollView) holdPlaceAt(at float64) {
	p := &sv.place
	off := sv.s.off.Y
	if p.pending && p.off == off || !sv.s.v || sv.plain || len(sv.children) == 0 || sv.s.view.H <= 0 {
		return
	}
	if p.ok && p.off == off && p.at == at && p.content == sv.s.content.H {
		p.pending = true // nothing moved since it was taken
		return
	}
	w := sv.children[0]
	y := off + at - w.WidgetBase().rect.Y
	var path []int
	doc := false
	for {
		if _, ok := w.(interface{ document() }); ok {
			doc = true
		}
		// The first child that ends below the top of the view: the
		// tallest of those side by side (a list item, not its marker).
		best := -1
		var br gfx.Rect
		for i, c := range w.WidgetBase().children {
			b := c.WidgetBase()
			r := b.rect
			if !b.hidden && r.Y+r.H > y && (best < 0 || r.Y < br.Y || r.Y == br.Y && r.H > br.H) {
				best, br = i, r
			}
		}
		if best < 0 {
			break
		}
		w = w.WidgetBase().children[best]
		path = append(path, best)
		y -= br.Y
		if _, ok := w.(interface{ ChildOffset() gfx.Point }); ok {
			break // what is in it scrolls on its own
		}
	}
	if !doc {
		p.ok = false
		return
	}
	*p = viewPlace{
		pending: true, ok: true, path: path, y: y, h: w.WidgetBase().rect.H, at: at,
		// At an end of the document the reader stays there, unless a
		// point was asked for.
		atTop: at == 0 && off <= 0, atEnd: at == 0 && off > 0 && off >= sv.s.max().Y-1,
		off: off, content: sv.s.content.H,
	}
}

// arranged puts the held place back, once all of the content is laid
// out.
func (sv *ScrollView) arranged() {
	p := &sv.place
	if !p.pending {
		return
	}
	p.pending = false
	if sv.s.off.Y != p.clamped || len(sv.children) == 0 {
		p.ok = false // scrolled while being laid out: that wins
		return
	}
	w := sv.children[0]
	top := w.WidgetBase().rect.Y
	for _, i := range p.path {
		kids := w.WidgetBase().children
		if i >= len(kids) {
			p.ok = false
			return
		}
		w = kids[i]
		top += w.WidgetBase().rect.Y
	}
	y := p.y
	if y > 0 && p.h > 0 {
		y *= w.WidgetBase().rect.H / p.h // as far into it as before
	}
	switch {
	case p.atTop:
		y = 0
	case p.atEnd:
		y = sv.s.max().Y
	default:
		y += top - p.at
	}
	if y != sv.s.off.Y {
		sv.s.jump(gfx.Point{X: sv.s.off.X, Y: y})
		sv.Invalidate()
	}
	p.off, p.content = sv.s.off.Y, sv.s.content.H
}

// reanchor has l, a popup hanging from w, take its anchor from at again
// when new fonts, metrics or a new UI scale have moved what it hangs
// from. Between such changes it stays where it was opened, unless w is
// moved with it open (followMoved).
func (r *Root) reanchor(l *Layer, w Widget, at func() gfx.Rect) {
	seen := r.accEpoch // the count of such changes
	again := 0
	l.anchored = true
	l.follow = func() gfx.Rect {
		if r.accEpoch != seen {
			// A submenu finds its row only after its menu has moved, a
			// layout later.
			seen, again = r.accEpoch, 3
		}
		if again == 0 && !l.moved || w.WidgetBase().root != r {
			return l.Anchor
		}
		if again == 0 {
			return at()
		}
		again--
		if m, ok := l.Widget.(*menu); ok && m.hover >= 0 {
			m.ensureVisible(m.hover) // the rows have other heights
		}
		return at()
	}
}
