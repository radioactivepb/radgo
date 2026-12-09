package wpt

import "io"

// Expect is the expected outcome of a test or subtest. The zero value is
// ExpectPass, the strictest: an unlisted test must pass.
type Expect uint8

// Expected outcomes. Every value but ExpectPass needs a reason in the
// file.
const (
	ExpectPass  Expect = iota // the result must be ResultPass
	ExpectFail                // any result but ResultPass, ResultCrash and ResultNone
	ExpectSkip                // not run
	ExpectCrash               // the result must be ResultCrash
	ExpectFlaky               // any result but ResultCrash and ResultNone; never "unexpected pass"
)

// String returns "pass", "fail", "skip", "crash" or "flaky", or
// "invalid".
func (e Expect) String() string {
	switch e {
	case ExpectPass:
		return "pass"
	case ExpectFail:
		return "fail"
	case ExpectSkip:
		return "skip"
	case ExpectCrash:
		return "crash"
	case ExpectFlaky:
		return "flaky"
	}
	return "invalid"
}

// Result is the observed outcome of a test or subtest, with the statuses
// of wptrunner. For a testharness test-level (harness) result, ResultPass
// stands for OK.
//
// The zero value, ResultNone, means nothing was recorded. It is a harness
// bug, not a test outcome: Run fails the Go test for it whatever the
// expectation says, and update mode does not write it.
type Result uint8

// Observed results.
const (
	ResultNone               Result = iota // nothing recorded; always an error
	ResultPass                             // PASS, or OK for a harness status
	ResultFail                             // FAIL
	ResultError                            // ERROR: the test itself broke
	ResultTimeout                          // TIMEOUT
	ResultNotRun                           // NOTRUN
	ResultPreconditionFailed               // PRECONDITION_FAILED (optional feature absent)
	ResultCrash                            // CRASH: the renderer or engine panicked; needs ExpectCrash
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

// Matches reports whether r satisfies e. ResultNone satisfies nothing.
// ExpectSkip is satisfied by nothing either, since a skipped test has no
// result.
func (e Expect) Matches(r Result) bool {
	switch {
	case r == ResultNone:
		return false
	case e == ExpectPass:
		return r == ResultPass
	case e == ExpectFail:
		return r != ResultPass && r != ResultCrash
	case e == ExpectCrash:
		return r == ResultCrash
	case e == ExpectFlaky:
		return r != ResultCrash
	}
	return false
}

// KeyKind says what part of a test a Key names.
type KeyKind uint8

// Key kinds. The zero value is KeyTest.
const (
	// KeyTest is the test-level result: the reftest or crashtest result,
	// or a testharness test's harness status (OK, ERROR, TIMEOUT). It
	// does not cover the test's subtests, as in wptrunner.
	KeyTest KeyKind = iota
	// KeySubtest is one named subtest.
	KeySubtest
	// KeyAllSubtests ("*" in the file) is the default for every subtest
	// of the test that has no KeySubtest entry.
	KeyAllSubtests
)

// Key names a test, one of its subtests, or all of its subtests. Subtest
// is used only with KeySubtest; it may be "".
type Key struct {
	Test    string  // test URL, as Item.URL
	Subtest string  // WPT subtest name; only with KeySubtest
	Kind    KeyKind // test level, one subtest, or all subtests
}

// Expectation is one status line of an expectation file.
type Expectation struct {
	Key    Key    // what the line is about
	Expect Expect // the expected outcome
	// Reason says why. Required for everything but pass; pass lines exist
	// only to override a KeyAllSubtests entry for one subtest. Reasons
	// starting "new:" are written by update mode and make a normal Run
	// fail until a person replaces them.
	Reason string
}

// Expectations is a parsed expectation file. The zero value is empty and
// ready to use; with it every test is expected to pass. It is read-only
// after ParseExpectations, so its methods are safe for concurrent use;
// Run keeps its own copy for update mode.
type Expectations struct {
	// Header holds the comment lines before the first entry, without
	// the leading "# ". WriteTo writes it back, so the regeneration
	// command survives an update.
	Header []string

	m     map[Key]Expectation
	fuzzy map[string][]FuzzyRule // test URL -> overrides
}

// ParseExpectations reads an expectation file (format in DESIGN.md).
// name is used in errors only. It returns a *SyntaxError wrapping
// ErrExpectations for an unknown status, a non-pass line without a
// reason, a test URL not starting with "/", a malformed quoted subtest
// name, a bad fuzzy line, or a duplicate key; and one wrapping ErrLimit
// over lim.MaxExpectBytes or lim.MaxLineBytes. Entries are not checked
// against a manifest here; Run reports those as stale. A zero lim means
// DefaultLimits. It reads r to EOF or the first error and does not close
// it. The result is owned by the caller.
func ParseExpectations(r io.Reader, name string, lim Limits) (*Expectations, error) {
	panic(unimplemented)
}

// Lookup returns the expectation for k: the exact entry if any; for a
// KeySubtest key with no entry, the test's KeyAllSubtests entry; else
// ExpectPass with ok false. A KeyTest key never falls back to anything.
func (e *Expectations) Lookup(k Key) (x Expectation, ok bool) {
	panic(unimplemented)
}

// Fuzzy returns the fuzzy overrides for a reftest ("fuzzy" lines), in
// file order, for use as the first source of ResolveFuzzy.
func (e *Expectations) Fuzzy(test string) []FuzzyRule {
	panic(unimplemented)
}

// Entries returns all status entries sorted by Test, then KeyTest,
// KeyAllSubtests, then subtests by name in byte order. The slice is new
// on each call and owned by the caller.
func (e *Expectations) Entries() []Expectation {
	panic(unimplemented)
}

// WriteTo writes the canonical format: the Header lines (each prefixed
// "# "), a blank line, then per test its fuzzy lines and its status lines
// in Entries order. Comments between entries are not kept. Writing a
// parsed canonical file back reproduces it byte for byte.
func (e *Expectations) WriteTo(w io.Writer) (int64, error) {
	panic(unimplemented)
}
