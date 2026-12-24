package docscan

import (
	"image"
	"math"
	"math/rand"
	"slices"
	"testing"
)

// sheetCorners are the corners of the box at the photo's middle that
// drawTurned's inBox(x, y, 0, 0, w, h) draws, in a W×H photo.
func sheetCorners(W, H int, w, h, roll float64) [4]Point {
	sin, cos := math.Sincos(roll * math.Pi / 180)
	var q [4]Point
	for i, d := range [4]Point{{-w, -h}, {w, -h}, {w, h}, {-w, h}} {
		q[i] = Point{float64(W/2) + (d.X*cos-d.Y*sin)/2, float64(H/2) + (d.Y*cos+d.X*sin)/2}
	}
	return q
}

// TestFindPageClutter has a sheet on a light desk with things beside it
// whose edges, with the sheet's own, make outlines too: edgeSheet must give
// the sheet's corners or nothing, and FindPage does as it says where
// brightPage finds nothing (it can go wrong at a hard shadow).
func TestFindPageClutter(t *testing.T) {
	base := scene{W: 1000, H: 750, Tilt: 12, Pan: 4, Noise: 4, Seed: 1, Desk: 205}
	fallOff(&base, 0.35, 90)
	want := base.corners()
	bottom := int(want[2].Y)
	for i, c := range []struct {
		name  string
		edit  func(*scene)
		found bool
	}{
		{"dark thing on the right", func(s *scene) { s.Objects = []object{{image.Rect(900, 100, 1000, 650), 60}} }, true},
		{"grey thing on the right", func(s *scene) { s.Objects = []object{{image.Rect(900, 100, 1000, 650), 150}} }, true},
		{"dark thing on the left", func(s *scene) { s.Objects = []object{{image.Rect(0, 0, 90, 750), 70}} }, true},
		{"dark thing below", func(s *scene) { s.Objects = []object{{image.Rect(100, bottom+30, 900, 750), 60}} }, true},
		{"desk's edge below", func(s *scene) { s.Objects = []object{{image.Rect(0, bottom+40, 1000, 750), 70}} }, true},
		{"bright thing above", func(s *scene) { s.Objects = []object{{image.Rect(200, 5, 800, 70), 236}} }, false},
		{"bright thing under the sheet", func(s *scene) { s.Objects = []object{{image.Rect(200, 40, 800, 200), 228}} }, false},
		{"dark things on two sides", func(s *scene) {
			s.Objects = []object{{image.Rect(900, 0, 1000, 750), 60}, {image.Rect(0, bottom+30, 1000, 750), 80}}
		}, true},
		{"shadow over the desk", func(s *scene) {
			s.Shadow, s.ShadowAngle, s.ShadowSoft, s.ShadowAt = 0.28, 19, 0, Point{500, float64(bottom + 40)}
		}, false},
		{"shadow over the sheet", func(s *scene) {
			s.Shadow, s.ShadowAngle, s.ShadowSoft, s.ShadowAt = 0.25, 70, 0, Point{450, 375}
		}, true},
	} {
		if testing.Short() && i%5 != 0 {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := base
			c.edit(&s)
			g := s.render()
			small := downscale(g, 2)
			sh, ok := edgeSheet(g, small, 2)
			if ok && (sh.Cut != [4]bool{} || anyOrder(sh.Corners, want) > 2) {
				t.Errorf("wrong: %v, want %.0f", sh, want)
			}
			if !ok && c.found {
				t.Error("no sheet found")
			}
			if _, bright := brightPage(g, small, 2); !bright {
				if q, page := FindPage(g); page != ok || q != sh.Corners {
					t.Errorf("FindPage: %.0f %v, want %v %v", q, page, sh, ok)
				}
			}
		})
	}
}

// TestFindPageBestOfMany has a sheet with several outlines a few pixels
// apart that all pass: the one that follows the edges best wins.
func TestFindPageBestOfMany(t *testing.T) {
	s := scene{
		W: 800, H: 600, Tilt: 10.1112, Pan: 0.29677, Roll: -0.65302, Fill: 0.761678, ShiftX: 0.0287232, ShiftY: -0.0487594,
		Desk: 171.838, Paper: 243.965, Objects: []object{{image.Rect(23, 177, 200, 277), 202.503}}, Grid: -1,
		Shadow: 0.44386, ShadowAngle: 221.926, ShadowSoft: 800, ShadowAt: Point{436.124, 217.942}, Noise: 2.87604, Seed: 626,
	}
	if q, ok := FindPage(s.render()); !ok || anyOrder(q, s.corners()) > 2 {
		t.Errorf("%.0f %v, want %.0f", q, ok, s.corners())
	}
}

// TestFindPageRandom has random sheets on light desks with clutter against
// them and uneven light.
func TestFindPageRandom(t *testing.T) {
	t.Parallel()
	n, right := 24, 0
	if testing.Short() {
		n = 3
	}
	for i := range n {
		r := rand.New(rand.NewSource(int64(i)))
		s := scene{
			W: 600, H: 450, Seed: int64(i), Noise: 1 + 4*r.Float64(), Fill: 0.5 + 0.25*r.Float64(),
			Tilt: 20*r.Float64() - 10, Pan: 16*r.Float64() - 8, Roll: 12*r.Float64() - 6, Paper: 235, Desk: 175 + 40*r.Float64(),
		}
		want := s.corners()
		x0, x1 := int(min(want[0].X, want[3].X)), int(max(want[1].X, want[2].X))
		y0, y1 := int(min(want[0].Y, want[1].Y)), int(max(want[2].Y, want[3].Y))
		for range 1 + r.Intn(2) {
			gap := r.Intn(40) - 5
			o := [4]image.Rectangle{
				image.Rect(x1+gap, r.Intn(200), 600, 250+r.Intn(250)), image.Rect(0, r.Intn(200), x0-gap, 250+r.Intn(250)),
				image.Rect(r.Intn(250), y1+gap, 350+r.Intn(300), 450), image.Rect(r.Intn(250), 0, 350+r.Intn(300), y0-gap),
			}[r.Intn(4)]
			s.Objects = append(s.Objects, object{o, 50 + 190*r.Float64()})
		}
		fallOff(&s, 0.1+0.35*r.Float64(), 360*r.Float64())
		g := s.render()
		var q Sheet
		ok := false
		if q, ok = edgeSheet(g, g, 1); !ok || q.Cut != [4]bool{} {
			continue
		}
		// The edge of a thing that nearly runs along the paper's can move a
		// side a few pixels.
		if e := anyOrder(q.Corners, want); e > 8 {
			t.Errorf("scene %d: corners off by %.1f px: %.0f, want %.0f", i, e, q.Corners, want)
		} else {
			right++
		}
	}
	if right < n/2 {
		t.Errorf("%d of %d sheets found", right, n)
	}
}

// TestNoFrames checks that a framed picture on a page or wall is no sheet,
// and that a sheet on a mat is one, not the mat.
func TestNoFrames(t *testing.T) {
	t.Parallel()
	for i, roll := range []float64{4, 0, 38} {
		if testing.Short() && i > 0 {
			return
		}
		g := drawTurned(800, 600, roll, 0.2*float64(i%2), 3, 1, func(x, y float64) float64 {
			switch {
			case inBox(x, y, 0, 0, 420, 280):
				return 200
			case inBox(x, y, 0, 0, 500, 360):
				return 90
			}
			return 238
		})
		if q, ok := FindPage(g); ok {
			t.Errorf("roll %v: a frame is taken for a sheet: %.0f", roll, q)
		}
	}
	g := drawTurned(800, 600, 5, 0.3, 3, 1, func(x, y float64) float64 {
		switch {
		case inBox(x, y, 0, 0, 380, 270):
			return 238
		case inBox(x, y, 0, 0, 560, 440):
			return 200
		}
		return 120
	})
	if s, ok := edgeSheet(g, g, 1); !ok || anyOrder(s.Corners, sheetCorners(800, 600, 380, 270, 5)) > 2 {
		t.Errorf("sheet on a mat: %v %v", s, ok)
	}
}

// TestOverlappingSheets: one of the two may be found, not both as one.
func TestOverlappingSheets(t *testing.T) {
	t.Parallel()
	const w, h = 340, 240
	for i, d := range []float64{60, 100, 160} {
		if testing.Short() && i > 0 {
			break
		}
		g := drawTurned(800, 600, 3, 0.3, 3, int64(i), func(x, y float64) float64 {
			switch {
			case inBox(x, y, d/2, d/3, w, h):
				return 238
			case inBox(x, y, -d/2, -d/3, w, h):
				return 230
			}
			return 195
		})
		q, ok := FindPage(g)
		if !ok {
			continue
		}
		if a := polyArea(q[:]); a > 1.05*w*h || a < 0.95*w*h {
			t.Errorf("apart by %v: %.0f with %.2f times a sheet's area", d, q, a/(w*h))
		}
	}
}

// TestCheckSide has one thing wrong with the top side in each case.
func TestCheckSide(t *testing.T) {
	whole := Sheet{Corners: [4]Point{{100, 100}, {700, 100}, {700, 500}, {100, 500}}}
	cut := Sheet{Corners: [4]Point{{100, 100}, {800, 100}, {800, 500}, {100, 500}}, Cut: [4]bool{1: true}}
	paper := func(x, y float64) float64 {
		if y > -200 && x > -300 {
			return 230
		}
		return 190
	}
	for _, c := range []struct {
		name  string
		s     Sheet
		level func(x, y float64) float64
		want  bool
	}{
		{"sheet", whole, paper, true},
		{"cut sheet", cut, paper, true},
		{"edge ends before the cut side", cut, func(x, y float64) float64 {
			if x > 300 {
				return 230
			}
			return paper(x, y)
		}, false},
		{"corner hidden by something bright", whole, func(x, y float64) float64 {
			if x > 220 {
				return 230
			}
			return paper(x, y)
		}, true},
		{"no paper at the corner", whole, func(x, y float64) float64 {
			if x > 220 {
				return 190
			}
			return paper(x, y)
		}, false},
		{"only a line", whole, func(x, y float64) float64 {
			if y < -200 && y > -207 {
				return 60
			}
			return 230
		}, false},
	} {
		g := drawTurned(800, 600, 0, 0, 2, 1, c.level)
		if _, ok := checkSide(g, c.s, 0, 1); ok != c.want {
			t.Errorf("%s: %v, want %v", c.name, ok, c.want)
		}
	}
}

// TestFindSheetNotAcross checks that a sheet running out of the photo on
// two opposite sides gives no outline: two parallel edges are not enough.
func TestFindSheetNotAcross(t *testing.T) {
	g := drawTurned(800, 600, 1, 0.3, 3, 1, func(x, y float64) float64 {
		if math.Abs(y) < 180 {
			return 235
		}
		return 195
	})
	if s, ok := edgeSheet(g, g, 1); ok {
		t.Errorf("edgeSheet: %.0f %v", s.Corners, s.Cut)
	}
	for _, s := range houghOutlines(closeInk(g)) {
		if s.Cut[0] && s.Cut[2] || s.Cut[1] && s.Cut[3] {
			t.Fatalf("outline cut on opposite sides: %v", s)
		}
	}
}

func TestOrderSheet(t *testing.T) {
	want := Sheet{[4]Point{{10, 10}, {90, 12}, {88, 60}, {8, 58}}, [4]bool{false, true, true, false}}
	for k := range 4 {
		var s Sheet
		for i := range 4 {
			s.Corners[(i+k)%4], s.Cut[(i+k)%4] = want.Corners[i], want.Cut[i]
		}
		if got := orderSheet(s); got != want {
			t.Errorf("turned by %d: %v, want %v", k, got, want)
		}
	}
}

// TestRolledSheetTurned checks that rolledSheet leaves sheets turned less
// than rolledMin to edgeSheet.
func TestRolledSheetTurned(t *testing.T) {
	for _, c := range []struct {
		roll float64
		want bool
	}{{12, false}, {30, true}, {45, true}} {
		g := drawTurned(800, 600, c.roll, 0.3, 3, 1, func(x, y float64) float64 {
			if inBox(x, y, 0, 0, 420, 300) {
				return 238
			}
			return 195
		})
		s, ok := rolledSheet(g, g, 1)
		if ok != c.want || ok && anyOrder(s.Corners, sheetCorners(800, 600, 420, 300, c.roll)) > 2 {
			t.Errorf("turned by %v: %.0f %v, want %v", c.roll, s.Corners, ok, c.want)
		}
	}
}

// TestBrightOutlineKept checks that brightPage's outline stays as it is,
// to the bit, unless a whole one is clearly better.
func TestBrightOutlineKept(t *testing.T) {
	t.Parallel()
	for i, c := range []struct {
		name string
		s    scene
		kept bool
	}{
		{"turned 30", scene{Roll: 30, Fill: 0.5}, true},
		{"turned -25", scene{Roll: -25, Fill: 0.5, Tilt: 10}, true},
		{"runs out on the right", scene{ShiftX: 0.2, Tilt: 8, Fill: 0.75}, true},
		{"runs out at the bottom", scene{ShiftY: 0.25, Roll: 5, Tilt: 8, Fill: 0.75}, true},
		{"corner outside", scene{ShiftY: 0.13, Roll: -9, Tilt: 8, Fill: 0.75}, false},
	} {
		if testing.Short() && i%2 != 0 {
			continue
		}
		s := c.s
		s.Noise, s.Seed = 4, 1
		if s.W, s.H = 600, 450; s.Roll*s.Roll > 400 {
			s.W, s.H = 800, 600
		}
		g := s.render()
		old, ok := brightPage(g, g, 1)
		if !ok {
			t.Fatalf("%s: brightPage finds nothing", c.name)
		}
		q, ok := FindPage(g)
		if !ok || c.kept && q != old {
			t.Errorf("%s: %v, want %v", c.name, q, old)
		}
		if want := s.corners(); !c.kept && (anyOrder(old, want) < 4 || anyOrder(q, want) > 2) {
			t.Errorf("%s: %.0f, brightPage's %.0f, want %.0f", c.name, q, old, want)
		}
	}
}

// TestCheckSideRough has a side no clearer than the steps beside it.
func TestCheckSideRough(t *testing.T) {
	s := Sheet{Corners: [4]Point{{100, 100}, {700, 100}, {700, 500}, {100, 500}}}
	for _, noise := range []float64{5, 45} {
		g := drawTurned(800, 600, 0, 0, noise, 2, func(x, y float64) float64 {
			if y > -200 && x > -300 {
				return 130
			}
			return 120
		})
		if c, ok := checkSide(g, s, 0, 1); ok != (noise == 5) || c.contrast < edgeMinStep {
			t.Errorf("noise %v: %v %v", noise, c, ok)
		}
	}
}

// TestCheckOutlineCorners checks that one corner may be hidden, not two.
func TestCheckOutlineCorners(t *testing.T) {
	t.Parallel()
	for n := range 3 {
		g := drawTurned(800, 600, 0, 0, 2, 1, func(x, y float64) float64 {
			if inBox(x, y, 0, 0, 600, 400) || n > 0 && inBox(x, y, 270, -170, 100, 100) || n > 1 && inBox(x, y, -270, 170, 100, 100) {
				return 230
			}
			return 190
		})
		s := Sheet{Corners: [4]Point{{100, 100}, {700, 100}, {700, 500}, {100, 500}}}
		if got := checkOutline(g, closeInk(g), s, 1); got != (n < 2) {
			t.Errorf("%d corners hidden: %v", n, got)
		}
	}
}

// TestDeskInOutline has an outline with desk in it, over a strip or a
// wedge, and the same with a shadow on paper instead, which is all right.
func TestDeskInOutline(t *testing.T) {
	t.Parallel()
	s := Sheet{Corners: [4]Point{{100, 100}, {700, 100}, {700, 500}, {100, 500}}}
	for _, c := range []struct {
		name          string
		edge          func(x, y float64) bool // whether (x, y) is past the edge
		inside, split bool
	}{
		{"strip", func(x, y float64) bool { return x > 200 }, false, true},
		{"slanted strip", func(x, y float64) bool { return x > 200+y/5 }, false, true},
		{"wedge by the side", func(x, y float64) bool { return x > 320-(y+200)/8 }, true, false},
	} {
		for _, shadow := range []bool{false, true} {
			g := drawTurned(800, 600, 0, 0, 2, 1, func(x, y float64) float64 {
				paper := inBox(x, y, 0, 0, 600, 400)
				switch past := c.edge(x, y); {
				case paper && past:
					return 190
				case shadow && past:
					return 150
				case paper:
					return 235
				case !shadow && x > 300 && math.Abs(y) < 200:
					return 60
				}
				return 190
			})
			inside := false
			for i := range 4 {
				inside = inside || deskInside(closeInk(g), s, i, 1, 40)
			}
			if want := c.inside && !shadow; inside != want {
				t.Errorf("%s, shadow %v: deskInside %v, want %v", c.name, shadow, inside, want)
			}
			if checkOutline(g, closeInk(g), s, 1) && !shadow {
				t.Errorf("%s: passes checkOutline", c.name)
			}
			if c.inside {
				continue
			}
			if split := splitAcross(g, s, [4]float64{45, 45, 45, 45}, 45); split != (c.split && !shadow) {
				t.Errorf("%s, shadow %v: splitAcross %v", c.name, shadow, split)
			}
		}
	}
}

// TestSheetCutOrigin checks the cut sides of a sheet found by its
// brightness in a SubImage, where the photo's edge is not at 0, and in a
// small photo, where a sheet close to the edge is still whole.
func TestSheetCutOrigin(t *testing.T) {
	box := func(w, h int, r image.Rectangle) *image.Gray {
		g := image.NewGray(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				g.Pix[y*w+x] = 60
				if image.Pt(x, y).In(r) {
					g.Pix[y*w+x] = 230
				}
			}
		}
		return g
	}
	for _, c := range []struct {
		name string
		g    *image.Gray
		cut  [4]bool
	}{
		{"cut on the right", box(400, 300, image.Rect(60, 50, 400, 250)), [4]bool{1: true}},
		{"cut at the top", box(400, 300, image.Rect(60, 0, 340, 200)), [4]bool{0: true}},
		{"small, 6 px off the edge", box(200, 150, image.Rect(6, 25, 170, 125)), [4]bool{}},
	} {
		for _, at := range []image.Point{{}, {500, 300}, {-1000, -200}} {
			g := &image.Gray{Pix: c.g.Pix, Stride: c.g.Stride, Rect: c.g.Rect.Add(at)}
			s, ok := FindSheet(g)
			if !ok || s.Cut != c.cut {
				t.Errorf("%s, origin %v: %v %v, want sides %v cut", c.name, at, s, ok, c.cut)
			}
			if !slices.ContainsFunc(s.Corners[:], func(p Point) bool { return p.X > float64(at.X)+150 }) {
				t.Errorf("%s, origin %v: corners %v are not in the photo's coordinates", c.name, at, s.Corners)
			}
		}
	}
}
