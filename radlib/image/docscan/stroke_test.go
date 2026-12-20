package docscan

import (
	"image"
	"math"
	"sort"
	"testing"
)

// TestStrokeWidthTilt45 is issue #79: on a sheet tilted 45 degrees in a
// slightly blurred photo, the ink lines are 3 to 9 px wide in the output
// but StrokeWidth came out near 1, outvoted by the thin ragged band the
// blurred sheet edge leaves along the output's edges.
func TestStrokeWidthTilt45(t *testing.T) {
	cases := []struct {
		tilt, blur, grid float64
	}{
		{45, 1.5, -1}, {45, 2, -1}, {45, 1.5, 30}, {0, 1, 30}, {20, 0, 30},
	}
	for _, c := range cases {
		s := scene{W: 1000, H: 750, Tilt: c.tilt, Noise: 5, Seed: 1, Grid: c.grid}
		res, err := Process(gaussBlurGray(s.render(), c.blur), nil)
		if err != nil {
			t.Fatal(err)
		}
		ws := borderWidths(s, res)
		if len(ws) < 10 {
			t.Fatalf("%+v: border line found at only %d places", c, len(ws))
		}
		want := ws[len(ws)/2]
		if math.Abs(res.StrokeWidth-want) > 1.5 {
			t.Errorf("%+v: StrokeWidth %.2f, want about %.0f (border line widths %v)", c, res.StrokeWidth, want, ws)
		}
	}
}

// TestStrokeWidthEdgeBand checks strokeWidth directly: 4 px lines with a
// ragged one- and two-pixel ink band along every edge of the image.
func TestStrokeWidthEdgeBand(t *testing.T) {
	const w, h = 400, 300
	g := image.NewGray(image.Rect(0, 0, w, h))
	for i := range g.Pix {
		g.Pix[i] = 255
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			d := min(x, y, w-1-x, h-1-y)
			band := 1 + (x*7+y*13)%3/2 // 1 or 2 px, ragged
			if d < band && (x+y)%5 != 0 {
				g.Pix[y*w+x] = 0
			}
		}
	}
	for _, y0 := range []int{100, 200} {
		for y := y0; y < y0+4; y++ {
			for x := 50; x < 350; x++ {
				g.Pix[y*w+x] = 0
			}
		}
	}
	for y := 50; y < 250; y++ {
		for x := 200; x < 204; x++ {
			g.Pix[y*w+x] = 0
		}
	}
	if sw := strokeWidth(g); math.Abs(sw-4) > 0.5 {
		t.Errorf("strokeWidth = %.2f, want 4", sw)
	}
	blank := image.NewGray(image.Rect(0, 0, 10, 10))
	for i := range blank.Pix {
		blank.Pix[i] = 255
	}
	if sw := strokeWidth(blank); sw != 1 {
		t.Errorf("strokeWidth of a page without ink = %v, want 1", sw)
	}
}

// borderWidths measures the ink run across the drawing's border line at
// several places along each side, in output pixels.
func borderWidths(s scene, res *Result) []float64 {
	s.defaults()
	toOut := inv3(res.Homography)
	Hs := s.homography()
	w, h := res.Ink.Rect.Dx(), res.Ink.Rect.Dy()
	ink := func(x, y int) bool { return x >= 0 && y >= 0 && x < w && y < h && res.Ink.Pix[y*w+x] == 0 }
	var out []float64
	for k := 1; k < 8; k++ {
		f := float64(k) / 8
		for side := 0; side < 4; side++ {
			var p Point
			vert := side%2 == 0
			switch side {
			case 0:
				p = Point{10, 10 + f*(s.SheetH-20)}
			case 1:
				p = Point{10 + f*(s.SheetW-20), 10}
			case 2:
				p = Point{s.SheetW - 10, 10 + f*(s.SheetH-20)}
			case 3:
				p = Point{10 + f*(s.SheetW-20), s.SheetH - 10}
			}
			q := applyH(toOut, applyH(Hs, p))
			x, y := int(q.X), int(q.Y)
			if !ink(x, y) {
				continue
			}
			n := 1
			if vert {
				for i := x - 1; ink(i, y); i-- {
					n++
				}
				for i := x + 1; ink(i, y); i++ {
					n++
				}
			} else {
				for i := y - 1; ink(x, i); i-- {
					n++
				}
				for i := y + 1; ink(x, i); i++ {
					n++
				}
			}
			out = append(out, float64(n))
		}
	}
	sort.Float64s(out)
	return out
}

// gaussBlurGray returns g blurred by a Gaussian of standard deviation
// sigma pixels (a copy of g when sigma is not above zero), as a camera's
// optics and demosaicing soften a photo.
func gaussBlurGray(g *image.Gray, sigma float64) *image.Gray {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	out := image.NewGray(g.Rect)
	if !(sigma > 0) {
		copy(out.Pix, g.Pix)
		return out
	}
	r := int(math.Ceil(3 * sigma))
	k := make([]float64, 2*r+1)
	sum := 0.0
	for i := range k {
		d := float64(i - r)
		k[i] = math.Exp(-d * d / (2 * sigma * sigma))
		sum += k[i]
	}
	for i := range k {
		k[i] /= sum
	}
	tmp := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := 0.0
			for i, kv := range k {
				xx := min(max(x+i-r, 0), w-1)
				v += kv * float64(g.Pix[y*g.Stride+xx])
			}
			tmp[y*w+x] = v
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := 0.0
			for i, kv := range k {
				yy := min(max(y+i-r, 0), h-1)
				v += kv * tmp[yy*w+x]
			}
			out.Pix[y*out.Stride+x] = uint8(math.Min(255, v+0.5))
		}
	}
	return out
}

// TestStrokeWidthLongRuns checks that horizontal runs longer than 255
// pixels still count at their full length: bars 258 px wide and 10 px
// tall measure 10, not 258 mod 256 = 2 (issue #91: the run buffer is one
// saturating byte per pixel).
func TestStrokeWidthLongRuns(t *testing.T) {
	const w, h = 300, 200
	ink := image.NewGray(image.Rect(0, 0, w, h))
	for i := range ink.Pix {
		ink.Pix[i] = 255
	}
	for y0 := 20; y0+10 < h-10; y0 += 30 {
		for y := y0; y < y0+10; y++ {
			for x := 20; x < 20+258; x++ {
				ink.Pix[y*ink.Stride+x] = 0
			}
		}
	}
	if got := strokeWidth(ink); math.Abs(got-10) > 0.5 {
		t.Errorf("strokeWidth = %.2f, want 10", got)
	}
}
