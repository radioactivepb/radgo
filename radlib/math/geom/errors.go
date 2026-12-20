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
	// such as a negative tolerance.
	ErrInvalid = errors.New("geom: invalid input")
)

// InputError names where in the input a problem was found.
type InputError struct {
	// Op is the function that failed, such as "SimplifyDP".
	Op string

	// Ring and Vertex locate the offending vertex, or are -1 when they
	// do not apply. Functions that take a single point slice report
	// Ring -1.
	Ring, Vertex int

	// Err is one of the package's sentinel errors.
	Err error
}

// Error returns "geom: " followed by the operation, the location and the
// cause.
func (e *InputError) Error() string {
	return "geom: " + e.Op + ": ring " + strconv.Itoa(e.Ring) +
		" vertex " + strconv.Itoa(e.Vertex) + ": " + e.Err.Error()
}

// Unwrap returns e.Err.
func (e *InputError) Unwrap() error { return e.Err }

// Default limits. They are generous for real drawings (a detailed map
// region or a full PCB layer) and keep a hostile input from taking more
// than a few seconds.
const (
	// DefaultMaxVertices is the most vertices a limited function accepts.
	DefaultMaxVertices = 1 << 20

	// DefaultMaxWork is the most elementary steps (distance evaluations,
	// heap operations) an algorithm with a worse-than-n·log n worst case
	// may take.
	DefaultMaxWork = 1 << 28

	// DefaultMaxFlattenSegments is the most line segments one curve is
	// split into by Flatten. A tolerance so small that more would be
	// needed gives this many segments and a larger error than asked.
	DefaultMaxFlattenSegments = 1 << 14
)

// Limits bounds the work done on untrusted input. Every field's zero
// value means the matching default, so Limits{} is safe. Limits is
// embedded in each options struct that needs it.
type Limits struct {
	// MaxVertices is the most input vertices; zero means
	// DefaultMaxVertices.
	MaxVertices int

	// MaxWork is the most elementary steps; zero means DefaultMaxWork.
	MaxWork int64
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
