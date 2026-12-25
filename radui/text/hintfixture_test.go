package text

// FreeType's light hinting of the test fonts, from testdata/hint (written by
// scripts/ft-hint-fixtures.py, which describes the format), and the measures
// of section 1 of the hinting design, for the hinter's tests.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radui/gfx"
)

// ftFixture is testdata/hint/freetype.json.
type ftFixture struct {
	FreeType string    `json:"freetype"`
	Sizes    []int     `json:"sizes"` // em sizes in 1/64 px
	Fonts    []*ftFont `json:"fonts"`
}

// ftFont is one font's part of the fixture.
type ftFont struct {
	File   string      `json:"file"` // in testdata
	UPEM   int         `json:"upem"`
	Modes  []string    `json:"modes"` // "autohint", "native"
	Glyphs []*ftGlyph  `json:"glyphs"`
	At     [][]*ftSize `json:"at"` // by size index, then glyph index
}

// ftGlyph is a glyph's outline as FreeType holds it, in font units, y up.
type ftGlyph struct {
	Rune rune         `json:"r"`
	ID   sfnt.GlyphID `json:"id"`
	Ends []int        `json:"ends"` // last point of each contour
	Tags string       `json:"tags"` // per point: '1' on curve, '0' conic, '2' cubic
	X    []float64    `json:"x"`
	Y    []float64    `json:"y"`
}

// ftSize is a glyph at one size. Ys are per FreeType point, in 1/64 px, y up.
type ftSize struct {
	Unhinted []float64  `json:"u"`
	Hinted   []ftHinted `json:"h"` // by mode, as ftFont.Modes
}

// ftHinted is one mode's hinting of a glyph.
type ftHinted struct {
	Delta []float64 `json:"d"` // hinted minus unhinted y
	Top   int       `json:"t"` // bitmap rows above the baseline
	Rows  int       `json:"n"` // bitmap height
}

// ys returns the hinted y of each FreeType point in mode m.
func (s *ftSize) ys(m int) []float64 {
	v := slices.Clone(s.Unhinted)
	for i, d := range s.Hinted[m].Delta {
		v[i] += d
	}
	return v
}

// loadFTFixture reads the fixture and checks that its arrays agree.
func loadFTFixture(t testing.TB) *ftFixture {
	t.Helper()
	b, err := os.ReadFile("testdata/hint/freetype.json")
	if err != nil {
		t.Fatal(err)
	}
	fx := new(ftFixture)
	if err := json.Unmarshal(b, fx); err != nil {
		t.Fatal(err)
	}
	for _, f := range fx.Fonts {
		if len(f.At) != len(fx.Sizes) {
			t.Fatalf("%s: %d sizes, want %d", f.File, len(f.At), len(fx.Sizes))
		}
		for _, g := range f.Glyphs {
			n := len(g.Tags)
			if len(g.X) != n || len(g.Y) != n || len(g.Ends) == 0 || g.Ends[len(g.Ends)-1] != n-1 {
				t.Fatalf("%s %q: bad outline", f.File, g.Rune)
			}
		}
		for si, row := range f.At {
			if len(row) != len(f.Glyphs) {
				t.Fatalf("%s size %d: %d glyphs, want %d", f.File, si, len(row), len(f.Glyphs))
			}
			for gi, s := range row {
				n := len(f.Glyphs[gi].Tags)
				ok := len(s.Unhinted) == n && len(s.Hinted) == len(f.Modes)
				for _, h := range s.Hinted {
					ok = ok && len(h.Delta) == n
				}
				if !ok {
					t.Fatalf("%s %q size %d: bad entry", f.File, f.Glyphs[gi].Rune, si)
				}
			}
		}
	}
	return fx
}

// ftRef says where one point of this package's outline comes from: FreeType
// point i (i == j), or the on-curve point implied halfway between the conic
// points i and j.
type ftRef struct{ i, j int }

// value picks the referenced value out of a per-FreeType-point array.
func (r ftRef) value(v []float64) float64 { return (v[r.i] + v[r.j]) / 2 }

// ftValues returns v, per FreeType point, rearranged per outline point.
func ftValues(refs []ftRef, v []float64) []float64 {
	out := make([]float64, len(refs))
	for k, r := range refs {
		out[k] = r.value(v)
	}
	return out
}

// outlinePoints returns the points of segs in order: every argument of every
// segment, controls included.
func outlinePoints(segs []sfnt.Segment) []sfnt.Point {
	var pts []sfnt.Point
	for _, s := range segs {
		n := 1
		switch s.Op {
		case sfnt.QuadTo:
			n = 2
		case sfnt.CubicTo:
			n = 3
		}
		pts = append(pts, s.Args[:n]...)
	}
	return pts
}

// align matches the outline segs, in font units as LoadGlyph returns it,
// with g's points: one ftRef for each of outlinePoints(segs). The two
// libraries start contours and close them differently, so points are matched
// by position (within a font unit, for composite and CFF rounding); of
// several at one position, the next in FreeType's order is taken.
func (g *ftGlyph) align(segs []sfnt.Segment) ([]ftRef, error) {
	type cand struct {
		ref  ftRef
		x, y float64
	}
	var cands []cand
	for i := range g.X {
		cands = append(cands, cand{ftRef{i, i}, g.X[i], g.Y[i]})
	}
	start := 0
	for _, end := range g.Ends {
		for i := start; i <= end; i++ {
			j := i + 1
			if j > end {
				j = start
			}
			if g.Tags[i] == '0' && g.Tags[j] == '0' {
				cands = append(cands, cand{ftRef{i, j}, (g.X[i] + g.X[j]) / 2, (g.Y[i] + g.Y[j]) / 2})
			}
		}
		start = end + 1
	}
	n, prev := len(g.X), -1
	var refs []ftRef
	for _, p := range outlinePoints(segs) {
		best, bestDist, bestStep := -1, math.Inf(1), 0
		for k, c := range cands {
			d := math.Max(math.Abs(c.x-float64(p.X)), math.Abs(c.y-float64(p.Y)))
			step := (c.ref.i - prev - 1 + 2*n) % n
			if d <= 1 && (d < bestDist || d == bestDist && step < bestStep) {
				best, bestDist, bestStep = k, d, step
			}
		}
		if best < 0 {
			return nil, fmt.Errorf("%q: no FreeType point at %g,%g", g.Rune, p.X, p.Y)
		}
		refs = append(refs, cands[best].ref)
		prev = cands[best].ref.j
	}
	return refs, nil
}

// ftScore counts how close hinted ys come to FreeType's. The zero value is
// empty; add accumulates over glyphs and sizes.
type ftScore struct {
	points, within16, within48 int
	worst                      float64 // largest |dy|, 1/64 px
}

// add compares got with want, point by point, both in 1/64 px with y up, as
// ftValues(refs, size.ys(mode)) gives want.
func (s *ftScore) add(t testing.TB, got, want []float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d hinted ys, fixture has %d", len(got), len(want))
	}
	for i := range got {
		d := math.Abs(got[i] - want[i])
		s.points++
		if d <= 16 {
			s.within16++
		}
		if d <= 48 {
			s.within48++
		}
		s.worst = math.Max(s.worst, d) // NaN stays
	}
}

func (s ftScore) share16() float64 { return float64(s.within16) / float64(max(1, s.points)) }
func (s ftScore) share48() float64 { return float64(s.within48) / float64(max(1, s.points)) }

func (s ftScore) String() string {
	return fmt.Sprintf("%d points: %.2f%% within 16/64 px, %.2f%% within 48/64, worst %.1f/64",
		s.points, 100*s.share16(), 100*s.share48(), s.worst)
}

// coverageStats measures grey text as section 1 of the design does. H is the
// share of inked pixels (coverage at least 1/16) that are half lit (25% to
// 75%); F is the share of inked pixels that are half lit and in a horizontal
// run of 3 or more half-lit pixels. The zero value is empty; several images
// may be added. Runs do not continue from one image into another, so masks
// of single glyphs can score a lower F than the same text on a surface.
type coverageStats struct{ ink, half, flat int }

func (c *coverageStats) add(w, h int, at func(x, y int) uint8) {
	for y := range h {
		run := 0
		for x := range w {
			v := int(at(x, y))
			if v*16 >= 255 {
				c.ink++
			}
			if v*4 < 255 || v*4 > 3*255 {
				run = 0
				continue
			}
			c.half++
			switch run++; {
			case run == 3:
				c.flat += 3
			case run > 3:
				c.flat++
			}
		}
	}
}

func (c *coverageStats) addMask(m *gfx.Mask) {
	if m != nil {
		c.add(m.W, m.H, func(x, y int) uint8 { return m.Pix[y*m.Stride+x] })
	}
}

// addSurface adds an opaque surface of grey text: white on black, or black
// on white when darkOnLight is set.
func (c *coverageStats) addSurface(s *gfx.Surface, darkOnLight bool) {
	c.add(s.W, s.H, func(x, y int) uint8 {
		v := s.Pix[y*s.Stride+x*4+1] // green of B, G, R, A
		if darkOnLight {
			return 255 - v
		}
		return v
	})
}

func (c coverageStats) H() float64 { return float64(c.half) / float64(max(1, c.ink)) }
func (c coverageStats) F() float64 { return float64(c.flat) / float64(max(1, c.ink)) }

func ftTestFont(t testing.TB, file string) *Font {
	t.Helper()
	b, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// The fixture's unhinted points are this package's outlines, scaled.
func TestHintFixtureOutlines(t *testing.T) {
	fx := loadFTFixture(t)
	if len(fx.Fonts) != 2 {
		t.Fatalf("%d fonts, want 2", len(fx.Fonts))
	}
	for _, ff := range fx.Fonts {
		f := ftTestFont(t, ff.File)
		if int(f.data().upem) != ff.UPEM {
			t.Fatalf("%s: upem %g, fixture %d", ff.File, f.data().upem, ff.UPEM)
		}
		var o sfnt.Outline
		for gi, g := range ff.Glyphs {
			if id := f.glyph(g.Rune); id != g.ID {
				t.Fatalf("%s %q: glyph %d, fixture %d", ff.File, g.Rune, id, g.ID)
			}
			if err := f.data().sf.LoadGlyph(g.ID, &o); err != nil {
				t.Fatal(err)
			}
			refs, err := g.align(o.Segments)
			if err != nil {
				t.Errorf("%s: %v", ff.File, err)
				continue
			}
			used := make([]bool, len(g.X))
			for _, r := range refs {
				used[r.i], used[r.j] = true, true
			}
			if i := slices.Index(used, false); i >= 0 {
				t.Errorf("%s %q: FreeType point %d is not in the outline", ff.File, g.Rune, i)
			}
			pts := outlinePoints(o.Segments)
			for si, size := range fx.Sizes {
				scale := float64(size) / f.data().upem
				want := ftValues(refs, ff.At[si][gi].Unhinted)
				for k, p := range pts {
					if y := float64(p.Y) * scale; math.Abs(y-want[k]) > 1 {
						t.Fatalf("%s %q at %g px, point %d: y %g/64, FreeType %g/64",
							ff.File, g.Rune, float64(size)/64, k, y, want[k])
					}
				}
			}
		}
	}
}

// The unhinted outlines score below full marks against FreeType's hinting,
// and FreeType's own ys score full marks.
func TestHintFixtureScore(t *testing.T) {
	fx := loadFTFixture(t)
	for _, ff := range fx.Fonts {
		for m, mode := range ff.Modes {
			var none, same ftScore
			for _, row := range ff.At {
				for _, s := range row {
					want := s.ys(m)
					none.add(t, s.Unhinted, want)
					same.add(t, want, want)
				}
			}
			t.Logf("%s %s, unhinted: %v", ff.File, mode, none)
			if same.share16() != 1 || same.share48() != 1 || same.worst != 0 {
				t.Errorf("%s %s against itself: %v", ff.File, mode, same)
			}
			if none.points == 0 || none.share16() >= 1 || none.worst == 0 {
				t.Errorf("%s %s: hinting changes nothing: %v", ff.File, mode, none)
			}
		}
	}
}

// The fixture's bitmap rows are those of its hinted outlines, and the
// hinter gives almost every glyph the same ones: letters are as tall as
// FreeType's and stand on the same row. Its points are close too, but not
// all the same, by design (section 2.7).
func TestHintLikeFreeType(t *testing.T) {
	fx := loadFTFixture(t)
	for _, ff := range fx.Fonts {
		f := ftTestFont(t, ff.File)
		var h hinter
		var o sfnt.Outline
		var score ftScore
		glyphs, sameRows := 0, 0
		for gi, g := range ff.Glyphs {
			if err := f.data().sf.LoadGlyph(g.ID, &o); err != nil {
				t.Fatal(err)
			}
			refs, err := g.align(o.Segments)
			if err != nil {
				t.Fatal(err)
			}
			for si, size := range fx.Sizes {
				s := ff.At[si][gi]
				for m, mode := range ff.Modes {
					hy := s.ys(m)
					top, bottom := math.Ceil(slices.Max(hy)/64), math.Floor(slices.Min(hy)/64)
					// Control points may lie outside the curve.
					if d := s.Hinted[m]; float64(d.Top) > top || float64(d.Top-d.Rows) < bottom || !strings.Contains(g.Tags, "0") && !strings.Contains(g.Tags, "2") && (float64(d.Top) != top || float64(d.Top-d.Rows) != bottom) {
						t.Errorf("%s %s %q at %g px: %d rows from %d, the outline spans %g to %g", ff.File, mode, g.Rune, float64(size)/64, d.Rows, d.Top, bottom, top)
					}
				}
				if !h.hint(f, g.ID, o.Segments, uint32(size)) {
					continue // not a letter or digit
				}
				var got []float64
				for _, p := range outlinePoints(o.Segments) {
					got = append(got, float64(h.y(p.Y)))
				}
				want := ftValues(refs, s.ys(0))
				score.add(t, got, want)
				glyphs++
				if math.Ceil(slices.Max(got)/64) == math.Ceil(slices.Max(want)/64) && math.Floor(slices.Min(got)/64) == math.Floor(slices.Min(want)/64) {
					sameRows++
				}
			}
		}
		share := float64(sameRows) / float64(max(1, glyphs))
		t.Logf("%s: %v; %d glyphs, %.2f%% on the same rows", ff.File, score, glyphs, 100*share)
		// 95.2 and 92.6% when written. The others are signs, the tails of
		// Q and j, r (FreeType leaves a faint row over it) and DejaVu's u,
		// which has a point above its ink.
		if glyphs < 1000 || share < 0.92 || score.share16() < 0.93 || score.share48() < 0.97 || !(score.worst < 80) {
			t.Errorf("%s: further from FreeType than it was", ff.File)
		}
	}
}

func TestCoverageStats(t *testing.T) {
	// A half-lit run of 4, one of 2, a solid pixel, a faint one below the
	// ink threshold and a lightly inked one.
	row := []uint8{128, 128, 128, 128, 0, 64, 191, 255, 15, 16}
	var c coverageStats
	c.addMask(&gfx.Mask{Pix: row, Stride: len(row), W: len(row), H: 1})
	if want := (coverageStats{ink: 8, half: 6, flat: 4}); c != want {
		t.Errorf("mask: %+v, want %+v", c, want)
	}
	for _, dark := range []bool{false, true} {
		s := gfx.NewSurface(len(row), 1)
		for x, v := range row {
			if dark {
				v = 255 - v
			}
			copy(s.Pix[4*x:], []byte{v, v, v, 255})
		}
		var cs coverageStats
		cs.addSurface(s, dark)
		if cs != c {
			t.Errorf("surface, dark %v: %+v, want %+v", dark, cs, c)
		}
	}
}
