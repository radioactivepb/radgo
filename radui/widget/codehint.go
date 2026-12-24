package widget

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radlib/unicode/width"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Inlay hints: text that is shown inside a line and is not part of it.
//
// A line with hints is laid out as one string with the hints' text put in
// (codeRow.ins says where), so the hints take their room in the line.
// Every place that turns a text offset into a place on screen or back
// goes through the row's toDisp, leftEdge, rightEdge and fromDisp, which
// count them in.

const (
	// codeHintTextLimit is the longest hint a CodeEditor shows, in bytes.
	codeHintTextLimit = 256
	// codeLineHints is the most hints shown on one line.
	codeLineHints = 64
)

// InlayHint is text a CodeEditor shows inside a line, dimmed, such as the
// type of a variable or the name of a parameter
// (CodeEditor.SetInlayHints). It is not part of the text: the caret steps
// over it, and copying, searching and column numbers leave it out.
//
// Experimental: new in 0.6.
type InlayHint struct {
	// Offset is the byte offset in the text where the hint shows.
	Offset int
	// Text is what it says. Tabs and line breaks show as spaces, and
	// more than 256 bytes are cut.
	Text string
	// PaddingLeft and PaddingRight leave a space before and after it.
	PaddingLeft, PaddingRight bool
	// Leading says the hint belongs to the text after it, as the name of
	// a parameter does: the caret at Offset is drawn after it, and what
	// is typed there stays after it. Otherwise it belongs to the text
	// before it, as an inferred type does: the caret is drawn before it,
	// and what is typed there pushes it along. Where both kinds are at
	// one offset, those of the text before show first, and the caret and
	// what is typed come before all of them.
	Leading bool
	// Tooltip, if set, shows when the pointer rests on the hint.
	Tooltip string
}

// codeHint is an InlayHint at the offset off, which follows edits, with
// the text to show (without padding).
type codeHint struct {
	off   int
	shown string
	h     InlayHint
	gone  bool // its place was deleted (adjustHints)
}

// codeInsert is a hint in a laid-out line: n bytes of display text,
// padding included, at offset at of the line with its tabs expanded.
type codeInsert struct {
	at, n   int
	cells   int // columns it takes
	leading bool
	tip     string // the hint's Tooltip
}

func codeHintOrder(a, b codeHint) int {
	if a.off != b.off {
		return a.off - b.off
	}
	// At one offset, what belongs to the text before comes first.
	x, y := 0, 0
	if a.h.Leading {
		x = 1
	}
	if b.h.Leading {
		y = 1
	}
	return cmp.Compare(x, y)
}

// codeHintText is s as a hint shows it: one line of valid UTF-8 of at
// most codeHintTextLimit bytes.
func codeHintText(s string) string {
	if len(s) > codeHintTextLimit {
		n := codeHintTextLimit
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n] + "…"
	}
	s = strings.ToValidUTF8(s, "�")
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == 0x85 || r == 0x2028 || r == 0x2029 {
			return ' '
		}
		return r
	}, s)
}

// SetInlayHints replaces the inlay hints; nil or none removes them. They
// move with the text as it is edited, until replaced, and SetText
// removes them. A hint whose surroundings are deleted goes with them.
//
// Offsets are clamped to the text. Hints with no Text are dropped, as
// are those past the 100 000th, and a line shows its first 64. Lines
// longer than a few kilobytes, which are laid out in pieces, show none.
//
// Experimental: new in 0.6.
func (c *CodeEditor) SetInlayHints(hints []InlayHint) {
	c.flush()
	c.hints, c.hintCols = nil, 0
	for _, h := range hints {
		if len(c.hints) == codeMarkLimit {
			break
		}
		s := codeHintText(h.Text)
		if s == "" {
			continue
		}
		h.Tooltip = codeCutTip(h.Tooltip)
		c.hints = append(c.hints, codeHint{off: c.runeOff(c.clampOff(h.Offset)), shown: s, h: h})
	}
	slices.SortStableFunc(c.hints, codeHintOrder)
	c.measureHints()
	// The lines are laid out again when next in view. (relayHints does
	// nothing with no hints, and the old ones may all be gone.)
	for i, r := range c.rows {
		if r.pieces == nil {
			c.dropRow(i)
		}
	}
	if c.Theme() != nil && !c.rect.Empty() {
		c.scrollRange()
		c.placeCompletions()
	}
	c.Invalidate()
}

// InlayHints returns the hints where they are now, moved by the edits
// since SetInlayHints, in order.
//
// Experimental: new in 0.6.
func (c *CodeEditor) InlayHints() []InlayHint {
	c.flush()
	var out []InlayHint
	for _, h := range c.hints {
		x := h.h
		x.Offset = h.off
		out = append(out, x)
	}
	return out
}

// relayHints lays lines out again where which hints show has changed.
// Lines laid out in pieces show none.
func (c *CodeEditor) relayHints() {
	if len(c.hints) == 0 {
		return
	}
	for i, r := range c.rows {
		if r.pieces == nil {
			c.dropRow(i)
		}
	}
}

// measureHints sets hintCols, the width in columns of the widest line
// with hints.
func (c *CodeEditor) measureHints() {
	tw := c.tabWidth()
	lines := c.buf.LineCount()
	start := c.lineStarts(len(c.hints))
	for i := 0; i < len(c.hints); {
		// The line of the next hint, at or after the last one's.
		off := c.hints[i].off
		var ln int
		if len(c.hints) < 64 {
			ln = c.buf.LineOf(off)
		} else {
			ln = sort.Search(lines, func(k int) bool { return start(k) > off }) - 1
		}
		ls, next := start(ln), c.buf.Len()+1
		le := c.buf.Len()
		if ln+1 < lines {
			next = start(ln + 1)
			le = next - 1 // a "\r" counted in does no harm
		}
		cells, n := 0, 0
		for ; i < len(c.hints) && c.hints[i].off < next; i++ {
			if n++; n <= codeLineHints {
				cells += c.hints[i].cells()
			}
		}
		// A line has no more columns than tw times its bytes.
		if widest := max(c.hintCols, c.maxCols); le-ls <= codeLongLine && (le-ls)*tw+cells > widest {
			// Read the line, and count its columns only if its tabs
			// could make it the widest.
			s := c.lineText(ln)
			if len(s)+(tw-1)*strings.Count(s, "\t")+cells > widest {
				c.hintCols = max(c.hintCols, columns(s, tw)+cells)
			}
		}
	}
}

// nextLineStart is where the line after ln starts, or past the end of the
// text for the last: every offset of line ln, its break included, is
// before it.
func (c *CodeEditor) nextLineStart(ln int) int {
	if ln+1 < c.buf.LineCount() {
		return c.buf.LineStart(ln + 1)
	}
	return c.buf.Len() + 1
}

// padded is the hint's display text.
func (h *codeHint) padded() string {
	s := h.shown
	if h.h.PaddingLeft {
		s = " " + s
	}
	if h.h.PaddingRight {
		s += " "
	}
	return s
}

// cells is the number of columns the hint takes.
func (h *codeHint) cells() int {
	n := width.String(h.shown)
	if h.h.PaddingLeft {
		n++
	}
	if h.h.PaddingRight {
		n++
	}
	return n
}

// adjustHints moves the hints through changes to the buffer. As the
// tokens do (codeTokens.change), it moves only those near each change and
// keeps a count for those after, so that changes in order through the
// text, forwards or backwards, pass over each hint once.
func (c *CodeEditor) adjustHints(cs []buffer.Change) {
	hs := c.hints
	if len(hs) == 0 {
		return
	}
	// Those from gap on are shift bytes further on than they say.
	gap, shift := len(hs), 0
	gone := false
	for _, ch := range cs {
		first := sort.Search(len(hs), func(i int) bool {
			if i >= gap {
				return hs[i].off+shift >= ch.Off
			}
			return hs[i].off >= ch.Off
		})
		for ; gap > first; gap-- {
			hs[gap-1].off -= shift
		}
		for ; gap < first; gap++ {
			hs[gap].off += shift
		}
		end := ch.Off + ch.Removed
		order := false
		pushed := -1 // the offset where a hint of the text before was, last
		j := first
		for ; j < len(hs) && hs[j].off+shift <= end; j++ {
			h := &hs[j]
			off := h.off + shift
			switch {
			case h.gone:
				h.off = codeAdjust(off, ch, false)
			case off > ch.Off && off < end:
				h.off, h.gone, gone = ch.Off, true, true
			default:
				if !h.h.Leading {
					pushed = off
				}
				// A Leading hint behind one of the text before goes with it.
				h.off = codeAdjust(off, ch, !h.h.Leading || off == pushed)
			}
			order = order || j > first && codeHintOrder(hs[j-1], *h) > 0
		}
		if order {
			slices.SortStableFunc(hs[first:j], codeHintOrder)
		}
		shift += ch.Inserted - ch.Removed
		for k := first; k < j; k++ {
			hs[k].off -= shift
		}
	}
	for ; gap < len(hs); gap++ {
		hs[gap].off += shift
	}
	if gone {
		c.hints = slices.DeleteFunc(hs, func(h codeHint) bool { return h.gone })
	}
}

// withHints puts the hints of line i into its display text disp, whose
// tabs are expanded already, and moves its styles to suit. at and shift
// say where text being composed was put into the line.
func (c *CodeEditor) withHints(i int, disp string, tabs []codeTab, styles []TextStyle, at, shift int) (string, []TextStyle, []codeInsert) {
	ls, le, next := c.buf.LineStart(i), c.buf.LineEnd(i), c.nextLineStart(i)
	first := sort.Search(len(c.hints), func(k int) bool { return c.hints[k].off >= ls })
	if first == len(c.hints) || c.hints[first].off >= next || c.Theme() == nil {
		return disp, styles, nil
	}
	src := codeRow{tabs: tabs}
	var ins []codeInsert
	var texts []string
	var shown []*codeHint // the hint of each of ins
	// Text being composed shows at the caret: before the hints there if
	// one of them belongs to the text before (see InlayHint.Leading).
	beforeAt := false
	for k := first; k < len(c.hints) && c.hints[k].off < next && len(ins) < codeLineHints; k++ {
		h := &c.hints[k]
		// Inside a snippet being filled in the code does not parse yet
		// and a server's hints land among the stops, which say what
		// goes there anyway.
		if sn := c.snip; sn != nil && h.off > sn.start && h.off < sn.end {
			continue
		}
		o := min(h.off, le) - ls // an edit can leave one inside "\r\n"
		beforeAt = beforeAt || o == at && !h.h.Leading
		if shift > 0 && (o > at || o == at && beforeAt) {
			o += shift
		}
		s := h.padded()
		ins = append(ins, codeInsert{at: src.toDisp(o), n: len(s), cells: h.cells(), leading: h.h.Leading, tip: h.h.Tooltip})
		texts = append(texts, s)
		shown = append(shown, h)
	}
	if len(ins) == 0 {
		return disp, styles, nil
	}
	var b strings.Builder
	p := 0
	for k, in := range ins {
		b.WriteString(disp[p:in.at])
		b.WriteString(texts[k])
		p = in.at
	}
	b.WriteString(disp[p:])

	t := c.Theme()
	out := make([]TextStyle, 0, len(styles)+len(ins)*2)
	k, added := 0, 0
	hint := func() {
		h := shown[k]
		a := ins[k].at + added
		if h.h.PaddingLeft {
			a++
		}
		out = append(out, TextStyle{Start: a, End: a + len(h.shown), Color: t.TextMuted, Background: t.Text.WithAlpha(20)})
		added += ins[k].n
		k++
	}
	for _, st := range styles {
		// Hints before the style, then the parts of it between those
		// inside it.
		for k < len(ins) && ins[k].at <= st.Start {
			hint()
		}
		for k < len(ins) && ins[k].at < st.End {
			part := st
			part.End = ins[k].at
			part.Start, part.End = part.Start+added, part.End+added
			out = append(out, part)
			st.Start = ins[k].at
			hint()
		}
		st.Start, st.End = st.Start+added, st.End+added
		out = append(out, st)
	}
	for k < len(ins) {
		hint()
	}
	return b.String(), out, ins
}

// --- offsets in a laid-out line ---

// tabbed is the display offset of byte i of the (composed) source line,
// before hints are counted.
func (r *codeRow) tabbed(i int) int {
	d := i
	for _, t := range r.tabs {
		if t.src < i {
			d += t.extra
		}
	}
	return d
}

// toDisp is where the caret before byte i of the source line shows: after
// the hints before it, and after those at it if all of them are Leading.
func (r *codeRow) toDisp(i int) int {
	d := r.tabbed(i)
	add := 0
	for k := range r.ins {
		if !r.precedes(k, d) {
			break
		}
		add += r.ins[k].n
	}
	return d + add
}

// precedes reports whether insert k comes before the caret at d, an
// offset without hints. The inserts are in order, those of one place
// that belong to the text before them first.
func (r *codeRow) precedes(k, d int) bool {
	// The first of a place says for all of them.
	return r.ins[k].at < d || r.ins[k].at == d && r.allLeading(d)
}

// allLeading reports whether every insert at d is Leading.
func (r *codeRow) allLeading(d int) bool {
	i := sort.Search(len(r.ins), func(k int) bool { return r.ins[k].at >= d })
	return i < len(r.ins) && r.ins[i].at == d && r.ins[i].leading
}

// leftEdge is where the character at byte i of the source line starts:
// after every hint at i.
func (r *codeRow) leftEdge(i int) int {
	d := r.tabbed(i)
	add := 0
	for _, in := range r.ins {
		if in.at > d {
			break
		}
		add += in.n
	}
	return d + add
}

// rightEdge is where the text before byte i of the source line ends:
// before every hint at i.
func (r *codeRow) rightEdge(i int) int {
	d := r.tabbed(i)
	add := 0
	for _, in := range r.ins {
		if in.at >= d {
			break
		}
		add += in.n
	}
	return d + add
}

// unhint takes the hints out of a display offset; one inside a hint is
// at the hint.
func (r *codeRow) unhint(d int) int {
	added := 0
	for _, in := range r.ins {
		p := in.at + added
		if d <= p {
			break
		}
		if d < p+in.n {
			return in.at
		}
		added += in.n
	}
	return d - added
}

// hintAt returns the hint whose text, padding included, holds the
// display character at d.
func (r *codeRow) hintAt(d int) (codeInsert, bool) {
	added := 0
	for _, in := range r.ins {
		p := in.at + added
		if d < p {
			break
		}
		if d < p+in.n {
			return in, true
		}
		added += in.n
	}
	return codeInsert{}, false
}

// hintUnder returns the hint drawn at p, in the editor's coordinates.
func (c *CodeEditor) hintUnder(p gfx.Point) (codeInsert, bool) {
	if len(c.hints) == 0 || c.Theme() == nil || p.X < c.gutterW() {
		return codeInsert{}, false
	}
	ox, oy := c.origin()
	ln, ok := c.rowAt(p.Y - oy)
	if !ok {
		return codeInsert{}, false
	}
	r := c.row(ln)
	if r.ins == nil {
		return codeInsert{}, false
	}
	d, ok := r.clusterAt(p.X-ox, c.lineH()/2)
	if !ok {
		return codeInsert{}, false
	}
	return r.hintAt(d)
}

// --- columns ---

// shownColumn is the column at which the caret at off shows: its column
// in the text and the columns of the hints before it.
func (c *CodeEditor) shownColumn(off, tw int) int {
	col := c.column(off, tw)
	if len(c.hints) == 0 || c.Theme() == nil {
		return col
	}
	ln := c.buf.LineOf(off)
	r := c.row(ln)
	if r.ins == nil {
		return col
	}
	d := r.tabbed(off - c.buf.LineStart(ln))
	for k := range r.ins {
		if !r.precedes(k, d) {
			break
		}
		col += r.ins[k].cells
	}
	return col
}

// offsetShownAt returns the offset on line whose caret shows nearest
// column col, counted as shownColumn counts.
func (c *CodeEditor) offsetShownAt(line, col, tw int) int {
	if len(c.hints) == 0 || c.Theme() == nil {
		return c.offsetAtColumn(line, col, tw)
	}
	r := c.row(line)
	ls := c.buf.LineStart(line)
	added := 0
	for _, in := range r.ins {
		// The hint's place in the text, and the column it starts at.
		off := min(ls+r.fromTabs(in.at), c.buf.LineEnd(line))
		at := c.column(off, tw)
		if col < at+added {
			break
		}
		if col <= at+added+in.cells {
			return off // on the hint
		}
		added += in.cells
	}
	return c.offsetAtColumn(line, col-added, tw)
}

// widenForHints keeps the scroll range as wide as a line with hints, r,
// which has just been laid out.
func (c *CodeEditor) widenForHints(r *codeRow) {
	if r.ins != nil && r.lay != nil {
		c.hintCols = max(c.hintCols, int(math.Ceil(r.lay.Width/c.cellW())))
	}
}
