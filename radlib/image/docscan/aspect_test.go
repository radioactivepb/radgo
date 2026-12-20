package docscan

import (
	"math"
	"math/rand"
	"testing"
)

// TestAspectOneAxisTilt is issue #78: a sheet tilted about one axis (the
// usual photo from the edge of a desk) has one pair of sides parallel in
// the photo, so the focal length cannot be solved from the corners. The
// aspect must still come out right, and stay stable under small corner
// errors near that case.
func TestAspectOneAxisTilt(t *testing.T) {
	cases := []struct{ tilt, pan, roll float64 }{
		{20, 0, 0}, {35, 0, 0}, {45, 0, 0}, {0, 20, 0}, {10, 0, 20},
		{15, -5, -3}, {25, 10, 6}, // both axes: focal length solvable
	}
	const W, H = 2000, 1500
	for _, c := range cases {
		s := scene{W: W, H: H, Tilt: c.tilt, Pan: c.pan, Roll: c.roll}
		s.defaults()
		want := s.SheetW / s.SheetH
		q := s.corners()
		a := estimateAspect(q, W, H, focalPixels(DefaultFocalLength35mm, W, H))
		if e := a/want - 1; math.Abs(e) > 0.01 {
			t.Errorf("tilt %v pan %v roll %v: aspect %.4f, want %.4f (%+.1f%%)", c.tilt, c.pan, c.roll, a, want, 100*e)
		}
		rng := rand.New(rand.NewSource(1))
		worst := 0.0
		for k := 0; k < 100; k++ {
			p := q
			for i := range p {
				p[i].X += 0.5 * rng.NormFloat64()
				p[i].Y += 0.5 * rng.NormFloat64()
			}
			a := estimateAspect(p, W, H, focalPixels(DefaultFocalLength35mm, W, H))
			worst = math.Max(worst, math.Abs(a/want-1))
		}
		if worst > 0.02 {
			t.Errorf("tilt %v pan %v roll %v: aspect off by up to %.1f%% with 0.5 px corner noise", c.tilt, c.pan, c.roll, 100*worst)
		}
	}
}

// TestAspectProcess checks Process end to end on a rendered photo with
// one-axis tilt, and that FocalLength35mm is used.
func TestAspectProcess(t *testing.T) {
	for _, f35 := range []float64{0, 50} {
		s := scene{W: 1000, H: 750, Tilt: 30, Fill: 0.6, Seed: 1, Noise: 2}
		if f35 > 0 {
			s.Focal = focalPixels(f35, 1000, 750)
		}
		s.defaults()
		want := s.SheetW / s.SheetH
		res, err := Process(s.render(), &Options{FocalLength35mm: f35, NoDeskew: true})
		if err != nil {
			t.Fatal(err)
		}
		if !res.PageFound {
			t.Fatalf("f35 %v: no page found", f35)
		}
		if e := cornerErr(res.Corners, s.corners()); e > 3 {
			t.Errorf("f35 %v: corners off by %.1f px", f35, e)
		}
		if e := res.MeasuredAspect/want - 1; math.Abs(e) > 0.02 {
			t.Errorf("f35 %v: MeasuredAspect %.4f, want %.4f (%+.1f%%)", f35, res.MeasuredAspect, want, 100*e)
		}
	}
}
