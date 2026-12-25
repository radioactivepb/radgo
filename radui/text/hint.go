package text

import (
	"cmp"
	"slices"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Slight hinting: a small vertical-only autohinter.
//
// The rules and constants below (the blue zone strings, the x-height
// scale adjustment, how segments are found, linked into stems and
// placed) are based in part on FreeType 2.13.2's Latin auto-hinter
// (src/autofit, Copyright (C) 2003-2023 by David Turner, Robert Wilhelm,
// and Werner Lemberg; FreeType License, see NOTICE section U6); this is
// not the original code and its output is close to, not the same as,
// FreeType's "light" mode.
//
// A glyph is hinted by moving horizontal features only: the tops and
// bottoms of letters go to whole pixels (blue zones), and the other
// horizontal stems to where they cover pixel rows best. Stems keep their
// thickness, and x coordinates and advances never change, so layout is
// the same with and without. The result is a monotone map from outline y
// to device y, applied to every point, so an outline cannot fold.
//
// Everything is integer arithmetic (font units in 1/64, device pixels in
// 26.6, scales in 16.16), so all architectures give the same pixels.

// Hinting is how a Renderer fits glyphs to the pixel grid. Experimental:
// new in 0.4.
type Hinting uint8

const (
	// HintingNone draws outlines as the font has them.
	HintingNone Hinting = iota
	// HintingSlight moves the horizontal features of Latin, Greek and
	// Cyrillic glyphs to pixel rows, like FreeType's light mode (the
	// "slight" of Linux desktops' font settings): letter tops, baselines
	// and crossbars are sharp, shapes stay close to the design, and
	// widths and spacing do not change. Glyphs of other scripts, symbols
	// and colour glyphs are drawn as with HintingNone, and so is text
	// that is rotated, skewed or over 1024 device pixels per em.
	HintingSlight
)

// Limits on what is hinted; past them a glyph is drawn unhinted.
const (
	hintMaxPoints   = 4096
	hintMaxSegments = 256     // linking is quadratic
	hintMaxCoord    = 1 << 20 // font units
	hintMaxMove     = 96      // 1/64 px a feature may move from its scaled place
)

// Scripts, as stored per glyph.
const (
	hintNone uint8 = iota
	hintLatin
	hintGreek
	hintCyrillic
	hintScripts

	hintNoZones uint8 = 0x80 // stems are placed, zones ignored (accents)
)

// blueZone is a height shared by many letters: ref is where flat letters
// end and shoot where round ones do, in 1/64 font units.
type blueZone struct {
	ref, shoot   int32
	top, xHeight bool
}

// hintMetrics are one script's zones and stem thickness in a font.
type hintMetrics struct {
	zones []blueZone
	std   int32 // standard thickness of horizontal stems, 1/64 unit
	maxW  int32 // the largest one, for linking (0 when unknown)
	maxH  int32 // tallest zone letter or the em
}

type blueString struct {
	chars        string
	top, xHeight bool
}

var blueStrings = [hintScripts][]blueString{
	hintLatin: {
		{"THEZOCQS", true, false},
		{"HEZLOCUS", false, false},
		{"fijkdbh", true, false},
		{"uvxzoesc", true, true},
		{"nrxzoesc", false, false},
		{"pqgjy", false, false},
	},
	hintGreek: {
		{"ΓΒΕΖΘΟΩ", true, false},
		{"ΒΔΖΞΘΟ", false, false},
		{"βθδζλξ", true, false},
		{"αειοπστω", true, true},
		{"αειοπστω", false, false},
		{"βγημρφχψ", false, false},
	},
	hintCyrillic: {
		{"БВЕПЗОСЭ", true, false},
		{"БВЕШЗОСЭ", false, false},
		{"хпншезос", true, true},
		{"хпншезос", false, false},
		{"руф", false, false},
	},
}

// standardChars are the letters stem thickness is measured on, the first
// one the font has.
var standardChars = [hintScripts]string{hintLatin: "oO0", hintGreek: "οΟ", hintCyrillic: "оО"}

type hintRange struct {
	lo, hi rune
	script uint8
}

// hintRanges give characters their script; a glyph keeps the first
// script that reaches it, so later ranges do not undo no-zones ones.
var hintRanges = []hintRange{
	{0x5E, 0x60, hintLatin | hintNoZones},
	{0x7E, 0x7E, hintLatin | hintNoZones},
	{0xA8, 0xAA, hintLatin | hintNoZones},
	{0xAE, 0xB0, hintLatin | hintNoZones},
	{0xB2, 0xB4, hintLatin | hintNoZones},
	{0xB8, 0xBA, hintLatin | hintNoZones},
	{0xBC, 0xBE, hintLatin | hintNoZones},
	{0x2B0, 0x36F, hintLatin | hintNoZones},
	{0x1AB0, 0x1AFF, hintLatin | hintNoZones},
	{0x1DC0, 0x1DFF, hintLatin | hintNoZones},
	{0x2017, 0x2017, hintLatin | hintNoZones},
	{0x203E, 0x203E, hintLatin | hintNoZones},
	{0x2070, 0x209C, hintLatin | hintNoZones},
	{0x20, 0x2AF, hintLatin},
	{0x1E00, 0x1EFF, hintLatin},
	{0x2010, 0x206F, hintLatin},
	{0x20A0, 0x20CF, hintLatin},
	{0x2150, 0x218F, hintLatin},
	{0x2C60, 0x2C7F, hintLatin},
	{0xA720, 0xA7FF, hintLatin},
	{0xFB00, 0xFB06, hintLatin},

	{0x37A, 0x37A, hintGreek | hintNoZones},
	{0x384, 0x385, hintGreek | hintNoZones},
	{0x1FBD, 0x1FC1, hintGreek | hintNoZones},
	{0x1FCD, 0x1FCF, hintGreek | hintNoZones},
	{0x1FDD, 0x1FDF, hintGreek | hintNoZones},
	{0x1FED, 0x1FEF, hintGreek | hintNoZones},
	{0x1FFD, 0x1FFE, hintGreek | hintNoZones},
	{0x370, 0x3FF, hintGreek},
	{0x1F00, 0x1FFF, hintGreek},

	{0x483, 0x489, hintCyrillic | hintNoZones},
	{0x2DE0, 0x2DFF, hintCyrillic | hintNoZones},
	{0xA66F, 0xA67F, hintCyrillic | hintNoZones},
	{0xA69E, 0xA69F, hintCyrillic | hintNoZones},
	{0x400, 0x52F, hintCyrillic},
	{0x1C80, 0x1C8F, hintCyrillic},
	{0xA640, 0xA69F, hintCyrillic},
}

// hintScripts returns the script of every glyph. Instances of a variable
// font share their default's.
func (f *Font) hintScripts() []uint8 {
	if f.upright != nil {
		return f.upright.hintScripts()
	}
	if f.def != nil {
		return f.def.hintScripts()
	}
	f.hintScriptOnce.Do(func() {
		sf := f.data().sf
		n := sf.NumGlyphs()
		t := make([]uint8, n)
		for _, hr := range hintRanges {
			for r := hr.lo; r <= hr.hi; r++ {
				if g := int(f.glyph(r)); g > 0 && g < n && t[g] == 0 {
					t[g] = hr.script
				}
			}
		}
		// Glyphs that substitution makes (small capitals, alternates)
		// count as Latin, unless the font also has another script with
		// forms of its own, which they may belong to: joined Arabic
		// letters must not end on other rows than unjoined ones. A few
		// such characters (a baht sign) do not make a script.
		const (
			reached  = 0xFF
			minOther = 16
		)
		other := 0
		for _, cr := range sf.Coverage() {
			for r := cr.Lo; r <= cr.Hi; r++ {
				if g := int(f.glyph(r)); g > 0 && g < n && t[g] == 0 {
					t[g] = reached
				}
			}
			if cr.Hi >= 0x530 && cr.Lo < 0x1C80 || cr.Hi >= 0x2D00 && cr.Lo < 0x2DE0 ||
				cr.Hi >= 0x2E80 && cr.Lo < 0xA640 || cr.Hi >= 0xA800 && cr.Lo < 0xE000 ||
				cr.Hi >= 0xFB07 && cr.Lo < 0xFE00 {
				other += int(cr.Hi-cr.Lo) + 1
			}
		}
		for g := range t {
			switch {
			case t[g] == reached:
				t[g] = hintNone
			case t[g] == hintNone && g > 0 && other < minOther:
				t[g] = hintLatin
			}
		}
		gdefMarks(sf.Table("GDEF"), func(lo, hi int) {
			for g := lo; g <= hi && g < n; g++ {
				if t[g] != hintNone {
					t[g] |= hintNoZones
				}
			}
		})
		f.hintScript = t
	})
	return f.hintScript
}

// gdefMarks calls fn with the ranges of glyphs that a GDEF table classes
// as marks.
func gdefMarks(d []byte, fn func(lo, hi int)) {
	u16 := func(o int) int {
		if o < 0 || o+2 > len(d) {
			return 0
		}
		return int(d[o])<<8 | int(d[o+1])
	}
	const mark = 3
	o := u16(4) // GlyphClassDef
	if o == 0 {
		return
	}
	switch u16(o) {
	case 1:
		first := u16(o + 2)
		for i := range u16(o + 4) {
			if u16(o+6+2*i) == mark {
				fn(first+i, first+i)
			}
		}
	case 2:
		prev := -1 // ranges are sorted and disjoint: no glyph twice
		for i := range u16(o + 2) {
			lo, hi := u16(o+4+6*i), u16(o+6+6*i)
			if lo <= prev || hi < lo {
				return
			}
			if prev = hi; u16(o+8+6*i) == mark {
				fn(lo, hi)
			}
		}
	}
}

// hintData returns the font's metrics per script, measured once.
func (f *Font) hintData() *[hintScripts]hintMetrics {
	if f.upright != nil {
		return f.upright.hintData()
	}
	f.hintOnce.Do(func() {
		var h hinter
		var o sfnt.Outline
		for s := hintLatin; s < hintScripts; s++ {
			f.hint[s] = h.measure(f, s, &o)
		}
	})
	return &f.hint
}

// measure finds a script's zones and stem thickness from its letters.
func (h *hinter) measure(f *Font, script uint8, o *sfnt.Outline) hintMetrics {
	d := f.data()
	em := int32(d.upem) * 64
	m := hintMetrics{std: em / 41, maxH: em}
	load := func(r rune) bool {
		id := f.glyph(r)
		return id != 0 && d.sf.LoadGlyph(id, o) == nil && h.load(o.Segments, int32(d.upem))
	}
	for _, bs := range blueStrings[script] {
		var flats, rounds []int32
		for _, r := range bs.chars {
			if !load(r) {
				continue
			}
			y, round, ok := h.extremum(bs.top)
			if !ok {
				continue
			}
			if round {
				rounds = append(rounds, y)
			} else {
				flats = append(flats, y)
			}
			for _, p := range h.pts {
				m.maxH = max(m.maxH, p.y, -p.y)
			}
		}
		if len(flats)+len(rounds) == 0 {
			continue
		}
		slices.Sort(flats)
		slices.Sort(rounds)
		if len(flats) == 0 {
			flats = rounds
		}
		if len(rounds) == 0 {
			rounds = flats
		}
		z := blueZone{ref: flats[len(flats)/2], shoot: rounds[len(rounds)/2], top: bs.top, xHeight: bs.xHeight}
		if z.shoot != z.ref && z.top != (z.shoot > z.ref) {
			z.ref = (z.ref + z.shoot) / 2
			z.shoot = z.ref
		}
		m.zones = append(m.zones, z)
	}
	// Zones must not overlap: the upper end of one stops at the upper end
	// of the next one up.
	sorted := make([]*blueZone, len(m.zones))
	for i := range m.zones {
		sorted[i] = &m.zones[i]
	}
	lower := func(z *blueZone) int32 {
		if z.top {
			return z.ref
		}
		return z.shoot
	}
	upper := func(z *blueZone) *int32 {
		if z.top {
			return &z.shoot
		}
		return &z.ref
	}
	slices.SortStableFunc(sorted, func(a, b *blueZone) int { return cmp.Compare(lower(a), lower(b)) })
	for i := 1; i < len(sorted); i++ {
		a, b := upper(sorted[i-1]), upper(sorted[i])
		*a = min(*a, *b)
	}

	for _, r := range standardChars[script] {
		if f.glyph(r) == 0 {
			continue
		}
		if !load(r) || !h.findSegments() {
			break
		}
		h.linkSegments(0)
		m.std = 0
		for i, s := range h.segs {
			if s.link > i && h.segs[s.link].link == i {
				d := h.segs[s.link].pos - s.pos
				if d < 0 {
					d = -d
				}
				if d > 0 && (m.std == 0 || d < m.std) {
					m.std = d
				}
				m.maxW = max(m.maxW, d)
			}
		}
		if m.std == 0 {
			m.std = em / 41
		}
		break
	}
	return m
}

// hinter hints one glyph at a time; it holds the scratch buffers and the
// last glyph's result.
type hinter struct {
	// fullStems makes horizontal strokes at least a pixel thick, as the
	// instructions in Windows' fonts do; FreeType leaves them thinner.
	// Glyphs too small for that keep their thickness.
	fullStems bool

	upem  int32
	pts   []hintPoint
	ends  []int // end of each contour in pts
	segs  []hintSegment
	edges []hintEdge
	order []int
	saved []hintEdge // edges before placing
	tried []hintEdge // the same, for place
	widen bool       // fullStems, while placing a glyph that has room
	stood bool       // whether a bar left the uprights beside it, see rideStem
	ride  bool       // not to let it, see place
	again bool       // while placing a glyph that lost a stroke, see place

	scale int64 // 16.16, from font units to 1/64 px
	knots []hintKnot
}

type hintPoint struct {
	x, y int32 // 1/64 font units
	on   bool
	dir  int8 // horizontal direction of the way out: -1, 0 (none), 1
}

// hintSegment is a nearly horizontal run of points.
type hintSegment struct {
	pos, lo, hi int32 // y: middle and extent
	x0, x1      int32
	on0, on1    int32 // extent of the on-curve points
	round       bool
	top         bool // the upper side of a stroke
	link, serif int  // stem partner, or the segment this is a serif of; -1 for none
	score       int64
	edge        int
}

// hintEdge is one or more segments at the same height.
type hintEdge struct {
	fpos, lo, hi int32 // font units: height, and extent of the segments
	opos, pos    int32 // 26.6: scaled, and hinted
	top, round   bool
	done, blue   bool
	loose        bool  // moves with its neighbours, see place
	fit          int32 // zone position, if blue
	zshift       int32 // how far the zone moves, the same for its flat and round edges
	link, serif  int
	id           int
}

// hintKnot is a point of the map from font units to device pixels.
type hintKnot struct{ y, pos int32 }

func hintAbs(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// mulScale returns v (1/64 font units) in 1/64 px, rounded half away
// from zero, and kept within 2^22 px, which only broken fonts reach.
func (h *hinter) mulScale(v int32) int32 {
	const most = 1 << 28
	p := int64(v) * h.scale
	if p < 0 {
		return int32(max(-most, -((-p + 1<<21) >> 22)))
	}
	return int32(min(most, (p+1<<21)>>22))
}

func pixRound(v int32) int32 { return (v + 32) &^ 63 }

// hintUnits converts a font unit coordinate to 1/64 units.
func hintUnits(v float32) int32 {
	if v < 0 {
		return -int32(-v*64 + 0.5)
	}
	return int32(v*64 + 0.5)
}

// load takes an outline's points, leaving out a closing point that
// repeats its contour's first, and finds their directions. It reports
// whether the outline is within the limits and not blank.
func (h *hinter) load(segs []sfnt.Segment, upem int32) bool {
	h.upem = upem
	h.pts, h.ends = h.pts[:0], h.ends[:0]
	start := 0
	end := func() {
		n := len(h.pts)
		if n > start+1 && h.pts[n-1].on && h.pts[n-1].x == h.pts[start].x && h.pts[n-1].y == h.pts[start].y {
			n--
			h.pts = h.pts[:n]
		}
		if n > start {
			h.ends = append(h.ends, n)
		}
		start = n
	}
	for i := range segs {
		s := &segs[i]
		n := 1
		switch s.Op {
		case sfnt.MoveTo:
			end()
		case sfnt.QuadTo:
			n = 2
		case sfnt.CubicTo:
			n = 3
		}
		for a, p := range s.Args[:n] {
			if !(p.X > -hintMaxCoord && p.X < hintMaxCoord && p.Y > -hintMaxCoord && p.Y < hintMaxCoord) {
				return false
			}
			h.pts = append(h.pts, hintPoint{x: hintUnits(p.X), y: hintUnits(p.Y), on: a == n-1})
		}
		if len(h.pts) > hintMaxPoints {
			return false
		}
	}
	end()
	if len(h.pts) < 3 {
		return false
	}
	start = 0
	for _, e := range h.ends {
		directions(h.pts[start:e], upem)
		start = e
	}
	return true
}

// directions sets the direction each point is left in: horizontal when
// the way to the next point is at least 14 times as wide as it is high.
// Steps shorter than about 1% of the em are added up and share the
// direction of their sum.
func directions(p []hintPoint, upem int32) {
	n := len(p)
	near := int64(20) * 64 * int64(upem) / 2048
	length := func(dx, dy int64) int64 { return max(dx, -dx) + max(dy, -dy) }
	// Start at a point that is not in the middle of a group of short
	// steps.
	first := 0
	for i := 0; i < n-1; i++ {
		q := (first + n - 1) % n
		if length(int64(p[first].x-p[q].x), int64(p[first].y-p[q].y)) >= 2*near-1 {
			break
		}
		first = q
	}
	from := 0
	var dx, dy int64
	for k := range n {
		a, b := &p[(first+k)%n], &p[(first+k+1)%n]
		dx += int64(b.x - a.x)
		dy += int64(b.y - a.y)
		if length(dx, dy) < near && k < n-1 {
			continue
		}
		var d int8
		if max(dx, -dx) > 14*max(dy, -dy) && length(dx, dy) >= near {
			d = 1
			if dx < 0 {
				d = -1
			}
		}
		for ; from <= k; from++ {
			p[(first+from)%n].dir = d
		}
		dx, dy = 0, 0
	}
}

// extremum returns the height of the outline's highest (or lowest) point
// and whether it is on a round feature.
func (h *hinter) extremum(top bool) (y int32, round, ok bool) {
	best, from, to, start := -1, 0, 0, 0
	for _, e := range h.ends {
		if e-start > 1 { // single points are attachment marks
			for i := start; i < e; i++ {
				if best < 0 || top && h.pts[i].y > h.pts[best].y || !top && h.pts[i].y < h.pts[best].y {
					best, from, to = i, start, e
				}
			}
		}
		start = e
	}
	if best < 0 {
		return 0, false, false
	}
	c := h.pts[from:to]
	n := len(c)
	b := best - from
	// Walk both ways over the points at about the same height: within 5
	// units, or at less than about 3 degrees.
	on0, on1 := -1, -1
	if c[b].on {
		on0, on1 = b, b
	}
	near := func(i int) bool {
		d := hintAbs(c[i].y - c[b].y)
		return d <= 5*64 || int64(hintAbs(c[i].x-c[b].x)) > 20*int64(d)
	}
	first, last := b, b
	for i := (b + n - 1) % n; i != b && near(i); i = (i + n - 1) % n {
		first = i
		if c[i].on {
			on0 = i
			if on1 < 0 {
				on1 = i
			}
		}
	}
	for i := (b + 1) % n; i != b && near(i); i = (i + 1) % n {
		last = i
		if c[i].on {
			on1 = i
			if on0 < 0 {
				on0 = i
			}
		}
	}
	flat := on0 >= 0 && hintAbs(c[on1].x-c[on0].x) > h.flatWidth()
	return c[b].y, !flat && (!c[first].on || !c[last].on), true
}

// flatWidth is the on-curve width from which a feature counts as flat
// even with curves at its ends.
func (h *hinter) flatWidth() int32 { return h.upem / 14 * 64 }

// findSegments collects the outline's horizontal segments. It reports
// false when there are too many.
func (h *hinter) findSegments() bool {
	h.segs = h.segs[:0]
	// Outer contours run clockwise in TrueType outlines and
	// counterclockwise in CFF ones; the total area tells, and with it
	// which way the top of a stroke runs.
	var area int64
	start := 0
	for _, e := range h.ends {
		q := h.pts[e-1]
		for _, p := range h.pts[start:e] {
			area += int64(q.x>>6)*int64(p.y>>6) - int64(p.x>>6)*int64(q.y>>6)
			q = p
		}
		start = e
	}
	topDir := int8(-1)
	if area < 0 {
		topDir = 1
	}
	start = 0
	for _, e := range h.ends {
		c := h.pts[start:e]
		start = e
		n := len(c)
		// Begin at the start of a run.
		s := 0
		for s < n && c[s].dir != 0 && c[s].dir == c[(s+n-1)%n].dir {
			s++
		}
		if s == n {
			continue
		}
		firstSeg := len(h.segs)
		prevEnd := -1
		for k := 0; k < n; {
			d := c[(s+k)%n].dir
			if d == 0 {
				k++
				continue
			}
			p := c[(s+k)%n]
			g := hintSegment{lo: p.y, hi: p.y, x0: p.x, x1: p.x, on0: hintMaxCoord * 64, on1: -hintMaxCoord * 64,
				top: d == topDir, link: -1, serif: -1, edge: -1, score: 32000}
			f0, f1 := p.on, p.on // whether the end points in x are on-curve
			from := k
			for {
				p = c[(s+k)%n]
				g.lo, g.hi = min(g.lo, p.y), max(g.hi, p.y)
				if p.x < g.x0 {
					g.x0, f0 = p.x, p.on
				}
				if p.x > g.x1 {
					g.x1, f1 = p.x, p.on
				}
				if p.on {
					g.on0, g.on1 = min(g.on0, p.x), max(g.on1, p.x)
				}
				if k > from && p.dir != d || k-from == n {
					break
				}
				k++
			}
			g.round = (!f0 || !f1) && g.on1-g.on0 < h.flatWidth()
			g.pos = g.lo + (g.hi-g.lo)/2
			if prevEnd == from && len(h.segs) > firstSeg {
				// A spike: two runs back to back. Keep the longer one.
				q := &h.segs[len(h.segs)-1]
				lo, hi := min(q.lo, g.lo), max(q.hi, g.hi)
				if q.x1-q.x0 <= g.x1-g.x0 {
					*q = g
				}
				q.lo, q.hi, q.pos = lo, hi, lo+(hi-lo)/2
			} else {
				h.segs = append(h.segs, g)
			}
			prevEnd = k
			if len(h.segs) > hintMaxSegments {
				return false
			}
		}
	}
	return true
}

// linkSegments pairs the lower and upper sides of horizontal strokes.
// maxW is the font's largest standard thickness, or 0.
func (h *hinter) linkSegments(maxW int32) {
	minLen := max(1, h.upem*64/256)
	lenScore := int64(h.upem) * 64 * 6000 / 2048
	for i := range h.segs {
		a := &h.segs[i]
		if a.top {
			continue
		}
		for j := range h.segs {
			b := &h.segs[j]
			if !b.top || b.pos <= a.pos {
				continue
			}
			l := min(a.x1, b.x1) - max(a.x0, b.x0)
			if l < minLen {
				continue
			}
			dist := int64(b.pos - a.pos)
			score := dist / 64
			if maxW > 0 {
				d := dist<<10/int64(maxW) - 1<<10
				switch {
				case d > 10000:
					score = 32000
				case d > 0:
					score = d * d / 3000
				default:
					score = 0
				}
			}
			score += lenScore / int64(l)
			if score < a.score {
				a.score, a.link = score, j
			}
			if score < b.score {
				b.score, b.link = score, i
			}
		}
	}
	for i := range h.segs {
		if s := &h.segs[i]; s.link >= 0 && h.segs[s.link].link != i {
			s.serif = h.segs[s.link].link
			s.link = -1
		}
	}
}

// findEdges merges segments at about the same height into edges, sorted
// from bottom to top.
func (h *hinter) findEdges(std int32) {
	h.edges, h.order = h.edges[:0], h.order[:0]
	for i := range h.segs {
		// A run a pixel high or more is a slope, not a feature.
		if h.mulScale(h.segs[i].hi-h.segs[i].lo) <= 64 {
			h.order = append(h.order, i)
		}
	}
	// Longest first: an edge takes the height of its longest segment.
	slices.SortStableFunc(h.order, func(a, b int) int {
		return cmp.Compare(h.segs[b].x1-h.segs[b].x0, h.segs[a].x1-h.segs[a].x0)
	})
	merge := min(h.mulScale(std/5), 16)
	for _, i := range h.order {
		s := &h.segs[i]
		for j := range h.edges {
			e := &h.edges[j]
			if e.top == s.top && h.mulScale(hintAbs(e.fpos-s.pos)) < merge {
				s.edge = j
				e.lo, e.hi = min(e.lo, s.lo), max(e.hi, s.hi)
				break
			}
		}
		if s.edge < 0 {
			s.edge = len(h.edges)
			h.edges = append(h.edges, hintEdge{fpos: s.pos, lo: s.lo, hi: s.hi, top: s.top, link: -1, serif: -1, id: s.edge})
		}
	}
	slices.SortFunc(h.edges, func(a, b hintEdge) int {
		if c := cmp.Compare(a.fpos, b.fpos); c != 0 {
			return c
		}
		if a.top != b.top {
			if a.top {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.id, b.id)
	})
	at := h.order[:0] // edge by id; no longer than the list of segments
	for range h.edges {
		at = append(at, 0)
	}
	for i := range h.edges {
		at[h.edges[i].id] = i
	}
	for i := range h.segs {
		if s := &h.segs[i]; s.edge >= 0 {
			s.edge = at[s.edge]
		}
	}
	for i := range h.edges {
		e := &h.edges[i]
		e.opos = h.mulScale(e.fpos)
		e.pos = e.opos
		round, flat := 0, 0
		for j := range h.segs {
			s := &h.segs[j]
			if s.edge != i {
				continue
			}
			if s.round {
				round++
			} else {
				flat++
			}
			// The partner is the nearest of the segments' partners.
			to, by := s.link, &e.link
			if s.serif >= 0 && h.segs[s.serif].edge != i {
				to, by = s.serif, &e.serif
			}
			if to < 0 || h.segs[to].edge < 0 {
				continue
			}
			if *by < 0 || hintAbs(s.pos-h.segs[to].pos) < hintAbs(e.fpos-h.edges[*by].fpos) {
				*by = h.segs[to].edge
			}
		}
		e.round = round > 0 && round >= flat
		if e.link >= 0 {
			e.serif = -1
		}
	}
}

// matchZones finds the zone each edge is in, and the edge's place in it.
func (h *hinter) matchZones(zones []blueZone) {
	for i := range h.edges {
		e := &h.edges[i]
		best := min(h.mulScale(h.upem/40*64), 32)
		for _, z := range zones {
			if z.top != e.top {
				continue
			}
			d := h.mulScale(z.ref - z.shoot)
			if d > 48 || d < -48 {
				continue // the overshoot is too big to be hidden
			}
			ref := pixRound(h.mulScale(z.ref))
			over := int32(0)
			switch a := hintAbs(d); {
			case a >= 48:
				over = 64
			case a >= 32:
				over = 32
			}
			if d < 0 {
				over = -over
			}
			zshift := ref - over/2 - (h.mulScale(z.ref)+h.mulScale(z.shoot))/2
			dist := h.mulScale(hintAbs(e.fpos - z.ref))
			if dist < best {
				best = dist
				e.blue, e.fit, e.zshift = true, ref, zshift
			}
			if e.round && dist != 0 && z.top == (e.fpos >= z.ref) {
				if dist := h.mulScale(hintAbs(e.fpos - z.shoot)); dist < best {
					best = dist
					e.blue, e.fit, e.zshift = true, ref-over, zshift
				}
			}
		}
	}
}

// placeStem returns where the lower edge of a stem of thickness l goes
// that would without rounding be at org.
func placeStem(org, l int32) int32 {
	if l < 96 {
		// Under 1.5 px: place the centre, in the middle of a pixel row
		// or, over 1 px, a little off it so that one side is sharp.
		c := org + l>>1
		up, down := int32(32), int32(32)
		if l > 64 {
			up, down = 38, 26
		}
		p := pixRound(c)
		if hintAbs(c-(p-up)) < hintAbs(c-(p+down)) {
			p -= up
		} else {
			p += down
		}
		return p - l/2
	}
	// Round the side that moves the stem least.
	a, b := pixRound(org), pixRound(org+l)-l
	if hintAbs(a-org) < hintAbs(b-org) {
		return a
	}
	return b
}

// hintLeastGap is the white, in 1/64 px, that hinting leaves between two
// stems (a counter, or the space under an accent) that had more.
const hintLeastGap = 40

// freeAccents takes accents out of zones that would press them against
// their letter: the top of the tilde of an ã may be near the height of
// capitals.
func (h *hinter) freeAccents() {
	es := h.edges
	for t := range es {
		if !es[t].blue || !es[t].top {
			continue
		}
		// The letter's top is the next zone below, the accent's bottom
		// the first lower side above that.
		u := t - 1
		for u >= 0 && !(es[u].blue && es[u].top) {
			u--
		}
		if u < 0 {
			continue
		}
		b := u + 1
		for b < t && es[b].top {
			b++
		}
		if b == t {
			continue
		}
		gap := es[b].opos - es[u].opos
		if now := gap + (es[t].fit - es[t].opos) - (es[u].fit - es[u].opos); now < gap && now < hintLeastGap {
			es[t].blue = false
		}
	}
}

// shiftAt returns how far the placed edges around the stem from edge i to
// edge j have moved, interpolated at its middle. FreeType takes the move
// of one edge, usually the baseline's, for the whole glyph, which bends
// shapes more when the top moved the other way.
func (h *hinter) shiftAt(i, j int) int32 {
	es := h.edges
	before, after := i-1, j+1
	for before >= 0 && !es[before].done {
		before--
	}
	for after < len(es) && !es[after].done {
		after++
	}
	if before < 0 && after >= len(es) {
		return 0
	}
	if before < 0 || after >= len(es) {
		// Outside all placed edges: follow the nearest, but not far, as
		// this may be the other end of a tall bracket.
		if before < 0 {
			before = after
		}
		d := es[before].pos - es[before].opos
		if es[before].blue {
			// Accents over flat and round letters move alike.
			d = es[before].zshift
		}
		return min(32, max(-32, d))
	}
	b, a := &es[before], &es[after]
	sb, sa := b.pos-b.opos, a.pos-a.opos
	if a.opos <= b.opos {
		return sb
	}
	c := min(a.opos, max(b.opos, (es[i].opos+es[j].opos)/2))
	return sb + int32(int64(c-b.opos)*int64(sa-sb)/int64(a.opos-b.opos))
}

// rideStem looks for a placed stem that shares heights with the one from
// edge i to edge j, such as the other half of a tilde, and returns i's
// place when both move alike. Rounding each on its own would flatten the
// shape they make.
func (h *hinter) rideStem(i, j int) (int32, bool) {
	es := h.edges
	for a := range es {
		b := es[a].link
		if b < 0 || es[a].top || !es[a].done || !es[b].done {
			continue
		}
		// The uprights of an H are not a stroke like its bar. With full
		// stems only bars thinner than a pixel leave them.
		l := es[j].opos - es[i].opos
		if !h.ride && (!h.fullStems || h.widen && l < 64) && es[b].opos-es[a].opos > 3*l {
			h.stood = true
			continue
		}
		if min(es[j].opos, es[b].opos) > max(es[i].opos, es[a].opos) {
			return es[i].opos + es[a].pos - es[a].opos, true
		}
	}
	return 0, false
}

// openGap returns how much to move the stem from edge i to edge j, which
// has its rounded place in i's pos, so that the white between it and the
// placed stems below and above does not close.
func (h *hinter) openGap(i, j int) int32 {
	es := h.edges
	below, above := int32(1<<20), int32(1<<20)
	below0, above0 := below, above
	pos, top := es[i].pos, es[i].pos+h.stem(es[j].opos-es[i].opos)
	if i > 0 && es[i-1].top && es[i-1].done {
		below, below0 = pos-es[i-1].pos, es[i].opos-es[i-1].opos
	}
	if k := j + 1; k < len(es) && !es[k].top && es[k].done {
		above, above0 = es[k].pos-top, es[k].opos-es[j].opos
	}
	const least = hintLeastGap
	move := int32(0)
	switch {
	case below < least && below < below0 && above-64 >= min(least, above0):
		move = 64
	case above < least && above < above0 && below-64 >= min(least, below0):
		move = -64
	}
	if hintAbs(pos+move-es[i].opos) > 64 {
		return 0
	}
	return move
}

// stem returns the hinted distance from one edge of a stem to the other,
// d scaled: the same, or at least a pixel with widen.
func (h *hinter) stem(d int32) int32 {
	if h.widen && hintAbs(d) < 64 {
		if d < 0 {
			return -64
		}
		return 64
	}
	return d
}

// placeEdges sets every edge's pos.
func (h *hinter) placeEdges() {
	es := h.edges
	placed := false // whether any edge has its place
	for i := range es {
		e := &es[i]
		if e.done {
			continue
		}
		a, b := i, e.link
		if !e.blue {
			if b < 0 || !es[b].blue {
				continue
			}
			a, b = b, i
		}
		es[a].pos, es[a].done = es[a].fit, true
		if h.again && b >= 0 && es[b].link != a && es[es[b].link].blue {
			// Edge b is the other side of the stroke at its own link.
			continue
		}
		if b >= 0 && !es[b].blue {
			es[b].pos = es[a].pos + h.stem(es[b].opos-es[a].opos)
			es[b].done = true
		}
		placed = true
	}
	// keepOrder raises edge i to the one below it, unless that would all
	// but close its stem.
	keepOrder := func(i int) {
		if i == 0 || !es[i-1].done || es[i].pos >= es[i-1].pos {
			return
		}
		if l := es[i].link; l < 0 || hintAbs(es[l].pos-es[i-1].pos) > 16 {
			es[i].pos = es[i-1].pos
		}
	}
	for i := range es {
		e := &es[i]
		if e.done || e.link < 0 || e.loose {
			continue
		}
		p := &es[e.link]
		if p.blue {
			e.pos, e.done = p.pos+h.stem(e.opos-p.opos), true
			continue
		}
		l := h.stem(p.opos - e.opos)
		if p.done {
			e.pos = p.pos - l
		} else {
			var ok bool
			if e.pos, ok = h.rideStem(i, e.link); !ok {
				thicker := l - (p.opos - e.opos)
				e.pos = placeStem(e.opos-thicker/2+h.shiftAt(i, e.link), l)
				e.pos += h.openGap(i, e.link)
			}
			p.pos = e.pos + l
		}
		e.done, p.done = true, true
		keepOrder(i)
		placed = true
	}
	for i := range es {
		e := &es[i]
		if e.done {
			continue
		}
		before, after := i-1, i+1
		for before >= 0 && !es[before].done {
			before--
		}
		for after < len(es) && !es[after].done {
			after++
		}
		switch {
		case e.serif >= 0 && hintAbs(es[e.serif].opos-e.opos) < 80:
			e.pos = es[e.serif].pos + e.opos - es[e.serif].opos
		case !placed:
			e.pos = pixRound(e.opos)
			placed = true
		case before >= 0 && after < len(es):
			b, a := &es[before], &es[after]
			e.pos = b.pos
			if a.opos != b.opos {
				e.pos += int32(int64(e.opos-b.opos) * int64(a.pos-b.pos) / int64(a.opos-b.opos))
			}
		default:
			e.pos = e.opos + h.shiftAt(i, i)
		}
		e.done = true
		keepOrder(i)
		if i+1 < len(es) && es[i+1].done && e.pos > es[i+1].pos {
			e.pos = es[i+1].pos
		}
	}
}

// fitScale sets the scale for size (1/64 px per em), adjusted so that
// the x-height is a whole number of pixels.
func (h *hinter) fitScale(m *hintMetrics, size uint32) {
	h.scale = (int64(size)<<16 + int64(h.upem)/2) / int64(h.upem)
	for _, z := range m.zones {
		if !z.xHeight {
			continue
		}
		scaled := h.mulScale(z.shoot)
		if fitted := (scaled + 40) &^ 63; scaled > 0 && fitted != scaled {
			old := h.scale
			h.scale = (old*int64(fitted) + int64(scaled)/2) / int64(scaled)
			d := h.mulScale(m.maxH)
			now := h.scale
			h.scale = old
			if d = hintAbs(d - h.mulScale(m.maxH)); d < 128 {
				h.scale = now
			}
		}
		return
	}
}

// hint works out the hinting of glyph id of f, whose outline is segs, at
// size 1/64 device pixels per em. It reports false for a glyph that is
// to be drawn as it is. After true, y gives the hinted heights.
func (h *hinter) hint(f *Font, id sfnt.GlyphID, segs []sfnt.Segment, size uint32) bool {
	scripts, upem := f.hintScripts(), f.data().upem
	if int(id) >= len(scripts) || scripts[id] == hintNone || size == 0 || upem < 16 || upem > 1<<16 {
		return false
	}
	m := &f.hintData()[scripts[id]&^hintNoZones]
	if len(m.zones) == 0 || !h.load(segs, int32(upem)) || !h.findSegments() {
		return false
	}
	h.fitScale(m, size)
	h.linkSegments(m.maxW)
	h.findEdges(m.std)
	if scripts[id]&hintNoZones == 0 {
		h.matchZones(m.zones)
	}
	h.freeAccents()
	if h.fullStems {
		h.saved = append(h.saved[:0], h.edges...)
		h.widen = true
		ok := h.place()
		h.widen = false
		if ok && h.open() {
			return true
		}
		copy(h.edges, h.saved)
	}
	return h.place()
}

// place places the edges and makes the map. Strokes side by side, as the
// breathing and the top arm of a Greek capital with one before it, can
// want pixel rows in the wrong order, and the map would leave one of them
// no height. Then an edge follows only the stroke it is a side of, and if
// that does not do, strokes that no zone holds give up their rows and
// move with the edges around them.
func (h *hinter) place() bool {
	h.tried = append(h.tried[:0], h.edges...)
	put := func() bool {
		copy(h.edges, h.tried)
		h.placeEdges()
		return h.makeKnots()
	}
	h.stood, h.ride = false, false
	defer func() { h.ride = false }()
	ok := put()
	if h.stood && !h.fullStems {
		// A thin stroke beside a tall one may be an accent's, with no
		// room to stand on a row of its own.
		if n := h.closed(); !ok || n > 0 {
			h.ride = true
			if rides := put(); !rides || ok && h.closed() >= n {
				h.ride = false
				ok = put()
			}
		}
	}
	if !ok || h.widen && !h.open() {
		return false
	}
	lost := h.lostStroke()
	if lost < 0 {
		return true
	}
	h.again = true
	for range 4 {
		if put() {
			if lost = h.lostStroke(); lost < 0 {
				break
			}
		}
		if !h.loosen(lost) {
			break
		}
	}
	h.again = false
	if lost < 0 {
		return true
	}
	// No better: as it was.
	for i := range h.tried {
		h.tried[i].loose = false
	}
	return put()
}

// closed returns how many gaps between strokes, half a pixel or more of
// white, the placed edges have all but closed.
func (h *hinter) closed() int {
	n := 0
	for i := 1; i < len(h.edges); i++ {
		a, b := &h.edges[i-1], &h.edges[i]
		if a.top && !b.top && b.opos-a.opos >= 32 && h.at(b.fpos)-h.at(a.fpos) < 16 {
			n++
		}
	}
	return n
}

// lostStroke returns the lower edge of a stroke that the map leaves less
// than a third of its thickness, or -1.
func (h *hinter) lostStroke() int {
	for i := range h.edges {
		e := &h.edges[i]
		if e.top || e.link < 0 || h.edges[e.link].link != i {
			continue
		}
		p := &h.edges[e.link]
		if was := p.opos - e.opos; was >= 16 && 3*(h.at(p.fpos)-h.at(e.fpos)) < was {
			return i
		}
	}
	return -1
}

// loosen marks in tried the lost stroke from edge i as loose, or where a
// zone holds it or that did not help, those that overlap it. It reports
// whether there was one.
func (h *hinter) loosen(i int) bool {
	es := h.tried
	free := func(a int) bool {
		b := es[a].link
		return !es[a].top && b >= 0 && !es[a].blue && !es[b].blue && !es[a].loose
	}
	mark := func(a int) { es[a].loose, es[es[a].link].loose = true, true }
	if free(i) {
		mark(i)
		return true
	}
	any := false
	for a := range es {
		if free(a) && a <= es[i].link+1 && es[a].link >= i-1 {
			mark(a)
			any = true
		}
	}
	return any
}

// open reports whether the placed edges leave white between all strokes
// that had half a pixel of it; those closer, as the halves of a tilde
// are, make one shape.
func (h *hinter) open() bool {
	for i := 1; i < len(h.edges); i++ {
		a, b := &h.edges[i-1], &h.edges[i]
		if !a.top || b.top || a.link < 0 || b.link < 0 {
			continue
		}
		if gap, was := b.pos-a.pos, b.opos-a.opos; was >= 32 && gap < min(was, hintLeastGap) {
			return false
		}
	}
	return true
}

// makeKnots turns the placed edges into the map from font units to
// device pixels. It reports false when hinting would move something too
// far.
func (h *hinter) makeKnots() bool {
	h.knots = h.knots[:0]
	for i := range h.edges {
		e := &h.edges[i]
		if hintAbs(e.pos-e.opos) > hintMaxMove {
			return false
		}
		lo, hi, pos := e.lo, e.hi, e.pos
		if n := len(h.knots); n > 0 {
			p := h.knots[n-1]
			lo, hi, pos = max(lo, p.y), max(hi, p.y), max(pos, p.pos)
			if lo == p.y && pos != p.pos {
				lo++
				hi = max(hi, lo)
			}
		}
		if n := len(h.knots); n == 0 || lo > h.knots[n-1].y {
			h.knots = append(h.knots, hintKnot{lo, pos})
		}
		if hi > lo {
			h.knots = append(h.knots, hintKnot{hi, pos})
		}
	}
	return true
}

// y returns the hinted height, in 1/64 px, of a point at height v.
func (h *hinter) y(v float32) int32 {
	return h.at(hintUnits(v))
}

// at is y for a height in 1/64 font units.
func (h *hinter) at(u int32) int32 {
	k := h.knots
	if len(k) == 0 {
		return h.mulScale(u)
	}
	if u <= k[0].y {
		return k[0].pos + h.mulScale(u-k[0].y)
	}
	for i := 1; i < len(k); i++ {
		if u <= k[i].y {
			a, b := k[i-1], k[i]
			d := int64(b.y - a.y)
			return a.pos + int32((int64(u-a.y)*int64(b.pos-a.pos)+d/2)/d)
		}
	}
	e := k[len(k)-1]
	return e.pos + h.mulScale(u-e.y)
}
