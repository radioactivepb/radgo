package widget

import (
	"math"
	"slices"
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radlib/unicode/bidi"
	"git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radlib/unicode/width"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/words"
	"git.radon.win/radon/radgo/radui/text"
)

// Long lines (radui-go issue #114).
//
// A CodeEditor line longer than codeLongLine display bytes (minified
// code, a data URL) is laid out in chunks of about 1-4 KB instead of
// whole. Chunk boundaries are chosen from the content, with a gear
// rolling hash as in content-defined chunking, so an edit changes only
// the chunks around it: the others have the same text as before and
// come from a cache keyed by their content. Each chunk knows its
// advance, and the row keeps the chunks' x positions, so a caret
// position is a binary search plus a lookup in one chunk, and painting
// draws only the chunks in view.
//
// An edit inside the line lays out only the chunks around it
// (patchLong, radui-go issue #115): chunk boundaries depend only on the
// text after the previous boundary, so the old chunks come back once a
// new boundary matches an old one past the edit. Shaping, caret
// positions and drawing cost what one chunk costs. Only the chunks
// drawn or asked about lately keep their layouts (trimChunks); the
// rest keep their advance and metrics and are laid out again when
// needed, so a 5 MB line holds megabytes, not hundreds of them.
//
// Chunks break only between two ASCII characters that are not both
// punctuation, so no grapheme cluster, Arabic joining or punctuation
// ligature ("=>", "!=") is cut; a font's letter ligatures ("fi", "0x")
// may be. A stretch with no such place (a long
// run of non-ASCII text) is cut at a grapheme cluster boundary every
// codeChunkMax bytes. Each chunk is laid out left to right on its own:
// kerning across a chunk boundary is lost, and a right-to-left run
// that spans one is reordered within each chunk. Monospace code fonts
// do not kern, and the editor lays lines out left to right anyway.

const (
	// codeLongLine is the length in display bytes above which a line
	// is laid out in chunks.
	codeLongLine = 4096
	// codeChunkMin and codeChunkMax bound a chunk's length in bytes. A
	// chunk ends at the first allowed place after codeChunkMin where
	// the rolling hash has its top codeChunkBits bits clear (one place
	// in about 1<<codeChunkBits), or codeChunkLate bits past
	// codeChunkMid, or else at codeChunkMax. The top bits depend on the
	// last 64 bytes, the low ones on only the last few. Cuts at
	// codeChunkMax move with every edit before them, so the looser test
	// past codeChunkMid makes them rare (normalized chunking, as in
	// FastCDC).
	codeChunkMin  = 1024 // at least 64, for patchLong
	codeChunkMid  = 2048
	codeChunkMax  = 4096
	codeChunkBits = 10
	codeChunkLate = 6
)

// codeGear is the gear hash's table: a fixed pseudo-random value per
// byte (splitmix64).
var codeGear = func() (g [256]uint64) {
	x := uint64(0x9E3779B97F4A7C15)
	for i := range g {
		x += 0x9E3779B97F4A7C15
		z := x
		z = (z ^ z>>30) * 0xBF58476D1CE4E5B9
		z = (z ^ z>>27) * 0x94D049BB133111EB
		g[i] = z ^ z>>31
	}
	return g
}()

// codeChunk is a stretch of a long line, shared by every place the
// same text (and styles) appears. It keeps its advance and vertical
// metrics always, but its layout (some 100 KB) only while it is in use:
// trimChunks drops the layouts of chunks not drawn or asked about
// lately, and layout lays a chunk out again when it is needed, so a
// long line holds layouts for about the chunks in view, not all of
// them (radui-go issue #115).
type codeChunk struct {
	key    string
	s      string      // the chunk's display text
	styles []TextStyle // its styles, relative to s
	face   *text.Face
	ed     *CodeEditor // whose counters and list of laid-out chunks
	lay    *text.Layout
	rich   *text.RichLayout
	adv    float64 // where the caret goes after the chunk's text
	top, h float64 // the layout's first baseline and height
	used   uint64  // the editor's paint count when last used
}

// layout returns the chunk's layout, laying it out again if trimChunks
// dropped it.
func (ch *codeChunk) layout() *text.Layout {
	c := ch.ed
	ch.used = c.paints
	if ch.lay != nil {
		return ch.lay
	}
	c.chunkLays++
	o := text.Options{Align: text.AlignLeft, Dir: bidi.LeftToRight}
	if len(ch.styles) > 0 {
		spans, _ := styledSpans(ch.s, ch.styles, ch.face, func(bool, bool) *text.Face { return ch.face })
		ch.rich = text.LayoutRich(spans, o)
		ch.lay = ch.rich.Layout
	} else {
		ch.lay = ch.face.Layout(ch.s, o)
	}
	c.laidOut = append(c.laidOut, ch)
	return ch.lay
}

// codeAdvance returns where the caret goes after the text of lay, a
// single left-to-right line: Layout.Caret at the end, without the
// per-byte table Caret builds (as text.Line.endX finds it).
func codeAdvance(lay *text.Layout) float64 {
	if len(lay.Lines) != 1 || lay.Lines[0].RTL {
		x, _, _ := lay.Caret(len(lay.Text))
		return x
	}
	ln := &lay.Lines[0]
	x := 0.0
	for _, r := range ln.Runs {
		x = max(x, r.X+r.Advance)
	}
	return ln.X + max(x, ln.Width)
}

// codePiece places a chunk in a row: at its display offset and x.
type codePiece struct {
	at int
	x  float64
	*codeChunk
}

// codeChunkSlack is about how many chunks no row uses the cache may
// hold before trimChunks drops them.
const codeChunkSlack = 256

// asciiCell reports whether s[i] is a printable ASCII character that is
// a grapheme cluster of its own: one display column, and a cluster
// boundary on both sides. A following non-ASCII byte may be a
// combining mark, so it does not count.
func asciiCell(s string, i int) bool {
	b := s[i]
	return b >= 0x20 && b < 0x7f && (i+1 == len(s) || s[i+1] < 0x80)
}

// codePunct reports whether b is ASCII punctuation, which programming
// fonts may join into ligatures.
func codePunct(b byte) bool {
	return b > ' ' && b < 0x7f && !(b >= '0' && b <= '9' || b|0x20 >= 'a' && b|0x20 <= 'z' || b == '_')
}

// codeChunkBounds returns the display offsets where the chunks of the
// long line s start; the first is 0.
func codeChunkBounds(s string) []int {
	out := make([]int, 1, len(s)/codeChunkMin+2)
	codeCuts(s, 0, 0, 0, len(s), func(i int) bool {
		out = append(out, i)
		return true
	})
	return out
}

// codeCuts finds chunk cuts in s from offset i, which starts a grapheme
// cluster, with the chunk in progress starting at start and h the gear
// hash of the (up to 64) bytes before i. It calls cut with each cut at or
// after i and before limit, and stops when cut returns false. It returns
// where it stopped: at the cut that stopped it, or at the first cluster
// start at or past limit. A cluster that reaches the end of s counts as
// reaching limit too, as s may be a window that ends inside it; ok is
// false then, unless limit is len(s).
func codeCuts(s string, i, start int, h uint64, limit int, cut func(i int) bool) (at int, ok bool) {
	for i < limit {
		n := 1
		if !asciiCell(s, i) || i+1 == len(s) {
			n = max(1, segment.FirstGrapheme(s[i:]))
			if i+n >= len(s) && limit < len(s) {
				return i, false
			}
		}
		// i starts a grapheme cluster.
		if l := i - start; l >= codeChunkMin {
			a, b := s[i-1], s[i]
			bits := codeChunkBits
			if l >= codeChunkMid {
				bits = codeChunkLate
			}
			ok := h>>(64-bits) == 0 && a >= 0x20 && a < 0x7f && b >= 0x20 && b < 0x7f && !(codePunct(a) && codePunct(b))
			if ok || l >= codeChunkMax {
				start = i
				if !cut(i) {
					return i, true
				}
			}
		}
		for k := i; k < i+n; k++ {
			h = h<<1 + codeGear[s[k]]
		}
		i += n
	}
	return i, true
}

// longRow lays out the long display line disp, with styles already
// moved onto it, from cached chunks where it can.
func (c *CodeEditor) longRow(disp string, styles []TextStyle, f *text.Face) *codeRow {
	c.longLays++
	bounds := codeChunkBounds(disp)
	r := &codeRow{pieces: make([]codePiece, 0, len(bounds))}
	if c.chunks == nil {
		c.chunks = map[string]*codeChunk{}
	}
	x, asc, desc := 0.0, 0.0, 0.0
	si := 0
	var local []TextStyle
	for k, a := range bounds {
		b := len(disp)
		if k+1 < len(bounds) {
			b = bounds[k+1]
		}
		local = localStyles(styles, &si, a, b, local[:0])
		ch := c.chunkFor(disp[a:b], local, f)
		r.pieces = append(r.pieces, codePiece{at: a, x: x, codeChunk: ch})
		x += ch.adv
		asc, desc = max(asc, ch.top), max(desc, ch.h-ch.top)
	}
	r.width, r.asc, r.h = x, asc, asc+desc
	r.marks = codeMarks(styles, len(disp))
	return r
}

// codeMarks returns the wavy marks of a long line's styles. They belong
// to the row, not its chunks, so a mark across a chunk boundary is one
// wave.
func codeMarks(styles []TextStyle, n int) []wavyMark {
	var marks []wavyMark
	for _, st := range styles {
		if st.Wavy.A != 0 && st.Start < min(st.End, n) {
			marks = append(marks, wavyMark{st.Start, min(st.End, n), st.Wavy})
		}
	}
	return marks
}

// localStyles appends to out the styles that cover part of [a, b) of
// a line, clipped to it and moved to start at a. styles are sorted by
// start; *si is where to start looking, and is moved past the styles
// that end at or before a, so calls for chunks in order cost the
// styles once.
func localStyles(styles []TextStyle, si *int, a, b int, out []TextStyle) []TextStyle {
	for *si < len(styles) && styles[*si].End <= a {
		*si++
	}
	for _, st := range styles[*si:] {
		if st.Start >= b {
			break
		}
		if st.End <= a {
			continue
		}
		st.Start, st.End = max(st.Start, a)-a, min(st.End, b)-a
		out = append(out, st)
	}
	return out
}

// chunkFor returns the chunk of display text s with the styles local,
// from the cache or laid out now.
func (c *CodeEditor) chunkFor(s string, local []TextStyle, f *text.Face) *codeChunk {
	key := paraKey(s, local)
	if ch := c.chunks[key]; ch != nil {
		return ch
	}
	s = strings.Clone(s) // do not keep the whole line alive
	if len(local) == 0 {
		key = paraKey(s, nil)
	}
	return c.newChunk(key, s, slices.Clone(local), f)
}

// newChunk lays out a chunk's text s with its styles, notes its
// metrics and adds it to the cache under key.
func (c *CodeEditor) newChunk(key, s string, styles []TextStyle, f *text.Face) *codeChunk {
	ch := &codeChunk{key: key, s: s, styles: styles, face: f, ed: c}
	lay := ch.layout()
	ch.adv = codeAdvance(lay)
	ch.top, ch.h = lay.Lines[0].Y, lay.Height
	if n := len(c.laidOut); n > 2*codeLaidMax {
		// Laying out a long line lays out every chunk once, for its
		// metrics; keeping all those layouts until trimChunks drops
		// them (two paints later) would hold hundreds of megabytes for
		// a 5 MB line, for good if nothing paints again. Drop this one
		// now: the few chunks in view are laid out again when drawn.
		ch.lay, ch.rich = nil, nil
		c.laidOut[n-1] = nil
		c.laidOut = c.laidOut[:n-1]
	}
	if c.chunks == nil {
		c.chunks = map[string]*codeChunk{}
	}
	c.chunks[key] = ch
	c.chunksNew++
	return ch
}

// piece returns the index of the piece holding display offset d; an
// offset on a boundary belongs to the piece it starts.
func (r *codeRow) piece(d int) int {
	return max(0, sort.Search(len(r.pieces), func(k int) bool { return r.pieces[k].at > d })-1)
}

// caretAt returns the x of the caret before display offset d.
func (r *codeRow) caretAt(d int) float64 {
	if r.pieces == nil {
		x, _, _ := r.lay.Caret(d)
		return x
	}
	p := r.pieces[r.piece(d)]
	x, _, _ := p.layout().Caret(d - p.at)
	return p.x + x
}

// spans returns where the display text [a, b) is drawn, as lineSpans.
func (r *codeRow) spans(a, b int) []xSpan {
	if r.pieces == nil {
		return lineSpans(&r.lay.Lines[0], a, b, r.caretAt)
	}
	var out []xSpan
	for k := r.piece(a); k < len(r.pieces) && r.pieces[k].at < b; k++ {
		p := r.pieces[k]
		s, e := max(a-p.at, 0), min(b-p.at, len(p.s))
		if s == 0 && e == len(p.s) {
			out = addSpan(out, xSpan{p.x, p.x + p.adv}) // whole: no need to lay it out
			continue
		}
		lay := p.layout()
		for _, sp := range lineSpans(&lay.Lines[0], s, e, func(i int) float64 { x, _, _ := lay.Caret(i); return x }) {
			out = addSpan(out, xSpan{p.x + sp.lo, p.x + sp.hi})
		}
	}
	return out
}

// indexAt returns the display offset of the caret position nearest x;
// mid is a height within the line.
func (r *codeRow) indexAt(x, mid float64) int {
	if r.pieces == nil {
		return r.lay.Index(x, mid)
	}
	k := sort.Search(len(r.pieces), func(k int) bool { return r.pieces[k].x+r.pieces[k].adv > x })
	p := r.pieces[min(k, len(r.pieces)-1)]
	return p.at + p.layout().Index(x-p.x, p.h/2)
}

// clusterAt returns the display offset of the character drawn at x.
func (r *codeRow) clusterAt(x, mid float64) (int, bool) {
	if r.pieces == nil {
		d, _, ok := r.lay.ClusterAt(x, mid)
		return d, ok
	}
	k := sort.Search(len(r.pieces), func(k int) bool { return r.pieces[k].x+r.pieces[k].adv > x })
	p := r.pieces[min(k, len(r.pieces)-1)]
	d, _, ok := p.layout().ClusterAt(x-p.x, p.h/2)
	return p.at + d, ok
}

// height returns the height of the row's text.
func (r *codeRow) height() float64 {
	if r.pieces == nil {
		return r.lay.Height
	}
	return r.h
}

// textWidth returns the width of the row's text.
func (r *codeRow) textWidth() float64 {
	if r.pieces == nil {
		return r.lay.Width
	}
	return r.width
}

// drawLong draws the pieces of a long row that reach into [xl, xr],
// with the row's text top at (ox, ty).
func (c *CodeEditor) drawLong(p *Painter, r *codeRow, ox, ty, xl, xr float64, col gfx.Color) {
	m := 4 * c.lineH() // room for glyphs that reach past their advance
	k := 0
	if !c.noCull {
		k = sort.Search(len(r.pieces), func(k int) bool { return r.pieces[k].x+r.pieces[k].adv >= xl-m })
	}
	// [dlo, dhi) is the display text of the pieces drawn.
	dlo, dhi := math.MaxInt, -1
	if k < len(r.pieces) {
		dlo = r.pieces[k].at
	}
	for ; k < len(r.pieces); k++ {
		pc := r.pieces[k]
		if !c.noCull && pc.x > xr+m {
			break
		}
		dhi = pc.at + len(pc.s)
		c.chunksDrawn++
		y := ty + r.asc - pc.top
		if lay := pc.layout(); pc.rich != nil {
			p.Text.DrawRich(p.Canvas, pc.rich, ox+pc.x, y, col)
		} else {
			p.DrawLayout(lay, ox+pc.x, y, col)
		}
	}
	// The wavy marks in view, as paraLayout.drawWavy draws them: a
	// zigzag of step-wide segments from the mark's start.
	//
	// Marks are culled by display offset before any caret position is
	// found, and the positions of those left come from one carets pass
	// in offset order: a caretAt per mark rebuilt a chunk's caret table
	// each time, and laid out again every chunk holding a mark, so a
	// repaint of a long line full of spelling marks took seconds
	// (radui-go issue #172).
	var offs []int
	for _, mk := range r.marks {
		if c.noCull || mk.end >= dlo && mk.start <= dhi {
			offs = append(offs, mk.start, mk.end)
		}
	}
	if len(offs) == 0 {
		return
	}
	slices.Sort(offs)
	offs = slices.Compact(offs)
	xs := make([]float64, len(offs))
	at := r.carets()
	for i, d := range offs {
		xs[i] = at(d)
	}
	xOf := func(d int) float64 {
		i, _ := slices.BinarySearch(offs, d)
		return xs[i]
	}
	c.marksPlaced += len(offs)
	const step = 2.0
	base := ty + r.asc + 2
	for _, mk := range r.marks {
		if !c.noCull && (mk.end < dlo || mk.start > dhi) {
			continue
		}
		x0, x1 := xOf(mk.start), xOf(mk.end)
		if x1 < x0 {
			x0, x1 = x1, x0 // right-to-left text
		}
		k := 0
		if !c.noCull {
			if x0 > xr+m || x1 < xl-m {
				continue
			}
			k = max(0, int((xl-m-x0)/step))
		}
		var pts []gfx.Point
		for ; x0+float64(k)*step <= x1; k++ {
			px := x0 + float64(k)*step
			if !c.noCull && px > xr+m {
				break
			}
			dy := -1.0
			if k%2 == 1 {
				dy = 1
			}
			pts = append(pts, gfx.Point{X: ox + px, Y: base + dy})
		}
		if len(pts) > 1 {
			p.Polyline(pts, 1, mk.color)
		}
	}
}

// codeLaidMax is about how many chunk layouts a CodeEditor keeps beyond
// those used in the last two paints.
const codeLaidMax = 64

// trimChunks drops cached chunks that no current row uses, and the
// layouts of chunks not used in the last two paints once more than
// codeLaidMax chunks hold one. A chunk
// falls out of use when an edit replaces it, which adds a chunk, or
// when its row is dropped; so the cache is trimmed once codeChunkSlack
// chunks were added since the last trim, or once it holds that many
// more chunks than the rows use. Either way the unused chunks kept are
// a fixed number, not a share of the line, whose layouts take about
// 100 KB each.
func (c *CodeEditor) trimChunks() {
	if len(c.laidOut) > codeLaidMax {
		keep := c.laidOut[:0]
		for _, ch := range c.laidOut {
			if ch.used+1 >= c.paints {
				keep = append(keep, ch)
			} else {
				ch.lay, ch.rich = nil, nil
			}
		}
		clear(c.laidOut[len(keep):])
		c.laidOut = keep
	}
	c.trimChunkCache()
}

// trimChunkCache drops the cached chunks no current row uses, once
// codeChunkSlack chunks were added since it last ran or the cache holds
// that many more than the rows use. trimChunks runs it on every paint,
// and lineEdited once codeChunkSlack chunks were added, so edits to an editor
// that is not painted (a hidden tab) do not grow the cache without
// bound (radui-go issue #174).
func (c *CodeEditor) trimChunkCache() {
	live := 0
	for _, r := range c.rows {
		live += len(r.pieces)
	}
	if c.chunksNew <= codeChunkSlack && len(c.chunks) <= live+codeChunkSlack {
		return
	}
	c.chunksNew = 0
	keep := make(map[string]*codeChunk, live)
	for _, r := range c.rows {
		for _, p := range r.pieces {
			keep[p.key] = p.codeChunk
		}
	}
	c.chunks = keep
}

// carets returns a function giving the caret x of display offsets
// asked in increasing order, as caretAt does, in one pass over each
// chunk rather than one per offset.
func (r *codeRow) carets() func(d int) float64 {
	if r.pieces == nil {
		if len(r.lay.Lines) != 1 || r.lay.Lines[0].Start != 0 {
			return r.caretAt
		}
		xs := r.lay.LineCarets(0)
		return func(d int) float64 {
			if d >= 0 && d < len(xs) && xs[d] == xs[d] { // not NaN
				return xs[d]
			}
			return r.caretAt(d)
		}
	}
	k, xs := -1, []float64(nil)
	return func(d int) float64 {
		if j := r.piece(d); j != k {
			k, xs = j, r.pieces[j].layout().LineCarets(0)
		}
		p := r.pieces[k]
		if i := d - p.at; i >= 0 && i < len(xs) && xs[i] == xs[i] { // not NaN
			return p.x + xs[i]
		}
		x, _, _ := p.layout().Caret(d - p.at)
		return p.x + x
	}
}

// --- navigation in long lines ---

// codeNavReach is how far either side of an offset in a long line the
// editor reads when moving by grapheme cluster or word, in bytes. The
// buffer's own navigation segments the line from its start, which on a
// 2 MB line takes milliseconds per key press.
const codeNavReach = 4096

// codeRestart reports whether grapheme (or, with word, word)
// segmentation of s may start afresh at s[i], giving the same
// boundaries after i as segmenting from further back. Between two
// printable ASCII characters there is always a grapheme cluster
// boundary. After white space or a bracket or operator character, and
// before a printable ASCII character that is not a space, there is
// always a word boundary (UAX #29 WB999), and no word rule looks back
// past such a character. The tests check both against segmenting the
// whole line.
func codeRestart(s string, i int, word bool) bool {
	a, b := s[i-1], s[i]
	if a < 0x20 || a >= 0x7f || b < 0x20 || b >= 0x7f {
		return false
	}
	return !word || b != ' ' && strings.IndexByte(" (){}[]=+*/<>!&|?~^%", a) >= 0
}

// navAround runs f, which reads a snapshot as the buffer's navigation
// methods do, on the text around off when off is inside a long line,
// and on the whole buffer otherwise or when the text around off is not
// enough to be sure of the answer.
func (c *CodeEditor) navAround(off int, word bool, f func(s buffer.Snapshot, off int) (int, int)) (int, int) {
	snap := c.buf.Snapshot()
	off = c.clampOff(off)
	ln := snap.LineOf(off)
	st, end := snap.LineStart(ln), snap.LineEnd(ln)
	if end-st <= codeLongLine || off < st || off > end {
		return f(snap, off)
	}
	a, b := max(st, off-codeNavReach), min(end, off+codeNavReach)
	w := string(snap.Slice(a, b))
	q, e := 0, len(w) // the window, as restart points or the line's ends
	if a > st {
		q = -1
		for i := 1; i < off-a; i++ {
			if codeRestart(w, i, word) {
				q = i
				break
			}
		}
	}
	if b < end {
		e = -1
		for i := len(w) - 1; i > off-a; i-- {
			if codeRestart(w, i, word) {
				e = i
				break
			}
		}
	}
	if q < 0 || e < 0 {
		return f(snap, off)
	}
	r0, r1 := f(buffer.NewString(w[q:e]).Snapshot(), off-a-q)
	// At the line's start or end the answer may be on the next or
	// previous line, which the window does not hold; the buffer finds
	// those without reading this line.
	if (off == st || off == end) && r0 == off-a-q && r1 == r0 {
		return f(snap, off)
	}
	// An answer at the window's edge may only be where the window
	// ended: look at the whole line.
	if (min(r0, r1) <= 0 && a+q > st) || (max(r0, r1) >= e-q && a+e < end) {
		return f(snap, off)
	}
	return a + q + r0, a + q + r1
}

func (c *CodeEditor) nav1(off int, word bool, f func(s buffer.Snapshot, off int) int) int {
	r, _ := c.navAround(off, word, func(s buffer.Snapshot, off int) (int, int) {
		r := f(s, off)
		return r, r
	})
	return r
}

// nextGrapheme, prevGrapheme, nextWord, prevWord and wordAt are the
// buffer's methods of those names, quick in long lines too. Words are those
// of every other widget.
func (c *CodeEditor) nextGrapheme(off int) int {
	return c.nav1(off, false, buffer.Snapshot.NextGrapheme)
}

func (c *CodeEditor) prevGrapheme(off int) int {
	return c.nav1(off, false, buffer.Snapshot.PrevGrapheme)
}

func (c *CodeEditor) nextWord(off int) int {
	return c.nav1(off, true, func(s buffer.Snapshot, off int) int { return s.NextWordOptions(off, &words.Options) })
}

func (c *CodeEditor) prevWord(off int) int {
	return c.nav1(off, true, func(s buffer.Snapshot, off int) int { return s.PrevWordOptions(off, &words.Options) })
}

func (c *CodeEditor) wordAt(off int) (int, int) {
	return c.navAround(off, true, func(s buffer.Snapshot, off int) (int, int) { return s.WordAtOptions(off, &words.Options) })
}

// column is Snapshot.Column, quick on ASCII text.
func (c *CodeEditor) column(off, tw int) int {
	snap := c.buf.Snapshot()
	off = c.clampOff(off)
	ln := snap.LineOf(off)
	st := snap.LineStart(ln)
	col := 0
	s := c.slice(st, min(off, snap.LineEnd(ln)))
	for i := 0; i < len(s); {
		if asciiCell(s, i) {
			col++
			i++
			continue
		}
		n := max(1, segment.FirstGrapheme(s[i:]))
		if g := s[i : i+n]; g == "\t" {
			col += tw - col%tw
		} else {
			col += width.Cluster(g)
		}
		i += n
	}
	return col
}

// offsetAtColumn is Snapshot.OffsetAtColumn, quick on ASCII text.
func (c *CodeEditor) offsetAtColumn(line, col, tw int) int {
	snap := c.buf.Snapshot()
	if line >= snap.LineCount() {
		return snap.Len()
	}
	line = max(line, 0)
	st, end := snap.LineStart(line), snap.LineEnd(line)
	// Column col is usually about col bytes in; read a margin more, and
	// read the whole line if that was not enough.
	s := string(snap.Slice(st, min(end, st+2*col+256)))
	cut := st+len(s) < end
	cc, pos := 0, 0
	for pos < len(s) && cc < col {
		n, w := 1, 1
		if !asciiCell(s, pos) {
			n = max(1, segment.FirstGrapheme(s[pos:]))
			if g := s[pos : pos+n]; g == "\t" {
				w = tw - cc%tw
			} else {
				w = width.Cluster(g)
			}
		}
		if cc+w > col {
			if col-cc > cc+w-col {
				pos += n
			}
			break
		}
		cc += w
		pos += n
	}
	if cut && pos > len(s)-64 {
		return snap.OffsetAtColumn(line, col, tw)
	}
	return st + pos
}

// --- edits in long lines (radui-go issue #115) ---

// restyleLong gives each piece of the long row r, n display bytes, its
// share of styles: a piece whose styles changed takes the chunk of the
// same text with the new styles, and the pieces' x positions are
// worked out again if any did.
func (c *CodeEditor) restyleLong(r *codeRow, styles []TextStyle, n int, f *text.Face) {
	si, changed := 0, false
	var local []TextStyle
	for k := range r.pieces {
		p := &r.pieces[k]
		b := n
		if k+1 < len(r.pieces) {
			b = r.pieces[k+1].at
		}
		local = localStyles(styles, &si, p.at, b, local[:0])
		if !slices.Equal(local, p.styles) {
			p.codeChunk = c.chunkFor(p.s, local, f)
			changed = true
		}
	}
	if changed {
		x := 0.0
		for k := range r.pieces {
			r.pieces[k].x = x
			x += r.pieces[k].adv
		}
	}
}

// patchLong lays out line ln again after an edit inside it, from its
// laid-out row r as it was before the edit: bytes [lo, hi) of the line
// (line offsets, as it is now) replace hi-lo-delta bytes at lo. It reads
// and lays out only the text from the chunk before the edit to the
// first chunk boundary after it that was a boundary before too. The
// chunks after a boundary depend only on the text after it (the next
// cut is codeChunkMin bytes on at least, and the hash it reads covers
// the 64 bytes before it), so from there on they are the old ones,
// moved. It returns nil when it cannot do
// that: the line has tabs or is no longer long, or no old boundary turns
// up within a few chunks (then the caller lays out the whole line).
//
// styles are the line's styles now. Every chunk whose share of them
// changed (a match before the edit that now reaches further, say) is
// taken from the cache or laid out with its new styles, the others
// stay: that costs a pass over the styles, not a layout of the line.
//
// r must have been laid out without tabs or preedit.
func (c *CodeEditor) patchLong(ln int, r *codeRow, lo, hi, delta int, styles []TextStyle, f *text.Face) *codeRow {
	snap := c.buf.Snapshot()
	ls, le := snap.LineStart(ln), snap.LineEnd(ln)
	n := le - ls
	if n <= codeLongLine || lo < 0 || hi > n || lo > hi {
		return nil
	}
	old := r.pieces
	// The last old chunk starting before lo: its start was a cut, and
	// every decision up to lo-1 reads only bytes before lo.
	k0 := 0
	if lo > 0 {
		k0 = r.piece(lo - 1)
	}
	c0 := old[k0].at
	for reach := 4 * codeChunkMax; ; reach *= 4 {
		we := min(n, hi+64+reach)
		w := codeNoBreaks(c.slice(ls+c0, ls+we)) // as row shows it
		if strings.IndexByte(w[lo-c0:hi-c0], '\t') >= 0 {
			return nil // a tab came in: display offsets move
		}
		limit := len(w)
		if we < n {
			limit = len(w) - 64 // room to see a whole cluster
		}
		var cuts []int
		m := -1 // the old piece that the resynchronizing cut starts
		_, ok := codeCuts(w, 0, 0, 0, limit, func(i int) bool {
			j := c0 + i
			if j >= hi {
				// The text from j on is as before, moved by delta: if
				// the old line had a cut there, the rest is the same.
				if k := sort.Search(len(old), func(k int) bool { return old[k].at >= j-delta }); k < len(old) && k > k0 && old[k].at == j-delta {
					m = k
					return false
				}
			}
			cuts = append(cuts, j)
			return true
		})
		if !ok {
			if we == n {
				return nil
			}
			continue
		}
		if m < 0 && we < n {
			if reach >= 64*codeChunkMax {
				return nil // a far-reaching change: lay the line out whole
			}
			continue
		}
		// Splice: old pieces before k0, new chunks from c0 to the
		// resynchronizing cut (or the line end), then the old pieces
		// from m, moved.
		end := n
		if m >= 0 {
			end = old[m].at + delta
		}
		nr := &codeRow{pieces: make([]codePiece, 0, len(old)+len(cuts)+1)}
		nr.pieces = append(nr.pieces, old[:k0]...)
		x := old[k0].x
		starts := append([]int{c0}, cuts...)
		si := 0
		var local []TextStyle
		for k, a := range starts {
			b := end
			if k+1 < len(starts) {
				b = starts[k+1]
			}
			local = localStyles(styles, &si, a, b, local[:0])
			ch := c.chunkFor(w[a-c0:b-c0], local, f)
			nr.pieces = append(nr.pieces, codePiece{at: a, x: x, codeChunk: ch})
			x += ch.adv
		}
		if m >= 0 {
			dx := x - old[m].x
			for _, p := range old[m:] {
				p.at += delta
				p.x += dx
				nr.pieces = append(nr.pieces, p)
			}
		}
		if len(styles) > 0 || r.styled {
			c.restyleLong(nr, styles, n, f)
			nr.marks = codeMarks(styles, n)
		}
		asc, desc := 0.0, 0.0
		for _, p := range nr.pieces {
			asc, desc = max(asc, p.top), max(desc, p.h-p.top)
		}
		last := nr.pieces[len(nr.pieces)-1]
		nr.width, nr.asc, nr.h = last.x+last.adv, asc, asc+desc
		return nr
	}
}
