package docscan

import (
	"image"
	"testing"
)

// TestNoStripOfScan has pages that are images themselves, with no sheet
// edge in them: the paper between two dark bars is no sheet (#237).
func TestNoStripOfScan(t *testing.T) {
	for _, foot := range []int{980, 1040, 1240} {
		for _, across := range []bool{false, true} {
			r := image.Rect(0, 0, 1300, 1700)
			if across {
				r = image.Rect(0, 0, 1700, 1300)
			}
			g := image.NewGray(r)
			for i := range g.Pix {
				g.Pix[i] = uint8(240 + (i*7919)%5)
			}
			for _, y0 := range []int{560, foot} {
				for y := y0; y < y0+20; y++ {
					for x := 100; x < 1200; x++ {
						if across {
							g.Pix[x*g.Stride+y] = 60
						} else {
							g.Pix[y*g.Stride+x] = 60
						}
					}
				}
			}
			if s, ok := FindSheet(g); ok {
				t.Errorf("bars at 560 and %d, across %v: a sheet at %.0f", foot, across, s.Corners)
			}
		}
	}
}

// TestLongSheets has sheets longer than any usual one, which are found
// whole on a light desk too.
func TestLongSheets(t *testing.T) {
	for _, c := range []struct {
		name             string
		w, h, desk, roll float64
	}{
		{"3:1 on a dark desk", 840, 280, 70, 2},
		{"3:1 on a light desk", 840, 280, 200, 0},
		{"3:1 on a light desk, turned", 840, 280, 195, 10},
		{"4:1 on a light desk", 1100, 275, 205, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := scene{W: 1200, H: 900, SheetW: c.w, SheetH: c.h, Desk: c.desk, Roll: c.roll, Tilt: 5, Pan: 3, Noise: 4, Seed: 1}
			q, ok := FindPage(s.render())
			if e := cornerErr(q, s.corners()); !ok || e > 8 {
				t.Errorf("found %v, %.1f px off", ok, e)
			}
		})
	}
}
