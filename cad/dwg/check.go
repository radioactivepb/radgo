package dwg

import (
	"fmt"
	"math"

	"git.radon.win/radon/radlib-go/cad/drawing"
)

// check rejects non-finite numbers and entity types it cannot write.
func check(d *drawing.Drawing) error {
	bad := func(f ...float64) bool {
		for _, x := range f {
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return true
			}
		}
		return false
	}
	pts := func(ps ...drawing.Point) bool {
		for _, p := range ps {
			if bad(p.X, p.Y) {
				return true
			}
		}
		return false
	}
	verts := func(vs []drawing.Vertex) bool {
		for _, v := range vs {
			if bad(v.P.X, v.P.Y, v.Bulge) {
				return true
			}
		}
		return false
	}
	if pts(d.Min, d.Max) {
		return fmt.Errorf("%w: non-finite extents", ErrInvalid)
	}
	for i, e := range d.Entities {
		var nf bool
		switch v := e.(type) {
		case *drawing.Line:
			nf = pts(v.P1, v.P2)
		case *drawing.Circle:
			nf = pts(v.Center) || bad(v.Radius)
		case *drawing.Arc:
			nf = pts(v.Center) || bad(v.Radius, v.StartAngle, v.EndAngle)
		case *drawing.Polyline:
			nf = verts(v.Vertices)
		case *drawing.Ellipse:
			nf = pts(v.Center, v.MajorAxis) || bad(v.Ratio, v.StartParam, v.EndParam)
		case *drawing.Spline:
			nf = pts(v.ControlPoints...) || bad(v.Knots...)
		case *drawing.Text:
			nf = pts(v.Insert, v.Align) || bad(v.Height, v.Rotation, v.WidthScale, v.Oblique)
		case *drawing.Hatch:
			for _, l := range v.Loops {
				nf = nf || verts(l)
			}
		case nil:
			return fmt.Errorf("%w: entity %d is nil", ErrInvalid, i)
		default:
			return fmt.Errorf("%w: entity type %T", ErrUnsupported, e)
		}
		if nf || bad(e.EntityStyle().LineWidth) {
			return fmt.Errorf("%w: entity %d has a non-finite number", ErrInvalid, i)
		}
	}
	return nil
}
