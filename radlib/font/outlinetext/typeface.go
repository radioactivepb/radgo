package outlinetext

import (
	"cmp"
	"math"
	"math/bits"
	"slices"
	"sort"
	"strings"
	"unicode"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Lettering in another typeface. A letter of one sans serif often fits
// another letter of the next quite well (the "S" of DejaVu Sans fits "5",
// its "G" fits "C"), so one letter does not tell and the score of a line
// hardly does: text in DejaVu Sans scores 0.86 a letter, small Arial on a
// plotter's grid 0.83 to 0.9. What tells is how wide each kind of letter is
// and how far the pen moves on, which every typeface sets its own way.
// Rounding to a grid is off by as much to one side as to the other, so it
// goes out of the median over all the "E"s; a wrong typeface does not.
//
// misfit adds up two signs, both 0 for the template font:
//
//   - the share of kinds of letters that are, as the median, more than
//     offWidth wider or narrower than the template;
//   - the room between neighbours over what the font leaves, as the 80%
//     quantile of its distance from the median, times roomWeight, which
//     makes the two about as large.
//
// Measured on whole pages, each letter against the bundled font: Arial
// 0.05 to 0.09, FreeSans 0.10, both on a grid as coarse as 0.05 em 0.16 to
// 0.21; DejaVu Sans, as Matplotlib and others draw, 0.35 to 0.57, Carlito
// 0.6 and a technical face 0.8. The limit lies between them; few letters
// must be further off, since a sample of 30 scatters by 0.1.
const (
	offWidth   = 0.045 // em
	roomWeight = 4
	maxRoom    = 0.13 // em; more is a space or a kerned pair

	foreignMisfit = 0.28
	ownMisfit     = 0.2 // well inside, for a size to stay on a page that is foreign
	minJudged     = 24  // letters it takes to judge a page
	minSize       = 40  // letters it takes to judge one size by itself
)

// plainLetter reports whether a character says something about the
// typeface. Bars look the same in all, and a "1" has a foot or not.
func plainLetter(r string) bool {
	c := []rune(r)[0]
	return (unicode.IsLetter(c) || unicode.IsDigit(c)) && c != 'I' && c != 'l' && c != 'i' && c != '1'
}

// misfit measures how far the letters of runs are from the template font.
// n is the number of letters it could measure. One letter by itself may be a
// symbol (a triangle reads as "v") and says nothing.
func misfit(runs []*Run) (n int, off float64) {
	wide := map[string][]float64{}
	var room []float64
	for _, r := range runs {
		if len(r.Glyphs) < 2 {
			continue
		}
		for i, g := range r.Glyphs {
			if g.Rune == " " || g.kind != inkGlyph || math.IsNaN(g.off) || !plainLetter(g.Rune) {
				continue
			}
			k := g.Rune
			if r.Bold {
				k += "b"
			}
			wide[k] = append(wide[k], g.off)
			n++
			if i > 0 && math.Abs(g.gap) < maxRoom && plainLetter(r.Glyphs[i-1].Rune) {
				room = append(room, g.gap)
			}
		}
	}
	all, bad := 0, 0
	for _, v := range wide {
		// A kind counts for more the surer its median is, up to a point,
		// or the "E"s and "A"s would speak for the whole alphabet.
		w := min(len(v), 4)
		all += w
		if math.Abs(median(v)) > offWidth {
			bad += w
		}
	}
	if all == 0 {
		return 0, 0
	}
	off = float64(bad) / float64(all)
	if len(room) > 0 {
		mid := median(room)
		for i, v := range room {
			room[i] = math.Abs(v - mid)
		}
		slices.Sort(room)
		off += roomWeight * room[len(room)*4/5]
	}
	return n, off
}

// foreign reports whether n letters that are off by m are in another
// typeface than the template font.
func foreign(n int, m float64) bool {
	return n >= minJudged && m > foreignMisfit+2/float64(n)
}

// A line of enough letters says by itself which typeface it is in, whatever
// else the page has in its size: a title of twenty letters is too little for
// misfit, and a number in the template font may be as high as a logo.
//
// Lines measured with the bundled font by stray: Arial 0.005 to 0.031 from
// 9 letters on and at most 0.043 with 4; Verdana, Tahoma and other sans
// serifs 0.05 to 0.09, and 0.064 and up with 4.
const (
	ownStray     = 0.03 // with set; the line stays on a page that is foreign
	minOwnLine   = 8    // letters it takes for that
	foreignStray = 0.036
	strayFew     = 0.1  // over the number of letters, on top of foreignStray
	minLine      = 4    // letters it takes to judge a line
	mostWider    = 0.12 // of the font's width; more is another typeface
)

// stray is how far the letters of a line are off the template's widths, plus
// how uneven the room between them is, both as the mean and in em. n is the
// number of letters it could measure, and set how much wider or closer than
// the font they are set. The leg of the R differs among the fonts that share
// Arial's widths, by as much as in another typeface.
func stray(r *Run) (n int, off, set float64) {
	tells := func(c string) bool { return plainLetter(c) && c != "R" }
	var room, wider []float64
	adv := func(g Glyph) float64 { return g.Origin.Dist(g.End) / r.Size }
	for _, g := range r.Glyphs {
		if g.Rune != " " && g.kind == inkGlyph && !math.IsNaN(g.off) && tells(g.Rune) && adv(g) > 0 {
			wider = append(wider, g.off/adv(g))
		}
	}
	// Lettering a little wider or narrower than the font may read as well at
	// the font's own width, and then all its letters are off alike.
	k := 0.0
	if len(wider) >= minLine {
		if k = median(wider); math.Abs(k) > mostWider {
			k = 0
		}
	}
	for i, g := range r.Glyphs {
		if g.Rune == " " || g.kind != inkGlyph || math.IsNaN(g.off) || !tells(g.Rune) {
			continue
		}
		n++
		off += math.Abs(g.off - k*adv(g))
		if i > 0 && math.Abs(g.gap) < maxRoom && tells(r.Glyphs[i-1].Rune) {
			room = append(room, g.gap-k*adv(r.Glyphs[i-1]))
		}
	}
	if n == 0 {
		return 0, 0, 0
	}
	off /= float64(n)
	if len(room) > 0 {
		set = median(room)
		sum := 0.0
		for _, v := range room {
			sum += math.Abs(v - set)
		}
		off += sum / float64(len(room))
	}
	return n, off, math.Abs(set)
}

// dropForeign leaves out the lettering of a page that is in another
// typeface than the template font: some of it would read, and wrong. A
// size and weight with enough letters is judged by itself, so that a title
// block in another typeface does not take the labels with it, and the rest
// together with the page. A page of too few letters to judge stays as it was
// read.
//
// The lines read with a DejaVu face are judged by themselves. The others are
// judged as if there were no DejaVu faces: with the reading that theirs gave
// of such a line.
func dropForeign(runs []Run) []Run {
	drop := make([]bool, len(runs))
	for _, substitute := range [2]bool{false, true} {
		var at []int // of each of set in runs, or -1
		var set []Run
		for i := range runs {
			if runs[i].substitute == substitute {
				at, set = append(at, i), append(set, runs[i])
			}
			if !substitute {
				for _, r := range runs[i].shadow {
					at, set = append(at, -1), append(set, r)
				}
			}
		}
		for k, out := range foreignRuns(set) {
			if at[k] >= 0 {
				drop[at[k]] = out
			}
		}
	}
	var kept []Run
	for i := range runs {
		if !drop[i] {
			kept = append(kept, runs[i])
		}
	}
	return kept
}

// minProof is how many characters of lines read at a width it takes to
// judge a size at that width.
const minProof = 12

// atWidth takes lettering of one size that is set narrower or wider than the
// font, as CAD programs do with a width factor, and measures it against the
// font at that width. Only lines of some length tell their width and are read at it;
// short labels among them would else make the page look like another
// typeface. It does so only when at that width the letters are clearly the
// template font's. The runs are changed, their glyphs replaced.
func atWidth(runs []*Run) {
	var ws []float64
	for _, r := range runs {
		for _, g := range r.Glyphs {
			if g.ink > 0.3 && g.kind == inkGlyph && plainLetter(g.Rune) {
				ws = append(ws, (g.ink+g.off)/g.ink*r.Width)
			}
		}
	}
	if len(ws) < minJudged {
		return
	}
	width := median(ws)
	if math.Abs(width-1) <= minStretch {
		return
	}
	// Some lines must have read well at that width.
	proof := 0
	for _, r := range runs {
		if r.Width != 1 && math.Abs(r.Width-width) <= offWidth {
			proof += len(r.Glyphs)
		}
	}
	if proof < minProof {
		return
	}
	at := make([]Run, len(runs))
	set := make([]*Run, len(runs))
	for i, r := range runs {
		at[i] = *r
		at[i].Glyphs = slices.Clone(r.Glyphs)
		k := width / r.Width // over the width the run was read at
		for j := range at[i].Glyphs {
			g := &at[i].Glyphs[j]
			g.off -= (k - 1) * g.ink
			if j > 0 {
				p := r.Glyphs[j-1]
				g.gap -= (k - 1) * p.Origin.Dist(p.End) / r.Size
			}
		}
		set[i] = &at[i]
	}
	if n, m := misfit(set); n >= minJudged && m <= ownMisfit {
		for i, r := range runs {
			r.Glyphs = at[i].Glyphs
		}
	}
}

// foreignRuns says which of runs are in another typeface than the templates.
func foreignRuns(runs []Run) []bool {
	runs = slices.Clone(runs) // atWidth changes what is measured
	bySize := make([]*Run, len(runs))
	for i := range runs {
		bySize[i] = &runs[i]
	}
	slices.SortStableFunc(bySize, func(a, b *Run) int {
		switch {
		case a.Bold != b.Bold && b.Bold, a.Bold == b.Bold && a.Size < b.Size:
			return -1
		case a.Bold == b.Bold && a.Size == b.Size:
			return 0
		}
		return 1
	})
	out := map[*Run]bool{}
	var rest []*Run
	for i := 0; i < len(bySize); {
		j := i
		for j < len(bySize) && bySize[j].Bold == bySize[i].Bold && bySize[j].Size <= 1.03*bySize[i].Size {
			j++
		}
		size := bySize[i:j]
		i = j
		atWidth(size)
		switch n, m := misfit(size); {
		case foreign(n, m):
			for _, r := range size {
				out[r] = true
			}
		case n < minSize || m > ownMisfit:
			rest = append(rest, size...)
		}
	}
	n, m := misfit(rest)
	all, page := misfit(bySize)
	if foreign(n, m) || foreign(all, page) && (n < minJudged || m > ownMisfit) {
		for _, r := range rest {
			out[r] = true
		}
	}
	drop := make([]bool, len(runs))
	for i := range runs {
		switch n, off, set := stray(&runs[i]); {
		case n >= minOwnLine && off+set < ownStray:
			out[&runs[i]] = false
		case n >= minLine && off > foreignStray+strayFew/float64(n):
			out[&runs[i]] = true
		}
		drop[i] = out[&runs[i]]
	}
	return drop
}

// accented reports whether a cluster is a letter with a mark of its own
// above it (ã, é, ô), of which the charset has only i and j.
func (c *framed) accented(em float64) bool {
	bar, ok := c.markGap(em)
	if !ok {
		return false
	}
	// The dot of an i is as wide as its stem, and a j is narrow.
	above, below := [2]float64{math.Inf(1), math.Inf(-1)}, [2]float64{math.Inf(1), math.Inf(-1)}
	for _, rg := range c.rings {
		for _, p := range rg {
			b := &below
			if p.Y > bar {
				b = &above
			}
			b[0], b[1] = math.Min(b[0], p.X), math.Max(b[1], p.X)
		}
	}
	return below[1]-below[0] > 0.28*em || above[1]-above[0] > below[1]-below[0]+0.06*em
}

// ringsAbove returns the rings that lie wholly above y.
func ringsAbove(rings [][]drawing.Point, y float64) (out [][]drawing.Point) {
	for _, r := range rings {
		if len(r) > 0 && bbox(r)[1] > y {
			out = append(out, r)
		}
	}
	return out
}

// marked returns the templates of the face whose accent has the size and the
// shape of what lies above the letter of the cluster. A junction dot or an
// arrowhead close above a letter is not one: the whole shape of the letter
// would say little about so small a part.
func (c *framed) marked(f *face, em float64) (out []*template) {
	bar, ok := c.markGap(em)
	if !ok {
		return nil
	}
	above := ringsAbove(c.rings, bar)
	if len(above) == 0 {
		return nil
	}
	have := newMark(above)
	for _, t := range f.glyphs {
		if t.mark != nil && have.like(t.mark, em, c.seam) {
			out = append(out, t)
		}
	}
	return out
}

// accentShaped reports whether b, over a letter of height h, has the shape of
// the accent of some letter of the face, at the size that makes the letter a
// capital or a small one. seam is the step b is rounded to.
func (f *face) accentShaped(h float64, b *mark, seam float64) bool {
	for _, em := range [2]float64{h / f.capH, h / (0.74 * f.capH)} {
		for _, t := range f.glyphs {
			if t.mark != nil && em > 0 && b.like(t.mark, em, seam) {
				return true
			}
		}
	}
	return false
}

// mark is the size and the shape of an accent. The shape is drawn once, so
// that comparing two of them costs next to nothing: a page can hold a great
// many small shapes over a great many others.
type mark struct {
	w, h float64
	bits [markGrid * markGrid / 64]uint64 // the shape stretched to its box
}

const markGrid = 16

// newMark returns the mark that rings make, by the even-odd rule.
func newMark(rings [][]drawing.Point) *mark {
	box := bbox(slices.Concat(rings...))
	m := &mark{w: box[2] - box[0], h: box[3] - box[1]}
	for j := range markGrid {
		y := box[1] + (float64(j)+0.5)/markGrid*m.h
		var row [markGrid]bool // whether it turns over between ink and paper right of here
		for _, r := range rings {
			for k, p := range r {
				q := r[(k+1)%len(r)]
				if (p.Y <= y) == (q.Y <= y) {
					continue
				}
				x := p.X + (y-p.Y)/(q.Y-p.Y)*(q.X-p.X)
				for i := range markGrid {
					if box[0]+(float64(i)+0.5)/markGrid*m.w < x {
						row[i] = !row[i]
					}
				}
			}
		}
		for i, in := range row {
			if in {
				m.bits[(j*markGrid+i)/64] |= 1 << ((j*markGrid + i) % 64)
			}
		}
	}
	return m
}

// like reports whether m has, em times as large, the size and the shape of
// want. seam is the step m is rounded to.
func (m *mark) like(want *mark, em, seam float64) bool {
	near := func(got, want float64) bool { return math.Abs(got-want) < 0.3*want+seam/em }
	if !near(m.w/em, want.w) || !near(m.h/em, want.h) {
		return false
	}
	both, either := 0, 0
	for i, v := range m.bits {
		both += bits.OnesCount64(v & want.bits[i])
		either += bits.OnesCount64(v | want.bits[i])
	}
	return both*10 >= either*7
}

// markGap finds clear paper all across a cluster, between the body of a
// letter and what lies above it.
func (c *framed) markGap(em float64) (y float64, ok bool) {
	var spans [][2]float64
	for _, rg := range c.rings {
		if len(rg) > 0 {
			b := bbox(rg)
			spans = append(spans, [2]float64{b[1], b[3]})
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	top := math.Inf(1)
	for i, s := range spans {
		if i > 0 && s[0]-top > math.Max(0.02*em, 1.5*c.seam) && top-c.y0 > 0.4*em {
			return (s[0] + top) / 2, true
		}
		if i == 0 || s[1] > top {
			top = s[1]
		}
	}
	return 0, false
}

// footReach is how much further to the right a letter reaches at its foot
// than at its top.
func (c *framed) footReach() float64 {
	band := 0.12 * c.h()
	foot, top := math.Inf(-1), math.Inf(-1)
	reach := func(p, q drawing.Point, y0, y1 float64) float64 {
		if p.Y > q.Y {
			p, q = q, p
		}
		if q.Y < y0 || p.Y > y1 {
			return math.Inf(-1)
		}
		at := func(y float64) float64 {
			if q.Y == p.Y {
				return math.Max(p.X, q.X)
			}
			return p.X + (math.Min(math.Max(y, p.Y), q.Y)-p.Y)/(q.Y-p.Y)*(q.X-p.X)
		}
		return math.Max(at(y0), at(y1))
	}
	for _, rg := range c.rings {
		for i, p := range rg {
			q := rg[(i+1)%len(rg)]
			foot = math.Max(foot, reach(p, q, c.y0, c.y0+band))
			top = math.Max(top, reach(p, q, c.y1-band, c.y1))
		}
	}
	return foot - top
}

// maxPartRounds bounds how often dropPartWords looks again: each round takes
// away at least one more piece of a word that is not whole.
const maxPartRounds = 8

// dropPartWords leaves out the words with a letter that is not in the
// charset, such as an ã: what is left of them is no word. Runs are cut at
// the spaces beside such a word. The mark over a letter is often no part of
// the line it was read in, so it is looked for among all that did not read.
func (r *rec) dropPartWords(runs []Run) []Run {
	at := map[int]int{} // blob by polygon
	for i, b := range r.blobs {
		for _, p := range b.polys {
			at[p] = i
		}
	}
	gone := map[int]bool{} // blobs of words left out
	for range maxPartRounds {
		used, largest := map[int]bool{}, 0.0
		for i := range runs {
			largest = math.Max(largest, runs[i].Size)
			if len(runs[i].Glyphs) == 1 {
				// It may be a letter of a word that reads the other way: an
				// ó without its mark is an o from every side.
				continue
			}
			for _, t := range runs[i].Tags {
				used[at[t]] = true
			}
		}
		left := make([]int, 0, len(r.blobs))
		for i, b := range r.blobs {
			if !used[i] && b.bb[2]-b.bb[0] < 1.5*largest && b.bb[3]-b.bb[1] < 1.5*largest {
				left = append(left, i)
			}
		}
		sort.Slice(left, func(i, j int) bool { return r.blobs[left[i]].bb[0] < r.blobs[left[j]].bb[0] })
		var out []Run
		n := len(gone)
		for i := range runs {
			if r.stopped() {
				return nil
			}
			out = append(out, r.wholeWords(&runs[i], left, at, gone, largest)...)
		}
		runs = slices.DeleteFunc(out, func(q Run) bool {
			return len(q.Glyphs) == 1 && len(q.Tags) > 0 && gone[at[q.Tags[0]]]
		})
		if len(gone) == n {
			break
		}
	}
	return runs
}

// corners is how many corners the outline of a blob has.
func (r *rec) corners(blob int) (n int) {
	for _, p := range r.blobs[blob].polys {
		for _, rg := range r.polys[p].Rings {
			for i, q := range rg {
				a, b := q.Sub(rg[(i+len(rg)-1)%len(rg)]), rg[(i+1)%len(rg)].Sub(q)
				if math.Abs(a.Cross(b)) > 0.02*a.Len()*b.Len() {
					n++
				}
			}
		}
	}
	return n
}

// wholeWords cuts the words with a foreign letter out of a run and adds
// their blobs to gone. left are the blobs of the page that did not read, by
// their left edges, none wider or higher than 1.5 times largest.
func (r *rec) wholeWords(run *Run, left []int, at map[int]int, gone map[int]bool, largest float64) []Run {
	em := run.Size
	if em <= 0 || len(run.Glyphs) == 0 {
		return []Run{*run}
	}
	// box is a blob in the frame of the run, in em from its start.
	o := rotPt(run.Glyphs[0].Origin, run.Angle)
	box := func(b [4]float64) [4]float64 {
		p, q := rotPt(drawing.Point{X: b[0], Y: b[1]}, run.Angle), rotPt(drawing.Point{X: b[2], Y: b[3]}, run.Angle)
		return [4]float64{(math.Min(p.X, q.X) - o.X) / em, (math.Min(p.Y, q.Y) - o.Y) / em,
			(math.Max(p.X, q.X) - o.X) / em, (math.Max(p.Y, q.Y) - o.Y) / em}
	}
	all := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	join := func(a, b [4]float64) [4]float64 {
		return [4]float64{math.Min(a[0], b[0]), math.Min(a[1], b[1]), math.Max(a[2], b[2]), math.Max(a[3], b[3])}
	}
	for _, t := range run.Tags {
		all = join(all, r.blobs[at[t]].bb)
	}
	type sign struct {
		box   [4]float64
		mid   float64 // of its width
		solid bool    // not the ring of an å
	}
	var marks []sign
	var letters [][4]float64
	var ids []int // the blobs of letters
	own := map[int]bool{}
	for _, t := range run.Tags {
		own[at[t]] = true
	}
	from := sort.Search(len(left), func(i int) bool { return r.blobs[left[i]].bb[0] >= all[0]-em-1.5*largest })
	for _, i := range left[from:] {
		if r.stopped() {
			return nil
		}
		b := r.blobs[i].bb
		if b[0] > all[2]+em {
			break
		}
		if b[2] < all[0]-em || b[1] > all[3]+em || b[3] < all[1]-em || r.blobs[i].key != run.Key || own[i] {
			continue
		}
		switch q := box(b); {
		case r.corners(i) <= 3: // an arrow
		case q[2]-q[0] > 0.08 && q[2]-q[0] < 0.5 && q[3]-q[1] > 0.04 && q[3]-q[1] < 0.35 && q[1] > 0.45:
			marks = append(marks, sign{q, (q[0] + q[2]) / 2,
				len(r.blobs[i].polys) == 1 && len(r.polys[r.blobs[i].polys[0]].Rings) == 1 && r.corners(i) > 5})
		case q[3]-q[1] > 0.45 && q[3]-q[1] < 1.1 && q[1] > -0.35 && q[1] < 0.08 &&
			// Two letters that touch are one path where one has an accent.
			(q[2]-q[0] < 1.1 || q[2]-q[0] < 2.2 && r.frame([]int{i}, run.Angle).accented(em)):
			letters, ids = append(letters, q), append(ids, i)
		}
	}
	if len(marks) == 0 && len(letters) == 0 {
		return []Run{*run}
	}
	// A single dot is a mark over few letters (ż, ė); over others it is a
	// junction of the drawing.
	slices.SortFunc(marks, func(a, b sign) int { return cmp.Compare(a.mid, b.mid) })
	marked := func(l [4]float64, on rune) bool {
		if l[3]-l[1] <= 0.4 {
			return false
		}
		n, dots := 0, 0
		from := sort.Search(len(marks), func(i int) bool { return marks[i].mid > l[0] })
		for _, m := range marks[from:] {
			if !(m.mid < l[2]) {
				break
			}
			if m.box[1] > l[3]-0.02 && m.box[1] < l[3]+0.14 {
				n++
				if w, h := m.box[2]-m.box[0], m.box[3]-m.box[1]; m.solid && w < 1.3*h && h < 1.3*w {
					dots++
				}
			}
		}
		return n > 0 && (n != 1 || dots != 1 || on == 0 || strings.ContainsRune("cegzCEGZ", on))
	}
	// A letter out of the charset beside the run: one with a mark, in the
	// same path or not, or one that hangs below the line and did not read,
	// as a ç.
	beside := func(x float64, d int) bool {
		for i, l := range letters {
			gap := l[0] - x
			if d < 0 {
				gap = x - l[2]
			}
			if gap > -0.1 && gap < 0.2 && (gone[ids[i]] || marked(l, 0) || l[1] < -0.12 && r.corners(ids[i]) > 8 || r.frame([]int{ids[i]}, run.Angle).accented(em)) {
				gone[ids[i]] = true
				return true
			}
		}
		return false
	}
	var out []Run
	cut := false
	keep := func(g []Glyph) {
		for len(g) > 0 && g[len(g)-1].Rune == " " {
			g = g[:len(g)-1]
		}
		for len(g) > 0 && g[0].Rune == " " {
			g = g[1:]
		}
		if len(g) == 0 {
			return
		}
		q := *run
		q.Glyphs, q.Tags, q.Score = slices.Clip(g), nil, 0
		for _, c := range g {
			q.Tags = append(q.Tags, c.tags...)
			q.Score += c.score
		}
		if !hasAlnum(&q) {
			for _, t := range q.Tags {
				gone[at[t]] = true
			}
			return
		}
		out = append(out, q)
	}
	start := 0
	for i := 0; i < len(run.Glyphs); {
		if run.Glyphs[i].Rune == " " {
			i++
			continue
		}
		j := i
		ink := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		part := false
		for ; j < len(run.Glyphs) && run.Glyphs[j].Rune != " "; j++ {
			l := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
			for _, t := range run.Glyphs[j].tags {
				l = join(l, box(r.blobs[at[t]].bb))
			}
			ink = join(ink, l)
			part = part || marked(l, []rune(run.Glyphs[j].Rune)[0])
		}
		if r.stopped() {
			return nil
		}
		if part || beside(ink[0], -1) || beside(ink[2], 1) {
			cut = true
			keep(run.Glyphs[start:i])
			start = j
			for _, g := range run.Glyphs[i:j] {
				for _, t := range g.tags {
					gone[at[t]] = true
				}
			}
		}
		i = j
	}
	if !cut {
		return []Run{*run}
	}
	keep(run.Glyphs[start:])
	return out
}
