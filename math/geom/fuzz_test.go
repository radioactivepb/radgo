package geom

import (
	"encoding/binary"
	"math"
	"testing"
)

// geomFuzzFloats decodes b as float64 values, mapping some bit patterns
// to small integers so that degenerate (equal, collinear) inputs are
// common.
func geomFuzzFloats(b []byte) []float64 {
	var out []float64
	for len(b) > 0 {
		if b[0] < 0x80 || len(b) < 9 {
			out = append(out, float64(int(b[0]%16)-8))
			b = b[1:]
			continue
		}
		out = append(out, math.Float64frombits(binary.LittleEndian.Uint64(b[1:9])))
		b = b[9:]
	}
	return out
}

func geomFuzzPoints(b []byte) []Point {
	f := geomFuzzFloats(b)
	pts := make([]Point, len(f)/2)
	for i := range pts {
		pts[i] = Point{f[2*i], f[2*i+1]}
	}
	return pts
}

func FuzzSegmentIntersect(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8})
	f.Add([]byte{0, 0, 4, 4, 0, 4, 4, 0})
	f.Add([]byte{0, 0, 4, 0, 2, 0, 6, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		p := geomFuzzPoints(data)
		if len(p) < 4 {
			return
		}
		s, o := Segment{p[0], p[1]}, Segment{p[2], p[3]}
		got := s.Intersect(o)
		finite := p[0].IsFinite() && p[1].IsFinite() && p[2].IsFinite() && p[3].IsFinite()
		if !finite {
			if got.Kind != NoIntersection {
				t.Fatal("non-finite input intersects")
			}
			return
		}
		if (got.Kind != NoIntersection) != geomBruteMeet(s, o) {
			t.Fatalf("%v × %v: kind %d disagrees with exact test", s, o, got.Kind)
		}
		if got.Kind == OverlapIntersection && (!s.Contains(got.P) || !s.Contains(got.Q) || !o.Contains(got.P) || !o.Contains(got.Q)) {
			t.Fatalf("overlap ends not on both segments: %+v", got)
		}
		if got.T < 0 || got.T > 1 || got.U < 0 || got.U > 1 {
			t.Fatalf("parameters out of range: %+v", got)
		}
	})
}

// FuzzShapes runs the polygon, curve and simplification functions on
// arbitrary input, checking that they do not panic or run away and that
// a few invariants hold.
func FuzzShapes(f *testing.F) {
	f.Add([]byte{0, 0, 10, 0, 10, 10, 0, 10, 5, 5, 3})
	f.Add([]byte{0x80, 0, 0, 0, 0, 0, 0, 0xf8, 0x7f, 1, 2, 3, 4, 5, 6, 7, 8})
	f.Fuzz(func(t *testing.T, data []byte) {
		pts := geomFuzzPoints(data)
		if len(pts) > 2000 {
			pts = pts[:2000]
		}
		ring := Ring(pts)
		_ = ring.Area()
		_, _ = ring.Centroid()
		_ = ring.Orientation()
		for _, p := range pts[:min(len(pts), 8)] {
			if loc := ring.Locate(p); p.IsFinite() && ringFinite(ring) && loc != Boundary {
				t.Fatalf("vertex %v of ring not on its boundary: %v", p, loc)
			}
		}
		h := ConvexHull(pts)
		for _, p := range pts {
			if p.IsFinite() && len(h) >= 3 && h.Locate(p) == Outside {
				t.Fatalf("point %v outside hull %v", p, h)
			}
		}
		lim := &SimplifyOptions{Limits: Limits{MaxWork: 1 << 16}}
		if out, err := SimplifyDP(pts, 1, lim); err == nil && len(pts) >= 2 && (out[0] != pts[0] || out[len(out)-1] != pts[len(pts)-1]) {
			t.Fatal("DP lost an end")
		}
		lim.Closed = true
		_, _ = SimplifyVW(pts, 1, lim)
		_ = Polygon{Outer: ring}.Normalize()
		if len(pts) >= 4 {
			c := CubicBez{pts[0], pts[1], pts[2], pts[3]}
			q := QuadBez{pts[0], pts[1], pts[2]}
			_ = c.Bounds()
			_ = q.Bounds()
			if n := len(c.Flatten(1e-300, nil)); n > DefaultMaxFlattenSegments {
				t.Fatal("too many segments")
			}
			_, _ = c.Nearest(pts[3], 0)
			_, _ = q.Nearest(pts[3])
			_ = c.IntersectLine(Line{pts[2], pts[3]})
			_ = q.IntersectSegment(Segment{pts[0], pts[3]})
			_ = c.Inflections()
			_ = c.Length(0)
			_ = q.Length(0)
			_ = c.Tangent(0.5)
			if len(pts) >= 6 {
				a := Arc{Center: pts[0], Rx: pts[1].X, Ry: pts[1].Y, Rotation: pts[2].X, Start: pts[2].Y, Sweep: pts[3].X}
				_ = a.Bounds()
				if n := len(a.Flatten(pts[3].Y, nil)); n > DefaultMaxFlattenSegments {
					t.Fatal("too many arc segments")
				}
				if n := len(a.Cubics(pts[4].X, nil)); n > DefaultMaxFlattenSegments {
					t.Fatal("too many arc cubics")
				}
				_, _ = a.Transform(Affine{pts[4].X, pts[4].Y, pts[5].X, pts[5].Y, 0, 0})
				_ = a.Length(1e-6)
				_, _ = (SVGArc{From: pts[0], To: pts[1], Rx: pts[2].X, Ry: pts[2].Y, Rotation: pts[3].X, Large: true}).Center()
				_, _ = ArcFromBulge(pts[4], pts[5], pts[3].Y)
				_, _, _ = CircleThrough(pts[0], pts[1], pts[2])
			}
		}
	})
}

func ringFinite(r Ring) bool {
	for _, p := range r {
		if !p.IsFinite() {
			return false
		}
	}
	return true
}
