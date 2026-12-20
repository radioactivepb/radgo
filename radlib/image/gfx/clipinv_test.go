package gfx

import (
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"testing"
)

// TestClipInvariance checks that drawing with a clip rectangle C gives,
// inside C, exactly the pixels that drawing without it gives: a partial
// repaint must match a full one. Outside C nothing may change.
func TestClipInvariance(t *testing.T) {
	const w, h = 144, 112
	n := 300
	if testing.Short() {
		n = 60
	}
	// Seeds that caught each way the clip used to leak into the result,
	// found by reverting one part of the fix at a time (they depend on
	// drawScene's use of its random numbers, so search again if that
	// changes): fills pinned and summed from the clip's left edge (261,
	// 587), path clip masks likewise (5115, 6016, 16888), shadow masks
	// likewise (537, 885, 12122), and box blurs whose float running sums
	// depended on where the mask started (5, 10, 41, 89; 89 is listed
	// since -short stops before it). With extras, seed 13 catches
	// DrawShadow returning early, without clearing the clip under an
	// unbounded mode, when the shadow cannot reach the clip.
	seeds := []uint64{261, 587, 5115, 6016, 16888, 537, 885, 12122, 89}
	for i := range n {
		seeds = append(seeds, uint64(i))
	}
	img := NewSurface(13, 9)
	for y := 0; y < img.H; y++ {
		for x := 0; x < img.W; x++ {
			img.Set(x, y, RGBA(uint8(x*19), uint8(y*27), uint8(x*y*7), uint8(140+x*8)))
		}
	}
	// A transparent background shows every level of coverage in alpha.
	var bg Color
	fails := 0
	for _, seed := range seeds {
		// Each seed runs twice: the plain scene the pinned seeds were found
		// with, and one with extras (unbounded blend modes, layers, masks)
		// drawn from a second stream so the first keeps its sequence.
		for _, extra := range []bool{false, true} {
			if fails >= 10 {
				break
			}
			scene := func(s *Surface) {
				var x *rand.Rand
				if extra {
					x = rand.New(rand.NewPCG(seed, 13))
				}
				drawScene(s, rand.New(rand.NewPCG(seed, 7)), x, img)
			}
			full := NewSurface(w, h)
			scene(full)

			r := rand.New(rand.NewPCG(seed, 99))
			var clips []Rect
			for k := 0; k < 6; k++ {
				x0, y0 := r.IntN(w), r.IntN(h)
				clips = append(clips, RectFrom(image.Rect(x0, y0, x0+1+r.IntN(w-x0), y0+1+r.IntN(h-y0))))
			}
			// Fractional (rounded to pixels by ClipRect), empty, and partly
			// or wholly outside the surface.
			q := rand.New(rand.NewPCG(seed, 101))
			fw, fh := float64(w), float64(h)
			clips = append(clips,
				Rect{q.Float64() * fw, q.Float64() * fh, q.Float64() * fw / 2, q.Float64() * fh / 2},
				Rect{q.Float64() * fw, q.Float64() * fh, 0, 0},
				Rect{-20, fh - 10.5, 40.25, 30},
				Rect{fw + 5, -30, 20, 20})
			for _, cr := range clips {
				part := NewSurface(w, h)
				part.ClipRect(cr)
				c := part.Clip()
				scene(part)
				if msg := diffClipped(full, part, c, bg); msg != "" {
					t.Errorf("seed %d extra %v clip %v (%v): %s", seed, extra, cr, c, msg)
					fails++
					break
				}
			}
		}
	}
}

// diffClipped reports the first pixel where part differs from full
// inside c, or from bg outside it.
func diffClipped(full, part *Surface, c image.Rectangle, bg Color) string {
	b := bg.premul()
	for y := 0; y < full.H; y++ {
		for x := 0; x < full.W; x++ {
			i := y*full.Stride + x*4
			got := [4]uint8(part.Pix[i : i+4])
			want := [4]uint8(full.Pix[i : i+4])
			if !image.Pt(x, y).In(c) {
				want = [4]uint8{b.b, b.g, b.r, b.a}
			}
			if got != want {
				return fmt.Sprintf("pixel (%d,%d) = %v, want %v", x, y, got, want)
			}
		}
	}
	return ""
}

// drawScene draws a few random shapes driven by r, and, when x is not
// nil, extras driven by x: unbounded blend modes, layers and masks.
// The coordinates suit a 72×56 surface; s is scaled to fit.
func drawScene(s *Surface, r *rand.Rand, x *rand.Rand, img *Surface) {
	s.Scale(float64(s.W)/72, float64(s.H)/56)
	f := func(lo, hi float64) float64 { return lo + r.Float64()*(hi-lo) }
	col := func() Color {
		a := uint8(255) // opaque shows every level of coverage
		if r.IntN(2) == 0 {
			a = uint8(40 + r.IntN(216))
		}
		return RGBA(uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256)), a)
	}
	path := func() *Path {
		p := NewPath()
		switch r.IntN(5) {
		case 4:
			// Long curvy outlines across (and past) the whole surface cross
			// most clip rectangles many times.
			p.MoveTo(f(-40, 110), f(-40, 100))
			for k := 0; k < 10+r.IntN(20); k++ {
				p.CubicTo(f(-40, 110), f(-40, 100), f(-40, 110), f(-40, 100), f(-40, 110), f(-40, 100))
			}
			p.Close()
		case 0:
			p.Ellipse(f(-10, 70), f(-10, 60), f(2, 50), f(2, 40))
		case 1:
			p.RoundRect(Rect{f(-20, 60), f(-20, 50), f(1, 70), f(1, 60)}, f(0, 12))
		default:
			p.MoveTo(f(-30, 100), f(-30, 90))
			for k := 0; k < 2+r.IntN(5); k++ {
				switch r.IntN(3) {
				case 0:
					p.LineTo(f(-30, 100), f(-30, 90))
				case 1:
					p.QuadTo(f(-30, 100), f(-30, 90), f(-30, 100), f(-30, 90))
				default:
					p.CubicTo(f(-30, 100), f(-30, 90), f(-30, 100), f(-30, 90), f(-30, 100), f(-30, 90))
				}
			}
			p.Close()
			if r.IntN(2) == 0 {
				p.Rule = EvenOdd
			}
		}
		return p
	}
	paint := func() Paint {
		switch r.IntN(4) {
		case 0:
			return LinearGradient{Start: Pt(f(0, 70), f(0, 50)), End: Pt(f(0, 70), f(0, 50)),
				Stops: []Stop{{0, col()}, {1, col()}}}
		case 1:
			return Radial(Pt(f(0, 70), f(0, 50)), f(5, 60), Stop{0, col()}, Stop{1, col()})
		}
		return col()
	}
	for k := 0; k < 1+r.IntN(4); k++ {
		s.Save()
		switch r.IntN(4) {
		case 0:
			s.Translate(f(-10, 10), f(-10, 10))
			s.Scale(f(0.5, 2), f(0.5, 2))
		case 1:
			// Fractional HiDPI scales, as radui uses.
			sc := []float64{1.25, 1.5, 1.75, 2.25}[r.IntN(4)]
			s.Scale(sc, sc)
		case 2:
			s.Translate(f(20, 50), f(20, 40))
			s.Rotate(f(-math.Pi, math.Pi))
			s.Translate(f(-30, 0), f(-30, 0))
		}
		if r.IntN(4) == 0 {
			s.ClipPath(path())
		}
		if r.IntN(6) == 0 {
			s.SetAlpha(f(0.2, 1))
		}
		if r.IntN(8) == 0 {
			s.SetBlendMode(Multiply)
		}
		if x != nil && x.IntN(4) == 0 {
			s.SetBlendMode(unboundedModes[x.IntN(len(unboundedModes))])
		}
		switch r.IntN(6) {
		case 0, 1:
			s.Fill(path(), paint())
		case 2:
			st := StrokeStyle{Width: f(0.5, 8), Join: Join(r.IntN(3)), Cap: Cap(r.IntN(3))}
			if r.IntN(3) == 0 {
				st.Dash = []float64{f(1, 8), f(1, 8)}
			}
			s.Stroke(path(), st, paint())
		case 3:
			s.FillRect(Rect{f(-10, 60), f(-10, 50), f(1, 50), f(1, 40)}, paint())
		case 4:
			s.DrawImage(img, Rect{f(-10, 60), f(-10, 50), f(4, 60), f(4, 50)})
		case 5:
			blur := 0.0
			if r.IntN(4) != 0 {
				blur = f(0.5, 24)
			}
			s.DrawShadow(path(), Pt(f(-8, 8), f(-8, 8)), blur, col())
		}
		if x != nil {
			drawExtra(s, x)
		}
		s.Restore()
	}
}

var unboundedModes = []BlendMode{Src, SrcIn, SrcOut, DstIn, DstAtop}

// drawExtra draws a mask or a layer of shapes, driven by x.
func drawExtra(s *Surface, x *rand.Rand) {
	f := func(lo, hi float64) float64 { return lo + x.Float64()*(hi-lo) }
	col := RGBA(uint8(x.IntN(256)), uint8(x.IntN(256)), uint8(x.IntN(256)), uint8(40+x.IntN(216)))
	switch x.IntN(3) {
	case 0:
		// A mask at device resolution, partly off the surface at times.
		m := &Mask{W: 1 + x.IntN(60), H: 1 + x.IntN(50), X: x.IntN(20) - 10, Y: x.IntN(20) - 10}
		m.Stride = m.W
		m.Pix = make([]uint8, m.W*m.H)
		for i := range m.Pix {
			m.Pix[i] = uint8(x.IntN(256))
		}
		s.DrawMask(m, x.IntN(200)-30, x.IntN(160)-30, col)
	case 1:
		modes := append([]BlendMode{SrcOver, Multiply, Screen}, unboundedModes...)
		s.SaveLayer(f(0.2, 1), modes[x.IntN(len(modes))])
		s.Fill(NewPath().Ellipse(f(-10, 70), f(-10, 60), f(2, 40), f(2, 30)), col)
		if x.IntN(2) == 0 {
			s.SetBlendMode(unboundedModes[x.IntN(len(unboundedModes))])
		}
		s.DrawShadow(NewPath().RoundRect(Rect{f(-10, 60), f(-10, 50), f(1, 40), f(1, 30)}, f(0, 8)),
			Pt(f(-8, 8), f(-8, 8)), f(0, 16), col)
		s.Restore()
	}
}

// Partial repaints now rasterize a shape's whole width on the surface;
// these measure that against full repaints.

func benchClipped(b *testing.B, clip image.Rectangle, draw func(s *Surface)) {
	s := NewSurface(1200, 800)
	b.ReportAllocs()
	for b.Loop() {
		s.ResetClip()
		if !clip.Empty() {
			s.ClipRect(RectFrom(clip))
		}
		draw(s)
	}
}

var (
	benchSmallClip = image.Rect(580, 380, 620, 420)
	benchStrip     = image.Rect(0, 390, 1200, 410)
)

func benchFill(s *Surface) {
	s.Fill(NewPath().RoundRect(Rect{20.5, 20.25, 1150, 750}, 24), RGBA(10, 120, 200, 200))
}

func benchShadow(s *Surface) {
	s.DrawShadow(NewPath().RoundRect(Rect{100.5, 100.25, 1000, 600}, 24), Pt(0, 6), 24, RGBA(0, 0, 0, 120))
}

func BenchmarkClipFillFull(b *testing.B)    { benchClipped(b, image.Rectangle{}, benchFill) }
func BenchmarkClipFillSmall(b *testing.B)   { benchClipped(b, benchSmallClip, benchFill) }
func BenchmarkClipFillStrip(b *testing.B)   { benchClipped(b, benchStrip, benchFill) }
func BenchmarkClipShadowFull(b *testing.B)  { benchClipped(b, image.Rectangle{}, benchShadow) }
func BenchmarkClipShadowSmall(b *testing.B) { benchClipped(b, benchSmallClip, benchShadow) }

func BenchmarkClipPathSmall(b *testing.B) {
	benchClipped(b, benchSmallClip, func(s *Surface) {
		s.Save()
		s.ClipPath(NewPath().Circle(600, 400, 500))
		s.FillRect(Rect{0, 0, 1200, 800}, RGB(1, 2, 3))
		s.Restore()
	})
}

func BenchmarkClipScenes(b *testing.B) {
	img := NewSurface(13, 9)
	for b.Loop() {
		for seed := range uint64(20) {
			s := NewSurface(144, 112)
			s.ClipRect(Rect{30, 20, 60, 50})
			drawScene(s, rand.New(rand.NewPCG(seed, 7)), nil, img)
		}
	}
}

// TestUnboundedClipOutOfReach checks that unbounded blend modes clear the
// whole clip even when the shape cannot reach it, as they do unclipped.
func TestUnboundedClipOutOfReach(t *testing.T) {
	far := &Mask{W: 2, H: 2, Stride: 2, Pix: []uint8{255, 255, 255, 255}}
	draws := map[string]func(s *Surface){
		"shadow": func(s *Surface) {
			s.DrawShadow(NewPath().Rect(Rect{70, 70, 20, 20}), Pt(0, 0), 4, RGB(0, 0, 0))
		},
		"fill":     func(s *Surface) { s.FillRect(Rect{70.5, 70, 20, 20}, RGB(0, 0, 0)) },
		"mask":     func(s *Surface) { s.DrawMask(far, 70, 70, RGB(0, 0, 0)) },
		"mask far": func(s *Surface) { s.DrawMask(far, 1<<30, 0, RGB(0, 0, 0)) },
	}
	for name, draw := range draws {
		for _, mode := range []BlendMode{Src, SrcIn, SrcOut, DstIn, DstAtop} {
			for _, clip := range []Rect{{}, {0, 0, 20, 20}, {0.5, 0.5, 19.25, 19.75}} {
				s := NewSurface(100, 100)
				s.Clear(RGB(200, 10, 10))
				if !clip.Empty() {
					s.ClipRect(clip)
				}
				s.SetBlendMode(mode)
				draw(s)
				if got := s.Pixel(5, 5); got != (Color{}) {
					t.Errorf("%s mode %d clip %v: pixel (5,5) = %v, want transparent", name, mode, clip, got)
				}
			}
		}
	}
}
