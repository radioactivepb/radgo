package diff

import (
	"errors"
	"strconv"
)

// Sentinel errors. Functions document which of them they return; check
// with errors.Is, since they are usually wrapped with context.
var (
	// ErrTooLarge is returned when an input exceeds a limit: more
	// elements than Options.MaxElements, a patch larger than
	// ParseOptions.MaxSize, or a patch apply that runs out of
	// ApplyOptions.MaxWork. The error wrapping it names the limit.
	ErrTooLarge = errors.New("diff: input too large")

	// ErrUnsupported is returned for patch features this package
	// recognises but does not handle: git binary patches ("GIT binary
	// patch"), and applying a FilePatch that has Binary set.
	ErrUnsupported = errors.New("diff: unsupported patch feature")

	// ErrRejected is matched by every *RejectError, so callers that do not
	// need the hunk numbers can test errors.Is(err, ErrRejected).
	ErrRejected = errors.New("diff: hunks rejected")
)

// errUnimplemented is returned by the stubs of this sketch.
var errUnimplemented = errors.New("diff: unimplemented")

// Default limits. They are safe for untrusted input and generous for
// real files; each can be changed with the option field named in its
// comment, where zero means the default.
const (
	// DefaultMaxElements caps the length of each input sequence (lines,
	// words, runes or slice elements, per side). Options.MaxElements.
	DefaultMaxElements = 1 << 21

	// DefaultMaxCost is the smallest per-split edit cost at which the
	// Myers search stops looking for a minimal middle snake and takes the
	// best diagonal so far (GNU diff's "too expensive" heuristic).
	// Options.MaxCost.
	DefaultMaxCost = 1024

	// DefaultMaxWork caps the total work of one diff, counted in
	// diagonal steps across every split. Options.MaxWork.
	DefaultMaxWork = 1 << 30

	// DefaultContext is the number of unchanged lines around each hunk,
	// as in diff -u and git diff. UnifiedOptions.Context.
	DefaultContext = 3

	// DefaultMaxPatchSize caps the bytes Parse reads. ParseOptions.MaxSize.
	DefaultMaxPatchSize = 64 << 20

	// DefaultFuzz is the number of context lines Apply may ignore at each
	// end of a hunk that does not match exactly, as GNU patch's default
	// fuzz factor. ApplyOptions.Fuzz.
	DefaultFuzz = 2

	// DefaultMaxApplyWork caps the line comparisons Apply spends looking
	// for the places hunks fit. ApplyOptions.MaxWork.
	DefaultMaxApplyWork = 1 << 28

	// DefaultMarkerSize is the length of conflict markers ("<<<<<<<").
	// MergeOptions.MarkerSize.
	DefaultMarkerSize = 7
)

// An Op says what an Edit does.
type Op uint8

// The edit operations. The zero Op is Equal.
const (
	Equal  Op = iota // elements are in both sequences
	Delete           // elements of a are not in b
	Insert           // elements of b are not in a
)

// String returns "equal", "delete" or "insert", or "Op(n)" for other
// values.
func (o Op) String() string {
	switch o {
	case Equal:
		return "equal"
	case Delete:
		return "delete"
	case Insert:
		return "insert"
	}
	return "Op(" + strconv.Itoa(int(o)) + ")"
}

// An Edit is one run of a Script: the elements a[AStart:AEnd] and
// b[BStart:BEnd]. For Equal the two ranges have the same length and equal
// elements; for Delete the b range is empty (BStart == BEnd, the position
// in b where the deletion happens); for Insert the a range is empty.
//
// The units are those of the function that made the Script: element
// indices for Slices, byte offsets for Text.
type Edit struct {
	Op           Op
	AStart, AEnd int
	BStart, BEnd int
}

// A Script is an edit script: the edits that turn a into b, in order.
//
// Edits covers both sequences without gaps: the first edit starts at 0 in
// both, each edit starts where the previous one ended, and the last ends
// at len(a) and len(b). No edit is empty, and two adjacent edits never
// have the same Op. Where elements are replaced, the Delete comes first
// and the Insert follows it, as in diff output. Two empty inputs give an
// empty Edits.
//
// The zero Script is the script of two empty sequences.
type Script struct {
	Edits []Edit

	// Minimal reports whether the script is a shortest edit script (its
	// Dist is len(a)+len(b)-2*LCS). It is false for the Patience and
	// Histogram algorithms, which do not promise minimality, and for
	// Myers when Options.MaxCost or Options.MaxWork cut the search
	// short; the script is still correct.
	Minimal bool
}

// Dist returns the number of deleted plus inserted elements.
func (s Script) Dist() int {
	n := 0
	for _, e := range s.Edits {
		switch e.Op {
		case Delete:
			n += e.AEnd - e.AStart
		case Insert:
			n += e.BEnd - e.BStart
		}
	}
	return n
}

// Unchanged reports whether the script has no Delete or Insert edits,
// that is, whether the two sequences were equal.
func (s Script) Unchanged() bool {
	for _, e := range s.Edits {
		if e.Op != Equal {
			return false
		}
	}
	return true
}

// Group splits the script into hunks the way diff -u does: each group
// holds a run of changes with up to context unchanged elements on each
// side, and changes separated by at most 2*context unchanged elements
// share a group. Equal edits at the ends of a group are trimmed to
// context elements. A negative context is treated as zero. An unchanged
// script gives no groups.
//
// The groups are new slices; s is not modified.
func (s Script) Group(context int) [][]Edit {
	panic("unimplemented")
}

// An Algorithm chooses how Slices, Text, Unified and Merge find an edit
// script.
type Algorithm uint8

// The algorithms. The zero Algorithm is Myers.
const (
	// Myers is the O(ND) algorithm of E. W. Myers (1986) with the
	// linear-space divide-and-conquer refinement (section 4b), as in GNU
	// diff and git: minimal unless Options.MaxCost or Options.MaxWork
	// stop it.
	Myers Algorithm = iota

	// Patience matches lines that occur exactly once in both inputs,
	// keeps the longest increasing run of those matches, and recurses
	// between them, falling back to Myers where there are no unique
	// lines (git diff --patience). Not minimal; often more readable on
	// source code with moved blocks.
	Patience

	// Histogram is git's extension of patience: it anchors on the
	// lowest-occurrence lines rather than only unique ones, and falls back
	// to Myers when a region's lines repeat too often (git diff
	// --histogram). Not minimal.
	Histogram
)

// String returns "myers", "patience" or "histogram", or "Algorithm(n)".
func (a Algorithm) String() string {
	switch a {
	case Myers:
		return "myers"
	case Patience:
		return "patience"
	case Histogram:
		return "histogram"
	}
	return "Algorithm(" + strconv.Itoa(int(a)) + ")"
}

// Space says which white space differences line comparisons ignore.
type Space uint8

// The white space modes. The zero Space compares exactly.
const (
	SpaceExact  Space = iota // compare white space exactly
	SpaceAtEOL               // ignore white space at line end (diff -Z, git --ignore-space-at-eol)
	SpaceChange              // ignore changes in the amount of white space (diff -b)
	SpaceAll                 // ignore all white space (diff -w)
)

// Options control Slices, Text, Unified and Merge. Nil or the zero Options
// mean all defaults: Myers with the default limits, exact comparison.
type Options struct {
	// Algorithm chooses the diff algorithm. Zero means Myers.
	Algorithm Algorithm

	// MaxElements caps the length of each input after splitting (lines
	// for Unified and Merge, tokens for Text, elements for Slices).
	// Longer input fails with an error wrapping ErrTooLarge. Zero means
	// DefaultMaxElements.
	MaxElements int

	// MaxCost is the edit cost (the D of Myers' paper) at which one
	// middle-snake search gives up on minimality and splits at the
	// diagonal that reached furthest. Zero means the larger of
	// DefaultMaxCost and the integer square root of len(a)+len(b), as GNU
	// diff does. Set it to len(a)+len(b) or more for a minimal diff
	// whatever the cost (MaxWork still applies).
	MaxCost int

	// MaxWork caps the total diagonal steps of one diff. When it runs out
	// the remaining regions are finished in linear time: their common
	// prefix and suffix are kept and the rest becomes one Delete and one
	// Insert. The result is correct but not minimal (Script.Minimal is
	// false). The output is deterministic: it depends only on the inputs
	// and options, never on the clock. Zero means DefaultMaxWork.
	MaxWork int64

	// The fields below change how lines and tokens compare in Text,
	// Unified and Merge. Output always shows the original text. Slices
	// ignores them; map elements to keys yourself.

	// IgnoreCase compares with Unicode simple case folding (diff -i).
	IgnoreCase bool

	// Space chooses which white space differences to ignore. Zero means
	// SpaceExact.
	Space Space

	// StripCR ignores a carriage return before a line's newline
	// (diff --strip-trailing-cr).
	StripCR bool
}

// Slices returns an edit script that turns a into b. Script edits are
// element indices into a and b.
//
// Slices does not retain a or b. It returns an error wrapping ErrTooLarge
// if either slice is longer than opt.MaxElements; it never fails
// otherwise. The text-comparison fields of Options are ignored.
//
// Slices is safe to call from several goroutines at once.
func Slices[T comparable](a, b []T, opt *Options) (Script, error) {
	return Script{}, errUnimplemented
}
