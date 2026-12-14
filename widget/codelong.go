package widget

import (
	"sort"
	"strings"

	"git.radon.win/radon/radlib-go/v2/text/buffer"
	"git.radon.win/radon/radlib-go/v2/unicode/bidi"
	"git.radon.win/radon/radlib-go/v2/unicode/segment"
	"git.radon.win/radon/radlib-go/v2/unicode/width"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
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
// The line is still read whole on every change (copied out of the
// buffer, its tabs expanded and its chunk boundaries found), which is
// a few milliseconds for 2 MB; shaping, caret positions and drawing
// cost what one chunk costs.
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
	codeChunkMin  = 1024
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

// codeChunk is a laid-out stretch of a long line, shared by every
// place the same text (and styles) appears.
type codeChunk struct {
	key  string
	lay  *text.Layout
	rich *text.RichLayout
	adv  float64 // where the caret goes after the chunk's text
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
	var h uint64
	start := 0
	for i := 0; i < len(s); {
		n := 1
		if !asciiCell(s, i) {
			n = max(1, segment.FirstGrapheme(s[i:]))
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
				out = append(out, i)
				start = i
			}
		}
		for k := i; k < i+n; k++ {
			h = h<<1 + codeGear[s[k]]
		}
		i += n
	}
	return out
}

// longRow lays out the long display line disp, with styles already
// moved onto it, from cached chunks where it can.
func (c *CodeEditor) longRow(disp string, styles []TextStyle, f *text.Face) *codeRow {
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
		s := disp[a:b]
		key := s
		local = local[:0]
		if len(styles) > 0 {
			// Styles come sorted by start; skip those that ended.
			for si < len(styles) && styles[si].End <= a {
				si++
			}
			for _, st := range styles[si:] {
				if st.Start >= b {
					break
				}
				if st.End <= a {
					continue
				}
				st.Start, st.End = max(st.Start, a)-a, min(st.End, b)-a
				local = append(local, st)
			}
			if len(local) > 0 {
				key = styleKey(s, local)
			}
		}
		ch := c.chunks[key]
		if ch == nil {
			s = strings.Clone(s) // do not keep the whole line alive
			if len(local) == 0 {
				key = s
			}
			ch = c.layChunk(key, s, local, f)
			c.chunks[key] = ch
			c.chunksNew++
		}
		r.pieces = append(r.pieces, codePiece{at: a, x: x, codeChunk: ch})
		x += ch.adv
		top := ch.lay.Lines[0].Y
		asc, desc = max(asc, top), max(desc, ch.lay.Height-top)
	}
	r.width, r.asc, r.h = x, asc, asc+desc
	// Wavy marks belong to the row, not its chunks, so a mark across a
	// chunk boundary is one wave.
	for _, st := range styles {
		if st.Wavy.A != 0 && st.Start < min(st.End, len(disp)) {
			r.marks = append(r.marks, wavyMark{st.Start, min(st.End, len(disp)), st.Wavy})
		}
	}
	return r
}

// layChunk lays out one chunk's text s with its styles.
func (c *CodeEditor) layChunk(key, s string, styles []TextStyle, f *text.Face) *codeChunk {
	c.chunkLays++
	ch := &codeChunk{key: key}
	o := text.Options{Align: text.AlignLeft, Dir: bidi.LeftToRight}
	if len(styles) > 0 {
		spans, _ := styledSpans(s, styles, f, func(bool, bool) *text.Face { return f })
		ch.rich = text.LayoutRich(spans, o)
		ch.lay = ch.rich.Layout
	} else {
		ch.lay = f.Layout(s, o)
	}
	ch.adv, _, _ = ch.lay.Caret(len(s))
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
	x, _, _ := p.lay.Caret(d - p.at)
	return p.x + x
}

// indexAt returns the display offset of the caret position nearest x;
// mid is a height within the line.
func (r *codeRow) indexAt(x, mid float64) int {
	if r.pieces == nil {
		return r.lay.Index(x, mid)
	}
	k := sort.Search(len(r.pieces), func(k int) bool { return r.pieces[k].x+r.pieces[k].adv > x })
	p := r.pieces[min(k, len(r.pieces)-1)]
	return p.at + p.lay.Index(x-p.x, p.lay.Height/2)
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
	for ; k < len(r.pieces); k++ {
		pc := r.pieces[k]
		if !c.noCull && pc.x > xr+m {
			break
		}
		c.chunksDrawn++
		y := ty + r.asc - pc.lay.Lines[0].Y
		if pc.rich != nil {
			p.Text.DrawRich(p.Canvas, pc.rich, ox+pc.x, y, col)
		} else {
			p.DrawLayout(pc.lay, ox+pc.x, y, col)
		}
	}
	// The wavy marks in view, as paraLayout.drawWavy draws them: a
	// zigzag of step-wide segments from the mark's start.
	const step = 2.0
	base := ty + r.asc + 2
	for _, mk := range r.marks {
		x0, x1 := r.caretAt(mk.start), r.caretAt(mk.end)
		if x1 < x0 {
			x0, x1 = x1, x0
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

// trimChunks drops cached chunks that no current row uses. A chunk
// falls out of use when an edit replaces it, which adds a chunk, or
// when its row is dropped; so the cache is trimmed once codeChunkSlack
// chunks were added since the last trim, or once it holds that many
// more chunks than the rows use. Either way the unused chunks kept are
// a fixed number, not a share of the line, whose layouts take about
// 100 KB each.
func (c *CodeEditor) trimChunks() {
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
		return r.caretAt
	}
	k, xs := -1, []float64(nil)
	return func(d int) float64 {
		if j := r.piece(d); j != k {
			k, xs = j, r.pieces[j].lay.LineCarets(0)
		}
		p := r.pieces[k]
		if i := d - p.at; i >= 0 && i < len(xs) && xs[i] == xs[i] { // not NaN
			return p.x + xs[i]
		}
		x, _, _ := p.lay.Caret(d - p.at)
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
	if end-st <= codeLongLine || off <= st || off >= end {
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
// buffer's methods of those names, quick in long lines too.
func (c *CodeEditor) nextGrapheme(off int) int {
	return c.nav1(off, false, buffer.Snapshot.NextGrapheme)
}

func (c *CodeEditor) prevGrapheme(off int) int {
	return c.nav1(off, false, buffer.Snapshot.PrevGrapheme)
}

func (c *CodeEditor) nextWord(off int) int { return c.nav1(off, true, buffer.Snapshot.NextWord) }

func (c *CodeEditor) prevWord(off int) int { return c.nav1(off, true, buffer.Snapshot.PrevWord) }

func (c *CodeEditor) wordAt(off int) (int, int) {
	return c.navAround(off, true, buffer.Snapshot.WordAt)
}

// column is Snapshot.Column, quick on ASCII text.
func (c *CodeEditor) column(off, tw int) int {
	snap := c.buf.Snapshot()
	off = c.clampOff(off)
	ln := snap.LineOf(off)
	st := snap.LineStart(ln)
	col := 0
	s := string(snap.Slice(st, min(off, snap.LineEnd(ln))))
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
