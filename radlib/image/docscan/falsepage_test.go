package docscan

import (
	"image"
	"math"
	"math/rand"
	"testing"
)

// drawTurned renders a w×h photo of level(x, y), a pattern in photo
// pixels with (0, 0) at the photo's middle, turned by roll degrees, in
// light that falls off by the share light from left to right.
func drawTurned(w, h int, roll, light, noise float64, seed int64, level func(x, y float64) float64) *image.Gray {
	g := image.NewGray(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(seed))
	sin, cos := math.Sincos(roll * math.Pi / 180)
	for y := range h {
		for x := range w {
			sum := 0.0
			for k := range 4 {
				px, py := float64(x-w/2)+0.25+0.5*float64(k%2), float64(y-h/2)+0.25+0.5*float64(k/2)
				sum += level(px*cos+py*sin, py*cos-px*sin) / 4
			}
			sum = sum*(1-light*float64(x)/float64(w)) + noise*rng.NormFloat64()
			g.Pix[y*w+x] = uint8(math.Min(255, math.Max(0, sum+0.5)))
		}
	}
	return g
}

// hash is a number from 0 to 1 that depends only on i and j.
func hash(i, j float64) float64 {
	v := math.Sin(i*127.1+j*311.7+3) * 43758.5453
	return v - math.Floor(v)
}

// inBox reports whether (x, y) is in the box with the given middle and
// size.
func inBox(x, y, cx, cy, w, h float64) bool {
	return math.Abs(x-cx) <= w/2 && math.Abs(y-cy) <= h/2
}

// notPages are patterns for drawTurned in a photo of about 800 by 600
// that hold no sheet, or none over 15% of it.
var notPages = []struct {
	name  string
	level func(x, y float64) float64
}{
	{"even", func(x, y float64) float64 { return 200 }},
	{"cloth", func(x, y float64) float64 { return 150 + 25*math.Sin(x/3) + 25*math.Sin(y/3) }},
	{"gravel", func(x, y float64) float64 { return 60 + 160*hash(math.Floor(x/9), math.Floor(y/9)) }},
	{"wood", func(x, y float64) float64 { return 150 + 30*math.Sin(y/7+3*math.Sin(x/150)) + 10*math.Sin(y/2) }},
	{"planks", func(x, y float64) float64 {
		row := math.Floor(y / 110)
		if y-110*row < 5 || math.Mod(math.Abs(x+300*hash(row, 1)), 500) < 5 {
			return 50
		}
		return 130 + 80*hash(row, 2)
	}},
	{"tiles", func(x, y float64) float64 {
		if math.Mod(x+5000, 160) < 7 || math.Mod(y+5000, 160) < 7 {
			return 70
		}
		return 205
	}},
	{"wide joints", func(x, y float64) float64 {
		if math.Mod(x+5040, 180) < 25 || math.Mod(y+5040, 180) < 25 {
			return 70
		}
		return 205
	}},
	{"bricks", func(x, y float64) float64 {
		row := math.Floor(y / 60)
		if y-60*row < 8 || math.Mod(x+5000+70*math.Mod(row+1000, 2), 140) < 8 {
			return 190
		}
		return 90 + 60*hash(row, math.Floor((x+70*math.Mod(row+1000, 2))/140))
	}},
	{"chessboard", func(x, y float64) float64 {
		if math.Mod(math.Floor(x/90)+math.Floor(y/90)+1000, 2) == 0 {
			return 220
		}
		return 60
	}},
	{"blinds", func(x, y float64) float64 {
		if math.Mod(y+5000, 40) < 12 {
			return 70
		}
		return 215
	}},
	{"window 2x2", func(x, y float64) float64 {
		if inBox(math.Abs(x), math.Abs(y), 125, 95, 220, 160) {
			return 235
		}
		return 80
	}},
	{"window 3x2", func(x, y float64) float64 {
		if inBox(math.Abs(math.Abs(x)-80), math.Abs(y), 80, 105, 146, 196) || inBox(x, math.Abs(y), 0, 105, 146, 196) {
			return 235
		}
		return 80
	}},
	{"window 2x2, thin bars", func(x, y float64) float64 {
		if inBox(math.Abs(x), math.Abs(y), 110, 90, 212, 172) {
			return 225
		}
		return 80
	}},
	{"four papers on a light desk", func(x, y float64) float64 {
		if inBox(math.Abs(x), math.Abs(y), 130, 105, 246, 194) {
			return 235
		}
		return 200
	}},
	{"uneven papers", func(x, y float64) float64 {
		if inBox(x, y, -135, -100, 250, 190) || inBox(x, y, 130, -85, 240, 200) || inBox(x, y, -110, 115, 260, 200) || inBox(x, y, 150, 130, 230, 190) {
			return 235
		}
		return 190
	}},
	{"fan of papers", func(x, y float64) float64 {
		for k := range 4 {
			sin, cos := math.Sincos(float64(k)*0.35 - 0.5)
			if inBox(x*cos+y*sin, y*cos-x*sin, 40*float64(k)-60, 0, 330, 230) {
				return 235 - 4*float64(k)
			}
		}
		return 200
	}},
	{"scan with a border", func(x, y float64) float64 {
		if inBox(x, y, 0, 0, 620, 450) && !inBox(x, y, 0, 0, 614, 444) {
			return 20
		}
		return 236
	}},
	{"scan with a heavy border", func(x, y float64) float64 {
		if inBox(x, y, 0, 0, 640, 460) && !inBox(x, y, 0, 0, 618, 438) {
			return 20
		}
		return 236
	}},
	{"scan of a table", func(x, y float64) float64 {
		if inBox(x, y, 0, 0, 603, 443) && (math.Mod(x+5300, 100) < 3 || math.Mod(y+5220, 40) < 3) {
			return 30
		}
		return 236
	}},
	{"scan with grey bands", func(x, y float64) float64 {
		if inBox(x, y, 0, 0, 600, 440) && math.Mod(y+5220, 80) < 40 {
			return 200
		}
		return 236
	}},
	{"plate", func(x, y float64) float64 {
		if math.Hypot(x, y) < 230 {
			return 230
		}
		return 190
	}},
	{"hexagon", func(x, y float64) float64 {
		if math.Abs(y) < 200 && math.Abs(x)*0.866+math.Abs(y)/2 < 200 {
			return 230
		}
		return 190
	}},
	{"triangle", func(x, y float64) float64 {
		if y < 220 && y > 2*math.Abs(x)-280 {
			return 230
		}
		return 190
	}},
	{"corner of a table", func(x, y float64) float64 {
		if x > -150 && y > -100 {
			return 220
		}
		return 110
	}},
	{"edge of a table", func(x, y float64) float64 {
		if y > -100 {
			return 220
		}
		return 110
	}},
	{"shelf", func(x, y float64) float64 {
		if math.Mod(y+5100, 280) < 14 {
			return 50
		}
		return 40 + 190*hash(math.Floor(x/37), math.Floor((y+5100)/280))
	}},
	{"keyboard", func(x, y float64) float64 {
		if inBox(x, y, 0, 0, 640, 280) {
			if math.Mod(x+5000, 46) < 6 || math.Mod(y+5000, 46) < 6 {
				return 90
			}
			return 210
		}
		return 150
	}},
}

// TestNoFalsePages checks the finders that go by sides on their own, also
// on the patterns brightPage takes for a sheet (a table's corner is a
// bright region with four sides): none may give a whole sheet, and
// FindPage none where brightPage gives none.
func TestNoFalsePages(t *testing.T) {
	for i, c := range notPages {
		if testing.Short() && i%3 != 0 {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			roll := []float64{4, 40, -13}[i%3]
			g := drawTurned(800, 600, roll, 0.3, 2+5*float64(i%2), int64(i), c.level)
			if s, ok := rolledSheet(g, g, 1); ok {
				t.Errorf("roll %v: rolledSheet finds %.0f", roll, s.Corners)
			}
			if s, ok := edgeSheet(g, g, 1); ok && s.Cut == [4]bool{} {
				t.Errorf("roll %v: edgeSheet finds %.0f", roll, s.Corners)
			}
			if i%4 != 0 {
				return
			}
			if _, bright := brightPage(g, g, 1); !bright {
				if q, ok := FindPage(g); ok {
					t.Errorf("roll %v: FindPage finds %.0f", roll, q)
				}
			}
		})
	}
}
