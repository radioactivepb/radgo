package geom

import (
	"errors"
	"fmt"
	"strconv"

	"git.radon.win/radon/radlib-go/v2/internal/errs"
)

// Sentinel errors. Every error this package returns matches one of them
// with errors.Is; errors about a particular vertex are an [*InputError]
// that wraps one.
var (
	// ErrNonFinite reports a coordinate (or a tolerance, distance or grid
	// step) that is NaN or ±Inf.
	ErrNonFinite = errors.New("geom: coordinate is NaN or infinite")

	// ErrTooLarge reports input or work over a limit in [Limits]: too
	// many vertices, too many intersections, too many steps.
	ErrTooLarge = errors.New("geom: input too large")

	// ErrRange reports a coordinate too far from the origin for the grid
	// step in use. Only the planned stage-2 boolean and offset functions,
	// which are not in this sketch's API yet, will return it.
	ErrRange = errors.New("geom: coordinate out of range for grid")

	// ErrInvalid reports input that breaks a documented precondition,
	// such as a polygon that [Polygon.Validate] rejects.
	ErrInvalid = errors.New("geom: invalid input")

	// ErrUnsupported is meant to report an option value this version does
	// not implement, such as an unknown [FillRule] passed to a planned
	// function. No function in this sketch returns it yet (the stubs that
	// return an error use the standard library's errors.ErrUnsupported
	// directly). It wraps errors.ErrUnsupported, so
	// errors.Is(err, errors.ErrUnsupported) also holds for it.
	ErrUnsupported = errs.Unsupported("geom: unsupported operation")
)

// InputError names where in the input a problem was found.
//
// Ring and Vertex index the input as the function received it: for a
// []Ring argument Ring is the ring index; for a [MultiPolygon] the rings
// are counted in the order [MultiPolygon.Rings] lists them. Either is -1
// when it does not apply. For the planned functions with two inputs
// (subject and clip), Input is 0 for the first and 1 for the second.
type InputError struct {
	// Op is the function that failed, such as "SimplifyDP".
	Op string

	// Input is 0 for the first geometry argument and 1 for the second.
	Input int

	// Ring and Vertex locate the offending vertex, or are -1.
	Ring, Vertex int

	// Err is one of the package's sentinel errors.
	Err error
}

// Error returns "geom: " followed by the operation, the location and the
// cause.
func (e *InputError) Error() string {
	return "geom: " + e.Op + ": input " + strconv.Itoa(e.Input) +
		" ring " + strconv.Itoa(e.Ring) + " vertex " + strconv.Itoa(e.Vertex) +
		": " + e.Err.Error()
}

// Unwrap returns e.Err.
func (e *InputError) Unwrap() error { return e.Err }

// Default limits. They are generous for real drawings (a detailed map
// region or a full PCB layer) and keep a hostile input from taking more
// than a few seconds or a few hundred megabytes.
const (
	// DefaultMaxVertices is the most vertices, summed over all input
	// rings and polylines, that a limited function accepts.
	DefaultMaxVertices = 1 << 20

	// DefaultMaxIntersections is the most edge crossings a boolean
	// operation or offset may find before it gives up. Two inputs with n
	// edges each can cross n² times, so this bounds the output size.
	DefaultMaxIntersections = 1 << 22

	// DefaultMaxWork is the most elementary steps (distance evaluations,
	// sweep events, ear tests) an algorithm with a worse-than-n·log n
	// worst case may take.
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

	// MaxIntersections is the most crossings found; zero means
	// DefaultMaxIntersections.
	MaxIntersections int

	// MaxWork is the most elementary steps; zero means DefaultMaxWork.
	MaxWork int64
}

// unimplemented is the panic value of the stubs in this sketch that have
// no error result.
const unimplemented = "geom: unimplemented"

// errUnimplemented is returned by the stubs that have an error result. It
// wraps errors.ErrUnsupported (from the standard library, not this
// package's ErrUnsupported).
var errUnimplemented = fmt.Errorf("geom: not implemented: %w", errors.ErrUnsupported)
