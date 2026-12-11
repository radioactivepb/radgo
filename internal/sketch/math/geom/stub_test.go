package geom

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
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
			var pv any
			panicked := func() (p bool) {
				defer func() { pv = recover(); p = pv != nil }()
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
			if pv != unimplemented {
				t.Fatalf("panic = %v, want %q", pv, unimplemented)
			}
		})
	}
}

// TestErrUnsupportedWrapsStd checks that this package's ErrUnsupported
// matches the standard library's errors.ErrUnsupported, so callers can
// test for either, and that its text starts with the package name.
func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Fatal("errors.Is(ErrUnsupported, errors.ErrUnsupported) = false")
	}
	if errors.Is(errors.ErrUnsupported, ErrUnsupported) {
		t.Fatal("errors.ErrUnsupported matches this package's ErrUnsupported")
	}
	wrapped := fmt.Errorf("context: %w", ErrUnsupported)
	if !errors.Is(wrapped, ErrUnsupported) || !errors.Is(wrapped, errors.ErrUnsupported) {
		t.Fatalf("wrapped %v does not match both sentinels", wrapped)
	}
	if got, want := ErrUnsupported.Error(), "geom: "; !strings.HasPrefix(got, want) {
		t.Fatalf("ErrUnsupported.Error() = %q, want prefix %q", got, want)
	}
}
