package geom

import (
	"errors"
	"reflect"
	"testing"
)

// TestStubsFailLoudly calls every function and every method of the
// package's types with zero arguments and checks that each either panics
// or returns an error matching errors.ErrUnsupported, so that no stub can
// silently return a zero value. Add a function to implemented when it is
// written.
func TestStubsFailLoudly(t *testing.T) {
	implemented := map[string]bool{
		"*InputError.Error":  true,
		"*InputError.Unwrap": true,
	}
	returnsErr := map[string]bool{
		"SimplifyDP":       true,
		"SimplifyVW":       true,
		"Polygon.Validate": true,
	}

	funcs := map[string]any{
		"AffineFromArray": AffineFromArray,
		"ArcFromBulge":    ArcFromBulge,
		"BoundsOf":        func() { BoundsOf(Point{}) },
		"CircleThrough":   CircleThrough,
		"ConvexHull":      ConvexHull,
		"InCircle":        InCircle,
		"LocateRings":     LocateRings,
		"Orient":          Orient,
		"Orient2D":        Orient2D,
		"PointsFrom":      PointsFrom[Point],
		"PointsTo":        PointsTo[Point],
		"Pt":              Pt,
		"RectXYWH":        RectXYWH,
		"Rotate":          Rotate,
		"RotateAbout":     RotateAbout,
		"Scale":           Scale,
		"SimplifyDP":      SimplifyDP,
		"SimplifyVW":      SimplifyVW,
	}
	values := []any{
		Affine{}, Arc{}, SVGArc{}, QuadBez{}, CubicBez{}, CurveHit{},
		&InputError{Err: ErrInvalid}, Limits{}, SimplifyOptions{}, Segment{},
		IntersectionKind(0), SegmentIntersection{}, Line{}, SegKind(0),
		PathSeg{}, Subpath{}, Path{}, Point{}, Polyline{}, Ring{},
		Location(0), FillRule(0), Polygon{}, MultiPolygon{}, Orientation(0),
		Rect{},
	}
	for _, v := range values {
		rv := reflect.ValueOf(v)
		name := rv.Type().Name()
		if rv.Kind() == reflect.Pointer {
			name = "*" + rv.Type().Elem().Name()
		}
		for i := 0; i < rv.NumMethod(); i++ {
			funcs[name+"."+rv.Type().Method(i).Name] = rv.Method(i).Interface()
		}
	}

	for name, f := range funcs {
		if implemented[name] {
			continue
		}
		t.Run(name, func(t *testing.T) {
			fv := reflect.ValueOf(f)
			args := make([]reflect.Value, fv.Type().NumIn())
			for i := range args {
				args[i] = reflect.Zero(fv.Type().In(i))
			}
			var out []reflect.Value
			panicked := func() (p bool) {
				defer func() { p = recover() != nil }()
				out = fv.Call(args)
				return false
			}()
			if returnsErr[name] {
				if panicked {
					t.Fatal("panicked, want an error matching errors.ErrUnsupported")
				}
				err, _ := out[len(out)-1].Interface().(error)
				if !errors.Is(err, errors.ErrUnsupported) {
					t.Fatalf("err = %v, want one matching errors.ErrUnsupported", err)
				}
				return
			}
			if !panicked {
				t.Fatal("did not panic")
			}
		})
	}
}
