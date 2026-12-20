package ocr

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"sort"
	"strconv"
)

// ErrWorkBudget is returned when finding the text layout needs more
// than Options.MaxWork comparisons.
var ErrWorkBudget = errors.New("ocr: layout work budget exceeded")

// DefaultMaxWork is the default Options.MaxWork: 2²⁶ comparisons,
// about half a second of line finding on a current PC. A dense page
// of 9,000 characters needs about 100,000; the limit stops images in
// which most ink shapes are near hundreds of others (dense noise,
// hatching) from running much longer.
const DefaultMaxWork = 1 << 26

// Direction is the direction a line of text runs in.
type Direction uint8

const (
	// Horizontal text runs left to right.
	Horizontal Direction = iota
	// Vertical text runs up or down the page (text turned 90°). Which
	// way it reads is not known from the layout alone; see FindText.
	Vertical
)

// String returns "horizontal" or "vertical".
func (d Direction) String() string {
	switch d {
	case Horizontal:
		return "horizontal"
	case Vertical:
		return "vertical"
	}
	return "Direction(" + strconv.Itoa(int(d)) + ")"
}

// LineBox is one line of text found by FindText.
type LineBox struct {
	// Bounds is the line's ink box in image pixels, small marks such
	// as dots and hyphens included.
	Bounds image.Rectangle
	// Height is the cap height in pixels, measured across the line
	// (vertically for Horizontal lines, horizontally for Vertical
	// ones).
	Height float64
}

// Block is a group of nearby lines with the same direction and
// similar height, such as a note or a multi-line label.
type Block struct {
	// Bounds is the union of the lines' boxes, in image pixels.
	Bounds image.Rectangle
	// Dir is the direction all of the block's lines run in.
	Dir Direction
	// Lines are top to bottom for Horizontal blocks and left to right
	// for Vertical ones (the reading order of text turned 90°
	// counterclockwise).
	Lines []LineBox
}

// FindText finds the blocks and lines of text in img, both horizontal
// and vertical, without reading them. It is meant for flattened
// drawings and scans with dark text on a light background (see
// image/docscan), in front of any Engine: crop each block or line
// from the image and pass the crop to Recognize.
//
// It uses Options.MaxPixels, MinHeight, MaxHeight (the cap height
// range of text to find) and MaxWork; MinConfidence and Language are
// ignored. A nil opt gives the defaults.
//
// FindText cannot tell vertical text that reads bottom to top (turned
// 90° counterclockwise, the usual drawing convention) from text that
// reads top to bottom. Rotate a Vertical crop 90° clockwise before
// recognizing it, and the other way if that reads nothing useful.
// An ink shape that fits both a horizontal and a vertical line goes
// with the one whose shapes measure the larger median cap height
// across it (characters are taller than they are wide), so the
// direction does not depend on how many lines are stacked; a Vertical
// line needs at least two shapes, so a single character is always
// Horizontal. Text of characters as wide as they are tall (or wider,
// such as a column of W) can come out in the wrong direction.
//
// Blocks are sorted by the top, then the left of their Bounds, in
// img's own coordinates (relative to the parent for a SubImage). It
// returns ErrTooLarge for images over MaxPixels, ErrWorkBudget when
// the layout needs more than MaxWork comparisons, an error wrapping
// ctx.Err() when ctx ends, and an error for a nil or malformed image.
// It does no I/O and is safe to call concurrently.
func FindText(ctx context.Context, img image.Image, opt *Options) ([]Block, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	o = o.withDefaults()
	b, err := checkImage(img, o.MaxPixels)
	if err != nil {
		return nil, err
	}
	if b.Empty() {
		return nil, nil
	}
	f := &finder{ctx: ctx, minH: o.MinHeight, maxH: o.MaxHeight, max: o.MaxWork}
	if err := f.spend(0); err != nil {
		return nil, err
	}
	p := newPage(img)
	pt := transpose(p)

	// Link in both directions, then give each shape to one direction
	// (see vertical) and link again with only those.
	hg, err := f.link(p, f.tall(p, nil))
	if err != nil {
		return nil, err
	}
	vg, err := f.link(pt, f.tall(pt, nil))
	if err != nil {
		return nil, err
	}
	vert, err := f.vertical(p, pt, hg, vg)
	if err != nil {
		return nil, err
	}
	if hg, err = f.link(p, f.tall(p, func(i int) bool { return !vert[i] })); err != nil {
		return nil, err
	}
	if vg, err = f.link(pt, f.tall(pt, func(i int) bool { return vert[i] })); err != nil {
		return nil, err
	}
	used := make([]bool, len(p.comps))
	hl, err := f.lines(p, hg, used)
	if err != nil {
		return nil, err
	}
	vl, err := f.lines(pt, vg, used)
	if err != nil {
		return nil, err
	}
	if err := f.marks(p, hl, used); err != nil {
		return nil, err
	}
	if err := f.marks(pt, vl, used); err != nil {
		return nil, err
	}
	finishLines(p, hl)
	finishLines(pt, vl)
	hb, err := f.blocks(hl, Horizontal, b.Min)
	if err != nil {
		return nil, err
	}
	vb, err := f.blocks(vl, Vertical, b.Min)
	if err != nil {
		return nil, err
	}
	out := append(hb, vb...)
	sort.SliceStable(out, func(i, j int) bool {
		bi, bj := out[i].Bounds.Min, out[j].Bounds.Min
		if bi.Y != bj.Y {
			return bi.Y < bj.Y
		}
		return bi.X < bj.X
	})
	return out, nil
}

// vertical decides, for each shape, whether it belongs to a vertical
// line: when its vertical group (in pt) has at least two shapes and a
// larger median cap height (the shapes' widths in p) than its
// horizontal group (in p). Glyphs are taller than they are wide, so
// the true direction measures the larger cap height, and unlike group
// size this does not change with the number of lines stacked across
// the text (characters in a block of horizontal lines also link into
// columns). Group size decides only an exact tie, and a tie of both
// goes Horizontal, so a single character is always Horizontal.
func (f *finder) vertical(p, pt *page, hg, vg [][]int) ([]bool, error) {
	type stat struct{ med, size int32 }
	measure := func(q *page, groups [][]int) ([]stat, error) {
		st := make([]stat, len(q.comps))
		var hs []int32
		for _, g := range groups {
			if err := f.spend(len(g)); err != nil {
				return nil, err
			}
			hs = hs[:0]
			for _, i := range g {
				hs = append(hs, int32(q.comps[i].h()))
			}
			sort.Slice(hs, func(a, b int) bool { return hs[a] < hs[b] })
			s := stat{med: hs[len(hs)/2], size: int32(len(g))}
			for _, i := range g {
				st[i] = s
			}
		}
		return st, nil
	}
	h, err := measure(p, hg)
	if err != nil {
		return nil, err
	}
	v, err := measure(pt, vg)
	if err != nil {
		return nil, err
	}
	vert := make([]bool, len(p.comps))
	for i := range vert {
		if v[i].size < 2 {
			continue
		}
		vert[i] = v[i].med > h[i].med || v[i].med == h[i].med && v[i].size > h[i].size
	}
	return vert, nil
}

// withDefaults fills in the zero (or invalid) options.
func (o Options) withDefaults() Options {
	o.MaxPixels = maxPixels(o.MaxPixels)
	if !(o.MinHeight > 0) || math.IsInf(o.MinHeight, 0) {
		o.MinHeight = 6
	}
	if !(o.MaxHeight > 0) || math.IsInf(o.MaxHeight, 0) {
		o.MaxHeight = 200
	}
	if !(o.MinConfidence > 0) || math.IsInf(o.MinConfidence, 0) {
		o.MinConfidence = 0.3
	}
	switch {
	case o.MaxWork == 0:
		o.MaxWork = DefaultMaxWork
	case o.MaxWork < 0:
		o.MaxWork = -1 // no limit
	}
	return o
}

// noLimitPixels is the pixel limit for a negative MaxPixels: the most
// pixels the int32 component labels, and on 32-bit platforms the 4-byte
// label buffer, can index.
const noLimitPixels = min(math.MaxInt32, math.MaxInt/4)

// maxPixels returns the pixel limit in effect for a MaxPixels option.
func maxPixels(n int) int {
	switch {
	case n == 0:
		return DefaultMaxPixels
	case n < 0:
		return noLimitPixels
	}
	return n
}

// transpose returns p's components mirrored across the diagonal, so
// vertical text becomes horizontal. Only w, h and comps are set: that
// is all line finding reads.
func transpose(p *page) *page {
	t := &page{w: p.h, h: p.w, comps: make([]comp, len(p.comps))}
	for i, c := range p.comps {
		t.comps[i] = comp{x0: c.y0, y0: c.x0, x1: c.y1, y1: c.x1, n: c.n, id: c.id}
	}
	return t
}

// finder finds horizontal text lines on a page, counting its work.
type finder struct {
	ctx        context.Context
	minH, maxH float64
	work, max  int // max < 0: no limit
}

// stripH is the height in pixels of the row strips that index shapes
// and lines by y, so only shapes on overlapping rows are compared.
const stripH = 16

// spend charges n units of work and checks ctx now and then.
func (f *finder) spend(n int) error {
	before := f.work
	f.work += n
	if f.max >= 0 && (f.work > f.max || f.work < before) {
		return fmt.Errorf("%w (more than %d comparisons)", ErrWorkBudget, f.max)
	}
	if before == 0 || before>>14 != f.work>>14 {
		if err := f.ctx.Err(); err != nil {
			return fmt.Errorf("ocr: %w", err)
		}
	}
	return nil
}

// tall returns the components of letter and digit size (keep, if not
// nil, picks among them), sorted by x0 then index.
func (f *finder) tall(p *page, keep func(int) bool) []int {
	maxH := f.maxH * 1.4
	var tall []int
	for i, c := range p.comps {
		h := float64(c.h())
		if c.n < 4 || h < f.minH || h > maxH || float64(c.w()) > 3*maxH {
			continue
		}
		if keep != nil && !keep(i) {
			continue
		}
		tall = append(tall, i)
	}
	sort.Slice(tall, func(a, b int) bool {
		ca, cb := p.comps[tall[a]], p.comps[tall[b]]
		if ca.x0 != cb.x0 {
			return ca.x0 < cb.x0
		}
		return tall[a] < tall[b]
	})
	return tall
}

// link joins each tall component to the nearest compatible one on its
// right and returns the groups (indexes into p.comps), ordered by
// their leftmost component.
func (f *finder) link(p *page, tall []int) ([][]int, error) {
	// strips[s] lists, in x order, the ranks (positions in tall) of
	// the components whose rows meet strip s.
	strips := make([][]int32, p.h/stripH+1)
	for r, i := range tall {
		c := p.comps[i]
		s0, s1 := c.y0/stripH, (c.y1-1)/stripH
		if err := f.spend(s1 - s0 + 1); err != nil {
			return nil, err
		}
		for s := s0; s <= s1; s++ {
			strips[s] = append(strips[s], int32(r))
		}
	}
	parent := make([]int32, len(tall))
	for r := range parent {
		parent[r] = int32(r)
	}
	find := func(x int32) int32 {
		root := x
		for parent[root] != root {
			root = parent[root]
		}
		for parent[x] != root {
			parent[x], x = root, parent[x]
		}
		return root
	}
	seen := make([]int32, len(tall)) // seen[r] == ra+1: r compared to ra
	for ra, i := range tall {
		a := p.comps[i]
		ha := float64(a.h())
		best, bestGap := int32(-1), math.Inf(1)
		for s := a.y0 / stripH; s <= (a.y1-1)/stripH; s++ {
			list := strips[s]
			k := sort.Search(len(list), func(k int) bool { return list[k] > int32(ra) })
			for ; k < len(list); k++ {
				rb := list[k]
				b := p.comps[tall[rb]]
				if float64(b.x0-a.x1) > 1.6*ha {
					break
				}
				if err := f.spend(1); err != nil {
					return nil, err
				}
				if seen[rb] == int32(ra)+1 {
					continue // met in an earlier strip
				}
				seen[rb] = int32(ra) + 1
				hb := float64(b.h())
				if hb > 2.2*ha || ha > 2.2*hb {
					continue
				}
				// vertical overlap of at least half the smaller height
				ov := float64(min(a.y1, b.y1) - max(a.y0, b.y0))
				if ov < 0.5*math.Min(ha, hb) {
					continue
				}
				gap := float64(b.x0 - a.x1)
				if gap < -0.3*math.Min(float64(a.w()), float64(b.w())) {
					// heavily overlapping in x: stacked, not side by side
					if ov < 0.8*math.Min(ha, hb) {
						continue
					}
				}
				if gap < bestGap || gap == bestGap && rb < best {
					best, bestGap = rb, gap
				}
			}
		}
		if best >= 0 {
			parent[find(int32(ra))] = find(best)
		}
	}
	slot := make(map[int32]int, len(tall))
	var groups [][]int
	for r, i := range tall {
		root := find(int32(r))
		g, ok := slot[root]
		if !ok {
			g = len(groups)
			slot[root] = g
			groups = append(groups, nil)
		}
		groups[g] = append(groups[g], i)
	}
	return groups, nil
}

// lines measures each group's cap height and baseline and keeps the
// groups whose cap height is in range, marking their components used.
func (f *finder) lines(p *page, groups [][]int, used []bool) ([]lineGroup, error) {
	var lines []lineGroup
	for _, comps := range groups {
		if err := f.spend(len(comps)); err != nil {
			return nil, err
		}
		g := lineGroup{comps: comps}
		// cap height and baseline from the taller half of the components
		hs := make([]float64, len(g.comps))
		for k, i := range g.comps {
			hs[k] = float64(p.comps[i].h())
		}
		sort.Float64s(hs)
		ref := hs[len(hs)*2/3]
		var tops, bots []float64
		for _, i := range g.comps {
			c := p.comps[i]
			if float64(c.h()) >= 0.75*ref && float64(c.h()) <= 1.3*ref {
				tops = append(tops, float64(c.y0))
				bots = append(bots, float64(c.y1))
			}
		}
		if len(tops) == 0 {
			continue
		}
		sort.Float64s(tops)
		sort.Float64s(bots)
		g.capTop, g.base = tops[len(tops)/2], bots[len(bots)/2]
		g.capH = g.base - g.capTop
		if g.capH < f.minH || g.capH > f.maxH {
			continue
		}
		for _, i := range g.comps {
			used[i] = true
		}
		lines = append(lines, g)
	}
	return lines, nil
}

// marks attaches small marks (dots, commas, hyphens, accents, the
// parts of i j : ; = " %) to the line whose band and span contain them.
func (f *finder) marks(p *page, lines []lineGroup, used []bool) error {
	if len(lines) == 0 {
		return nil
	}
	// x span of each line, grown as marks join it
	lx0, lx1 := make([]float64, len(lines)), make([]float64, len(lines))
	strips := make([][]int32, p.h/stripH+1)
	last := len(strips) - 1
	for li := range lines {
		l := &lines[li]
		lx0[li], lx1[li] = math.Inf(1), math.Inf(-1)
		for _, k := range l.comps {
			lx0[li] = math.Min(lx0[li], float64(p.comps[k].x0))
			lx1[li] = math.Max(lx1[li], float64(p.comps[k].x1))
		}
		lo := math.Floor(l.capTop - 0.35*l.capH)
		hi := math.Floor(l.base + 0.45*l.capH)
		s0 := int(math.Max(0, math.Min(lo, float64(p.h)))) / stripH
		s1 := int(math.Max(0, math.Min(hi, float64(p.h)))) / stripH
		s0, s1 = min(s0, last), min(s1, last)
		if err := f.spend(s1 - s0 + 1); err != nil {
			return err
		}
		for s := s0; s <= s1; s++ {
			strips[s] = append(strips[s], int32(li))
		}
	}
	for i, c := range p.comps {
		if used[i] || c.n < 2 {
			continue
		}
		cy := float64(c.y0+c.y1) / 2
		best, bestD := -1, math.Inf(1)
		for _, li := range strips[min(int(cy)/stripH, last)] {
			if err := f.spend(1); err != nil {
				return err
			}
			l := &lines[li]
			if float64(c.h()) > 1.2*l.capH || float64(c.w()) > 1.5*l.capH {
				continue
			}
			if cy < l.capTop-0.35*l.capH || cy > l.base+0.45*l.capH {
				continue
			}
			d := math.Max(0, math.Max(lx0[li]-float64(c.x1), float64(c.x0)-lx1[li]))
			if d > 1.0*l.capH {
				continue
			}
			if d < bestD {
				best, bestD = int(li), d
			}
		}
		if best >= 0 {
			lines[best].comps = append(lines[best].comps, i)
			lx0[best] = math.Min(lx0[best], float64(c.x0))
			lx1[best] = math.Max(lx1[best], float64(c.x1))
			used[i] = true
		}
	}
	return nil
}

// finishLines sets each line's bounds from its components.
func finishLines(p *page, lines []lineGroup) {
	for li := range lines {
		l := &lines[li]
		l.x0, l.y0, l.x1, l.y1 = p.w, p.h, 0, 0
		for _, i := range l.comps {
			c := p.comps[i]
			l.x0, l.y0 = min(l.x0, c.x0), min(l.y0, c.y0)
			l.x1, l.y1 = max(l.x1, c.x1), max(l.y1, c.y1)
		}
	}
}

// findLines groups components into horizontal text lines.
func (f *finder) findLines(p *page) ([]lineGroup, error) {
	if err := f.spend(0); err != nil {
		return nil, err
	}
	groups, err := f.link(p, f.tall(p, nil))
	if err != nil {
		return nil, err
	}
	used := make([]bool, len(p.comps))
	lines, err := f.lines(p, groups, used)
	if err != nil {
		return nil, err
	}
	if err := f.marks(p, lines, used); err != nil {
		return nil, err
	}
	finishLines(p, lines)
	return lines, nil
}

// blocks groups lines (in their own frame, where they run left to
// right) into blocks: lines of similar height, stacked with at most
// about a line's height between them and overlapping along the line.
// Boxes are turned back to image coordinates for d and moved by off.
func (f *finder) blocks(lines []lineGroup, d Direction, off image.Point) ([]Block, error) {
	order := make([]int, len(lines))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool {
		la, lb := &lines[order[a]], &lines[order[b]]
		if la.y0 != lb.y0 {
			return la.y0 < lb.y0
		}
		if la.x0 != lb.x0 {
			return la.x0 < lb.x0
		}
		return order[a] < order[b]
	})
	parent := make([]int, len(order))
	for i := range parent {
		parent[i] = i
	}
	find := func(x int) int {
		root := x
		for parent[root] != root {
			root = parent[root]
		}
		for parent[x] != root {
			parent[x], x = root, parent[x]
		}
		return root
	}
	for ka, ia := range order {
		a := &lines[ia]
		for _, ib := range order[ka+1:] {
			b := &lines[ib]
			// b is at or below a's top; lines of up to 1.5 times
			// a's height may sit up to their own height below it
			if float64(b.y0-a.y1) > 1.5*a.capH {
				break
			}
			if err := f.spend(1); err != nil {
				return nil, err
			}
			ha, hb := a.capH, b.capH
			if ha > 1.5*hb || hb > 1.5*ha {
				continue
			}
			gap := float64(b.y0 - a.y1)
			if gap > math.Max(ha, hb) || gap < -0.5*math.Min(ha, hb) {
				continue
			}
			if min(a.x1, b.x1) <= max(a.x0, b.x0) {
				continue
			}
			parent[find(ib)] = find(ia)
		}
	}
	slot := map[int]int{}
	var out []Block
	for _, i := range order { // top to bottom in the line frame
		l := &lines[i]
		r := image.Rect(l.x0, l.y0, l.x1, l.y1)
		if d == Vertical {
			r = image.Rect(l.y0, l.x0, l.y1, l.x1)
		}
		r = r.Add(off)
		root := find(i)
		k, ok := slot[root]
		if !ok {
			k = len(out)
			slot[root] = k
			out = append(out, Block{Dir: d, Bounds: r})
		}
		out[k].Bounds = out[k].Bounds.Union(r)
		out[k].Lines = append(out[k].Lines, LineBox{Bounds: r, Height: l.capH})
	}
	return out, nil
}
