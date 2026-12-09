package wpt

import "io"

// Expect is the expected outcome of a test or subtest. The zero value is
// ExpectPass, the strictest: an unlisted test must pass.
type Expect uint8

// Expected outcomes.
const (
	ExpectPass Expect = iota // the result must be ResultPass
	ExpectFail               // the result must be anything but ResultPass
	ExpectSkip               // the test or subtest is not run
)

// String returns "pass", "fail" or "skip", or "invalid".
func (e Expect) String() string {
	switch e {
	case ExpectPass:
		return "pass"
	case ExpectFail:
		return "fail"
	case ExpectSkip:
		return "skip"
	}
	return "invalid"
}

// Result is the observed outcome of a test or subtest, with the statuses
// of wptrunner. The zero value, ResultNone, means no result was recorded
// and counts as a failure, so a harness bug cannot turn into a pass.
type Result uint8

// Observed results.
const (
	ResultNone               Result = iota // nothing recorded; a failure
	ResultPass                             // PASS (OK for a harness status)
	ResultFail                             // FAIL
	ResultError                            // ERROR: the test itself broke
	ResultTimeout                          // TIMEOUT
	ResultNotRun                           // NOTRUN
	ResultPreconditionFailed               // PRECONDITION_FAILED (optional feature absent)
	ResultCrash                            // CRASH: the renderer or engine panicked
)

// String returns the wptrunner spelling ("PASS", "FAIL", "ERROR",
// "TIMEOUT", "NOTRUN", "PRECONDITION_FAILED", "CRASH"), or "NONE".
func (r Result) String() string {
	switch r {
	case ResultPass:
		return "PASS"
	case ResultFail:
		return "FAIL"
	case ResultError:
		return "ERROR"
	case ResultTimeout:
		return "TIMEOUT"
	case ResultNotRun:
		return "NOTRUN"
	case ResultPreconditionFailed:
		return "PRECONDITION_FAILED"
	case ResultCrash:
		return "CRASH"
	}
	return "NONE"
}

// Expectation is one line of an expectation file.
type Expectation struct {
	Test string // test URL, as Item.URL
	// Subtest is the WPT subtest name. HasSubtest distinguishes an entry
	// for the subtest named "" from a test-level entry.
	Subtest    string
	HasSubtest bool
	Expect     Expect
	// Reason says why. Required (non-empty) for fail and skip; optional
	// for pass, which is only written to override a test-level entry for
	// one subtest.
	Reason string
}

// Expectations is a parsed expectation file: a set of entries keyed by
// (Test, Subtest). The zero value is empty and ready to use; with it every
// test is expected to pass. Not safe for concurrent mutation; Run
// serialises access.
type Expectations struct {
	// Header holds the comment lines before the first entry, without
	// the leading "# ". ParseExpectations fills it and WriteTo writes it
	// back, so the regeneration command survives an update.
	Header []string

	m map[expectKey]Expectation
}

type expectKey struct {
	test, subtest string
	hasSub        bool
}

// ParseExpectations reads an expectation file (format in DESIGN.md).
// name is used in errors only. It returns a *SyntaxError wrapping
// ErrExpectations for an unknown status, a fail or skip line without a
// reason, a test URL not starting with "/", a malformed quoted subtest
// name, or a duplicate (Test, Subtest) pair; and one wrapping ErrLimit
// over lim.MaxExpectBytes or lim.MaxLineBytes. Entries are not checked
// against a manifest here; Run reports those as stale. A zero lim means
// DefaultLimits.
func ParseExpectations(r io.Reader, name string, lim Limits) (*Expectations, error) {
	panic(unimplemented)
}

// Lookup returns the expectation for a subtest of test (or the test
// itself when sub is false): the exact entry if any, else for a subtest
// the test-level entry, else ExpectPass with ok false.
func (e *Expectations) Lookup(test, subtest string, sub bool) (x Expectation, ok bool) {
	panic(unimplemented)
}

// Set adds or replaces the entry for (x.Test, x.Subtest, x.HasSubtest).
// It returns ErrExpectations if x.Expect is fail or skip and x.Reason is
// empty, or if a field contains a newline.
func (e *Expectations) Set(x Expectation) error {
	panic(unimplemented)
}

// Delete removes the entry for (test, subtest, sub), if present.
func (e *Expectations) Delete(test, subtest string, sub bool) {
	panic(unimplemented)
}

// Entries returns all entries sorted by Test, then test-level before
// subtests, then Subtest in byte order.
func (e *Expectations) Entries() []Expectation {
	panic(unimplemented)
}

// WriteTo writes the canonical format: the Header lines (each prefixed
// "# "), a blank line, then one line per entry in Entries order. Comments
// between entries are not kept. Writing a parsed canonical file back
// without changes reproduces it byte for byte.
func (e *Expectations) WriteTo(w io.Writer) (int64, error) {
	panic(unimplemented)
}
