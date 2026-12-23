package gfx

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

func randMask(r *rand.Rand, w, h int, equal bool) (lcd, grey *Mask) {
	lcd = &Mask{LCD: true, W: w, H: h, X: -2, Y: 1, Stride: 3*w + 2, Pix: make([]uint8, (3*w+2)*h)}
	grey = &Mask{W: w, H: h, X: -2, Y: 1, Stride: w, Pix: make([]uint8, w*h)}
	for y := range h {
		for x := range w {
			p := lcd.Pix[y*lcd.Stride+3*x:][:3]
			for i := range p {
				p[i] = []uint8{0, 255, uint8(r.Uint32()), uint8(r.Uint32())}[r.IntN(4)]
			}
			if equal {
				p[1], p[2] = p[0], p[0]
			}
			grey.Pix[y*w+x] = mean3(p[0], p[1], p[2])
		}
	}
	return lcd, grey
}

// lcdStates are surface settings an LCD mask must respect.
var lcdStates = map[string]func(s *Surface){
	"plain": func(s *Surface) {},
	"alpha": func(s *Surface) { s.SetAlpha(0.6) },
	"rect":  func(s *Surface) { s.ClipRect(Rect{5, 4, 9, 7}) },
	"path":  func(s *Surface) { s.ClipPath(NewPath().Circle(12, 10, 7.3)) },
	"both":  func(s *Surface) { s.ClipPath(NewPath().Circle(12, 10, 7.3)); s.SetAlpha(0.3) },
	"mode":  func(s *Surface) { s.SetBlendMode(Multiply) },
	"layer": func(s *Surface) { s.SaveLayer(0.5, SrcOver) },
}

// lcdSlack is how far an LCD mask may be from the grey one: under a path
// clip and an alpha the three factors are rounded in another order.
func lcdSlack(state string) int {
	if state == "both" {
		return 2
	}
	return 0
}

func nearPix(a, b []byte, slack int) bool {
	for i := range a {
		if d := int(a[i]) - int(b[i]); d > slack || d < -slack {
			return false
		}
	}
	return len(a) == len(b)
}

// TestLCDMaskGrey: an LCD mask with equal channels draws exactly what the
// grey mask does; one with other channels draws what the mean does where
// the surface is not opaque, in a layer, in other modes and for other
// paints.
func TestLCDMaskGrey(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	grad := LinearGradient{End: Pt(24, 0), Stops: []Stop{{0, RGB(255, 0, 0)}, {1, RGB(0, 0, 255)}}}
	for name, set := range lcdStates {
		for _, paint := range []Paint{RGB(10, 200, 90), RGBA(250, 240, 20, 120), grad} {
			for _, bg := range []Color{RGB(255, 255, 255), RGB(30, 32, 36), RGBA(90, 10, 200, 254), {}} {
				for _, equal := range []bool{true, false} {
					_, solid := paint.(Color)
					if !equal && bg.A == 255 && solid && name != "mode" && name != "layer" {
						continue // coloured edges: TestLCDMaskChannels
					}
					lcd, grey := randMask(r, 17, 13, equal)
					draw := func(m *Mask) []byte {
						s := NewSurface(24, 20)
						s.Clear(bg)
						s.Save()
						set(s)
						s.DrawMask(m, 6, 3, paint)
						s.Restore()
						return s.Pix
					}
					if !nearPix(draw(lcd), draw(grey), lcdSlack(name)) {
						t.Errorf("%s, paint %v on %v, equal channels %v: LCD mask differs from the grey one", name, paint, bg, equal)
					}
				}
			}
		}
	}
}

// TestLCDMaskChannels: on an opaque surface each channel is the one the
// grey mask of that channel's coverage gives, and alpha stays 255.
func TestLCDMaskChannels(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	lcd, _ := randMask(r, 17, 13, false)
	for _, name := range []string{"plain", "alpha", "rect", "path", "both"} {
		for _, fg := range []Color{RGB(10, 200, 90), RGBA(250, 240, 20, 120)} {
			draw := func(m *Mask) *Surface {
				s := NewSurface(24, 20)
				s.Clear(RGB(200, 210, 220))
				lcdStates[name](s)
				s.DrawMask(m, 6, 3, fg)
				return s
			}
			got := draw(lcd)
			for ch := range 3 { // red, green, blue of the mask
				one := &Mask{W: lcd.W, H: lcd.H, X: lcd.X, Y: lcd.Y, Stride: lcd.W, Pix: make([]uint8, lcd.W*lcd.H)}
				for y := range lcd.H {
					for x := range lcd.W {
						one.Pix[y*lcd.W+x] = lcd.Pix[y*lcd.Stride+3*x+ch]
					}
				}
				want := draw(one)
				for i := 0; i < len(got.Pix); i += 4 {
					if g, w := got.Pix[i+2-ch], want.Pix[i+2-ch]; !nearPix([]byte{g}, []byte{w}, lcdSlack(name)) || got.Pix[i+3] != 255 {
						t.Fatalf("%s, %v: channel %d of pixel %d is %d, want %d (alpha %d)", name, fg, ch, i/4, g, w, got.Pix[i+3])
					}
				}
			}
		}
	}
}

func BenchmarkLCDMask(b *testing.B) {
	lcd, grey := randMask(rand.New(rand.NewPCG(5, 6)), 9, 12, false)
	for name, m := range map[string]*Mask{"lcd": lcd, "grey": grey} {
		b.Run(name, func(b *testing.B) {
			s := NewSurface(24, 20)
			s.Clear(RGB(255, 255, 255))
			for b.Loop() {
				s.DrawMask(m, 6, 3, RGB(0, 0, 0))
			}
		})
	}
}

// Random masks, half off the surface, clipped, faded, on any alpha: a
// clipped draw is part of the full one, and colours stay premultiplied.
func TestLCDMaskRandom(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4))
	for it := range 3000 {
		w, h := 1+rnd.IntN(9), 1+rnd.IntN(6)
		m := &Mask{LCD: true, W: w, H: h, Stride: 3*w + rnd.IntN(3), X: rnd.IntN(5) - 2, Y: rnd.IntN(5) - 2}
		m.Pix = make([]uint8, m.Stride*h)
		for i := range m.Pix {
			m.Pix[i] = uint8(rnd.IntN(256))
			if rnd.IntN(3) == 0 {
				m.Pix[i] = []uint8{0, 255}[rnd.IntN(2)]
			}
		}
		col := Color{uint8(rnd.IntN(256)), uint8(rnd.IntN(256)), uint8(rnd.IntN(256)), uint8([]int{255, 255, 128, 3}[rnd.IntN(4)])}
		bgA := uint8([]int{255, 255, 200, 0}[rnd.IntN(4)])
		setup := func() *Surface {
			s := NewSurface(24, 16)
			s.FillRect(Rect{X: 0, Y: 0, W: 14, H: 16}, Color{200, 30, 90, bgA})
			s.FillRect(Rect{X: 14, Y: 0, W: 10, H: 16}, Color{10, 220, 40, 255})
			return s
		}
		alpha := []float64{1, 1, 0.5}[rnd.IntN(3)]
		x, y := rnd.IntN(28)-3, rnd.IntN(20)-3
		full := setup()
		full.SetAlpha(alpha)
		full.DrawMask(m, x, y, col)
		part := setup()
		cr := Rect{X: float64(rnd.IntN(20)), Y: float64(rnd.IntN(12)), W: float64(1 + rnd.IntN(12)), H: float64(1 + rnd.IntN(8))}
		part.Save()
		part.ClipRect(cr)
		part.SetAlpha(alpha)
		part.DrawMask(m, x, y, col)
		part.Restore()
		base := setup()
		for py := range 16 {
			for px := range 24 {
				in := float64(px) >= cr.X && float64(px) < cr.X+cr.W && float64(py) >= cr.Y && float64(py) < cr.Y+cr.H
				want := base.Pix[py*base.Stride+px*4:][:4]
				if in {
					want = full.Pix[py*full.Stride+px*4:][:4]
				}
				got := part.Pix[py*part.Stride+px*4:][:4]
				if !bytes.Equal(got, want) {
					t.Fatalf("it %d px %d,%d in=%v got %v want %v", it, px, py, in, got, want)
				}
				f := full.Pix[py*full.Stride+px*4:][:4]
				if f[0] > f[3] || f[1] > f[3] || f[2] > f[3] {
					t.Fatalf("it %d: not premultiplied %v", it, f)
				}
			}
		}
		// Equal channels give what the grey mask gives.
		g := &Mask{W: w, H: h, Stride: w, X: m.X, Y: m.Y, Pix: make([]uint8, w*h)}
		m2 := &Mask{LCD: true, W: w, H: h, Stride: 3 * w, X: m.X, Y: m.Y, Pix: make([]uint8, 3*w*h)}
		for i := range g.Pix {
			g.Pix[i] = uint8(rnd.IntN(256))
			m2.Pix[3*i], m2.Pix[3*i+1], m2.Pix[3*i+2] = g.Pix[i], g.Pix[i], g.Pix[i]
		}
		a, b := setup(), setup()
		a.SetAlpha(alpha)
		b.SetAlpha(alpha)
		a.DrawMask(g, x, y, col)
		b.DrawMask(m2, x, y, col)
		if !bytes.Equal(a.Pix, b.Pix) {
			t.Fatalf("it %d: grey != lcd(r=g=b) col %v alpha %v bgA %d", it, col, alpha, bgA)
		}
	}
}
