package gfx

import (
	"image"
	"image/color"
	"testing"

	"git.radon.win/radon/radgo/internal/frozen"
)

// What draws on a Surface ends the promise of Freeze, what only reads it or
// sets the state doesn't.
func TestFreezeEnds(t *testing.T) {
	other := NewSurface(8, 8)
	other.Clear(RGB(9, 9, 9))
	red := RGB(255, 0, 0)
	all := Rect{W: 20, H: 20}
	mask := &Mask{W: 4, H: 4, Stride: 4, Pix: []uint8{9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9}}
	path := func() *Path { var p Path; p.Circle(10, 10, 6); return &p }
	for _, c := range []struct {
		name string
		do   func(s *Surface)
		ends bool
	}{
		{"nothing", func(s *Surface) {}, false},
		{"state", func(s *Surface) {
			s.Save()
			s.Translate(1, 1)
			s.ClipRect(all)
			s.ClipPath(path())
			s.SetAlpha(.5)
			s.Restore()
			s.ResetState()
		}, false},
		{"read", func(s *Surface) { s.At(1, 1); s.Pixel(1, 1); s.Bounds() }, false},
		{"be drawn", func(s *Surface) { other.DrawImage(s, all); other.CopyFrom(s, 0, 0, 5, 5, 0, 0) }, false},
		{"Clear", func(s *Surface) { s.Clear(red) }, true},
		{"FillRect", func(s *Surface) { s.FillRect(all, red) }, true},
		{"Fill", func(s *Surface) { s.Fill(path(), red) }, true},
		{"Fill, gradient", func(s *Surface) {
			s.Fill(path(), LinearGradient{End: Pt(9, 0), Stops: []Stop{{0, red}, {1, RGB(0, 0, 9)}}})
		}, true},
		{"Fill, mode", func(s *Surface) { s.SetBlendMode(Multiply); s.Fill(path(), red) }, true},
		{"Fill, clip path", func(s *Surface) { s.ClipPath(path()); s.FillRect(all, red) }, true},
		{"Stroke", func(s *Surface) { s.Stroke(path(), StrokeStyle{Width: 2}, red) }, true},
		{"DrawImage", func(s *Surface) { s.DrawImage(other, Rect{W: 8, H: 8}) }, true},
		{"DrawImage, scaled", func(s *Surface) { s.DrawImage(other, all) }, true},
		{"DrawImageResampled", func(s *Surface) { s.DrawImageResampled(other, Rect{W: 3, H: 3}, ResampleArea) }, true},
		{"DrawMask", func(s *Surface) { s.DrawMask(mask, 1, 1, red) }, true},
		{"DrawShadow", func(s *Surface) { s.DrawShadow(path(), Pt(1, 1), 3, red) }, true},
		{"Blur", func(s *Surface) { s.Blur(image.Rect(0, 0, 9, 9), 2) }, true},
		{"BackdropFilter", func(s *Surface) { s.BackdropFilter(path(), Filter{Blur(2)}) }, true},
		{"SaveLayer", func(s *Surface) { s.SaveLayer(.5, SrcOver); s.FillRect(all, red); s.Restore() }, true},
		{"Set", func(s *Surface) { s.Set(1, 1, color.White) }, true},
		{"CopyFrom", func(s *Surface) { s.CopyFrom(other, 0, 0, 2, 2, 0, 0) }, true},
		{"scroll", func(s *Surface) { s.CopyFrom(s, 0, 0, 5, 5, 0, 2) }, true},
	} {
		s := NewSurface(20, 20)
		s.Clear(RGB(1, 2, 3))
		s.Freeze()
		was := frozen.Of(s)
		c.do(s)
		if now := frozen.Of(s); (now == 0) != c.ends || was == 0 || now != 0 && now != was {
			t.Errorf("%s: the promise is %d after %d", c.name, now, was)
		}
		s.Freeze()
		if now := frozen.Of(s); now == 0 || now == was {
			t.Errorf("%s: frozen again: %d after %d", c.name, now, was)
		}
	}
}
