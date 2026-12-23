package geom

import (
	"errors"
	"fmt"
	"math"
	"strconv"
)

// Sentinel errors. Every error this package returns matches one of them
// with errors.Is; errors about a particular vertex are an [*InputError]
// that wraps one.
var (
	// ErrNonFinite reports a coordinate, tolerance or distance that is
	// NaN or ±Inf.
	ErrNonFinite = errors.New("geom: value is NaN or infinite")

	// ErrTooLarge reports input or work over a limit in [Limits]: too
	// many vertices or too many steps.
	ErrTooLarge = errors.New("geom: input too large")

	// ErrInvalid reports input that breaks a documented precondition,
	// such as a negative tolerance, or that [Polygon.Validate] rejects.
	ErrInvalid = errors.New("geom: invalid input")

	// ErrRange reports coordinates too large for the snapping grid: more
	// than 2^50 steps of a grid the caller chose (see [BoolOptions]), or,
	// with any grid, beyond 2^1023 (about 9e307). For an offset that
	// counts the points of the offset outline, and for a Minkowski sum
	// twice the sum of the inputs' largest |coordinate|.
	//
	// Experimental: new in 0.3.
	ErrRange = errors.New("geom: coordinate out of range for grid")
)

// InputError names where in the input a problem was found.
type InputError struct {
	// Op is the function that failed, such as "SimplifyDP".
	Op string

	// Input says which input holds the problem for functions with two:
	// 0 for the subject (or the only input), 1 for the clip.
	//
	// Experimental: new in 0.3.
	Input int

	// Ring and Vertex locate the offending vertex, or are -1 when they
	// do not apply. Functions that take a single point slice report
	// Ring -1.
	Ring, Vertex int

	// Problem says which validity rule the input breaks. It is set only
	// when Err is ErrInvalid and the error comes from a validity check
	// such as [Polygon.Validate].
	//
	// Experimental: new in 0.3.
	Problem Problem

	// At is where the problem was found when Problem is set: a vertex,
	// or a crossing point (rounded) for crossings.
	//
	// Experimental: new in 0.3.
	At Point

	// Err is one of the package's sentinel errors.
	Err error
}

// Error returns "geom: " followed by the operation, the location, the
// problem if any and the cause.
func (e *InputError) Error() string {
	s := "geom: " + e.Op + ": "
	if e.Input != 0 {
		s += "input " + strconv.Itoa(e.Input) + " "
	}
	s += "ring " + strconv.Itoa(e.Ring) + " vertex " + strconv.Itoa(e.Vertex)
	if e.Problem != NoProblem {
		s += ": " + e.Problem.String() + " at (" +
			strconv.FormatFloat(e.At.X, 'g', -1, 64) + ", " +
			strconv.FormatFloat(e.At.Y, 'g', -1, 64) + ")"
	}
	return s + ": " + e.Err.Error()
}

// Problem says which validity rule an input breaks. See [Polygon] for
// the rules.
//
// Experimental: new in 0.3.
type Problem uint8

// Problems found by [Polygon.Validate] and [MultiPolygon.Validate].
//
// Experimental: new in 0.3.
const (
	NoProblem            Problem = iota // the input is valid
	TooFewPoints                        // fewer than 3 distinct vertices, or zero area
	SelfIntersection                    // a ring crosses or touches itself
	RingsCross                          // two rings cross or share an edge
	WrongOrientation                    // Outer not counter-clockwise, or a hole not clockwise
	HoleOutside                         // a hole is not inside Outer
	NestedHole                          // a hole lies inside another hole
	DisconnectedInterior                // rings touch in a cycle, which cuts the interior in two
	PolygonsOverlap                     // two polygons of a MultiPolygon overlap
)

var problemNames = [...]string{
	NoProblem:            "no problem",
	TooFewPoints:         "too few points",
	SelfIntersection:     "self-intersection",
	RingsCross:           "rings cross",
	WrongOrientation:     "wrong orientation",
	HoleOutside:          "hole outside outer ring",
	NestedHole:           "nested hole",
	DisconnectedInterior: "disconnected interior",
	PolygonsOverlap:      "polygons overlap",
}

// String returns a short English description, such as
// "self-intersection", or "Problem(n)" for an unknown value.
func (p Problem) String() string {
	if int(p) < len(problemNames) {
		return problemNames[p]
	}
	return "Problem(" + strconv.Itoa(int(p)) + ")"
}

// Unwrap returns e.Err.
func (e *InputError) Unwrap() error { return e.Err }

// Default limits. They are generous for real drawings (a detailed map
// region or a full PCB layer) and keep a hostile input from taking more
// than a few seconds, or a few hundred megabytes of memory, on a current
// computer. Set lower ones to answer faster.
const (
	// DefaultMaxVertices is the most vertices a limited function accepts.
	DefaultMaxVertices = 1 << 20

	// DefaultMaxWork is the most elementary steps (distance evaluations,
	// heap operations; slower operations count as several steps) an algorithm with a worse-than-n·log n worst case
	// may take.
	DefaultMaxWork = 1 << 28

	// DefaultMaxFlattenSegments is the most line segments one curve is
	// split into by Flatten. A tolerance so small that more would be
	// needed gives this many segments and a larger error than asked.
	DefaultMaxFlattenSegments = 1 << 14

	// DefaultMaxIntersections is the most crossings a boolean
	// operation, offset or Minkowski sum may find, and separately the
	// most touch points (a vertex or crossing that lies on another
	// edge) it or a validity check may find.
	//
	// Experimental: new in 0.3.
	DefaultMaxIntersections = 1 << 20
)

// Limits bounds the work done on untrusted input. Every field's zero
// value means the matching default, so Limits{} is safe. Limits is
// embedded in each options struct that needs it.
type Limits struct {
	// MaxVertices is the most input vertices; zero or negative means
	// DefaultMaxVertices.
	MaxVertices int

	// MaxWork is the most elementary steps; zero or negative means
	// DefaultMaxWork.
	MaxWork int64

	// MaxIntersections is the most crossings, and separately the most
	// touch points; zero or negative means DefaultMaxIntersections.
	//
	// Experimental: new in 0.3.
	MaxIntersections int
}

func (l Limits) maxIntersections() int {
	if l.MaxIntersections > 0 {
		return l.MaxIntersections
	}
	return DefaultMaxIntersections
}

func (l Limits) maxVertices() int {
	if l.MaxVertices > 0 {
		return l.MaxVertices
	}
	return DefaultMaxVertices
}

func (l Limits) maxWork() int64 {
	if l.MaxWork > 0 {
		return l.MaxWork
	}
	return DefaultMaxWork
}

// checkPoints validates the size and finiteness of pts for op.
func checkPoints(op string, pts []Point, lim Limits) error {
	if len(pts) > lim.maxVertices() {
		return fmt.Errorf("geom: %s: %d vertices, limit %d: %w", op, len(pts), lim.maxVertices(), ErrTooLarge)
	}
	for i, p := range pts {
		if !p.IsFinite() {
			return &InputError{Op: op, Ring: -1, Vertex: i, Err: ErrNonFinite}
		}
	}
	return nil
}

// checkTol validates a tolerance-like argument: finite and not negative.
func checkTol(op, name string, v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("geom: %s: %s %v: %w", op, name, v, ErrNonFinite)
	}
	if v < 0 {
		return fmt.Errorf("geom: %s: %s %v is negative: %w", op, name, v, ErrInvalid)
	}
	return nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
