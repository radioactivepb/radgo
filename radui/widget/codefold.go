package widget

import (
	"slices"
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radlib/text/diff"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// Code folding: the ranges come from the program (a language server, a
// syntax tree), the editor keeps which are closed.

// codeFoldLimit is the most fold ranges a CodeEditor keeps.
const codeFoldLimit = 100_000

// codeEllipsis stands for the hidden lines of a closed fold, on screen
// and in the text given to assistive technology.
const codeEllipsis = "…"

// FoldKind says what a FoldRange holds. The editor keeps it for the
// program; it does not change how the range looks or folds.
//
// Experimental: new in 0.6.
type FoldKind uint8

// FoldKind values.
//
// Experimental: new in 0.6.
const (
	FoldCode    FoldKind = iota // a block of code, or anything else
	FoldComment                 // a comment
	FoldImports                 // imports or includes
	FoldRegion                  // a region marked in the source
)

// FoldRange is a range of lines that can be folded away
// (CodeEditor.SetFoldRanges): folded, its first line stays and the
// lines after it, through the last, are hidden.
//
// Experimental: new in 0.6.
type FoldRange struct {
	// Start and End are zero-based lines, the first and last of the
	// range.
	Start, End int
	Kind       FoldKind
}

// codeFold is a FoldRange at the offsets of its first and last line's
// starts, which follow edits.
type codeFold struct {
	start, end int
	kind       FoldKind
	closed     bool
}

// SetFoldRanges replaces the ranges that can be folded. With any set, the
// gutter has a column of chevrons at the first line of each: a click on
// one folds or unfolds it, as do Ctrl+Shift+[ and Ctrl+Shift+] at the
// caret (Command+Shift+[ and ], or Command+Option+[ and ], on macOS). A
// closed fold shows "…" after its first line, and a click on that opens
// it; its first line also shows the diagnostics of the lines it hides
// (SetGutterMarks). Nil or none removes them all, and the column.
//
// A range that starts on the line where a closed one did stays closed, so
// a language server can send the ranges again after each edit. Ranges
// outside the text are dropped or cut to it, as are ranges of less than
// two lines, all but the longest of those that start on one line, and
// those past the 100 000th. Ranges follow edits until replaced, and
// SetText removes them.
//
// The caret is never hidden: moving it into a closed fold (Select, a
// search, GoToLine, undo, typing) opens the fold, and the arrow keys step
// over one.
//
// Experimental: new in 0.6.
func (c *CodeEditor) SetFoldRanges(ranges []FoldRange) {
	c.flush()
	n := c.buf.LineCount()
	closed := map[int]bool{}
	for _, f := range c.folds {
		if f.closed {
			closed[c.buf.LineOf(f.start)] = true
		}
	}
	for _, off := range c.foldWant {
		closed[c.buf.LineOf(off)] = true
	}
	c.foldWant = nil
	rs := make([]FoldRange, 0, min(len(ranges), codeFoldLimit))
	for _, r := range ranges {
		r.End = min(r.End, n-1)
		if r.Start < 0 || r.End <= r.Start {
			continue
		}
		if len(rs) == codeFoldLimit {
			break
		}
		rs = append(rs, r)
	}
	slices.SortStableFunc(rs, func(a, b FoldRange) int {
		if a.Start != b.Start {
			return a.Start - b.Start
		}
		return b.End - a.End // the longest first
	})
	rs = slices.CompactFunc(rs, func(a, b FoldRange) bool { return a.Start == b.Start })
	c.refold(-1, func() {
		c.folds = make([]codeFold, len(rs))
		start := c.lineStarts(2 * len(rs))
		for i, r := range rs {
			c.folds[i] = codeFold{start: start(r.Start), end: start(r.End), kind: r.Kind, closed: closed[r.Start]}
		}
		if len(rs) == 0 {
			c.folds = nil
		}
	})
}

// foldLines returns the first and last line of fold i; ok is false when
// edits have left it less than two lines.
func (c *CodeEditor) foldLines(i int) (first, last int, ok bool) {
	f := c.folds[i]
	first, last = c.buf.LineOf(f.start), c.buf.LineOf(f.end)
	return first, last, last > first
}

// FoldRanges returns the ranges set with SetFoldRanges where they are
// now, moved by the edits since, in order of their first line.
//
// Experimental: new in 0.6.
func (c *CodeEditor) FoldRanges() []FoldRange {
	c.flush()
	var out []FoldRange
	for i := range c.folds {
		if a, b, ok := c.foldLines(i); ok {
			out = append(out, FoldRange{Start: a, End: b, Kind: c.folds[i].kind})
		}
	}
	return out
}

// Folded returns the first lines of the closed folds, in order. Keep
// them to open a file again as it was left (SetFolded). With no ranges
// set, it returns the lines SetFolded holds for them.
//
// Experimental: new in 0.6.
func (c *CodeEditor) Folded() []int {
	c.flush()
	var out []int
	if len(c.folds) == 0 {
		for _, off := range c.foldWant {
			out = append(out, c.buf.LineOf(off))
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	for i := range c.folds {
		if a, _, ok := c.foldLines(i); ok && c.folds[i].closed {
			out = append(out, a)
		}
	}
	return out
}

// SetFolded closes the folds that start on lines, as Folded returned
// them, and opens all others. A caret in a fold that closes moves to the
// end of its first line.
//
// A line that no range starts on yet is remembered until the next
// SetFoldRanges, which closes a range that starts there, unless the
// caret is in it by then. So an app can call SetFolded as soon as it has
// set the text, before a language server has sent the ranges. The lines
// follow edits; SetText, another SetFolded and Fold, Unfold,
// ToggleFold, FoldAll and UnfoldAll, the user's included, forget them.
//
// Experimental: new in 0.6.
func (c *CodeEditor) SetFolded(lines []int) {
	c.flush()
	want := make(map[int]bool, min(len(lines), codeFoldLimit))
	for _, l := range lines[:min(len(lines), codeFoldLimit)] {
		want[l] = true
	}
	c.foldWant = nil
	c.refold(-1, func() {
		found := make(map[int]bool, len(want))
		for i := range c.folds {
			ln := c.buf.LineOf(c.folds[i].start)
			c.folds[i].closed = want[ln]
			found[ln] = true
		}
		n := c.buf.LineCount()
		for ln := range want {
			if !found[ln] && ln >= 0 && ln < n {
				c.foldWant = append(c.foldWant, c.buf.LineStart(ln))
			}
		}
		c.leaveFolds()
	})
}

// foldAt returns the innermost range holding line that is closed or not
// as asked, or -1.
func (c *CodeEditor) foldAt(line int, closed bool) int {
	if line < 0 || line >= c.buf.LineCount() {
		return -1
	}
	// Typing at the start of a range's first line leaves its offset in
	// the middle of the line.
	next := c.nextLineStart(line)
	j := sort.Search(len(c.folds), func(i int) bool { return c.folds[i].start >= next })
	for i := j - 1; i >= 0; i-- {
		if _, b, ok := c.foldLines(i); ok && b >= line && c.folds[i].closed == closed {
			return i
		}
	}
	return -1
}

// foldStarting returns the range that starts on line, a closed one
// first, or -1.
func (c *CodeEditor) foldStarting(line int) int {
	if len(c.folds) == 0 || line < 0 || line >= c.buf.LineCount() {
		return -1
	}
	ls := c.buf.LineStart(line)
	found := -1
	for i := sort.Search(len(c.folds), func(i int) bool { return c.folds[i].start >= ls }); i < len(c.folds); i++ {
		a, _, ok := c.foldLines(i)
		if a != line {
			break
		}
		if ok && (found < 0 || c.folds[i].closed) {
			found = i
		}
	}
	return found
}

// Fold closes the innermost open range that holds line (zero-based): the
// one that starts there, if one does. A caret in the hidden lines moves
// to the end of the fold's first line. It reports whether it closed one.
//
// Experimental: new in 0.6.
func (c *CodeEditor) Fold(line int) bool {
	c.flush()
	c.foldWant = nil
	i := c.foldAt(line, false)
	if i < 0 {
		return false
	}
	c.refold(c.buf.LineOf(c.folds[i].start), func() {
		c.folds[i].closed = true
		c.leaveFolds()
	})
	return true
}

// Unfold opens the closed folds that start on line or hide it. It
// reports whether it opened any.
//
// Experimental: new in 0.6.
func (c *CodeEditor) Unfold(line int) bool {
	c.flush()
	c.foldWant = nil
	var open []int
	for i := range c.folds {
		if !c.folds[i].closed {
			continue
		}
		if a, b, ok := c.foldLines(i); ok && a <= line && line <= b && (a == line || c.lineHidden(line)) {
			open = append(open, i)
		}
	}
	if len(open) == 0 {
		return false
	}
	c.refold(c.shownLine(line), func() {
		for _, i := range open {
			c.folds[i].closed = false
		}
	})
	return true
}

// ToggleFold opens the closed fold that starts on line, or else closes
// the innermost open range holding it (Fold). It reports whether it did
// either.
//
// Experimental: new in 0.6.
func (c *CodeEditor) ToggleFold(line int) bool {
	c.flush()
	if i := c.foldStarting(line); i >= 0 && c.folds[i].closed {
		return c.Unfold(line)
	}
	return c.Fold(line)
}

// FoldAll closes every range.
//
// Experimental: new in 0.6.
func (c *CodeEditor) FoldAll() {
	c.flush()
	c.foldWant = nil
	c.refold(-1, func() {
		for i := range c.folds {
			c.folds[i].closed = true
		}
		c.leaveFolds()
	})
}

// UnfoldAll opens every range.
//
// Experimental: new in 0.6.
func (c *CodeEditor) UnfoldAll() {
	c.flush()
	c.foldWant = nil
	c.refold(-1, func() {
		for i := range c.folds {
			c.folds[i].closed = false
		}
	})
}

// recountFolds counts the closed folds again and drops the view.
func (c *CodeEditor) recountFolds() {
	c.nClosed = 0
	for i := range c.folds {
		if c.folds[i].closed {
			c.nClosed++
		}
	}
	c.viewOK = false
	c.foldGen++
}

// buildView works out the hidden lines from the closed folds.
func (c *CodeEditor) buildView() {
	v := &c.vw
	v.spans, v.cum = v.spans[:0], v.cum[:0]
	for i := range c.folds {
		if !c.folds[i].closed {
			continue
		}
		a, b, ok := c.foldLines(i)
		if !ok {
			continue
		}
		s := codeSpan{a + 1, b}
		// The folds are in order of their first line.
		if n := len(v.spans); n > 0 && s.first <= v.spans[n-1].last+1 {
			v.spans[n-1].last = max(v.spans[n-1].last, s.last)
			continue
		}
		v.spans = append(v.spans, s)
	}
	n := 0
	for _, s := range v.spans {
		v.cum = append(v.cum, n)
		n += s.last - s.first + 1
	}
	v.cum = append(v.cum, n)
	v.lens = v.lens[:0]
	// The lenses are in order of their lines.
	span := 0
	for _, l := range c.lenses {
		ln := c.buf.LineOf(l.off)
		if len(v.lens) > 0 && v.lens[len(v.lens)-1] == ln {
			continue
		}
		for span < len(v.spans) && v.spans[span].last < ln {
			span++
		}
		if span < len(v.spans) && v.spans[span].first <= ln {
			continue
		}
		v.lens = append(v.lens, ln)
	}
	c.viewOK = true
}

// leaveFolds moves a caret that a fold has just hidden to the end of the
// fold's first line, and the anchor with it unless it is elsewhere in
// sight. An anchor hidden by itself moves out on the side of the caret:
// after the fold, or to the end of its first line.
func (c *CodeEditor) leaveFolds() {
	c.recountFolds()
	ln := c.buf.LineOf(c.caret.Offset())
	if !c.lineHidden(ln) {
		if a := c.buf.LineOf(c.anchor.Offset()); c.lineHidden(a) {
			if head := c.shownLine(a); ln > head {
				c.anchor.Set(c.buf.LineStart(c.nextLine(head)))
			} else {
				c.anchor.Set(c.buf.LineEnd(head))
			}
			c.buf.Seal()
		}
		return
	}
	to := c.buf.LineEnd(c.shownLine(ln))
	if c.anchor.Offset() == c.caret.Offset() || c.lineHidden(c.buf.LineOf(c.anchor.Offset())) {
		c.anchor.Set(to)
	}
	c.caret.Set(to)
	c.hasPrefer = false
	c.buf.Seal()
}

// refold changes the folds with f and leaves line at (-1 for the top line
// in view) where it is on screen. The caret ends in sight. Info boxes
// close if the text moves: a language server sends the ranges again after
// every edit, and that must not take the signature being shown away.
func (c *CodeEditor) refold(at int, f func()) {
	var old []codeSpan
	if v := c.view(); v != nil {
		old = slices.Clone(v.spans)
	}
	column := len(c.folds) > 0
	c.keepPlace(at, func() {
		f()
		c.recountFolds()
		c.showCaret()
		var now []codeSpan
		if v := c.view(); v != nil {
			now = v.spans
		}
		if !slices.Equal(old, now) || column != (len(c.folds) > 0) {
			c.closeInfos(false)
		}
		if c.comp != nil && c.lineHidden(c.buf.LineOf(c.comp.word)) {
			c.CloseCompletions()
		}
	})
	c.Invalidate()
	c.selMoved()
}

// keepPlace changes what rows there are with f, and scrolls so that line
// at (-1 for the top line in view) stays where it is on screen, unless
// the text is at its top. A wheel glide goes on, to the place it was
// going to.
func (c *CodeEditor) keepPlace(at int, f func()) {
	shown := c.Theme() != nil && !c.rect.Empty()
	var delta float64
	if shown {
		if at < 0 || c.lineTop(at) < c.s.off.Y || c.lineTop(at) > c.s.off.Y+c.rect.H {
			at = c.lineAtY(0)
		}
		delta = c.lineTop(at) - c.s.off.Y
	}
	target, was := c.s.target, c.s.off.Y
	f()
	if shown {
		c.scrollRange()
		if y := c.s.off.Y; y > 0 {
			p := gfx.Point{X: c.s.off.X, Y: c.lineTop(min(at, c.buf.LineCount()-1)) - delta}
			to := p
			if c.s.stopAnim != nil {
				to = gfx.Point{X: target.X, Y: target.Y + p.Y - was}
			}
			c.s.setOffset(p)
			c.s.target = c.s.snap(to)
		}
		c.placeCompletions()
		c.noteView() // rows may have come or gone without a scroll
	}
}

// openFolds opens the closed folds that hide line ln.
func (c *CodeEditor) openFolds(ln int) {
	if !c.lineHidden(ln) {
		return
	}
	for i := range c.folds {
		if c.folds[i].closed {
			if a, b, ok := c.foldLines(i); ok && a < ln && ln <= b {
				c.folds[i].closed = false
			}
		}
	}
	c.recountFolds()
	c.Invalidate()
}

// openFoldsAt is openFolds for many lines, given in order.
func (c *CodeEditor) openFoldsAt(lines []int) {
	if c.nClosed == 0 {
		return
	}
	opened := false
	for i := range c.folds {
		if !c.folds[i].closed {
			continue
		}
		if a, b, ok := c.foldLines(i); ok {
			if k := sort.SearchInts(lines, a+1); k < len(lines) && lines[k] <= b {
				c.folds[i].closed, opened = false, true
			}
		}
	}
	if opened {
		c.recountFolds()
		c.Invalidate()
	}
}

// showCaret opens the folds that hide the caret.
func (c *CodeEditor) showCaret() {
	if c.nClosed > 0 {
		c.openFolds(c.buf.LineOf(c.caret.Offset()))
	}
}

// adjustFolds moves the fold ranges through changes to the buffer.
func (c *CodeEditor) adjustFolds(runs []codeRun) {
	if len(c.folds) == 0 {
		return
	}
	gone := false
	for i := range c.folds {
		f := &c.folds[i]
		for k := range runs {
			f.start, _ = runs[k].move(f.start, false)
			f.end, _ = runs[k].move(f.end, false)
		}
		gone = gone || f.end <= f.start
	}
	if gone {
		c.folds = slices.DeleteFunc(c.folds, func(f codeFold) bool { return f.end <= f.start })
		c.recountFolds()
	}
}

// skipFolds is where an arrow key that would move the caret from one
// offset to another, into a closed fold, takes it instead: past the fold
// going forward, to the end of its first line going back.
func (c *CodeEditor) skipFolds(from, to int) int {
	if c.nClosed == 0 {
		return to
	}
	ln := c.buf.LineOf(to)
	if !c.lineHidden(ln) {
		return to
	}
	head := c.shownLine(ln)
	if to > from {
		if n := c.nextLine(head); n < c.buf.LineCount() {
			return c.buf.LineStart(n)
		}
	}
	return c.buf.LineEnd(head)
}

// foldKey handles the fold and unfold shortcuts.
func (c *CodeEditor) foldKey(e *KeyEvent) bool {
	if len(c.folds) == 0 || (e.Key != window.KeyLeftBracket && e.Key != window.KeyRightBracket) {
		return false
	}
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	if m != ModCommand|window.ModShift && !(macKeys && m == ModCommand|window.ModAlt) {
		return false
	}
	ln := c.buf.LineOf(c.caret.Offset())
	if e.Key == window.KeyLeftBracket {
		c.Fold(ln)
	} else {
		c.Unfold(ln)
	}
	return true
}

// --- the gutter and the marker ---

// foldColW is the width of the gutter's column of chevrons, or 0 with no
// fold ranges.
func (c *CodeEditor) foldColW() float64 {
	if len(c.folds) == 0 {
		return 0
	}
	return float64(int(c.cellW()*1.6 + 0.999))
}

// paintFoldChevron draws the chevron of line ln, whose top is y, in the
// gutter: pointing right when closed, down when open.
func (c *CodeEditor) paintFoldChevron(p *Painter, ln int, y float64) {
	i := c.foldStarting(ln)
	if i < 0 {
		return
	}
	w := c.foldColW()
	cx, cy := c.gutterW()-1-w/2-1, y+c.lineH()/2
	s := c.cellW() * 0.38
	col := p.Theme.TextMuted
	var pts []gfx.Point
	if c.folds[i].closed {
		col = p.Theme.Text
		pts = []gfx.Point{{X: cx - s/2, Y: cy - s}, {X: cx + s/2, Y: cy}, {X: cx - s/2, Y: cy + s}}
	} else {
		pts = []gfx.Point{{X: cx - s, Y: cy - s/2}, {X: cx, Y: cy + s/2}, {X: cx + s, Y: cy - s/2}}
	}
	p.Polyline(pts, 1.4, col)
}

// closedAt reports whether line ln is the first line of a closed fold.
func (c *CodeEditor) closedAt(ln int) bool {
	if c.nClosed == 0 {
		return false
	}
	i := c.foldStarting(ln)
	return i >= 0 && c.folds[i].closed
}

// foldMark is the box of the "…" after line ln, the first of a closed
// fold, in the editor's coordinates.
func (c *CodeEditor) foldMark(ln int) gfx.Rect {
	ox, oy := c.origin()
	r := c.row(ln)
	x := r.textWidth()
	cw, lh := c.cellW(), c.lineH()
	return gfx.Rect{X: ox + x + cw*0.6, Y: oy + c.lineTop(ln) + 2, W: cw * 2.2, H: lh - 4}
}

// paintFoldMark draws the "…" of line ln.
func (c *CodeEditor) paintFoldMark(p *Painter, ln int) {
	b := c.foldMark(ln)
	t := p.Theme
	fill, ink := t.Text.WithAlpha(28), t.TextMuted
	// In the colour of the worst diagnostic it stands for.
	if m, ok := c.hiddenDiag(ln); ok {
		ink = codeMarkColor(t, m)
		fill = ink.WithAlpha(48)
	}
	p.FillRound(b, 3, fill)
	if c.ellipsis == nil {
		c.ellipsis = c.face().Layout(codeEllipsis, text.Options{Align: text.AlignLeft})
	}
	p.DrawLayout(c.ellipsis, b.X+(b.W-c.ellipsis.Width)/2, b.Y+(b.H-c.ellipsis.Height)/2, ink)
}

// foldHit returns the line whose chevron or "…" is at p, in the editor's
// coordinates.
func (c *CodeEditor) foldHit(p gfx.Point) (ln int, ok bool) {
	if len(c.folds) == 0 || c.Theme() == nil {
		return 0, false
	}
	_, oy := c.origin()
	ln, ok = c.rowAt(p.Y - oy)
	if !ok {
		return 0, false
	}
	if gw := c.gutterW(); p.X < gw {
		return ln, p.X >= max(gw-1-c.foldColW()-2, c.markerX()+c.markerW()) && p.X < gw-1 && c.foldStarting(ln) >= 0
	}
	if !c.closedAt(ln) {
		return 0, false
	}
	b := c.foldMark(ln)
	return ln, p.X >= b.X && p.X < b.X+b.W
}

// --- for assistive technology ---

// codeHidden is bytes [a, b) of the text, the hidden lines of a fold,
// which assistive technology is given as codeEllipsis at byte at of its
// copy of the text.
type codeHidden struct{ a, b, at int }

// accBuild brings the copy of the text given to assistive technology up
// to date: the whole text, but for the lines inside closed folds.
func (c *CodeEditor) accBuild() {
	if v := c.buf.Version(); c.accOK && c.accVer == v && c.accGen == c.foldGen {
		return
	}
	c.accVer, c.accGen, c.accOK = c.buf.Version(), c.foldGen, true
	c.accCut = c.accCut[:0]
	v := c.view()
	if v == nil {
		c.accText = c.slice(0, c.buf.Len())
		return
	}
	var sb strings.Builder
	at := 0
	snap := c.buf.Snapshot()
	write := func(a, b int) {
		for ch := range snap.Chunks(a, b) {
			sb.Write(ch)
		}
	}
	for _, s := range v.spans {
		a, b := c.buf.LineEnd(s.first-1), c.buf.LineEnd(s.last)
		write(at, a)
		c.accCut = append(c.accCut, codeHidden{a, b, sb.Len()})
		sb.WriteString(codeEllipsis)
		at = b
	}
	write(at, c.buf.Len())
	c.accText = sb.String()
}

// accOff maps an offset of the text to one of the copy accBuild made.
func (c *CodeEditor) accOff(off int) int {
	i := sort.Search(len(c.accCut), func(i int) bool { return c.accCut[i].a >= off })
	if i == 0 {
		return off
	}
	h := c.accCut[i-1]
	if off >= h.b {
		return off - h.b + h.at + len(codeEllipsis)
	}
	return h.at
}

// docOff maps an offset of the copy back to the text: the place before an
// ellipsis is the end of the fold's first line, and the place after it
// the end of its last.
func (c *CodeEditor) docOff(at int) int {
	i := sort.Search(len(c.accCut), func(i int) bool { return c.accCut[i].at >= at })
	if i == 0 {
		return at
	}
	h := c.accCut[i-1]
	if at < h.at+len(codeEllipsis) {
		return h.a
	}
	return at - h.at - len(codeEllipsis) + h.b
}

// accSetText makes the text s as an assistive technology asks. It was
// given the text without the folded lines, so only what s changes of
// that is replaced, as one undo step, and the lines it did not see stay:
// those of a fold go only when s has its "…" no more. It reports false,
// changing nothing, when it cannot tell where the folded lines belong.
func (c *CodeEditor) accSetText(s string) bool {
	c.accBuild()
	old := c.accText
	if len(c.accCut) == 0 {
		c.replace(0, c.buf.Len(), s)
		return true
	}
	// A value with bare "\n" for a CRLF file, or with "\r\n" for an LF
	// one, takes the file's line breaks: the folded lines keep theirs.
	if !strings.Contains(s, "\r") || !strings.Contains(old, "\r") {
		s = c.lineBreaks(s)
	}
	edits, ok := codeAccEdits(old, s, c.accCut, nil)
	if !ok {
		return false
	}
	for i := range edits {
		a := c.docOff(edits[i].Off)
		edits[i].Off, edits[i].Len = a, c.docOff(edits[i].Off+edits[i].Len)-a
	}
	c.replaceEach(edits)
	return true
}

// replaceEach makes edits, which are in the order of the text and do not
// overlap, as one undo step and one change, and leaves a bare caret
// after the last.
func (c *CodeEditor) replaceEach(edits []buffer.Edit) {
	if len(edits) == 0 || c.readOnly {
		return
	}
	c.buf.Seal()
	defer c.buf.Seal()
	if e := edits[0]; len(edits) == 1 {
		c.replace(e.Off, e.Off+e.Len, string(e.Text))
		return
	}
	c.EndSnippet()
	end := 0
	lines := make([]int, 0, 2*len(edits)) // those the edits start and end on
	for i, e := range edits {
		lines = append(lines, c.buf.LineOf(e.Off), c.buf.LineOf(e.Off+e.Len))
		if i == len(edits)-1 {
			end += e.Off + len(e.Text)
		} else {
			end += len(e.Text) - e.Len
		}
	}
	c.openFoldsAt(lines)
	if err := c.buf.Apply(edits); err != nil {
		return
	}
	c.caret.Set(end)
	c.anchor.Set(end)
	c.edited()
}

// codeAccEdits returns the edits, with offsets of old, that make old into
// s. old is the text assistive technology was given, which has "…" for
// hidden lines at cuts. An edit takes such a "…" out, and so the lines
// with it, only if s has fewer "…" than old. ok is false when that cannot
// be kept to. opt is for tests.
func codeAccEdits(old, s string, cuts []codeHidden, opt *diff.Options) (edits []buffer.Edit, ok bool) {
	removable := strings.Count(old, codeEllipsis) - strings.Count(s, codeEllipsis)
	var o diff.Options
	if opt != nil {
		o = *opt
	}
	edits, removed, ok := codeAccByLines(old, s, cuts, o)
	if ok && removed <= max(0, removable) {
		return edits, true
	}
	// The diff failed (the text is too large for it), or lost track of a
	// "…" that s still has, as when lines are moved. With as many of them
	// as before, they are taken to be the same ones in order.
	if removable != 0 {
		return nil, false
	}
	was, now := codeEllipses(old), codeEllipses(s)
	kept := make([][2]int, len(cuts))
	for i, h := range cuts {
		k, _ := slices.BinarySearch(was, h.at)
		kept[i] = [2]int{h.at, now[k]}
	}
	return codeAccBetween(nil, old, s, [2]int{0, len(old)}, [2]int{0, len(s)}, kept), true
}

// codeEllipses returns where the "…" of s are.
func codeEllipses(s string) []int {
	var at []int
	for i := 0; ; i += len(codeEllipsis) {
		k := strings.Index(s[i:], codeEllipsis)
		if k < 0 {
			return at
		}
		i += k
		at = append(at, i)
	}
}

// codeAccByLines is codeAccEdits by a comparison of the lines, and of the
// words where lines differ. removed is the number of cuts whose "…" the
// edits take out. ok is false when a comparison is too large.
func codeAccByLines(old, s string, cuts []codeHidden, o diff.Options) (edits []buffer.Edit, removed int, ok bool) {
	lines := o
	lines.StripCR = true // a line keeps its break if that is all that differs
	sc, err := diff.Text([]byte(old), []byte(s), diff.Lines, &lines)
	if err != nil {
		return nil, 0, false
	}
	next := 0 // the next cut
	for i := 0; i < len(sc.Edits); {
		e := sc.Edits[i]
		i++
		if e.Op == diff.Equal {
			for next < len(cuts) && cuts[next].at < e.AEnd {
				next++
			}
			continue
		}
		// A run of lines that differ.
		was, now := [2]int{e.AStart, e.AEnd}, [2]int{e.BStart, e.BEnd}
		for ; i < len(sc.Edits) && sc.Edits[i].Op != diff.Equal; i++ {
			was[1], now[1] = sc.Edits[i].AEnd, sc.Edits[i].BEnd
		}
		first := next
		for next < len(cuts) && cuts[next].at < was[1] {
			next++
		}
		kept, ok := codeAccKept(old, s, was, now, cuts[first:next], o)
		if !ok {
			return nil, 0, false
		}
		removed += next - first - len(kept)
		edits = codeAccBetween(edits, old, s, was, now, kept)
	}
	return edits, removed, true
}

// codeAccKept returns, for the cuts in the lines was of old whose "…" is
// still in the lines now of s, where it is in both.
func codeAccKept(old, s string, was, now [2]int, cuts []codeHidden, o diff.Options) (kept [][2]int, ok bool) {
	if len(cuts) == 0 {
		return nil, true
	}
	have, want := old[was[0]:was[1]], s[now[0]:now[1]]
	a, b := codeEllipses(have), codeEllipses(want)
	to := map[int]int{} // from a "…" of have to the one of want it stays as
	switch {
	case len(a) == len(b):
		for i := range a {
			to[a[i]] = b[i]
		}
	case len(b) > 0:
		sc, err := diff.Text([]byte(have), []byte(want), diff.Words, &o)
		if err != nil {
			return nil, false
		}
		k := 0
		for _, e := range sc.Edits {
			if e.Op != diff.Equal {
				continue
			}
			for k < len(a) && a[k] < e.AStart {
				k++
			}
			for ; k < len(a) && a[k] < e.AEnd; k++ {
				to[a[k]] = a[k] - e.AStart + e.BStart
			}
		}
	}
	for _, h := range cuts {
		at := h.at - was[0]
		x, ok := to[at]
		// Of "…" that touch, one taken out is as good as another: it is
		// the user's, not the one that stands for lines.
		for p := at - len(codeEllipsis); !ok && p >= 0 && strings.HasPrefix(have[p:], codeEllipsis); p -= len(codeEllipsis) {
			if x, ok = to[p]; ok {
				delete(to, p)
			}
		}
		if ok {
			kept = append(kept, [2]int{h.at, now[0] + x})
		}
	}
	return kept, true
}

// codeAccBetween appends the edits that make the bytes was of old into
// the bytes now of s, leaving alone the "…" that kept pairs: of each,
// where it is in old and in s.
func codeAccBetween(edits []buffer.Edit, old, s string, was, now [2]int, kept [][2]int) []buffer.Edit {
	a, b := was[0], now[0]
	add := func(a1, b1 int) {
		have, want := old[a:a1], s[b:b1]
		if have != want {
			p, q := codeCommon(have, want)
			edits = append(edits, buffer.Edit{Off: a + p, Len: len(have) - p - q, Text: []byte(want[p : len(want)-q])})
		}
	}
	for _, k := range kept {
		add(k[0], k[1])
		a, b = k[0]+len(codeEllipsis), k[1]+len(codeEllipsis)
	}
	add(was[1], now[1])
	return edits
}

// trackPointer keeps the pointer's shape right: a hand over a chevron, a
// "…" or a code lens.
func (c *CodeEditor) trackPointer(e Event) {
	pe, ok := e.(*PointerEvent)
	switch {
	case !ok:
		if len(c.folds) == 0 && len(c.lenses) == 0 && !c.hot {
			return
		}
	case pe.Kind == PointerLeave:
		c.hotAt = gfx.Point{X: -1, Y: -1}
	default:
		c.hotAt = pe.Pos
	}
	hot := false
	var lens *codeLens
	if c.hotAt.X >= 0 {
		if len(c.folds) > 0 {
			_, hot = c.foldHit(c.hotAt)
		}
		if lens = c.lensHit(c.hotAt); lens != nil {
			hot = true
		}
	}
	if lens != c.lensHot {
		c.lensHot = lens
		c.Invalidate()
	}
	if hot != c.hot {
		c.hot = hot
		if c.root != nil {
			c.root.CursorChanged()
		}
	}
}
