package outlinetext

import (
	_ "embed"
	"fmt"
	"math"

	"git.radon.win/radon/radlib-go/v2/font/sfnt"

	"git.radon.win/radon/radlib-go/v2/cad/drawing"
)

// Liberation Sans is metric-compatible with Arial, the usual CAD TrueType
// font. Licensed under the SIL Open Font License (fonts/OFL.txt).
//
//go:embed fonts/LiberationSans-Regular.ttf
var regularTTF []byte

//go:embed fonts/LiberationSans-Bold.ttf
var boldTTF []byte

// straightChars may be drawn entirely with thin straight strips.
const straightChars = "1lI|-_/\\iLTEFHNMKVWXYZAkvwxyz+=7!4[]#:;.,'\""

// charset lists the characters the recogniser tries.
const charset = `ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789` +
	`!"#$%&'()*+,-./:;<=>?@[\]_{|}~°±µØΩ²³`

// template is one glyph outline in em units (y up, pen origin at 0,0).
type template struct {
	r          string
	rings      [][]drawing.Point
	minX, minY float64
	maxX, maxY float64
	adv        float64
	fill       float64 // share of its ink box the glyph covers (prefilter.go)
	holes      int     // counters (holes.go)
	solLo      float64 // solidity range of this character over all
	solHi      float64 // faces and variants (holes.go)
}

func (t *template) w() float64 { return t.maxX - t.minX }
func (t *template) h() float64 { return t.maxY - t.minY }

type face struct {
	name     string
	bold     bool
	glyphs   []*template
	spaceAdv float64
	capH     float64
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
		adv, _ := f.GlyphAdvance(gi)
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
		t.fill = templateFill(t)
		fc.glyphs = append(fc.glyphs, t)
		if v := footless(t); v != nil {
			v.fill = templateFill(v)
			fc.glyphs = append(fc.glyphs, v)
		}
		if r == 'H' {
			fc.capH = t.maxY
		}
	}
	adv, _ := f.GlyphAdvance(f.GlyphIndex(' '))
	fc.spaceAdv = float64(adv) / upm
	if fc.capH == 0 {
		fc.capH = 0.716
	}
	return fc, nil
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

// scaledY returns a copy of f with every glyph stretched vertically by sy
// about the baseline, for fonts whose capitals are taller than f's.
func (f *face) scaledY(sy float64) *face {
	g := *f
	g.name = fmt.Sprintf("%s*%.3g", f.name, sy)
	g.capH *= sy
	g.glyphs = make([]*template, len(f.glyphs))
	for i, t := range f.glyphs {
		u := *t
		u.rings = make([][]drawing.Point, len(t.rings))
		for k, rg := range t.rings {
			q := make([]drawing.Point, len(rg))
			for j, p := range rg {
				q[j] = drawing.Point{X: p.X, Y: p.Y * sy}
			}
			u.rings[k] = q
		}
		u.minY, u.maxY = t.minY*sy, t.maxY*sy
		g.glyphs[i] = &u
	}
	return &g
}
