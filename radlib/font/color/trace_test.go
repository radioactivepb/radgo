package color

import (
	"errors"
	"fmt"
	stdcolor "image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// tracePainter prints paint calls in the format of HarfBuzz's
// test/api/test-paint.c, so its results-paint files are the oracle.
type tracePainter struct {
	b     strings.Builder
	level int
}

func (t *tracePainter) print(format string, args ...any) {
	t.b.WriteString(strings.Repeat("  ", t.level))
	fmt.Fprintf(&t.b, format, args...)
	t.b.WriteByte('\n')
}

func clean(v float32) float32 {
	if v == 0 {
		return 0
	}
	return v
}

// g3 formats like C's %.3g.
func g3(v float32) string { return fmt.Sprintf("%.3g", float64(v)) }

func (t *tracePainter) PushTransform(xx, yx, xy, yy, dx, dy float32) {
	t.print("start transform %s %s %s %s %s %s", g3(clean(xx)), g3(clean(yx)), g3(clean(xy)), g3(clean(yy)), g3(clean(dx)), g3(clean(dy)))
	t.level++
}
func (t *tracePainter) PopTransform() { t.level--; t.print("end transform") }
func (t *tracePainter) ColorGlyph(g sfnt.GlyphID) bool {
	t.print("paint color glyph %d; acting as failed", g)
	return false
}
func (t *tracePainter) PushClipGlyph(g sfnt.GlyphID) { t.print("start clip glyph %d", g); t.level++ }
func (t *tracePainter) PushClipRect(a, b, c, d float32) {
	t.print("start clip rectangle %s %s %s %s", g3(a), g3(b), g3(c), g3(d))
	t.level++
}
func (t *tracePainter) PopClip() { t.level--; t.print("end clip") }
func (t *tracePainter) Color(c stdcolor.NRGBA, fg bool) {
	t.print("solid %d %d %d %d", c.R, c.G, c.B, c.A)
}
func (t *tracePainter) FillGlyph(g sfnt.GlyphID, c stdcolor.NRGBA, fg bool) {
	t.print("fill glyph %d solid %d %d %d %d", g, c.R, c.G, c.B, c.A)
}
func (t *tracePainter) Image(img Image) bool {
	e := img.Extents
	t.print("image type %-4s size %d %d slant 0 extents %d %d %d %d", img.Format, img.Width, img.Height,
		e.XBearing, e.YBearing, e.Width, e.Height)
	return true
}
func (t *tracePainter) stops(ext Extend, s []ColorStop) {
	t.print("colors %d", ext)
	t.level++
	for _, c := range s {
		t.print("%s %d %d %d %d", g3(c.Offset), c.Color.R, c.Color.G, c.Color.B, c.Color.A)
	}
	t.level--
}
func (t *tracePainter) LinearGradient(cl *ColorLine, x0, y0, x1, y1, x2, y2 float32) {
	ax, ay, bx, by := ReduceLinearAnchors(x0, y0, x1, y1, x2, y2)
	s := cl.Stops(nil)
	lo, hi := NormalizeColorLine(s)
	t.print("linear gradient")
	t.level++
	t.print("p0 %s %s", g3(ax+lo*(bx-ax)), g3(ay+lo*(by-ay)))
	t.print("p1 %s %s", g3(ax+hi*(bx-ax)), g3(ay+hi*(by-ay)))
	t.stops(cl.Extend(), s)
	t.level--
}
func (t *tracePainter) RadialGradient(cl *ColorLine, x0, y0, r0, x1, y1, r1 float32) {
	t.print("radial gradient")
	t.level++
	t.print("p0 %s %s radius %s", g3(x0), g3(y0), g3(r0))
	t.print("p1 %s %s radius %s", g3(x1), g3(y1), g3(r1))
	t.stops(cl.Extend(), cl.Stops(nil))
	t.level--
}
func (t *tracePainter) SweepGradient(cl *ColorLine, cx, cy, a0, a1 float32) {
	t.print("sweep gradient")
	t.level++
	t.print("center %s %s", g3(cx), g3(cy))
	t.print("angles %s %s", g3(a0), g3(a1))
	t.stops(cl.Extend(), cl.Stops(nil))
	t.level--
}
func (t *tracePainter) PushGroup(CompositeMode) { t.print("push group"); t.level++ }
func (t *tracePainter) PopGroup(m CompositeMode) {
	t.level--
	t.print("pop group mode %d", m)
}

// paintTrace paints like hb_font_paint_glyph: a glyph without colour
// data is filled with the foreground.
func paintTrace(f *Font, g sfnt.GlyphID, opt *PaintOptions) string {
	var t tracePainter
	if !f.Paint(g, &t, opt) {
		t.FillGlyph(g, opt.Foreground, true)
	}
	return t.b.String()
}

// TestHarfBuzzPaint compares with HarfBuzz's own paint tests. Point
// RADLIB_HB_API at a HarfBuzz checkout's test/api directory; its fonts
// have mixed licences and are not copied here.
func TestHarfBuzzPaint(t *testing.T) {
	dir := os.Getenv("RADLIB_HB_API")
	if dir == "" {
		t.Skip("RADLIB_HB_API not set")
	}
	const (
		hand  = "fonts/noto_handwriting-cff2_colr_1.otf"
		tg    = "fonts/test_glyphs-glyf_colr_1.ttf"
		tgvf  = "fonts/test_glyphs-glyf_colr_1_variable.ttf"
		bad   = "fonts/bad_colrv1.ttf"
		roch  = "fonts/RocherColorGX.abc.ttf"
		cbdt2 = "fonts/cbdt-format19-index2.ttf"
		cbdt5 = "fonts/cbdt-format19-index5.ttf"
	)
	tests := []struct {
		font    string
		slant   float32
		glyph   sfnt.GlyphID
		palette int
		out     string
	}{
		{hand, 0, 10, 0, "hand-10"}, {hand, 0.2, 10, 0, "hand-10.2"},
		{tg, 0, 6, 0, "test-6"}, {tg, 0, 10, 0, "test-10"}, {tg, 0, 92, 0, "test-92"},
		{tg, 0, 106, 0, "test-106"}, {tg, 0, 116, 0, "test-116"}, {tg, 0, 123, 0, "test-123"},
		{tg, 0, 154, 0, "test-154"}, {tg, 0, 165, 0, "test-165"}, {tg, 0, 175, 0, "test-175"},
		{tgvf, 0, 6, 0, "testvf-6"}, {tgvf, 0, 10, 0, "testvf-10"}, {tgvf, 0, 92, 0, "testvf-92"},
		{tgvf, 0, 106, 0, "testvf-106"}, {tgvf, 0, 116, 0, "testvf-116"}, {tgvf, 0, 123, 0, "testvf-123"},
		{tgvf, 0, 154, 0, "testvf-154"}, {tgvf, 0, 165, 0, "testvf-165"}, {tgvf, 0, 175, 0, "testvf-175"},
		{bad, 0, 154, 0, "bad-154"},
		{roch, 0.3, 1, 0, "rocher-1"}, {roch, 0.3, 2, 2, "rocher-2"}, {roch, 0, 3, 200, "rocher-3"},
		{cbdt2, 0, 1, 0, "cbdt-format19-index2-a"}, {cbdt2, 0, 2, 0, "cbdt-format19-index2-b"},
		{cbdt5, 0, 1, 0, "cbdt-format19-index5-a"}, {cbdt5, 0, 2, 0, "cbdt-format19-index5-gap"},
		{cbdt5, 0, 3, 0, "cbdt-format19-index5-c"},
	}
	for _, tc := range tests {
		t.Run(tc.out, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join(dir, tc.font))
			if err != nil {
				t.Fatal(err)
			}
			sf, err := sfnt.Parse(b)
			if errors.Is(err, sfnt.ErrUnsupported) {
				t.Skip(err) // CFF2
			}
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join(dir, "results-paint", tc.out))
			if err != nil {
				t.Fatal(err)
			}
			// test-paint.c always paints with palette 0.
			opt := &PaintOptions{Slant: tc.slant, Foreground: stdcolor.NRGBA{A: 255}}
			got := paintTrace(New(sf), tc.glyph, opt)
			if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}
