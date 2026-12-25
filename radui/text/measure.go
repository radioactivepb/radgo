package text

import (
	"sort"
)

// measurer gives the widths of stretches of one string for line breaking.
// It shapes the text once, left to right, a block of grapheme clusters at
// a time and only as far as the queries reach, and remembers the pen
// position at each cluster boundary since the start of the current line.
// The width of s[a:b] is then a subtraction, so wrapping a paragraph costs
// one shaping pass however many break opportunities it has.
//
// Kerning inside the stretch is included and kerning across its ends is
// not, exactly as if s[a:b] were shaped on its own. Contextual effects
// that reach across a break are left to the final shaping of each line.
// Lines are drawn in bidi runs, which can cut what is measured here in
// one piece, so these widths are only wrap's estimate (issue #112).
//
// One difference from shaping s[a:b] on its own: the stretch is shaped
// in the context of the whole of s. So after a forced break inside a
// word, the rest of the word is measured in its contextual forms (Arabic
// medial rather than initial forms, say), as the final shaping of the
// line will draw it; the breaker before radui-go issue #106 measured it
// as a word of its own. With fonts whose joining forms differ in
// advance, break positions can differ from that breaker's.
type measurer struct {
	f    *Face
	s    string
	done int // bytes of s shaped so far

	// Cluster boundaries from the current line start on, in order.
	// xs is the pen position where the cluster at off starts (after the
	// kern with the glyph before it); xe is the end of the stretch
	// before off without that kern.
	off    []int
	xs, xe []float64
	head   int // entries before head are behind the line start

	x    float64 // pen position at done, without the kern that follows
	last *Glyph  // last glyph shaped, to kern across blocks
	buf  []Glyph
	lg   Glyph
}

func newMeasurer(f *Face, s string) *measurer {
	m := &measurer{f: f, s: s}
	m.off, m.xs, m.xe = append(m.off, 0), append(m.xs, 0), append(m.xe, 0)
	return m
}

// more shapes the next block of clusters. It returns false at the end.
func (m *measurer) more() bool {
	if m.done >= len(m.s) {
		return false
	}
	const block = 128
	start, end, n := m.done, m.done, 0
	for g := range graphemes(m.s[start:]) {
		end += len(g)
		if n++; n == block {
			break
		}
	}
	run := m.f.shape(m.s, start, end, false, m.buf)
	m.buf = run.Glyphs
	gs := run.Glyphs
	// Kern across the block edge: it moves where this block starts but
	// is no part of the stretch that ends here.
	k := 0.0
	if m.last != nil && len(gs) > 0 && m.last.Font == gs[0].Font {
		if kk := gs[0].Font.kern(m.last.r, gs[0].r, m.last.ID, gs[0].ID); kk != 0 {
			k = float64(kk) * m.f.Size / gs[0].Font.data().upem
		}
	}
	base := m.x + k
	m.xs[len(m.xs)-1] = base // the boundary at start
	gi := 0
	pos := start
	for g := range graphemes(m.s[start:end]) {
		pos += len(g)
		for gi < len(gs) && gs[gi].Cluster < pos {
			gi++
		}
		var xs, xe float64
		if gi < len(gs) {
			xs = base + gs[gi].X - gs[gi].lean // as the upright font measures
			xe = xs
			if gi > 0 && gs[gi-1].Font == gs[gi].Font {
				p := &gs[gi-1]
				if kk := p.Font.kern(p.r, gs[gi].r, p.ID, gs[gi].ID); kk != 0 {
					xe -= float64(kk) * m.f.Size / p.Font.data().upem
				}
			}
		} else {
			xs, xe = base+run.Advance, base+run.Advance
		}
		m.off = append(m.off, pos)
		m.xs = append(m.xs, xs)
		m.xe = append(m.xe, xe)
	}
	m.x = base + run.Advance
	if len(gs) > 0 {
		m.lg = gs[len(gs)-1]
		m.last = &m.lg
	}
	m.done = end
	return true
}

// index returns the entry for the boundary at or just before byte offset
// b, shaping as far as needed. b must not be before the line start.
func (m *measurer) index(b int) int {
	for m.off[len(m.off)-1] < b && m.more() {
	}
	i := m.head + sort.SearchInts(m.off[m.head:], b+1) - 1
	return max(i, m.head)
}

// at is index(b), and reports whether b is a cluster boundary of s. In
// rich text the caller's offsets are boundaries of the whole paragraph,
// which are not always boundaries of one span's text: a flag whose two
// regional indicators are in different spans shifts the pairing of the
// indicators after it. Callers then measure the stretch on its own
// instead of rounding it out to the clusters here; that is rare and
// costs about a line of shaping.
func (m *measurer) at(b int) (int, bool) {
	i := m.index(b)
	return i, m.off[i] == b
}

// startLine drops what is before byte offset b, the new line start.
func (m *measurer) startLine(b int) {
	m.head = m.index(b)
	if m.head > 1024 && m.head > len(m.off)/2 {
		n := copy(m.off, m.off[m.head:])
		copy(m.xs, m.xs[m.head:])
		copy(m.xe, m.xe[m.head:])
		m.off, m.xs, m.xe = m.off[:n], m.xs[:n], m.xe[:n]
		m.head = 0
	}
}

// fit returns the furthest cluster boundary c in (a, limit] such that
// s[a:c] is no wider than w, or a when not even the first cluster fits;
// all reports whether c == limit. It shapes only about w past a.
func (m *measurer) fit(a, limit int, w float64) (c int, all bool) {
	ia, ok := m.at(a)
	if !ok {
		// Not a boundary of s (see at): measure s[a:limit] on its own.
		// The result is then a boundary of s[a:limit].
		c, all = newMeasurer(m.f, m.s[a:limit]).fit(0, limit-a, w)
		return a + c, all
	}
	x0 := m.xs[ia]
	for m.off[len(m.off)-1] < limit && m.xe[len(m.xe)-1]-x0 <= w && m.more() {
	}
	// The last boundary at or before limit, shaping no further: past
	// where the loop stopped, everything is wider than w.
	il := ia + sort.SearchInts(m.off[ia:], limit+1) - 1
	if m.off[il] != limit && m.off[len(m.off)-1] >= limit {
		// limit is inside a cluster of s (see at).
		c, all = newMeasurer(m.f, m.s[a:limit]).fit(0, limit-a, w)
		return a + c, all
	}
	// The boundaries in (ia, il] whose stretch fits form a prefix, up to
	// zero-width oddities; binary search for its end.
	n := sort.Search(il-ia, func(k int) bool { return m.xe[ia+1+k]-x0 > w })
	c = m.off[ia+n]
	return c, c >= limit
}

// width returns the width of s[a:b], a and b cluster boundaries at or
// after the line start, shaping as far as b.
func (m *measurer) width(a, b int) float64 {
	if b <= a {
		return 0
	}
	ia, oka := m.at(a)
	ib, okb := m.at(b)
	if !oka || !okb { // see at
		return m.f.Shape(m.s[a:b], false).Advance
	}
	return m.xe[ib] - m.xs[ia]
}
