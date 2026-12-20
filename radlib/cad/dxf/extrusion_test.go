package dxf

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/cad/drawing"
	"git.radon.win/radon/radlib-go/v2/cad/internal/arcsweep"
)

// readEntities reads one ENTITIES section made of the given entity
// bodies (each starting with its "  0\nTYPE\n" line).
func readEntities(t *testing.T, ents ...string) []drawing.Entity {
	t.Helper()
	src := "  0\nSECTION\n  2\nENTITIES\n" + strings.Join(ents, "") + "  0\nENDSEC\n  0\nEOF\n"
	d, err := Read(strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	return d.Entities
}

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(b)) }

func nearPt(a, b drawing.Point) bool { return near(a.X, b.X) && near(a.Y, b.Y) }

const negZ = "210\n0\n220\n0\n230\n-1\n"

// Issue #75: the example from the issue. An ARC at OCS centre (-3,0),
// 0 to 90 degrees, extrusion (0,0,-1) is the world arc at (3,0) from 90
// to 180 degrees.
func TestExtrusionMirroredArc(t *testing.T) {
	es := readEntities(t, "  0\nARC\n 10\n-3\n 20\n0\n 30\n0\n 40\n1\n 50\n0\n 51\n90\n"+negZ)
	a, ok := es[0].(*drawing.Arc)
	if !ok {
		t.Fatalf("got %T", es[0])
	}
	if a.Center != (drawing.Point{X: 3}) || a.Radius != 1 || a.StartAngle != 90 || a.EndAngle != 180 {
		t.Errorf("got %+v", *a)
	}
}

func TestExtrusionMirroredCircle(t *testing.T) {
	es := readEntities(t, "  0\nCIRCLE\n 10\n-3\n 20\n2\n 30\n5\n 40\n1.5\n"+negZ)
	c, ok := es[0].(*drawing.Circle)
	if !ok {
		t.Fatalf("got %T", es[0])
	}
	if c.Center != (drawing.Point{X: 3, Y: 2}) || c.Radius != 1.5 {
		t.Errorf("got %+v", *c)
	}
}

func TestExtrusionMirroredLWPolyline(t *testing.T) {
	// A half circle bulge from (0,0) to (2,0) in OCS that bulges to OCS
	// -y (positive bulge: counterclockwise about the extrusion). In the
	// world it runs from (0,0) to (-2,0) and still bulges to -y, which
	// is clockwise seen from +Z: bulge -1.
	es := readEntities(t, "  0\nLWPOLYLINE\n 90\n2\n 70\n0\n 38\n7\n 10\n0\n 20\n0\n 42\n1\n 10\n2\n 20\n0\n"+negZ)
	pl, ok := es[0].(*drawing.Polyline)
	if !ok {
		t.Fatalf("got %T", es[0])
	}
	want := []drawing.Vertex{{P: drawing.Point{X: 0}, Bulge: -1}, {P: drawing.Point{X: -2}}}
	if len(pl.Vertices) != 2 {
		t.Fatalf("got %+v", pl.Vertices)
	}
	for i, v := range pl.Vertices {
		if !nearPt(v.P, want[i].P) || v.Bulge != want[i].Bulge {
			t.Errorf("vertex %d: got %+v, want %+v", i, v, want[i])
		}
	}
}

// The ELLIPSE from the issue comment: centre and major axis are world
// coordinates, but the minor axis is extrusion x major, so (0,0,-1)
// turns the parameters the other way.
func TestExtrusionMirroredEllipse(t *testing.T) {
	es := readEntities(t, "  0\nELLIPSE\n 10\n0\n 20\n0\n 30\n0\n 11\n4\n 21\n0\n 31\n0\n"+negZ+" 40\n0.5\n 41\n0\n 42\n1.5707963267948966\n")
	e, ok := es[0].(*drawing.Ellipse)
	if !ok {
		t.Fatalf("got %T", es[0])
	}
	ends := []drawing.Point{ellipsePoint(e, e.StartParam), ellipsePoint(e, e.EndParam)}
	// The arc runs from (4,0) clockwise to (0,-2); read counterclockwise
	// it is (0,-2) to (4,0).
	if !nearPt(ends[0], drawing.Point{Y: -2}) || !nearPt(ends[1], drawing.Point{X: 4}) {
		t.Errorf("got %+v, ends %v", *e, ends)
	}
	// Full ellipses stay full.
	es = readEntities(t, "  0\nELLIPSE\n 10\n0\n 20\n0\n 11\n4\n 21\n0\n"+negZ+" 40\n0.5\n 41\n0\n 42\n6.283185307179586\n")
	e = es[0].(*drawing.Ellipse)
	if e.EndParam-e.StartParam < 2*math.Pi-1e-12 {
		t.Errorf("full ellipse: got %+v", *e)
	}
}

func TestExtrusionMirroredTextAndHatch(t *testing.T) {
	es := readEntities(t,
		"  0\nTEXT\n 10\n1\n 20\n2\n 30\n0\n 40\n1\n  1\nA\n 50\n30\n 72\n1\n 11\n5\n 21\n2\n 31\n0\n"+negZ,
		"  0\nHATCH\n 10\n0\n 20\n0\n 30\n0\n"+negZ+"  2\nSOLID\n 70\n1\n 71\n0\n 91\n1\n 92\n2\n 72\n1\n 73\n1\n 93\n3\n 10\n0\n 20\n0\n 42\n0.5\n 10\n1\n 20\n0\n 10\n1\n 20\n1\n 97\n0\n 75\n0\n 76\n1\n 98\n0\n")
	tx := es[0].(*drawing.Text)
	// MIRRTEXT=0 form: readable glyphs at -a, centred text keeps its
	// point.
	if tx.Insert != (drawing.Point{X: -1, Y: 2}) || tx.Align != (drawing.Point{X: -5, Y: 2}) || tx.Rotation != -30 || tx.HAlign != drawing.AlignCenter {
		t.Errorf("text: got %+v", *tx)
	}
	h := es[1].(*drawing.Hatch)
	want := []drawing.Vertex{{P: drawing.Point{X: 0}, Bulge: -0.5}, {P: drawing.Point{X: -1}}, {P: drawing.Point{X: -1, Y: 1}}}
	if len(h.Loops) != 1 || len(h.Loops[0]) != 3 {
		t.Fatalf("hatch: got %+v", h.Loops)
	}
	for i, v := range h.Loops[0] {
		if !nearPt(v.P, want[i].P) || v.Bulge != want[i].Bulge {
			t.Errorf("hatch vertex %d: got %+v, want %+v", i, v, want[i])
		}
	}
}

// Entities without an extrusion, or with (0,0,1), read as before.
func TestExtrusionDefault(t *testing.T) {
	for _, ext := range []string{"", "210\n0\n220\n0\n230\n1\n", "230\n2.5\n"} {
		es := readEntities(t, "  0\nARC\n 10\n-3\n 20\n1\n 40\n1\n 50\n10\n 51\n90\n"+ext)
		a := es[0].(*drawing.Arc)
		if a.Center != (drawing.Point{X: -3, Y: 1}) || a.Radius != 1 || a.StartAngle != 10 || a.EndAngle != 90 {
			t.Errorf("%q: got %+v", ext, *a)
		}
	}
}

// ocsToWorld is the arbitrary axis algorithm of the DXF Reference
// ("Object Coordinate Systems (OCS)"), written out independently of the
// reader for the tests: it maps an OCS point to world x and y.
func ocsToWorld(n [3]float64, p [3]float64) drawing.Point {
	l := math.Sqrt(n[0]*n[0] + n[1]*n[1] + n[2]*n[2])
	n = [3]float64{n[0] / l, n[1] / l, n[2] / l}
	cross := func(a, b [3]float64) [3]float64 {
		return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
	}
	unit := func(a [3]float64) [3]float64 {
		l := math.Sqrt(a[0]*a[0] + a[1]*a[1] + a[2]*a[2])
		return [3]float64{a[0] / l, a[1] / l, a[2] / l}
	}
	var ax [3]float64
	if math.Abs(n[0]) < 1.0/64 && math.Abs(n[1]) < 1.0/64 {
		ax = unit(cross([3]float64{0, 1, 0}, n))
	} else {
		ax = unit(cross([3]float64{0, 0, 1}, n))
	}
	ay := unit(cross(n, ax))
	return drawing.Point{
		X: p[0]*ax[0] + p[1]*ay[0] + p[2]*n[0],
		Y: p[0]*ax[1] + p[1]*ay[1] + p[2]*n[1],
	}
}

func ellipsePoint(e *drawing.Ellipse, t float64) drawing.Point {
	mx, my := -e.MajorAxis.Y*e.Ratio, e.MajorAxis.X*e.Ratio
	c, s := math.Cos(t), math.Sin(t)
	return drawing.Point{X: e.Center.X + e.MajorAxis.X*c + mx*s, Y: e.Center.Y + e.MajorAxis.Y*c + my*s}
}

// onEllipse reports how far p is from e's curve: the smallest distance
// to a point at a sampled parameter, refined.
func ellipseDist(e *drawing.Ellipse, p drawing.Point) float64 {
	best, bt := math.Inf(1), 0.0
	for i := 0; i < 3600; i++ {
		t := 2 * math.Pi * float64(i) / 3600
		q := ellipsePoint(e, t)
		if d := math.Hypot(q.X-p.X, q.Y-p.Y); d < best {
			best, bt = d, t
		}
	}
	for step := 2 * math.Pi / 3600; step > 1e-15; step /= 2 {
		for _, t := range []float64{bt - step, bt + step} {
			q := ellipsePoint(e, t)
			if d := math.Hypot(q.X-p.X, q.Y-p.Y); d < best {
				best, bt = d, t
			}
		}
	}
	return best
}

// Tilted extrusions: a circle or arc in a plane that is not parallel to
// XY reads as its projection on XY, an ellipse. Checked against points
// taken from the OCS circle by ocsToWorld.
func TestExtrusionTiltedArc(t *testing.T) {
	for _, n := range [][3]float64{{0, 0.6, 0.8}, {0.3, -0.2, -0.9}, {0.01, 0.005, 1}, {1, 1, 1}, {-0.5, 0.1, -0.2}} {
		cx, cy, cz, r := 1.5, -2.0, 3.0, 2.0
		for _, arc := range [][2]float64{{0, 360}, {30, 120}, {300, 45}, {-20, 200}} {
			kind := "ARC"
			body := fmt.Sprintf(" 10\n%v\n 20\n%v\n 30\n%v\n 40\n%v\n210\n%v\n220\n%v\n230\n%v\n", cx, cy, cz, r, n[0], n[1], n[2])
			if arc[1] == 360 {
				kind = "CIRCLE"
			} else {
				body += fmt.Sprintf(" 50\n%v\n 51\n%v\n", arc[0], arc[1])
			}
			es := readEntities(t, "  0\n"+kind+"\n"+body)
			if len(es) != 1 {
				t.Fatalf("%v %v: got %d entities", n, arc, len(es))
			}
			e, ok := es[0].(*drawing.Ellipse)
			if !ok {
				t.Fatalf("%v %v: got %T", n, arc, es[0])
			}
			at := func(deg float64) drawing.Point {
				s, c := math.Sincos(deg * math.Pi / 180)
				return ocsToWorld(n, [3]float64{cx + r*c, cy + r*s, cz})
			}
			for deg := 0.0; deg < 360; deg += 7.5 {
				if d := ellipseDist(e, at(deg)); d > 1e-9 {
					t.Errorf("%v %v: point at %v degrees is %g off the ellipse %+v", n, arc, deg, d, *e)
				}
			}
			if kind == "CIRCLE" {
				if e.EndParam-e.StartParam < 2*math.Pi-1e-12 {
					t.Errorf("%v: circle is not a full ellipse: %+v", n, *e)
				}
				continue
			}
			// The ends, and a point in the middle of the sweep, match.
			sweep := arc[1] - arc[0]
			if sweep < 0 {
				sweep += 360
			}
			ps := []drawing.Point{ellipsePoint(e, e.StartParam), ellipsePoint(e, e.EndParam)}
			ws := []drawing.Point{at(arc[0]), at(arc[1])}
			if !(nearPt(ps[0], ws[0]) && nearPt(ps[1], ws[1])) && !(nearPt(ps[0], ws[1]) && nearPt(ps[1], ws[0])) {
				t.Errorf("%v %v: ends %v, want %v", n, arc, ps, ws)
			}
			span := e.EndParam - e.StartParam
			if span < 0 {
				span += 2 * math.Pi
			}
			mid := ellipsePoint(e, e.StartParam+span/2)
			if d := math.Hypot(mid.X-at(arc[0]+sweep/2).X, mid.Y-at(arc[0]+sweep/2).Y); d > 1e-6 {
				// The projection does not keep the parameter's midpoint,
				// so check the middle lies on the drawn side instead.
				if !onSweep(n, cx, cy, cz, r, arc[0], sweep, mid) {
					t.Errorf("%v %v: middle of the read arc %v is not on the OCS arc", n, arc, mid)
				}
			}
		}
	}
}

// onSweep reports whether world point p is the projection of a point of
// the OCS arc.
func onSweep(n [3]float64, cx, cy, cz, r, start, sweep float64, p drawing.Point) bool {
	for i := 0; i <= 20000; i++ {
		deg := start + sweep*float64(i)/20000
		s, c := math.Sincos(deg * math.Pi / 180)
		q := ocsToWorld(n, [3]float64{cx + r*c, cy + r*s, cz})
		if math.Hypot(q.X-p.X, q.Y-p.Y) < 1e-3 {
			return true
		}
	}
	return false
}

func TestExtrusionTiltedPolylines(t *testing.T) {
	n := [3]float64{0.3, -0.2, 0.9}
	ext := fmt.Sprintf("210\n%v\n220\n%v\n230\n%v\n", n[0], n[1], n[2])
	es := readEntities(t,
		"  0\nLWPOLYLINE\n 90\n3\n 70\n1\n 38\n2\n 10\n0\n 20\n0\n 10\n4\n 20\n0\n 10\n4\n 20\n3\n"+ext,
		// A bulge in a tilted plane projects to an elliptical arc, which
		// a Polyline cannot hold: left out.
		"  0\nLWPOLYLINE\n 90\n2\n 70\n0\n 10\n0\n 20\n0\n 42\n1\n 10\n2\n 20\n0\n"+ext,
		// So is text, whose glyphs would be distorted.
		"  0\nTEXT\n 10\n1\n 20\n2\n 30\n0\n 40\n1\n  1\nA\n"+ext,
		// And an ELLIPSE whose plane is seen edge on.
		"  0\nCIRCLE\n 10\n0\n 20\n0\n 40\n1\n210\n1\n220\n0\n230\n0\n",
	)
	if len(es) != 1 {
		t.Fatalf("got %d entities, want 1", len(es))
	}
	pl := es[0].(*drawing.Polyline)
	for i, o := range [][2]float64{{0, 0}, {4, 0}, {4, 3}} {
		w := ocsToWorld(n, [3]float64{o[0], o[1], 2})
		if !nearPt(pl.Vertices[i].P, w) || pl.Vertices[i].Bulge != 0 {
			t.Errorf("vertex %d: got %+v, want %v", i, pl.Vertices[i], w)
		}
	}
}

func TestExtrusionTiltedEllipse(t *testing.T) {
	// An ELLIPSE in the plane with normal n: major axis in that plane.
	n := [3]float64{0, 0.6, 0.8}
	maj := [3]float64{3, 0, 0} // perpendicular to n
	body := fmt.Sprintf("  0\nELLIPSE\n 10\n1\n 20\n1\n 30\n0\n 11\n%v\n 21\n%v\n 31\n%v\n210\n%v\n220\n%v\n230\n%v\n 40\n0.5\n 41\n0.5\n 42\n2\n",
		maj[0], maj[1], maj[2], n[0], n[1], n[2])
	es := readEntities(t, body)
	e, ok := es[0].(*drawing.Ellipse)
	if !ok {
		t.Fatalf("got %T", es[0])
	}
	// minor = 0.5 * n x maj = 0.5 * (0, 2.4, -1.8): world xy (0, 1.2).
	at := func(p float64) drawing.Point {
		c, s := math.Cos(p), math.Sin(p)
		return drawing.Point{X: 1 + 3*c, Y: 1 + 1.2*s}
	}
	for p := 0.0; p < 2*math.Pi; p += 0.1 {
		if d := ellipseDist(e, at(p)); d > 1e-9 {
			t.Errorf("param %v: %g off %+v", p, d, *e)
		}
	}
	ps := []drawing.Point{ellipsePoint(e, e.StartParam), ellipsePoint(e, e.EndParam)}
	if !nearPt(ps[0], at(0.5)) || !nearPt(ps[1], at(2)) {
		t.Errorf("ends %v, want %v %v", ps, at(0.5), at(2))
	}
}

func TestExtrusionZeroIsSkipped(t *testing.T) {
	es := readEntities(t, "  0\nCIRCLE\n 10\n0\n 20\n0\n 40\n1\n210\n0\n220\n0\n230\n0\n")
	if len(es) != 0 {
		t.Errorf("got %+v", es)
	}
}

// TestOCSMatchesEzdxf checks the reader's OCS transform, and the test
// helper ocsToWorld, against ezdxf 1.4.5 (ezdxf.math.OCS(n).to_wcs(p),
// world x and y), an independent implementation of the arbitrary axis
// algorithm.
func TestOCSMatchesEzdxf(t *testing.T) {
	for _, c := range []struct {
		n, p [3]float64
		want drawing.Point
	}{
		{[3]float64{0, 0.6, 0.8}, [3]float64{1.5, -2, 3}, drawing.Point{X: -1.5, Y: 3.4}},
		{[3]float64{0, 0.6, 0.8}, [3]float64{0.7, 0.2, 0}, drawing.Point{X: -0.7, Y: -0.16000000000000003}},
		{[3]float64{0.3, -0.2, -0.9}, [3]float64{1.5, -2, 3}, drawing.Point{X: 0.2155795832060753, Y: 1.6590559155946112}},
		{[3]float64{0.3, -0.2, -0.9}, [3]float64{0.7, 0.2, 0}, drawing.Point{X: 0.5427651206341286, Y: 0.4794518838521783}},
		{[3]float64{0.01, 0.005, 1}, [3]float64{1.5, -2, 3}, drawing.Point{X: 1.5300231195515677, Y: -1.9849759403805152}},
		{[3]float64{0.01, 0.005, 1}, [3]float64{0.7, 0.2, 0}, drawing.Point{X: 0.6999550037496539, Y: 0.1999975002968397}},
		{[3]float64{1, 1, 1}, [3]float64{1.5, -2, 3}, drawing.Point{X: 1.4878872167167825, Y: 3.6092075602764253}},
		{[3]float64{1, 1, 1}, [3]float64{0.7, 0.2, 0}, drawing.Point{X: -0.5766244049233559, Y: 0.41332508873781065}},
		{[3]float64{-0.5, 0.1, -0.2}, [3]float64{1.5, -2, 3}, drawing.Point{X: -2.3166721161936734, Y: -1.0663714308391006}},
		{[3]float64{-0.5, 0.1, -0.2}, [3]float64{0.7, 0.2, 0}, drawing.Point{X: -0.20889278200067207, Y: -0.6720841755028554}},
		{[3]float64{0, 0, -1}, [3]float64{1.5, -2, 3}, drawing.Point{X: -1.5, Y: -2}},
		{[3]float64{0, 0, -1}, [3]float64{0.7, 0.2, 0}, drawing.Point{X: -0.7, Y: 0.2}},
	} {
		if got := ocsToWorld(c.n, c.p); !nearPt(got, c.want) {
			t.Errorf("ocsToWorld(%v, %v) = %v, want %v", c.n, c.p, got, c.want)
		}
		ext := fmt.Sprintf("210\n%v\n220\n%v\n230\n%v\n", c.n[0], c.n[1], c.n[2])
		es := readEntities(t, fmt.Sprintf("  0\nLWPOLYLINE\n 38\n%v\n 10\n%v\n 20\n%v\n 10\n9\n 20\n9\n", c.p[2], c.p[0], c.p[1])+ext)
		if got := es[0].(*drawing.Polyline).Vertices[0].P; !nearPt(got, c.want) {
			t.Errorf("reader: %v, %v = %v, want %v", c.n, c.p, got, c.want)
		}
	}
}

// roundTrip writes es and reads the result back.
func roundTrip(t *testing.T, es []drawing.Entity) []drawing.Entity {
	t.Helper()
	var b strings.Builder
	if err := Write(&b, &drawing.Drawing{Entities: es}, nil); err != nil {
		t.Fatal(err)
	}
	d, err := Read(strings.NewReader(b.String()), nil)
	if err != nil {
		t.Fatal(err)
	}
	return d.Entities
}

// Review of #75: a mirrored near-full ARC must keep its sweep. Working
// out 180-end and 180-start one at a time rounded both to 179 (an
// empty Arc{179, 179}, which Write leaves out), so a full circle went
// missing; the sweep is taken once from the difference (#32).
func TestExtrusionMirroredNearFullArc(t *testing.T) {
	for _, z := range []string{"1", "-1"} {
		es := readEntities(t, "  0\nARC\n 10\n0\n 20\n0\n 30\n0\n 40\n1\n 50\n1\n 51\n0.99999999999999\n210\n0\n220\n0\n230\n"+z+"\n")
		a, ok := es[0].(*drawing.Arc)
		if !ok {
			t.Fatalf("230=%s: got %T", z, es[0])
		}
		if sw := arcsweep.Sweep(a.StartAngle, a.EndAngle); sw < 360-1e-9 {
			t.Errorf("230=%s: got %+v, sweep %g, want a near-full turn", z, *a, sw)
		}
		out := roundTrip(t, es)
		if len(out) != 1 {
			t.Fatalf("230=%s: round trip gave %d entities", z, len(out))
		}
		if _, ok := out[0].(*drawing.Circle); !ok {
			t.Errorf("230=%s: round trip gave %T, want *drawing.Circle", z, out[0])
		}
	}
}

// The ELLIPSE form of TestExtrusionMirroredNearFullArc: 2π-end and
// 2π-start round to the same value when end is the float just below
// start, which read as an empty ellipse arc instead of a full turn.
func TestExtrusionMirroredNearFullEllipse(t *testing.T) {
	end := math.Nextafter(0.5, 0)
	es := readEntities(t, fmt.Sprintf("  0\nELLIPSE\n 10\n0\n 20\n0\n 30\n0\n 11\n4\n 21\n0\n 31\n0\n"+negZ+" 40\n0.5\n 41\n0.5\n 42\n%.17g\n", end))
	e, ok := es[0].(*drawing.Ellipse)
	if !ok {
		t.Fatalf("got %T", es[0])
	}
	if sw := e.EndParam - e.StartParam; sw < 2*math.Pi-1e-9 {
		t.Errorf("got %+v, sweep %g, want a full turn", *e, sw)
	}
	out := roundTrip(t, es)
	if len(out) != 1 {
		t.Fatalf("round trip gave %d entities", len(out))
	}
	if r, ok := out[0].(*drawing.Ellipse); !ok || r.EndParam-r.StartParam < 2*math.Pi-1e-9 {
		t.Errorf("round trip gave %+v, want a full ellipse", out[0])
	}
}

// Mirrored TEXT reads in AutoCAD's MIRRTEXT=0 form (lead decision on the
// #75 review): Rotation -a, left and right alignment swapped and
// anchored at the other end of the box, the two points of aligned and
// fit text swapped, so the glyphs stay readable and cover the box the
// mirrored text covers.
func TestExtrusionMirroredTextReadable(t *testing.T) {
	es := readEntities(t,
		// The reviewer's example: left TEXT "AB" at OCS (2,0).
		"  0\nTEXT\n 10\n2\n 20\n0\n 30\n0\n 40\n1\n  1\nAB\n"+negZ,
		// Right/baseline at OCS (3,1), rotated 20 degrees.
		"  0\nTEXT\n 10\n0\n 20\n0\n 30\n0\n 40\n1\n  1\nAB\n 50\n20\n 72\n2\n 11\n3\n 21\n1\n 31\n0\n"+negZ,
		// Left/top: anchored at the alignment point.
		"  0\nTEXT\n 10\n0\n 20\n0\n 30\n0\n 40\n1\n  1\nAB\n 72\n0\n 11\n4\n 21\n5\n 31\n0\n 73\n3\n"+negZ,
		// Fit from OCS (1,0) to (6,0).
		"  0\nTEXT\n 10\n1\n 20\n0\n 30\n0\n 40\n1\n  1\nAB\n 72\n5\n 11\n6\n 21\n0\n 31\n0\n"+negZ,
	)
	want := []drawing.Text{
		{Insert: drawing.Point{X: -2}, Align: drawing.Point{X: -2}, HAlign: drawing.AlignRight},
		{Insert: drawing.Point{X: -3, Y: 1}, Align: drawing.Point{X: -3, Y: 1}, Rotation: -20, HAlign: drawing.AlignLeft},
		{Insert: drawing.Point{}, Align: drawing.Point{X: -4, Y: 5}, HAlign: drawing.AlignRight, VAlign: 3},
		{Insert: drawing.Point{X: -6}, Align: drawing.Point{X: -1}, HAlign: drawing.AlignFit},
	}
	if len(es) != len(want) {
		t.Fatalf("got %d entities", len(es))
	}
	for i, w := range want {
		g := es[i].(*drawing.Text)
		if !nearPt(g.Insert, w.Insert) || !nearPt(g.Align, w.Align) || g.Rotation != w.Rotation || g.HAlign != w.HAlign || g.VAlign != w.VAlign {
			t.Errorf("text %d: got Insert %v Align %v Rotation %g HAlign %d VAlign %d, want %v %v %g %d %d",
				i, g.Insert, g.Align, g.Rotation, g.HAlign, g.VAlign, w.Insert, w.Align, w.Rotation, w.HAlign, w.VAlign)
		}
	}
}
