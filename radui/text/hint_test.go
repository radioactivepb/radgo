package text

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radui/gfx"
)

// hinted hints r's glyph and returns its outline's points: the font's y
// and the hinted one in 1/64 px.
func hinted(t testing.TB, h *hinter, f *Font, r rune, size float64) (ys []float32, out []int32) {
	t.Helper()
	var o sfnt.Outline
	id := f.glyph(r)
	if id == 0 {
		t.Fatalf("no glyph for %q", r)
	}
	if err := f.data().sf.LoadGlyph(id, &o); err != nil {
		t.Fatal(err)
	}
	if !h.hint(f, id, o.Segments, uint32(size*64)) {
		t.Fatalf("%q at %v px is not hinted", r, size)
	}
	for _, s := range o.Segments {
		for _, p := range s.Args[:1+int(max(s.Op, sfnt.LineTo)-sfnt.LineTo)] {
			ys = append(ys, p.Y)
			out = append(out, h.y(p.Y))
		}
	}
	return ys, out
}

func extent(v []int32) (lo, hi int32) {
	lo, hi = math.MaxInt32, math.MinInt32
	for _, y := range v {
		lo, hi = min(lo, y), max(hi, y)
	}
	return lo, hi
}

// The point of hinting: letter tops and baselines are on whole pixels,
// at the same row for flat and round letters.
func TestHintZones(t *testing.T) {
	dv, in := testFonts(t)
	var h hinter
	for _, f := range []*Font{dv, in} {
		for size := 9.0; size <= 20; size += 0.5 {
			// Not u, which in DejaVu has a mark attachment point above it.
			for _, set := range []string{"xzvwnoesc", "HEZTOCS"} {
				_, ref := hinted(t, &h, f, rune(set[0]), size)
				_, top := extent(ref)
				if top&63 != 0 {
					t.Errorf("%s %v px: top of %c at %v", f.Family(), size, set[0], float64(top)/64)
				}
				for _, r := range set {
					_, ys := hinted(t, &h, f, r, size)
					lo, hi := extent(ys)
					if hi != top || lo != 0 {
						t.Errorf("%s %v px: %c is from %v to %v, want 0 to %v", f.Family(), size, r,
							float64(lo)/64, float64(hi)/64, float64(top)/64)
					}
				}
			}
		}
	}
}

// Accents keep their distance and stand at one height over flat and
// round letters.
func TestHintAccents(t *testing.T) {
	dv, in := testFonts(t)
	var h hinter
	for _, f := range []*Font{dv, in} {
		for size := 9.0; size <= 20; size++ {
			for _, set := range []string{"áéíóú", "àèìòù", "äëïöü", "ãñõ", "ÄËÏÖÜ", "ÃÑÕ", "ÀÈÌÒÙ"} {
				lo, hi := int32(math.MaxInt32), int32(0)
				for _, r := range set {
					_, ys := hinted(t, &h, f, r, size)
					_, top := extent(ys)
					lo, hi = min(lo, top), max(hi, top)
				}
				if hi-lo > 16 {
					t.Errorf("%s %v px: tops of %s are up to %d/64 px apart", f.Family(), size, set, hi-lo)
				}
			}
		}
	}
}

// Where strokes a pixel thick would close the white between them, all of
// the glyph's keep their thickness; ones over a pixel are not touched.
func TestHintFullStemsRoom(t *testing.T) {
	dv, in := testFonts(t)
	for _, f := range []*Font{dv, in} {
		for _, size := range []float64{6, 7, 8, 9, 10, 12, 18, 24} {
			for _, r := range "eagsBE8ñõåÇ" {
				plain, full := hinter{}, hinter{fullStems: true}
				hinted(t, &plain, f, r, size)
				hinted(t, &full, f, r, size)
				same := true
				for i := range full.edges {
					same = same && full.edges[i].pos == plain.edges[i].pos
				}
				if !same && !full.open() {
					t.Errorf("%s %c at %v px: strokes close up", f.Family(), r, size)
				}
				if size == 24 && !same {
					t.Errorf("%s %c at %v px: thick strokes changed", f.Family(), r, size)
				}
			}
		}
	}
}

// The full rows are Windows' look alone, and a Renderer that has drawn
// them draws plain ones after.
func TestFullStemsLook(t *testing.T) {
	_, in := testFonts(t)
	r := &Renderer{Hinting: HintingSlight}
	black := func(look textLook) int { // the most in a row
		setLook(t, look)
		// The bar of this T is less than a pixel thick.
		s := hintDraw(r, in, "T", 10, gfx.RGB(0, 0, 0), gfx.RGB(255, 255, 255))
		most := 0
		for y := range s.H {
			n := 0
			for x := range s.W {
				if s.Pix[y*s.Stride+4*x] == 0 {
					n++
				}
			}
			most = max(most, n)
		}
		return most
	}
	for _, look := range []textLook{lookWindows, lookLinux, lookMac, lookWindows} {
		got := black(look)
		if full := got >= 4; full != (look == lookWindows) {
			t.Errorf("look %v: %d black pixels in the bar of T", look, got)
		}
	}
}

// Windows draws no horizontal stroke thinner than a pixel, so fullStems
// makes those of small letters whole black rows.
func TestHintFullStems(t *testing.T) {
	dv, in := testFonts(t)
	for _, f := range []*Font{dv, in} {
		thin := 0
		for _, size := range []float64{9, 10, 11, 12, 13, 14, 16.5, 20} {
			for _, r := range "THELFZzeasonc" {
				plain, full := hinter{}, hinter{fullStems: true}
				hinted(t, &plain, f, r, size)
				hinted(t, &full, f, r, size)
				for i, e := range full.edges {
					if e.link <= i {
						continue
					}
					l := full.edges[e.link].pos - e.pos
					was := plain.edges[e.link].opos - plain.edges[i].opos
					if was > 128 {
						continue // the uprights of an H
					}
					if was < 60 {
						thin++
					}
					if l != max(64, was) {
						t.Errorf("%s %c at %v px: stem of %d/64 px becomes %d", f.Family(), r, size, was, l)
					}
					if was <= 64 && (e.pos&63 != 0) {
						t.Errorf("%s %c at %v px: stem at %v is not on a pixel row", f.Family(), r, size, float64(e.pos)/64)
					}
				}
			}
		}
		if thin == 0 {
			t.Errorf("%s: no thin stems tried", f.Family())
		}
	}
}

// Over every glyph of the test fonts: the map from outline to pixels
// never turns back and moves nothing far.
func TestHintBounds(t *testing.T) {
	dv, in := testFonts(t)
	vf, err := Open("testdata/notosansmono-vf-subset.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	var h hinter
	var o sfnt.Outline
	for _, f := range []*Font{dv, in, vf, vf.Instance(map[string]float64{"wght": 800})} {
		n := 0
		for id := range f.data().sf.NumGlyphs() {
			for _, size := range []uint32{8 * 64, 11*64 + 21, 13 * 64, 16 * 64, 31 * 64, 200 * 64} {
				if f.data().sf.LoadGlyph(sfnt.GlyphID(id), &o) != nil || !h.hint(f, sfnt.GlyphID(id), o.Segments, size) {
					continue
				}
				n++
				checkHint(t, &h, o.Segments)
				full := hinter{fullStems: true}
				if !full.hint(f, sfnt.GlyphID(id), o.Segments, size) {
					t.Fatalf("%s glyph %d at %d/64 px: only hinted without fullStems", f.Family(), id, size)
				}
				checkHint(t, &full, o.Segments)
			}
		}
		if n < 50 {
			t.Errorf("%s: only %d glyphs hinted", f.Family(), n)
		}
	}
}

func checkHint(t testing.TB, h *hinter, segs []sfnt.Segment) {
	t.Helper()
	for i := 1; i < len(h.knots); i++ {
		if a, b := h.knots[i-1], h.knots[i]; b.y <= a.y || b.pos < a.pos {
			t.Fatalf("knots %v and %v out of order", a, b)
		}
	}
	for i, e := range h.edges {
		if hintAbs(e.pos-e.opos) > hintMaxMove {
			t.Fatalf("edge %d moves from %d to %d", i, e.opos, e.pos)
		}
	}
	for _, s := range segs {
		for _, p := range s.Args {
			if d := hintAbs(h.y(p.Y) - h.mulScale(hintUnits(p.Y))); d > 2*hintMaxMove {
				t.Fatalf("y %v moves %d/64 px", p.Y, d)
			}
		}
	}
}

// Issue #232: the bar of an H goes to a pixel row of its own, where
// FreeType puts it, and does not ride on the uprights.
func TestHintBarOfH(t *testing.T) {
	fx := loadFTFixture(t)
	for _, ff := range fx.Fonts {
		f := ftTestFont(t, ff.File)
		var h hinter
		n := 0
		for gi, g := range ff.Glyphs {
			if g.Rune != 'H' {
				continue
			}
			for si, size := range fx.Sizes {
				if size > 18*64 {
					continue // both lie on a row, not always the same one
				}
				hinted(t, &h, f, 'H', float64(size)/64)
				want := ff.At[si][gi].ys(0)
				for i, y := range g.Y {
					n++
					if got := float64(h.y(float32(y))); math.Abs(got-want[i]) > 1 {
						t.Errorf("%s at %v px: height %v at %v/64, FreeType %v", ff.File, float64(size)/64, y, got, want[i])
					}
				}
			}
		}
		if n == 0 {
			t.Errorf("%s: no H", ff.File)
		}
	}
}

// A thin stroke beside a tall one, as an accent's beside another accent,
// takes no row of its own where that closes the gap to a third stroke.
func TestHintBarKeepsGaps(t *testing.T) {
	dv, _ := testFonts(t)
	for _, c := range []struct {
		upright         float32 // its height
		low, thick      float32 // the bar
		gap, thickAbove float32 // the stroke above it
		px              uint32
	}{
		{1000, 640, 120, 140, 90, 9},
		{1000, 660, 90, 140, 120, 9},
		{1300, 860, 120, 140, 150, 9},
		{1300, 880, 150, 140, 150, 11},
		{1450, 1120, 60, 160, 90, 9},
	} {
		above := c.low + c.thick + c.gap
		segs := slices.Concat(boxOutline(0, 0, 150, c.upright), boxOutline(200, c.low, 700, c.low+c.thick),
			boxOutline(200, above, 700, above+c.thickAbove))
		var h hinter
		if !h.hint(dv, dv.glyph('E'), segs, c.px*64) {
			t.Fatalf("%+v: not hinted", c)
		}
		if !h.stood || h.closed() > 0 {
			t.Errorf("%+v: bar tried on its own %v, gaps closed %d", c, h.stood, h.closed())
		}
	}
}

// boxOutline is a rectangle as an outline.
func boxOutline(x0, y0, x1, y1 float32) []sfnt.Segment {
	var s []sfnt.Segment
	for i, p := range []sfnt.Point{{X: x0, Y: y0}, {X: x0, Y: y1}, {X: x1, Y: y1}, {X: x1, Y: y0}, {X: x0, Y: y0}} {
		seg := sfnt.Segment{Op: sfnt.LineTo}
		if i == 0 {
			seg.Op = sfnt.MoveTo
		}
		seg.Args[0] = p
		s = append(s, seg)
	}
	return s
}

// Issue #212: an E with a breathing before it, as in U+1F19. Where the
// two strokes at its top want pixel rows in the wrong order, neither
// loses its height.
func TestHintStrokesSideBySide(t *testing.T) {
	dv, _ := testFonts(t)
	// right is where the breathing ends: before the arm, or over it,
	// where its top is linked to the lower side of the arm.
	for _, right := range []float32{-300, 60, 240} {
		for top := float32(1500); top < 1580; top += 10 {
			for thick := float32(120); thick < 340; thick += 20 {
				segs := slices.Concat(boxOutline(0, 0, 900, 150), boxOutline(0, 700, 900, 850), boxOutline(0, 1343, 900, 1493),
					boxOutline(right-300, top-thick, right, top))
				for px := uint32(8); px <= 16; px++ {
					var h hinter
					if !h.hint(dv, dv.glyph('E'), segs, px*64) {
						t.Fatalf("not hinted at %d px", px)
					}
					checkHint(t, &h, segs)
					for _, s := range [][2]float32{{0, 150}, {700, 850}, {1343, 1493}, {top - thick, top}} {
						was, got := h.mulScale(hintUnits(s[1]-s[0])), h.y(s[1])-h.y(s[0])
						if 3*got < was {
							t.Errorf("breathing %v to %v, ending at %v, %d px: the stroke at %v is %d/64 px, not %d", top-thick, top, right, px, s, got, was)
						}
					}
				}
			}
		}
	}
}

// Fixed results: the arithmetic is integer, so every architecture gives
// these.
func TestHintFixed(t *testing.T) {
	dv, in := testFonts(t)
	var h hinter
	for _, c := range []struct {
		f    *Font
		r    rune
		size float64
		want []hintKnot
	}{
		{dv, 'e', 13, []hintKnot{{-1856, 0}, {8128, 61}, {33024, 196}, {42176, 252}, {42240, 252}, {63424, 387}, {73408, 448}}},
		{dv, 'B', 11.5, []hintKnot{{0, 0}, {10624, 65}, {45632, 256}, {56128, 320}, {84928, 512}, {95552, 576}}},
		{in, 'a', 13.33, []hintKnot{{-1664, 0}, {0, 0}, {8512, 63}, {42624, 268}, {43008, 268}, {62336, 386}, {72448, 448}}},
		{in, 'ñ', 12, []hintKnot{{0, 0}, {62080, 384}, {71552, 448}, {72448, 448}, {84032, 492}, {84288, 492}, {89344, 525}, {92160, 542}, {97344, 576}, {97600, 576}}},
	} {
		hinted(t, &h, c.f, c.r, c.size)
		ok := len(h.knots) == len(c.want)
		for i := range c.want {
			ok = ok && h.knots[i] == c.want[i]
		}
		if !ok {
			t.Errorf("%s %c at %v: %v, want %v", c.f.Family(), c.r, c.size, h.knots, c.want)
		}
	}
}

// Widened strokes stay on the pixel row that plain ones are centred on.
func TestFullStemsPlace(t *testing.T) {
	dv, in := testFonts(t)
	n := 0
	for _, f := range []*Font{dv, in} {
		for _, size := range []float64{10, 10.5, 11, 11.5, 12, 12.5, 13} {
			for _, r := range "easzEB8" {
				plain, full := hinter{}, hinter{fullStems: true}
				hinted(t, &plain, f, r, size)
				hinted(t, &full, f, r, size)
				for i, e := range full.edges {
					if e.link <= i || e.blue || full.edges[e.link].blue {
						continue
					}
					n++
					was := plain.edges[i].pos + plain.edges[e.link].pos
					if d := e.pos + full.edges[e.link].pos - was; d < -4 || d > 4 {
						t.Errorf("%s %c at %v px: a stroke moves %d/128 px", f.Family(), r, size, d)
					}
				}
			}
		}
	}
	if n < 50 {
		t.Errorf("only %d strokes checked", n)
	}
}

func hintDraw(r *Renderer, f *Font, s string, size float64, fg, bg gfx.Color) *gfx.Surface {
	sf := gfx.NewSurface(int(size*float64(len(s)))+20, int(size*2)+4)
	sf.Clear(bg)
	r.DrawString(sf, NewFace(size, f), s, 5.3, math.Floor(size*1.5), fg)
	return sf
}

// fuzzyRows is the share of inked pixels that are half lit and in a
// horizontal run of three or more such: the grey rows that unhinted text
// has on letter tops, crossbars and baselines (white text on black).
func fuzzyRows(s *gfx.Surface) float64 {
	ink, fuzzy := 0, 0
	for y := range s.H {
		run := 0
		for x := 0; x <= s.W; x++ {
			v := uint8(0)
			if x < s.W {
				v = s.Pix[y*s.Stride+4*x]
			}
			if v >= 16 {
				ink++
			}
			if v >= 64 && v <= 191 {
				run++
				continue
			}
			if run >= 3 {
				fuzzy += run
			}
			run = 0
		}
	}
	return float64(fuzzy) / float64(ink)
}

func TestHintSharper(t *testing.T) {
	dv, in := testFonts(t)
	const s = "The quick brown fox jumps over the lazy dog 0123456789 Sphinx of black quartz"
	for _, f := range []*Font{dv, in} {
		var sum [2]float64
		for _, size := range []float64{12, 13, 14} {
			for i, hint := range []Hinting{HintingNone, HintingSlight} {
				r := NewRenderer()
				r.NoGamma, r.NoStemDarkening, r.Hinting = true, true, hint
				sum[i] += fuzzyRows(hintDraw(r, f, s, size, gfx.RGB(255, 255, 255), gfx.RGB(0, 0, 0))) / 3
			}
		}
		t.Logf("%s: fuzzy rows %.3f, hinted %.3f", f.Family(), sum[0], sum[1])
		if sum[1] > 0.4*sum[0] {
			t.Errorf("%s: fuzzy rows %.3f, hinted %.3f", f.Family(), sum[0], sum[1])
		}
	}
}

// Hinting may be switched between draws of one Renderer, and leaves
// widths, other scripts, symbols and colour glyphs alone.
func TestHintingSwitch(t *testing.T) {
	setLook(t, lookBoth) // on Linux hinted text has other coverage effects
	dv, _ := testFonts(t)
	black, white := gfx.RGB(0, 0, 0), gfx.RGB(255, 255, 255)
	fresh := func(h Hinting, f *Font, s string) *gfx.Surface {
		r := NewRenderer()
		r.Hinting = h
		return hintDraw(r, f, s, 13, black, white)
	}
	const s = "Hexagon: 85"
	plain, slight := fresh(HintingNone, dv, s), fresh(HintingSlight, dv, s)
	if bytes.Equal(plain.Pix, slight.Pix) {
		t.Error("hinting changes nothing")
	}
	r := NewRenderer()
	for i := range 4 {
		want := plain
		if r.Hinting = Hinting(i % 2); r.Hinting == HintingSlight {
			want = slight
		}
		if !bytes.Equal(hintDraw(r, dv, s, 13, black, white).Pix, want.Pix) {
			t.Errorf("draw %d (hinting %d) differs from a new Renderer's", i, r.Hinting)
		}
	}
	colr, err := Open("testdata/colr.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	colours := ""
	for r := 'A'; r < 'z'; r++ {
		if id := colr.glyph(r); id != 0 && colr.isColorGlyph(id) {
			colours += string(r)
		}
	}
	if len(colours) < 3 {
		t.Errorf("colour glyphs: only %q", colours)
	}
	for _, c := range []struct {
		f *Font
		s string
	}{{dv, "אבגדהוזשת"}, {colr, colours}} {
		if !bytes.Equal(fresh(HintingNone, c.f, c.s).Pix, fresh(HintingSlight, c.f, c.s).Pix) {
			t.Errorf("hinting changes %q", c.s)
		}
	}
	// A rotated run has no pixel rows to fit.
	rot := func(h Hinting) *gfx.Surface {
		r := NewRenderer()
		r.Hinting = h
		sf := gfx.NewSurface(80, 80)
		sf.Rotate(0.3)
		r.DrawString(sf, NewFace(13, dv), "Hex", 20, 20, black)
		return sf
	}
	if !bytes.Equal(rot(HintingNone).Pix, rot(HintingSlight).Pix) {
		t.Error("hinting changes rotated text")
	}
}

// Hinted glyphs keep their x coordinates, and stem darkening widens them
// without moving a height.
func TestHintDarkenWidthOnly(t *testing.T) {
	dv, in := testFonts(t)
	path := func(f *Font, r rune, bold float64, size uint32) gfx.Rect {
		rr := NewRenderer()
		rr.buildPathBold(f, f.glyph(r), 13/f.data().upem, 0, 0, bold, size)
		return rr.path.Bounds()
	}
	for _, f := range []*Font{dv, in} {
		for _, r := range "HoaxEgB8" {
			plain, hint := path(f, r, 0, 0), path(f, r, 0, 13*64)
			if plain.X != hint.X || plain.W != hint.W {
				t.Errorf("%s %c: hinting changes x from %v to %v", f.Family(), r, plain, hint)
			}
			bold := path(f, r, 0.04*f.data().upem, 13*64)
			if bold.Y != hint.Y || bold.H != hint.H {
				t.Errorf("%s %c: darkening changes hinted heights from %v to %v", f.Family(), r, hint, bold)
			}
			if bold.W < hint.W+0.4 {
				t.Errorf("%s %c: darkening widens from %v to %v", f.Family(), r, hint.W, bold.W)
			}
		}
	}
}

// Every instance of a variable font has its own zones and stems, and
// they may be measured from many goroutines.
func TestHintInstances(t *testing.T) {
	vf, err := Open("testdata/notosansmono-vf-subset.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	bold := vf.Instance(map[string]float64{"wght": 800})
	var wg sync.WaitGroup
	for range 8 {
		for _, f := range []*Font{vf, bold} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				f.hintData()
				f.hintScripts()
			}()
		}
	}
	wg.Wait()
	if a, b := vf.hintData()[hintLatin].std, bold.hintData()[hintLatin].std; b <= a {
		t.Errorf("standard stem %d at regular weight, %d at bold", a, b)
	}
	if &vf.hintScripts()[0] != &bold.hintScripts()[0] {
		t.Error("an instance has its own script table")
	}
}

func TestHintScripts(t *testing.T) {
	dv, _ := testFonts(t)
	s := dv.hintScripts()
	for r, want := range map[rune]uint8{'a': hintLatin, '7': hintLatin, 'é': hintLatin, '\u0301': hintLatin | hintNoZones,
		'^': hintLatin | hintNoZones, '²': hintLatin | hintNoZones, 'א': hintNone} {
		if g := dv.glyph(r); g == 0 || s[g] != want {
			t.Errorf("%q (glyph %d): script %#x, want %#x", r, g, s[g], want)
		}
	}
}

func TestGdefMarks(t *testing.T) {
	table := func(v ...uint16) []byte {
		b := []byte{0, 1, 0, 0, 0, 12, 0, 0, 0, 0, 0, 0}
		for _, x := range v {
			b = binary.BigEndian.AppendUint16(b, x)
		}
		return b
	}
	for i, c := range []struct {
		d    []byte
		want []int
	}{
		{nil, nil},
		{table(1, 5, 4, 1, 3, 3, 2), []int{6, 7}},
		{table(2, 3, 1, 4, 1, 6, 8, 3, 9, 9, 3), []int{6, 7, 8, 9}},
		{table(2, 2, 6, 8, 3, 8, 20, 3), []int{6, 7, 8}}, // overlapping ranges
		{table(2, 2, 9, 0, 1, 1, 8, 3), nil},             // backwards
		{table(1, 5, 4000), nil},                         // cut short
	} {
		var got []int
		gdefMarks(c.d, func(lo, hi int) {
			for g := lo; g <= hi; g++ {
				got = append(got, g)
			}
		})
		if len(got) != len(c.want) {
			t.Errorf("%d: %v, want %v", i, got, c.want)
			continue
		}
		for j := range got {
			if got[j] != c.want[j] {
				t.Errorf("%d: %v, want %v", i, got, c.want)
			}
		}
	}
}

// Outlines past the limits are left alone, quickly.
func TestHintLimits(t *testing.T) {
	dv, _ := testFonts(t)
	id := dv.glyph('x')
	var h hinter
	box := func(x, y, w, d float32) []sfnt.Segment {
		return []sfnt.Segment{
			{Op: sfnt.MoveTo, Args: [3]sfnt.Point{{X: x, Y: y}}},
			{Op: sfnt.LineTo, Args: [3]sfnt.Point{{X: x, Y: y + d}}},
			{Op: sfnt.LineTo, Args: [3]sfnt.Point{{X: x + w, Y: y + d}}},
			{Op: sfnt.LineTo, Args: [3]sfnt.Point{{X: x + w, Y: y}}},
		}
	}
	if !h.hint(dv, id, box(0, 0, 500, 1000), 13*64) {
		t.Error("a box is not hinted")
	}
	var many []sfnt.Segment
	for i := range 200 {
		many = append(many, box(0, float32(60*i), 500, 30)...)
	}
	if h.hint(dv, id, many, 13*64) {
		t.Error("400 segments are hinted")
	}
	for len(many) <= hintMaxPoints {
		many = append(many, many...)
	}
	if h.hint(dv, id, many, 13*64) {
		t.Error("too many points are hinted")
	}
	nan := float32(math.NaN())
	for _, v := range []float32{1 << 21, -1 << 21, nan, float32(math.Inf(1))} {
		if h.hint(dv, id, box(0, 0, 500, v), 13*64) {
			t.Errorf("a height of %v is hinted", v)
		}
	}
	if h.hint(dv, id, nil, 13*64) || h.hint(dv, id, box(0, 0, 9, 9)[:2], 13*64) {
		t.Error("a blank outline is hinted")
	}
}

// FuzzHint hints arbitrary outlines, also with metrics measured from a
// broken font.
func FuzzHint(f *testing.F) {
	font, err := os.ReadFile("testdata/notosansmono-vf-subset.ttf")
	if err != nil {
		f.Fatal(err)
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 8 {
		b := make([]byte, 40+rnd.IntN(200))
		for i := range b {
			b[i] = byte(rnd.Uint32())
		}
		f.Add(b, uint32(100+rnd.IntN(3000)), uint16(rnd.IntN(4096)))
	}
	f.Fuzz(func(t *testing.T, b []byte, size uint32, cut uint16) {
		// A few changed bytes make a font with odd outlines or upem.
		d := bytes.Clone(font)
		for i := range min(len(b), 12) / 3 {
			d[(int(cut)*17+int(b[3*i])<<8+int(b[3*i+1]))%len(d)] = b[3*i+2]
		}
		fo, err := Parse(d)
		if err != nil {
			if fo, err = Parse(font); err != nil {
				t.Fatal(err)
			}
		}
		var segs []sfnt.Segment
		for i := 0; i+13 <= len(b); i += 13 {
			s := sfnt.Segment{Op: sfnt.Op(b[i] % 4)}
			if i == 0 {
				s.Op = sfnt.MoveTo
			}
			for a := range s.Args {
				s.Args[a] = sfnt.Point{X: float32(int16(binary.LittleEndian.Uint16(b[i+1+4*a:]))) / 8,
					Y: float32(int16(binary.LittleEndian.Uint16(b[i+3+4*a:]))) / 8}
			}
			segs = append(segs, s)
		}
		size = size%(1024*64) + 1
		var h hinter
		for g := range min(fo.data().sf.NumGlyphs(), 6) {
			if h.hint(fo, sfnt.GlyphID(g), segs, size) {
				checkHint(t, &h, segs)
			}
		}
		r := NewRenderer()
		r.Hinting = HintingSlight
		r.DrawString(gfx.NewSurface(60, 30), NewFace(min(float64(size)/64, 40), fo), "aWo", 3, 20, gfx.RGB(0, 0, 0))
	})
}

func BenchmarkHint(b *testing.B) {
	dv, _ := testFonts(b)
	for _, hint := range []Hinting{HintingNone, HintingSlight} {
		b.Run([]string{"none", "slight"}[hint], func(b *testing.B) {
			r := NewRenderer()
			id := dv.glyph('g')
			b.ReportAllocs()
			for range b.N {
				r.glyphMask(dv, glyphKey{id: id, size: 13 * 64, mode: uint8(hint)})
			}
		})
	}
}
