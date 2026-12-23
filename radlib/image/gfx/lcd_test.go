package gfx

import (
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
