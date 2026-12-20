// Package arcsweep decides how cad/dxf and cad/dwg store a
// [drawing.Arc], so both writers keep the same geometry for the same arc.
//
// An Arc runs counterclockwise from StartAngle to EndAngle. Its sweep is
// worked out once, from the difference of the angles, before either
// angle is reduced to one turn: reducing each angle on its own and then
// subtracting can round a near-full turn to equal angles (nothing) or a
// sliver to a whole turn. [Classify] then checks that the angles as
// stored still describe that sweep.
//
// [drawing.Arc]: git.radon.win/radon/radlib-go/v2/cad/drawing.Arc
package arcsweep

import "math"

// Kind is how an arc is stored.
type Kind int

const (
	// Empty: the arc sweeps nothing that can be stored.
	Empty Kind = iota
	// Arc: an ARC with the stored angles.
	Arc
	// Circle: a full turn, stored as a CIRCLE.
	Circle
)

// Sweep returns the counterclockwise sweep, in degrees in [0, 360], of
// an arc from start to end degrees. Angles that differ by 360 or more
// either way are a full turn (360); this exact-circle test is on the
// difference, so float rounding in a full turn cannot make it a sliver.
// Otherwise a negative difference wraps through 0 degrees (0 to -0.001
// is 359.999, 0 to -359.999 is 0.001), and a wrap that rounds to 360 is
// a full turn. Equal angles sweep 0. A NaN difference gives NaN.
func Sweep(start, end float64) float64 {
	d := end - start
	if math.Abs(d) >= 360 {
		return 360
	}
	if d < 0 {
		d += 360 // may round to 360: a full turn
	}
	return d
}

// Reduce maps a to [0, turn), where turn is 360 (degrees) or 2π
// (radians). A value that rounds up to turn becomes 0.
func Reduce(a, turn float64) float64 {
	a = math.Mod(a, turn)
	if a < 0 {
		a += turn
	}
	if a >= turn {
		a = 0
	}
	return a
}

// Classify returns how to store an arc of sweep degrees (from [Sweep])
// whose angles, reduced to [0, turn) and converted to the stored unit,
// are a and b. turn is 360 when a and b are in degrees and 2π when they
// are in radians.
//
// A sweep of 360 is a Circle and a sweep of 0 (or NaN) is Empty. If the
// stored angles are equal, or run counterclockwise more than half a turn
// away from sweep (reducing them rounded a sliver into a near-full turn
// or the other way round), the arc is a Circle when sweep is over 180
// degrees and Empty otherwise: the error is then under a rounding step
// of the angles. Anything else is an Arc.
func Classify(sweep, a, b, turn float64) Kind {
	switch {
	case sweep >= 360:
		return Circle
	case !(sweep > 0):
		return Empty
	}
	w := b - a
	if w < 0 {
		w += turn
	}
	if a == b || math.Abs(w-sweep*turn/360) > turn/2 {
		if sweep > 180 {
			return Circle
		}
		return Empty
	}
	return Arc
}
