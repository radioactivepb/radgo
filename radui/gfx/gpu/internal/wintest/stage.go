//go:build linux || windows || darwin

package main

import (
	"image/color"
	"math"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
)

// What a stage shows: cases that are slow for the CPU renderer.
const (
	scaled = iota
	gradient
	fading
	shadows
	backdrop
	words
	glass
)

// stage is a widget that draws one of the cases as of the time at.
type stage struct {
	widget.Base
	kind int
	at   time.Duration

	photo *gfx.Surface
	line  *text.Layout
}

func (s *stage) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: 400, H: 300})
}
func (s *stage) Arrange()                {}
func (s *stage) Event(widget.Event) bool { return false }

func (s *stage) Paint(p *widget.Painter) {
	c, b, t := p.Canvas, s.Bounds(), s.at.Seconds()
	switch s.kind {
	case scaled:
		if s.photo == nil {
			s.photo = photo(800, 600)
		}
		c.DrawImage(s.photo, gfx.Rect{X: 20 * math.Sin(t), Y: 20 * math.Cos(t), W: b.W, H: b.H})
	case gradient:
		s.colours(c, b, t)
	case fading:
		s.colours(c, b, 0)
		c.SaveLayer(0.5+0.5*math.Cos(t*math.Pi), gfx.SrcOver)
		s.cards(p, b, 0, 4)
		c.Restore()
	case shadows:
		p.Fill(b, gfx.RGB(236, 238, 242))
		s.cards(p, b, t, 24)
	case backdrop:
		s.colours(c, b, t)
		s.cards(p, b, 0, 24)
		path := new(gfx.Path).RoundRect(gfx.Rect{X: b.W * 0.2, Y: b.H * 0.2, W: b.W * 0.6, H: b.H * 0.6}, 24)
		c.BackdropFilter(path, gfx.Filter{gfx.Blur(12), gfx.Saturate(1.6)})
		c.Fill(path, gfx.Color{R: 255, G: 255, B: 255, A: 90})
	case words:
		p.Fill(b, p.Theme.Window)
		if s.line == nil {
			s.line = p.Theme.Body().Layout("Text that fills the whole window and moves by fractions of a pixel, line after line, as in a terminal or an editor.", text.Options{})
		}
		for y := -20 + math.Mod(t*30, 18); y < b.H; y += 18 {
			p.DrawLayout(s.line, 8, y, p.Theme.Text)
		}
	case glass:
		c.Clear(gfx.Color{})
		r := gfx.Rect{X: 40, Y: 40, W: b.W - 80, H: b.H - 80}
		path := new(gfx.Path).RoundRect(r, 30)
		c.DrawShadow(path, gfx.Pt(0, 8), 24, gfx.Color{A: 160})
		c.Fill(path, gfx.Color{R: 40, G: 90, B: 200, A: 150})
		label(p, r.X+30, r.Y+30, "What is behind the window shows through.", gfx.RGB(255, 255, 255))
	}
}

func label(p *widget.Painter, x, y float64, s string, c gfx.Color) {
	p.DrawText(p.Theme.Body(), s, x, y, c)
}

func (s *stage) colours(c gfx.Canvas, b gfx.Rect, t float64) {
	g := &gfx.LinearGradient{End: gfx.Pt(b.W, b.H), Stops: []gfx.Stop{
		{Color: gfx.RGB(250, 120, 60)}, {Offset: 0.5 + 0.4*math.Sin(t), Color: gfx.RGB(70, 40, 160)}, {Offset: 1, Color: gfx.RGB(20, 180, 170)},
	}}
	c.FillRect(b, g)
}

// cards draws n cards with shadows, going around with t.
func (s *stage) cards(p *widget.Painter, b gfx.Rect, t float64, n int) {
	for i := range n {
		a := float64(i)*2.4 + t
		d := math.Sqrt(float64(i)/float64(n)) * 0.4
		r := gfx.Rect{X: b.W*(0.5+d*math.Cos(a)) - 80, Y: b.H*(0.5+d*math.Sin(a)) - 50, W: 160, H: 100}
		path := new(gfx.Path).RoundRect(r, 12)
		p.Canvas.DrawShadow(path, gfx.Pt(0, 6), 20, gfx.Color{A: 90})
		p.Canvas.Fill(path, gfx.RGB(255, 255, 255))
		label(p, r.X+12, r.Y+12, "A card", gfx.RGB(40, 40, 50))
	}
}

// photo makes something with colours and edges.
func photo(w, h int) *gfx.Surface {
	s := gfx.NewSurface(w, h)
	for y := range h {
		for x := range w {
			v := uint8(128 + 60*math.Sin(float64(x)/17) + 60*math.Cos(float64(y)/23))
			c := color.RGBA{v, uint8(x * 255 / w), uint8(y * 255 / h), 255}
			if (x/40+y/40)%7 == 0 {
				c = color.RGBA{255, 255, 255, 255}
			}
			s.Set(x, y, c)
		}
	}
	return s
}
