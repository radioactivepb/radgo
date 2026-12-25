// Package ocs takes entities from their object coordinate system (OCS) to the
// world and projects them on its XY plane, which is all that the 2D model of
// cad/drawing can hold.
//
// ARC, CIRCLE, LWPOLYLINE, 2D POLYLINE, TEXT and HATCH store their
// coordinates in the entity's OCS, which the extrusion direction (DXF groups
// 210, 220, 230; default 0,0,1) fixes by the arbitrary axis algorithm of the
// DXF Reference ("Object Coordinate Systems (OCS)" and "Arbitrary Axis
// Algorithm", DXF Reference for AutoCAD 2018): with N the unit extrusion, the
// OCS X axis is Wy x N when |Nx| and |Ny| are both under 1/64 and Wz x N
// otherwise (normalized), and the Y axis is N x X. A point (x, y, z) of the
// OCS is x·X + y·Y + z·N in the world. ELLIPSE keeps world coordinates but
// takes its minor axis as N x major, so the extrusion turns its parameters.
// LINE and SPLINE are in world coordinates and need nothing from here.
//
// cad/dwg and cad/dxf both use it.
//
// The functions expect finite numbers. Very large ones can overflow, so a
// caller that must not keep an infinity or NaN checks what it gets.
package ocs

import (
	"math"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/internal/arcsweep"
	"git.radon.win/radon/radgo/radlib/cad/internal/expand"
)

// tilt is the largest sideways part of a unit extrusion that is read as ±Z
// for angles, radii and bulges. Points always use the full transform. CAD
// programs write extrusions such as (1e-16, 0, -1) for mirrored entities; at
// 1e-9 the angles move by at most about 1e-9 radians and the radii by a
// relative 1e-18.
const tilt = 1e-9

// A kind says how an OCS maps onto world XY.
type kind int

const (
	// world: N is +Z (to within tilt): the OCS is the world.
	world kind = iota
	// mirror: N is -Z (to within tilt): X is -Wx and Y is Wy, so the OCS
	// is the world mirrored in its Y axis.
	mirror
	// tilted: the OCS plane is not parallel to XY; circles project to
	// ellipses.
	tilted
)

// A System is an object coordinate system. Make one with [New]; its methods
// are safe for concurrent use.
type System struct {
	kind      kind
	identity  bool // N is exactly 0,0,1: points are unchanged
	n, ax, ay [3]float64
}

// New returns the OCS of an extrusion direction, which need not have length 1.
// ok is false for one that fixes no plane: zero, infinite or NaN.
func New(n [3]float64) (s System, ok bool) {
	if n == [3]float64{0, 0, 1} {
		return System{kind: world, identity: true, n: n, ax: [3]float64{1, 0, 0}, ay: [3]float64{0, 1, 0}}, true
	}
	n, ok = Unit(n)
	if !ok {
		return s, false
	}
	if math.Abs(n[0]) < 1.0/64 && math.Abs(n[1]) < 1.0/64 {
		s.ax, _ = Unit(cross3([3]float64{0, 1, 0}, n))
	} else {
		s.ax, _ = Unit(cross3([3]float64{0, 0, 1}, n))
	}
	s.ay, _ = Unit(cross3(n, s.ax))
	s.n = n
	switch {
	case math.Hypot(n[0], n[1]) >= tilt:
		s.kind = tilted
	case n[2] > 0:
		s.kind = world
	default:
		s.kind = mirror
	}
	return s, true
}

// Tilted reports whether the plane is not parallel to world XY.
func (s *System) Tilted() bool { return s.kind == tilted }

// Unit scales v to length 1; ok is false for the zero vector. It scales
// by the largest component first, so huge components do not overflow.
func Unit(v [3]float64) ([3]float64, bool) {
	m := math.Max(math.Abs(v[0]), math.Max(math.Abs(v[1]), math.Abs(v[2])))
	if !(m > 0) || math.IsInf(m, 0) {
		return v, false
	}
	v = [3]float64{v[0] / m, v[1] / m, v[2] / m}
	l := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
	return [3]float64{v[0] / l, v[1] / l, v[2] / l}, true
}

func cross3(a, b [3]float64) [3]float64 {
	return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// Point maps the OCS point (x, y, z) to world XY.
func (s *System) Point(x, y, z float64) drawing.Point {
	if s.identity {
		return drawing.Point{X: x, Y: y}
	}
	return drawing.Point{
		X: x*s.ax[0] + y*s.ay[0] + z*s.n[0],
		Y: x*s.ax[1] + y*s.ay[1] + z*s.n[1],
	}
}

// Vec maps the OCS direction (x, y) to world XY.
func (s *System) Vec(x, y float64) drawing.Point {
	return drawing.Point{X: x*s.ax[0] + y*s.ay[0], Y: x*s.ax[1] + y*s.ay[1]}
}

// Insert returns how a block at the OCS point (x, y, z) goes to world XY,
// with its scales and its rotation in degrees, and the steps of its columns
// and rows, which turn with it but are not scaled.
func (s *System) Insert(x, y, z, sx, sy, deg, colStep, rowStep float64) (m expand.Matrix, col, row drawing.Point) {
	sin, cos := expand.Sincos(deg)
	m = matrix(s.Vec(cos*sx, sin*sx), s.Vec(-sin*sy, cos*sy), s.Point(x, y, z))
	return m, s.Vec(cos*colStep, sin*colStep), s.Vec(-sin*rowStep, cos*rowStep)
}

// Frame returns the matrix of something at the world point at whose x axis is
// the world direction x, of length 1, in this plane, which is not tilted.
func (s *System) Frame(x, at drawing.Point) expand.Matrix {
	y := drawing.Point{X: -x.Y, Y: x.X}
	if s.kind == mirror {
		y = drawing.Point{X: x.Y, Y: -x.X}
	}
	return matrix(x, y, at)
}

// matrix takes the axes to x and y and the origin to o.
func matrix(x, y, o drawing.Point) expand.Matrix {
	return expand.Matrix{A: x.X, B: x.Y, C: y.X, D: y.Y, E: o.X, F: o.Y}
}

// Vertices maps polyline vertices at elevation z to the world, in place.
// A mirror turns each bulge the other way. ok is false when the plane is
// tilted and a vertex has a bulge: the arc projects to an elliptical
// arc, which a polyline cannot hold; vs is then as it was.
func (s *System) Vertices(vs []drawing.Vertex, z float64) bool {
	if s.identity {
		return true
	}
	if s.kind == tilted {
		for _, v := range vs {
			if v.Bulge != 0 {
				return false
			}
		}
	}
	for i := range vs {
		vs[i].P = s.Point(vs[i].P.X, vs[i].P.Y, z)
		if s.kind == mirror {
			vs[i].Bulge = -vs[i].Bulge
		}
	}
	return true
}

// Circle returns the world form of an OCS circle (full) or arc from
// start to end degrees: an Arc or Circle when the plane is parallel to
// XY, else its projection, an Ellipse. The result is nil when the plane is
// seen edge on, so the projection has no area.
func (s *System) Circle(st drawing.Style, cx, cy, cz, r float64, full bool, start, end float64) drawing.Entity {
	c := s.Point(cx, cy, cz)
	switch {
	case s.kind != tilted && full:
		return &drawing.Circle{Style: st, Center: c, Radius: r}
	case s.kind == world:
		return &drawing.Arc{Style: st, Center: c, Radius: r, StartAngle: start, EndAngle: end}
	case s.kind == mirror:
		// The OCS angle a is the world angle 180-a, and the direction
		// of travel turns: the arc runs from 180-end to 180-start. The
		// sweep is taken once from the difference (cad/internal/arcsweep,
		// #32): 180-start on its own can round a near-full turn to an
		// empty arc.
		a := 180 - end
		return &drawing.Arc{Style: st, Center: c, Radius: r, StartAngle: a, EndAngle: a + arcsweep.Sweep(start, end)}
	}
	// A point of the circle is c + r·cos a·X + r·sin a·Y: an ellipse
	// with conjugate semi-axes r·X and r·Y and parameter a.
	ax, ay := s.Vec(r, 0), s.Vec(0, r)
	if full {
		return projectEllipse(st, c, ax, ay, 0, 2*math.Pi, true)
	}
	sw := arcsweep.Sweep(start, end)
	return projectEllipse(st, c, ax, ay, start*math.Pi/180, sw*math.Pi/180, sw >= 360)
}

// Ellipse returns the world form of an ELLIPSE with world centre c,
// world major axis m (x, y, z) and the given ratio and parameters, in
// radians. It is nil when the plane is seen edge on.
func (s *System) Ellipse(st drawing.Style, c drawing.Point, m [3]float64, ratio, start, end float64) drawing.Entity {
	switch s.kind {
	case world:
		return &drawing.Ellipse{Style: st, Center: c, MajorAxis: drawing.Point{X: m[0], Y: m[1]}, Ratio: ratio, StartParam: start, EndParam: end}
	case mirror:
		// The minor axis is N x major = -(Wz x major): the point at t
		// is the model's point at -t, so the parameters run from -end
		// to -start, here shifted by a whole turn. The sweep is taken
		// once from the difference, as for arcs.
		a := 2*math.Pi - end
		sw, _ := expand.ParamSweep(start, end)
		return &drawing.Ellipse{Style: st, Center: c, MajorAxis: drawing.Point{X: m[0], Y: m[1]}, Ratio: ratio,
			StartParam: a, EndParam: a + sw}
	}
	minor := cross3(s.n, m)
	u := drawing.Point{X: m[0], Y: m[1]}
	v := drawing.Point{X: ratio * minor[0], Y: ratio * minor[1]}
	sw, full := expand.ParamSweep(start, end)
	return projectEllipse(st, c, u, v, start, sw, full)
}

// projectEllipse is [expand.ProjectEllipse], with a nil Entity for none.
func projectEllipse(st drawing.Style, c, u, v drawing.Point, start, sweep float64, full bool) drawing.Entity {
	if e := expand.ProjectEllipse(st, c, u, v, start, sweep, full); e != nil {
		return e
	}
	return nil
}

// Text takes the points of t, a TEXT in the OCS with Insert at height z and
// Align at height alignZ, to the world, in place. A mirrored one reads in the
// form that mirrorText gives. ok is false, and t as it was, when the plane is
// tilted: the glyphs would be distorted, not just moved.
func (s *System) Text(t *drawing.Text, z, alignZ float64) (ok bool) {
	if s.kind == tilted {
		return false
	}
	t.Insert, t.Align = s.Point(t.Insert.X, t.Insert.Y, z), s.Point(t.Align.X, t.Align.Y, alignZ)
	if s.kind == mirror {
		mirrorText(t)
	}
	return true
}

// mirrorText turns TEXT read from a mirrored OCS (extrusion -Z, points
// already mapped to the world) into the form AutoCAD draws with
// MIRRTEXT=0: the glyphs stay readable and cover the same box. In the
// world the mirrored baseline runs at 180-a degrees with the glyphs' up
// direction at 90-a, a left-handed frame that drawing.Text cannot hold.
// Reading the baseline the other way, at -a, keeps the up direction, so
// the text sits on the same side of the baseline; the anchor moves to
// the other end of the box: left and right alignment swap (left text
// becomes right text ending at the same point), and the two points of
// aligned and fit text swap. Centred and middle text keep their point,
// and the vertical alignment is unchanged.
func mirrorText(t *drawing.Text) {
	t.Rotation = -t.Rotation
	expand.SwapAlign(t)
}
