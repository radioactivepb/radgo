package semver

import (
	"errors"
	"fmt"
	"strconv"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Sentinel errors. Every error from this package matches exactly one of
// them with errors.Is; parse errors are a [*SyntaxError] that wraps one.
var (
	// ErrInvalid reports input that is not a version or range in the
	// chosen dialect: a missing or empty part, a leading zero, a byte
	// outside the allowed set, trailing text.
	ErrInvalid = errors.New("semver: invalid syntax")

	// ErrTooLarge reports input over a limit in Options: too many bytes,
	// identifiers or comparators.
	ErrTooLarge = errors.New("semver: input too large")

	// ErrOverflow reports a major, minor or patch number that does not
	// fit in a uint64, in input or as the result of an increment.
	ErrOverflow = errors.New("semver: number overflows uint64")

	// ErrUnsupported reports a request the chosen dialect does not
	// define, such as ParseRange with the GoModule dialect. It wraps
	// errors.ErrUnsupported, so errors.Is(err, errors.ErrUnsupported)
	// also holds for it.
	ErrUnsupported = errs.Unsupported("semver: unsupported operation")
)

// SyntaxError describes why a version or range string was rejected. It
// is returned as a pointer, newly allocated for each error, holds a copy
// of (a prefix of) the input rather than a reference to it, and is not
// changed afterwards, so it may be shared between goroutines.
type SyntaxError struct {
	// Input is the rejected string, cut to its first 64 bytes followed
	// by "..." when longer, so that a hostile input cannot make the
	// error message large.
	Input string

	// Offset is the byte offset in the full input where the problem
	// was found.
	Offset int

	// Msg says what was wrong ("leading zero in minor version",
	// "empty pre-release identifier").
	Msg string

	// Err is ErrInvalid, ErrTooLarge, ErrOverflow or ErrUnsupported.
	Err error
}

// Error returns "semver: " followed by the quoted input, the offset and
// the message.
func (e *SyntaxError) Error() string {
	return "semver: " + strconv.Quote(e.Input) + ": offset " + strconv.Itoa(e.Offset) + ": " + e.Msg
}

// Unwrap returns e.Err.
func (e *SyntaxError) Unwrap() error { return e.Err }

// unimplemented is the panic value of the stubs in this sketch that have
// no error result.
const unimplemented = "semver: unimplemented"

// errUnimplemented is returned by the stubs that have an error result. It
// wraps errors.ErrUnsupported (from the standard library, not this
// package's ErrUnsupported).
var errUnimplemented = fmt.Errorf("semver: not implemented: %w", errors.ErrUnsupported)
