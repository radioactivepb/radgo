package docscan

import (
	"fmt"
	"image"
	"testing"
)

// TestFindPageNoWrongOutline is issue #77: a near-white object touching
// the sheet merged with it, and a shadow across the sheet left only the
// lit part, and FindPage returned those wrong outlines as found. Each
// case must give the true outline or, where marked, at least no page.
func TestFindPageNoWrongOutline(t *testing.T) {
	base := scene{W: 1000, H: 750, Tilt: 15, Pan: -5, Roll: -3, ShiftX: 0.02, Noise: 4, Seed: 3}
	q := base.corners()
	right := int(q[1].X)
	type tc struct {
		name    string
		s       scene
		mayFail bool // no page is acceptable
	}
	var cases []tc
	add := func(name string, mayFail bool, edit func(*scene)) {
		s := base
		edit(&s)
		cases = append(cases, tc{name, s, mayFail})
	}
	add("plain", false, func(s *scene) {})
	for _, r := range []image.Rectangle{
		image.Rect(right-40, 250, right+150, 500),
		image.Rect(400, int(q[2].Y)-30, 750, 750),
	} {
		add("object 200 at "+r.String(), false, func(s *scene) { s.Objects = []object{{r, 200}} })
		add("object 215 at "+r.String(), true, func(s *scene) { s.Objects = []object{{r, 215}} })
		add("object 170 at "+r.String(), false, func(s *scene) { s.Objects = []object{{r, 170}} })
	}
	for _, soft := range []float64{0, 3, 75} {
		add(fmt.Sprintf("shadow with a %v px edge", soft), false, func(s *scene) {
			s.Shadow, s.ShadowAngle, s.ShadowSoft, s.ShadowAt = 0.4, 70, soft, Point{440, 375}
		})
	}
	for _, c := range cases {
		p, ok := FindPage(c.s.render())
		switch e := cornerErr(p, q); {
		case !ok && !c.mayFail:
			t.Errorf("%s: no page found", c.name)
		case ok && e > 3:
			t.Errorf("%s: wrong outline returned as found, corners off by %.0f px", c.name, e)
		}
	}
}

// TestCheckSides checks the outline test on its own: the true outline
// passes, and outlines with a side across the paper or along a soft
// shadow edge fail.
func TestCheckSides(t *testing.T) {
	s := scene{W: 800, H: 600, Tilt: 10, Noise: 3, Seed: 1}
	q := s.corners()
	g := s.render()
	if ok, _ := checkSides(g, q); !ok {
		t.Error("true outline fails")
	}
	// Move the right side halfway in: it now crosses paper.
	bad := q
	bad[1].X = (q[0].X + q[1].X) / 2
	bad[2].X = (q[3].X + q[2].X) / 2
	if ok, _ := checkSides(g, bad); ok {
		t.Error("outline with a side across the paper passes")
	}
	// A soft shadow over the left half: the outline of the lit right
	// half, whose left side follows the shadow's edge, must fail.
	s.Shadow, s.ShadowAngle, s.ShadowSoft, s.ShadowAt = 0.4, 90, 60, Point{400, 300}
	g = s.render()
	at := func(a, b Point, x float64) Point { // point of segment ab at x
		return Point{x, a.Y + (b.Y-a.Y)*(x-a.X)/(b.X-a.X)}
	}
	lit := [4]Point{at(q[0], q[1], 400), q[1], q[2], at(q[3], q[2], 400)}
	if ok, _ := checkSides(g, lit); ok {
		t.Error("outline along a soft shadow edge passes")
	}
}
