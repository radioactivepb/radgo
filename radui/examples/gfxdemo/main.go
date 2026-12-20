// Command gfxdemo draws a sample of gfx features into a PNG, with no
// display needed.
//
//	go run ./examples/gfxdemo -o demo.png
package main

import (
	"flag"
	"image/png"
	"log"
	"math"
	"os"

	"git.radon.win/radon/radui-go/v2/gfx"
)

func main() {
	out := flag.String("o", "demo.png", "output file")
	flag.Parse()

	s := gfx.NewSurface(640, 400)
	s.Clear(gfx.RGB(30, 30, 30))
	s.FillRect(gfx.Rect{X: 10, Y: 10, W: 200, H: 40}, gfx.RGB(80, 160, 255))

	// Filled shapes and fill rules.
	var p gfx.Path
	s.Fill(p.RoundRect(gfx.Rect{X: 230, Y: 10, W: 180, H: 80}, 16), gfx.RGB(240, 180, 60))
	p.Reset()
	p.Rule = gfx.EvenOdd
	p.Circle(520, 60, 50).Circle(520, 60, 25)
	s.Fill(&p, gfx.RGB(120, 220, 140))

	// A star under rotation, with translucent overlap.
	for i, c := range []gfx.Color{gfx.RGBA(255, 80, 80, 180), gfx.RGBA(80, 200, 255, 180)} {
		s.Save()
		s.Translate(110+float64(i)*60, 200)
		s.Rotate(float64(i) * math.Pi / 10)
		var star gfx.Path
		for k := 0; k < 10; k++ {
			r := 70.0
			if k%2 == 1 {
				r = 28
			}
			a := float64(k)*math.Pi/5 - math.Pi/2
			if k == 0 {
				star.MoveTo(r*math.Cos(a), r*math.Sin(a))
			} else {
				star.LineTo(r*math.Cos(a), r*math.Sin(a))
			}
		}
		s.Fill(star.Close(), c)
		s.Restore()
	}

	// Strokes: joins and caps.
	for i, j := range []gfx.Join{gfx.MiterJoin, gfx.RoundJoin, gfx.BevelJoin} {
		var z gfx.Path
		x := 300 + float64(i)*110
		z.MoveTo(x, 250).LineTo(x+40, 150).LineTo(x+80, 250)
		s.Stroke(&z, gfx.StrokeStyle{Width: 14, Join: j, Cap: gfx.Cap(i)}, gfx.RGB(230, 230, 230))
	}

	// Curves, clipped.
	s.Save()
	s.ClipRect(gfx.Rect{X: 10, Y: 290, W: 620, H: 100})
	var wave gfx.Path
	wave.MoveTo(0, 340)
	for x := 0.0; x < 640; x += 80 {
		wave.CubicTo(x+30, 260, x+50, 420, x+80, 340)
	}
	s.Stroke(&wave, gfx.StrokeStyle{Width: 3}, gfx.RGB(255, 120, 200))
	s.Restore()

	// The canvas drawn back into itself, scaled down and rotated.
	thumb := gfx.FromImage(s)
	s.Save()
	s.Translate(560, 330)
	s.Rotate(-0.2)
	s.DrawImage(thumb, gfx.Rect{X: -64, Y: -40, W: 128, H: 80})
	s.Restore()

	f, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, s); err != nil {
		log.Fatal(err)
	}
}
