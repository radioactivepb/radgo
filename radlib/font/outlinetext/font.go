package outlinetext

import (
	_ "embed"
	"fmt"
	"math"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/font/sfnt"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Liberation Sans is metric-compatible with Arial, the usual CAD TrueType
// font. Licensed under the SIL Open Font License (fonts/OFL.txt).
//
//go:embed fonts/LiberationSans-Regular.ttf
var regularTTF []byte

//go:embed fonts/LiberationSans-Bold.ttf
var boldTTF []byte

// DejaVu Sans Condensed is what programs that draw with Python put in place
// of a font they lack, and its letters are not those of Arial. The files are
// cut down to the charset (fonts/SOURCES.md says how); fonts/DejaVu-LICENSE.txt
// has the terms.
//
//go:embed fonts/DejaVuSansCondensed-Regular.ttf
var dejaVuTTF []byte

//go:embed fonts/DejaVuSansCondensed-Bold.ttf
var dejaVuBoldTTF []byte

// Bundled returns the TrueType files of Liberation Sans that are built into
// the package: the template font a [Recognizer] uses when it has no other.
// The bytes are the caller's own.
func Bundled() (regular, bold []byte) {
	return slices.Clone(regularTTF), slices.Clone(boldTTF)
}

// straightChars may be drawn entirely with thin straight strips.
const straightChars = "1lI|-_/\\iLTEFHNMKVWXYZAkvwxyz+=7!4[]#:;.,'\""

// charset lists the characters the recogniser tries.
const charset = `ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789` +
	`!"#$%&'()*+,-./:;<=>?@[\]_{|}~°±µØΔΩ²³` + accentsAbove + `Çç`

// accentsAbove are the letters with a mark over them that are read.
const accentsAbove = `ÀÁÂÃÄÈÉÊËÌÍÎÏÒÓÔÕÖÙÚÛÜÑàáâãäèéêëìíîïòóôõöùúûüñ`

// template is one glyph outline in em units (y up, pen origin at 0,0).
type template struct {
	r          string
	rings      [][]drawing.Point
	minX, minY float64
	maxX, maxY float64
	adv        float64
	fill       float64 // share of its ink box the glyph covers (prefilter.go)
	holes      int     // counters (holes.go)
	round      bool    // an "O", "o" or "0" that is a circle (assemble.go)
	solLo      float64 // solidity range of this character over all
	solHi      float64 // faces and variants (holes.go)
	mark       *mark   // the accent over the letter, if it has one
}

func (t *template) w() float64 { return t.maxX - t.minX }
func (t *template) h() float64 { return t.maxY - t.minY }

type face struct {
	name       string
	bold       bool
	substitute bool // one of the DejaVu faces
	glyphs     []*template
	byRune     map[string]*template // the first template of each character
	spaceAdv   float64
	capH       float64
}

func loadFace(name string, data []byte, bold bool) (*face, error) {
	f, err := sfnt.Parse(data)
	if err != nil {
		return nil, err
	}
	upm := float64(f.UnitsPerEm())
	fc := &face{name: name, bold: bold}
	var o sfnt.Outline
	load := func(r rune) (*template, error) {
		gi := f.GlyphIndex(r)
		if gi == 0 {
			return nil, fmt.Errorf("no glyph %q", r)
		}
		if err := f.LoadGlyph(gi, &o); err != nil {
			return nil, err
		}
		adv := f.AdvanceWidth(gi)
		t := &template{r: string(r), adv: float64(adv) / upm}
		cv := func(p sfnt.Point) drawing.Point {
			return drawing.Point{X: float64(p.X) / upm, Y: float64(p.Y) / upm}
		}
		var ring []drawing.Point
		var cur drawing.Point
		for _, s := range o.Segments {
			switch s.Op {
			case sfnt.MoveTo:
				if len(ring) > 2 {
					t.rings = append(t.rings, ring)
				}
				cur = cv(s.Args[0])
				ring = []drawing.Point{cur}
			case sfnt.LineTo:
				cur = cv(s.Args[0])
				ring = append(ring, cur)
			case sfnt.QuadTo:
				c, p := cv(s.Args[0]), cv(s.Args[1])
				for i := 1; i <= 6; i++ {
					u := float64(i) / 6
					a := cur.Lerp(c, u)
					b := c.Lerp(p, u)
					ring = append(ring, a.Lerp(b, u))
				}
				cur = p
			case sfnt.CubicTo:
				c1, c2, p := cv(s.Args[0]), cv(s.Args[1]), cv(s.Args[2])
				for i := 1; i <= 8; i++ {
					u := float64(i) / 8
					a, b, c := cur.Lerp(c1, u), c1.Lerp(c2, u), c2.Lerp(p, u)
					d, e := a.Lerp(b, u), b.Lerp(c, u)
					ring = append(ring, d.Lerp(e, u))
				}
				cur = p
			}
		}
		if len(ring) > 2 {
			t.rings = append(t.rings, ring)
		}
		t.minX, t.minY = math.Inf(1), math.Inf(1)
		t.maxX, t.maxY = math.Inf(-1), math.Inf(-1)
		for _, rg := range t.rings {
			for _, p := range rg {
				t.minX, t.minY = math.Min(t.minX, p.X), math.Min(t.minY, p.Y)
				t.maxX, t.maxY = math.Max(t.maxX, p.X), math.Max(t.maxY, p.Y)
			}
		}
		return t, nil
	}
	for _, r := range charset {
		t, err := load(r)
		if err != nil || len(t.rings) == 0 {
			continue
		}
		if strings.ContainsRune(accentsAbove, r) {
			m := &framed{rings: t.rings, x0: t.minX, y0: t.minY, x1: t.maxX, y1: t.maxY}
			if bar, ok := m.markGap(1); ok {
				if above := ringsAbove(t.rings, bar); len(above) > 0 {
					t.mark = newMark(above)
				}
			}
		}
		t.fill = templateFill(t)
		fc.glyphs = append(fc.glyphs, t)
		for _, v := range []*template{footless(t), shortTail(t)} {
			if v != nil {
				v.fill = templateFill(v)
				fc.glyphs = append(fc.glyphs, v)
			}
		}
		if r == 'H' {
			fc.capH = t.maxY
		}
	}
	adv := f.AdvanceWidth(f.GlyphIndex(' '))
	fc.spaceAdv = float64(adv) / upm
	if fc.capH == 0 {
		fc.capH = 0.716
	}
	fc.index()
	return fc, nil
}

// index fills byRune.
func (f *face) index() {
	f.byRune = make(map[string]*template, len(f.glyphs))
	for _, t := range f.glyphs {
		if _, ok := f.byRune[t.r]; !ok {
			f.byRune[t.r] = t
		}
	}
}

func (f *face) adv(r string) float64 {
	for _, g := range f.glyphs {
		if g.r == r {
			return g.adv
		}
	}
	return f.spaceAdv
}

// footless returns a variant of a "1" with a foot serif (Liberation, Times)
// that has a plain stem down to the baseline instead, as in Arial,
// Helvetica and most CAD fonts, so recognition does not depend on having
// the drawing's own font. It returns nil for other glyphs or a "1"
// without a foot.
func footless(t *template) *template {
	if t.r != "1" || len(t.rings) != 1 {
		return nil
	}
	ring := t.rings[0]
	// The foot top is the lowest y above the baseline.
	footTop := math.Inf(1)
	for _, p := range ring {
		if p.Y > t.minY+0.01 && p.Y < footTop {
			footTop = p.Y
		}
	}
	if footTop > t.minY+0.2*t.h() {
		return nil // no foot
	}
	// The stem is where the outline crosses a line a third of the way up.
	y := t.minY + 0.35*t.h()
	stemL, stemR := math.Inf(1), math.Inf(-1)
	for i := range ring {
		a, b := ring[i], ring[(i+1)%len(ring)]
		if (a.Y < y) != (b.Y < y) {
			x := a.X + (y-a.Y)/(b.Y-a.Y)*(b.X-a.X)
			stemL, stemR = math.Min(stemL, x), math.Max(stemR, x)
		}
	}
	if !(stemR > stemL) || stemR-stemL > 0.5*t.w() {
		return nil
	}
	v := *t
	nr := make([]drawing.Point, len(ring))
	for i, p := range ring {
		if p.Y <= footTop+1e-6 {
			p.X = math.Max(stemL, math.Min(stemR, p.X))
		}
		nr[i] = p
	}
	v.rings = [][]drawing.Point{nr}
	v.minX, v.maxX = math.Inf(1), math.Inf(-1)
	for _, p := range nr {
		v.minX, v.maxX = math.Min(v.minX, p.X), math.Max(v.maxX, p.X)
	}
	return &v
}

// shortTail returns a variant of a "Q" whose tail hangs far below the
// baseline (Liberation) that has a short stroke across the bowl's lower
// right instead, as in Arial, Helvetica and most CAD fonts. Those reach
// 0.06 em below the baseline, too little for the Liberation shape to be
// tried at all, and were read as "O". It returns nil for other glyphs and
// for a "Q" that has a short tail already.
func shortTail(t *template) *template {
	if t.r != "Q" || len(t.rings) != 2 || t.minY > -0.1 {
		return nil
	}
	hole := bbox(t.rings[1])
	bowl := bbox(t.rings[0])
	if hole[3]-hole[1] > bowl[3]-bowl[1] {
		hole, bowl = bowl, hole
	}
	// The bowl alone: its outline without what hangs below the overshoot of
	// round letters, which is as far below the baseline as above cap height.
	side := hole[0] - bowl[0] // stroke width at the sides
	bottom := hole[1] - 0.85*side
	v := *t
	v.rings = nil
	cx, cy := (hole[0]+hole[2])/2, (bottom+bowl[3])/2
	ring := func(rx, ry float64, ccw bool) []drawing.Point {
		// a rounded shape between an ellipse and its box
		const n = 40
		q := make([]drawing.Point, n)
		for i := range q {
			a := 2 * math.Pi * float64(i) / n
			if !ccw {
				a = -a
			}
			c, s := math.Cos(a), math.Sin(a)
			q[i] = drawing.Point{
				X: cx + rx*math.Copysign(math.Pow(math.Abs(c), 0.92), c),
				Y: cy + ry*math.Copysign(math.Pow(math.Abs(s), 0.92), s),
			}
		}
		return q
	}
	rx, ry := (bowl[2]-bowl[0])/2, (bowl[3]-bottom)/2
	v.rings = append(v.rings, ring(rx, ry, true), ring((hole[2]-hole[0])/2, (hole[3]-hole[1])/2, false))
	// the tail: from inside the counter to just outside the bowl
	w := 0.8 * side
	x0, y0 := cx+0.18*rx, cy-0.55*ry
	x1, y1 := cx+0.95*rx, bottom-0.045
	dx, dy := x1-x0, y1-y0
	l := math.Hypot(dx, dy)
	nx, ny := -dy/l*w/2, dx/l*w/2
	v.rings = append(v.rings, []drawing.Point{
		{X: x1 - nx, Y: y1 - ny}, {X: x1 + nx, Y: y1 + ny}, {X: x0 + nx, Y: y0 + ny}, {X: x0 - nx, Y: y0 - ny}})
	v.minX, v.minY = math.Inf(1), math.Inf(1)
	v.maxX, v.maxY = math.Inf(-1), math.Inf(-1)
	for _, r := range v.rings {
		b := bbox(r)
		v.minX, v.minY = math.Min(v.minX, b[0]), math.Min(v.minY, b[1])
		v.maxX, v.maxY = math.Max(v.maxX, b[2]), math.Max(v.maxY, b[3])
	}
	return &v
}

// scaledY returns a copy of f with every glyph stretched vertically by sy
// about the baseline, for fonts whose capitals are taller than f's.
func (f *face) scaledY(sy float64) *face { return f.scaled(1, sy) }

// scaledX returns a copy of f set sx times as wide.
func (f *face) scaledX(sx float64) *face { return f.scaled(sx, 1) }

func (f *face) scaled(sx, sy float64) *face {
	g := *f
	g.name = fmt.Sprintf("%s*%.3g,%.3g", f.name, sx, sy)
	g.capH *= sy
	g.spaceAdv *= sx
	g.glyphs = make([]*template, len(f.glyphs))
	for i, t := range f.glyphs {
		u := *t
		u.rings = make([][]drawing.Point, len(t.rings))
		for k, rg := range t.rings {
			q := make([]drawing.Point, len(rg))
			for j, p := range rg {
				q[j] = drawing.Point{X: p.X * sx, Y: p.Y * sy}
			}
			u.rings[k] = q
		}
		u.minX, u.maxX, u.adv = t.minX*sx, t.maxX*sx, t.adv*sx
		u.minY, u.maxY = t.minY*sy, t.maxY*sy
		if t.mark != nil {
			m := *t.mark
			m.w, m.h = m.w*sx, m.h*sy
			u.mark = &m
		}
		g.glyphs[i] = &u
	}
	g.index()
	return &g
}
