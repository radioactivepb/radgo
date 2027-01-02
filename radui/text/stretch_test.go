package text

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// TestStretched draws text twice as wide, and half as wide: the rows of pixels
// that it has ink on are those of normal text, as sharp ones, and its glyphs
// are kept for the next time.
func TestStretched(t *testing.T) {
	_, mono := testFonts(t)
	for _, hint := range []Hinting{HintingNone, HintingSlight} {
		// rows is the ink on each row, as a share of the most on one.
		rows := func(r *Renderer, k float64) (out []float64, width int) {
			s := gfx.NewSurface(300, 30)
			s.Clear(gfx.RGB(255, 255, 255))
			s.SetTransform(gfx.Scale(k, 1))
			run := NewFace(14, mono).Shape("HTEz", false)
			r.DrawRun(s, run, 4, 20, gfx.RGB(0, 0, 0))
			most := 0.0
			for y := range s.H {
				ink := 0.0
				for x := range s.W {
					if v := 255 - s.Pixel(x, y).R; v > 0 {
						ink += float64(v)
						width = max(width, x)
					}
				}
				out = append(out, ink)
				most = max(most, ink)
			}
			for i := range out {
				out[i] /= most
			}
			return out, width
		}
		r := NewRenderer()
		r.Hinting, r.NoStemDarkening = hint, true
		want, w1 := rows(r, 1)
		for _, k := range []float64{2, 0.5} {
			got, w := rows(r, k)
			if r := float64(w) / float64(w1); r < k*0.93 || r > k*1.07 {
				t.Errorf("stretched by %v: the last ink is at %d, normally at %d", k, w, w1)
			}
			for y := range want {
				if d := got[y] - want[y]; d > 0.12 || d < -0.12 {
					t.Errorf("hinting %v, stretched by %v: row %d has %.2f of the ink, want %.2f", hint, k, y, got[y], want[y])
				}
			}
			n, _ := r.CacheSize()
			rows(r, k)
			if m, _ := r.CacheSize(); m != n || n < 8 {
				t.Errorf("%d glyphs are kept, then %d", n, m)
			}
		}
	}
}
