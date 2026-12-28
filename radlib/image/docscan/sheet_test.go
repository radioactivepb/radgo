package docscan

import (
	"image"
	"math"
	"testing"
)

// anyOrder is cornerErr whichever corner q starts with.
func anyOrder(q, want [4]Point) float64 {
	e := math.Inf(1)
	for k := range 4 {
		e = math.Min(e, cornerErr([4]Point{q[k], q[(k+1)%4], q[(k+2)%4], q[(k+3)%4]}, want))
	}
	return e
}

// fallOff makes the light fall off by the share by towards one side of
// the photo.
func fallOff(s *scene, by, angle float64) {
	s.Shadow, s.ShadowAngle, s.ShadowSoft = by, angle, float64(s.W)
	s.ShadowAt = Point{float64(s.W) / 2, float64(s.H) / 2}
}

// TestFindPageHard has sheets that no one level of brightness separates
// from the desk, or whose corners brightPage cuts off (#237).
func TestFindPageHard(t *testing.T) {
	base := scene{W: 1000, H: 750, Tilt: 12, Pan: 4, Noise: 4, Seed: 1}
	for _, c := range []struct {
		name string
		edit func(*scene)
		// bright is whether brightPage alone gives an outline.
		bright bool
	}{
		{"light desk", func(s *scene) { s.Desk = 205; fallOff(s, 0.35, 90) }, false},
		{"light desk, dim", func(s *scene) { s.Desk, s.Paper, s.Noise = 105, 120, 3; fallOff(s, 0.3, 20) }, false},
		{"grey desk, dark corner", func(s *scene) { s.Desk = 170; fallOff(s, 0.6, 45) }, false},
		{"clutter", func(s *scene) {
			s.Desk = 150
			s.Objects = []object{
				{image.Rect(0, 0, 200, 190), 225}, {image.Rect(700, 60, 1000, 150), 230},
				{image.Rect(780, 300, 930, 450), 215}, {image.Rect(380, 600, 500, 750), 235},
			}
			fallOff(s, 0.3, 90)
		}, false},
		{"turned 40", func(s *scene) { s.Roll, s.Fill, s.W, s.H = 40, 0.5, 800, 600 }, false},
		{"turned 45", func(s *scene) { s.Roll, s.Fill, s.Desk = 45, 0.5, 200 }, false},
		{"turned -44, uneven light", func(s *scene) { s.Roll, s.Fill, s.Desk = -44, 0.5, 190; fallOff(s, 0.35, 90) }, false},
		{"turned 42, wide", func(s *scene) { s.SheetW, s.SheetH, s.Roll, s.Fill, s.W, s.H = 431.8, 279.4, 42, 0.5, 800, 600 }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := base
			c.edit(&s)
			g, want := s.render(), s.corners()
			f := (s.W + workSide - 1) / workSide
			old, bright := brightPage(g, downscale(g, f), f)
			if bright != c.bright || bright && anyOrder(old, want) < 4 {
				t.Errorf("brightPage alone: %v, %.1f px off; the case tests nothing new", bright, anyOrder(old, want))
			}
			if b, ok := FindBrightPage(g); ok != bright || bright && b != old {
				t.Errorf("FindBrightPage: %v %v, want %v %v", b, ok, old, bright)
			}
			q, ok := FindPage(g)
			if !ok {
				t.Fatal("no page found")
			}
			if e := anyOrder(q, want); e > 1.5 {
				t.Errorf("corners off by %.1f px", e)
			}
			if o := orderQuad(q); !bright && o != q {
				t.Errorf("corners %.0f do not start at the top-left", q)
			}
			if sh, ok := FindSheet(g); !ok || sh.Corners != q || sh.Cut != [4]bool{} {
				t.Errorf("FindSheet: %v %v, want FindPage's %v with no side cut", sh, ok, q)
			}
		})
	}
}

// TestFindSheetCut checks sheets that run out of the photo.
func TestFindSheetCut(t *testing.T) {
	for _, c := range []struct {
		name string
		s    scene
		cut  [4]bool
		// page is whether FindPage gives the outline too, as it does on a
		// dark desk.
		page bool
	}{
		{"right", scene{Desk: 200, ShiftX: 0.22, Grid: -1}, [4]bool{1: true}, false},
		{"top", scene{Desk: 200, ShiftY: -0.25}, [4]bool{0: true}, false},
		{"bottom and left", scene{Desk: 195, ShiftX: -0.15, ShiftY: 0.2, Roll: 3}, [4]bool{2: true, 3: true}, false},
		{"right, dark desk", scene{ShiftX: 0.22}, [4]bool{1: true}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := c.s
			s.W, s.H, s.Tilt, s.Noise, s.Seed, s.Fill = 1000, 750, 8, 4, 1, 0.8
			if !c.page {
				fallOff(&s, 0.35, 90)
			}
			_, g := embed(s.render(), image.Pt(30, 20))
			q, page := FindPage(g)
			sh, ok := FindSheet(g)
			if !ok || sh.Cut != c.cut {
				t.Fatalf("FindSheet: %v %v, want sides %v cut", sh, ok, c.cut)
			}
			if page != c.page || page && q != sh.Corners {
				t.Errorf("FindPage: %v %v, want %v", q, page, c.page)
			}
			// The corners are where the sheet's sides meet the photo's edge.
			var lines [4]line
			want := s.corners()
			for i := range lines {
				sd, _ := sideOf(want, i)
				lines[i] = line{sd.a.X, sd.a.Y, sd.ux, sd.uy}
				if c.cut[i] {
					lines[i] = [4]line{{0, 0, 1, 0}, {1000, 0, 0, 1}, {0, 750, 1, 0}, {0, 0, 0, 1}}[i]
				}
			}
			want, _ = joinSides(lines, want, math.Inf(1))
			for i := range want {
				want[i].X += 30
				want[i].Y += 20
			}
			if e := cornerErr(sh.Corners, want); e > 3 {
				t.Errorf("corners off by %.1f px: %.0f, want %.0f", e, sh.Corners, want)
			}
			res, err := Process(g, &Options{NoDeskew: true})
			if err != nil {
				t.Fatal(err)
			}
			if res.PageFound != c.page {
				t.Errorf("Process: PageFound %v, want %v as FindPage", res.PageFound, c.page)
			}
		})
	}
}

func TestFindSheetBadInput(t *testing.T) {
	for _, g := range []*image.Gray{
		nil, {}, {Rect: image.Rect(0, 0, 1<<14, 1<<14)},
		{Rect: image.Rect(0, 0, 100, 100), Stride: 100, Pix: make([]uint8, 50)},
	} {
		if s, ok := FindSheet(g); ok || s != (Sheet{}) {
			t.Errorf("FindSheet of a bad image: %v %v", s, ok)
		}
		if q, ok := FindBrightPage(g); ok || q != ([4]Point{}) {
			t.Errorf("FindBrightPage of a bad image: %v %v", q, ok)
		}
	}
	if q, ok := FindBrightPage(image.NewGray(image.Rect(0, 0, 2000, 10))); ok || q != ([4]Point{}) {
		t.Errorf("FindBrightPage of a strip: %v %v", q, ok)
	}
}

// TestFindBrightPage: a sheet on a dark desk gives FindPage's corners, for
// a part of a larger image too.
func TestFindBrightPage(t *testing.T) {
	s := scene{W: 1000, H: 750, Tilt: 12, Pan: 4, Noise: 4, Seed: 1}
	_, g := embed(s.render(), image.Pt(30, 20))
	want, ok := FindPage(g)
	if !ok {
		t.Fatal("no page found")
	}
	q, ok := FindBrightPage(g)
	if !ok || q != want {
		t.Errorf("%v %v, want %v", q, ok, want)
	}
	c := s.corners()
	for i := range c {
		c[i].X += 30
		c[i].Y += 20
	}
	if e := cornerErr(q, c); e > 1.5 {
		t.Errorf("corners off by %.1f px", e)
	}
}

// TestSplitAcross checks that two sheets side by side are not one, and
// that ink and a fold do not split a sheet.
func TestSplitAcross(t *testing.T) {
	q := [4]Point{{100, 100}, {700, 100}, {700, 500}, {100, 500}}
	for _, c := range []struct {
		name string
		at   func(x, y float64) float64 // from the photo's middle
		want bool
	}{
		{"gap", func(x, y float64) float64 {
			if math.Abs(x-60) < 5 {
				return 180
			}
			return 235
		}, true},
		{"gap across", func(x, y float64) float64 {
			if math.Abs(y+30) < 12 {
				return 180
			}
			return 235
		}, true},
		{"ink", func(x, y float64) float64 {
			if (math.Abs(x) < 6 || math.Abs(y) < 6) && inBox(x, y, 0, 0, 570, 370) {
				return 30
			}
			return 235
		}, false},
		{"fold", func(x, y float64) float64 { return 235 - 18*math.Exp(-math.Abs(x)/4) }, false},
	} {
		g := drawTurned(800, 600, 0, 0.3, 3, 1, func(x, y float64) float64 {
			if !inBox(x, y, 0, 0, 600, 400) {
				return 180
			}
			return c.at(x, y)
		})
		if got := splitAcross(g, Sheet{Corners: q}, [4]float64{50, 50, 50, 50}, 50); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		// One of two sheets is all right, not both as one.
		if s, ok := edgeSheet(g, g, 1); (ok && cornerErr(s.Corners, q) < 5) == c.want {
			t.Errorf("%s: edgeSheet: %v %v", c.name, s, ok)
		}
	}
}

// TestFindPageFloor has a bright floor past a thin strip of desk: it
// merges with the sheet, and brightPage's outline goes down to the
// photo's edge.
func TestFindPageFloor(t *testing.T) {
	s := scene{W: 1000, H: 750, Fill: 0.8, ShiftY: -0.05, Noise: 4, Seed: 1}
	want := s.corners()
	y := int(want[2].Y)
	s.Objects = []object{{image.Rect(100, y+40, 900, 750), 235}, {image.Rect(100, y+7, 420, 750), 235}}
	g := s.render()
	if q, ok := brightPage(g, downscale(g, 2), 2); !ok || cornerErr(q, want) < 50 {
		t.Errorf("brightPage alone: %.0f %v; the case tests nothing new", q, ok)
	}
	if q, ok := FindPage(g); !ok || cornerErr(q, want) > 1.5 {
		t.Errorf("FindPage: %.0f %v, want %.0f", q, ok, want)
	}
}
