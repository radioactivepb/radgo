package diff

import (
	"errors"
	"fmt"
	"math"
	"strconv"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Sentinel errors. Functions say which of them they can return; the
// returned error usually wraps the sentinel with more context, so test
// with errors.Is.
var (
	// ErrTooLarge means an input went over a hard limit: too many lines
	// or tokens (Options.MaxElements, ApplyOptions.MaxElements), a patch
	// too big to parse (ParseOptions.MaxSize), or a patch whose hunks
	// could not be placed within ApplyOptions.MaxWork. Every such error
	// is a *LimitError naming the limit. A diff that runs out of
	// Options.MaxWork is not an error: it finishes with a non-minimal
	// result instead (see Options.MaxWork).
	ErrTooLarge = errors.New("diff: input too large")

	// ErrUnsupported means the input uses a feature this package
	// recognises but does not handle: Parse finding a context, normal or
	// ed diff, or Apply given a FilePatch with Binary set. It wraps
	// errors.ErrUnsupported, so errors.Is(err, errors.ErrUnsupported)
	// also holds for it.
	ErrUnsupported = errs.Unsupported("diff: unsupported operation")

	// ErrInvalid means an argument is malformed: an option set to a
	// value outside its named constants (an Algorithm, Space or Unit
	// that is not one of the constants below),
	// or a FilePatch that cannot be written or applied as it stands
	// (hunk counts that do not match their lines, hunks out of order or
	// overlapping, a Line with an unknown Op or a misplaced newline).
	ErrInvalid = errors.New("diff: invalid argument")

	// ErrRejected is matched by every *RejectError, so callers that do
	// not need the details can test errors.Is(err, ErrRejected).
	ErrRejected = errors.New("diff: hunks rejected")
)

// A LimitError reports that an input went over a limit. It matches
// ErrTooLarge with errors.Is.
type LimitError struct {
	// Limit is the name of the option field that was exceeded, such as
	// "MaxElements" or "MaxSize", without the name of its options type.
	Limit string

	// Max is the limit's value in effect (after defaults were applied),
	// in the unit of that field.
	Max int64
}

// Error returns a message such as "diff: input exceeds MaxElements
// (2097152)".
func (e *LimitError) Error() string {
	return "diff: input exceeds " + e.Limit + " (" + strconv.FormatInt(e.Max, 10) + ")"
}

// Is reports whether target is ErrTooLarge.
func (e *LimitError) Is(target error) bool { return target == ErrTooLarge }

// Default limits and settings. The limits are safe for untrusted input
// and generous for real files. Each is used when the option field named
// in its comment is zero.
const (
	// DefaultMaxElements is the most lines or tokens each input may have
	// (per side). Options.MaxElements, ApplyOptions.MaxElements.
	DefaultMaxElements = 1 << 21

	// DefaultMaxCost is the number of search rounds after which one
	// Myers split stops looking for the best split point and takes the
	// best one found so far. Options.MaxCost.
	DefaultMaxCost = 4096

	// DefaultMaxWork is the total work one diff may do, in work units
	// (see Options.MaxWork). Options.MaxWork.
	DefaultMaxWork = 1 << 28

	// DefaultContext is the number of unchanged lines shown around each
	// change in a unified diff. UnifiedOptions.Context.
	DefaultContext = 3

	// DefaultMaxPatchSize is the largest patch Parse reads, in bytes.
	// ParseOptions.MaxSize.
	DefaultMaxPatchSize = 64 << 20

	// DefaultFuzz is the number of context lines Apply may ignore at
	// each end of a hunk that does not otherwise fit. ApplyOptions.Fuzz.
	DefaultFuzz = 2

	// DefaultMaxApplyWork is the total work Apply may spend finding
	// where hunks fit, in line comparisons. ApplyOptions.MaxWork.
	DefaultMaxApplyWork = 1 << 28
)

// An Op says what an Edit or a Line does.
type Op uint8

// The operations. The zero Op is Equal.
const (
	Equal  Op = iota // present in both the old and the new version
	Delete           // present only in the old version
	Insert           // present only in the new version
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

// An Edit is one step of a Script: the elements a[AStart:AEnd] of the
// old sequence and b[BStart:BEnd] of the new one.
//
// For Equal the two ranges hold elements that compare equal; they have
// the same length, except in a Script from Text with options that ignore
// differences (see Text).
// For Delete the b range is empty (BStart == BEnd is the position in b
// where the deleted elements were); for Insert the a range is empty.
//
// The unit of the four fields depends on the function that made the
// Script: element indices for Slices, byte offsets for Text. The zero
// Edit is an empty Equal at the start of both sequences; it never appears
// in a Script.
type Edit struct {
	Op           Op
	AStart, AEnd int
	BStart, BEnd int
}

// A Script is an edit script: the edits that turn an old sequence a into
// a new sequence b, in order.
//
// Edits covers both sequences without gaps or overlaps: the first edit
// starts at 0 in both, each edit starts where the previous one ended, and
// the last one ends at the ends of a and b. No edit is empty, and two
// neighbouring edits never have the same Op, except that a Delete may be
// followed by an Insert: that pair is a replacement, and the Delete always
// comes first. Two empty sequences give an empty Edits.
//
// The zero Script is the script of two empty sequences. A Script is
// plain data; it does not refer to the sequences it was made from.
type Script struct {
	Edits []Edit

	// Minimal reports whether the script is a shortest edit script: one
	// whose Dist is as small as possible (len(a)+len(b) minus twice the
	// length of a longest common subsequence). It is false when
	// Options.MaxCost or Options.MaxWork cut the search short; the
	// script is correct either way.
	Minimal bool
}

// Dist returns the number of deleted plus inserted elements (or bytes,
// for a Script from Text).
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

// Unchanged reports whether the script has no Delete or Insert edit,
// that is, whether the two sequences compared equal.
func (s Script) Unchanged() bool {
	for _, e := range s.Edits {
		if e.Op != Equal {
			return false
		}
	}
	return true
}

// Group splits the script into hunks, the blocks of a unified diff: each
// group holds a run of changes with up to context unchanged elements
// before and after it, and two runs of changes separated by at most
// 2*context unchanged elements share a group. Equal edits at the ends of
// a group are cut down to context elements. A negative context counts as
// zero. A script without changes gives no groups.
//
// Group counts in the Script's own unit. It is meant for scripts from
// Slices, where that unit is elements (such as lines from SplitLines);
// on a Script from Text it would count bytes. To group a text by lines,
// split it with SplitLines and call Slices.
//
// The groups are new slices of new Edits; s is not modified.
func (s Script) Group(context int) [][]Edit {
	if context < 0 {
		context = 0
	}
	var groups [][]Edit
	var cur []Edit
	for i, e := range s.Edits {
		if e.Op != Equal {
			cur = append(cur, e)
			continue
		}
		n := e.AEnd - e.AStart
		first, last := i == 0, i == len(s.Edits)-1
		switch {
		case first && last:
			// No changes at all.
		case first:
			k := min(n, context)
			cur = append(cur, Edit{Equal, e.AEnd - k, e.AEnd, e.BEnd - k, e.BEnd})
		case last:
			k := min(n, context)
			cur = append(cur, Edit{Equal, e.AStart, e.AStart + k, e.BStart, e.BStart + k})
		case n-context <= context: // n <= 2*context without overflow
			cur = append(cur, e)
		default:
			cur = append(cur, Edit{Equal, e.AStart, e.AStart + context, e.BStart, e.BStart + context})
			groups = append(groups, trimEmpty(cur))
			cur = []Edit{{Equal, e.AEnd - context, e.AEnd, e.BEnd - context, e.BEnd}}
		}
	}
	if len(cur) > 0 {
		cur = trimEmpty(cur)
		for _, e := range cur {
			if e.Op != Equal {
				groups = append(groups, cur)
				break
			}
		}
	}
	return groups
}

// trimEmpty drops the empty Equal edits that a zero context leaves at the
// ends of a group.
func trimEmpty(g []Edit) []Edit {
	for len(g) > 0 && g[0].Op == Equal && g[0].AStart == g[0].AEnd {
		g = g[1:]
	}
	for len(g) > 0 && g[len(g)-1].Op == Equal && g[len(g)-1].AStart == g[len(g)-1].AEnd {
		g = g[:len(g)-1]
	}
	return g
}

// An Algorithm chooses how an edit script is found.
type Algorithm uint8

// The algorithms. The zero Algorithm is Myers.
const (
	// Myers finds a shortest edit script with E. W. Myers' O(ND)
	// algorithm (1986) in its linear-space form: time proportional to
	// the input size times the number of differences, memory
	// proportional to the input size. Options.MaxCost and
	// Options.MaxWork bound the time.
	Myers Algorithm = iota
)

// String returns "myers", or "Algorithm(n)" for other values.
func (a Algorithm) String() string {
	switch a {
	case Myers:
		return "myers"
	}
	return "Algorithm(" + strconv.Itoa(int(a)) + ")"
}

// Space says which white space differences a text comparison ignores.
// White space here means space, tab, vertical tab, form feed and carriage
// return; newlines end lines and are never ignored.
type Space uint8

// The white space modes. The zero Space compares white space exactly.
const (
	// SpaceExact treats every white space character as significant.
	SpaceExact Space = iota

	// SpaceAtEOL ignores white space at the end of a line, so "x  \n"
	// equals "x\n" (diff -Z, git --ignore-space-at-eol).
	SpaceAtEOL

	// SpaceChange ignores how much white space there is: any run of
	// white space equals any other non-empty run, and white space at the
	// end of a line is ignored. "a  b" equals "a b" but not "ab"
	// (diff -b).
	SpaceChange

	// SpaceAll ignores all white space, so "a b" equals "ab" (diff -w).
	SpaceAll
)

// Options control Slices, Text and Unified. A nil *Options or the
// zero Options means all defaults: Myers, the default limits, exact
// comparison. The functions copy what they need; changing the Options
// afterwards has no effect, and one Options may be shared by goroutines
// that do not change it.
//
// A limit (MaxElements, MaxCost, MaxWork) of zero means its default, a
// negative one no limit, for trusted input only.
type Options struct {
	// Algorithm chooses the diff algorithm. Zero means Myers. A value
	// that is not one of the Algorithm constants gives ErrInvalid.
	Algorithm Algorithm

	// MaxElements is the most elements each input may have after
	// splitting: lines for Unified, tokens for Text, elements
	// for Slices. More gives a *LimitError (ErrTooLarge). Zero means
	// DefaultMaxElements.
	MaxElements int

	// MaxCost bounds the effort of each Myers split. The search for a
	// split point proceeds in rounds, each allowing one more difference
	// from both ends, so a region with D differences needs about D/2
	// rounds. After MaxCost rounds the search stops and splits at the
	// point that got furthest; the script stays correct but may be
	// longer than necessary (Script.Minimal is false). Zero means
	// DefaultMaxCost. A value of len(a)+len(b) or more never stops early.
	MaxCost int

	// MaxWork bounds the total work of one call, in work units: one unit
	// per element comparison, hash table operation or search step,
	// charged by every step of a call. When the budget is spent, each region not
	// yet compared is finished at once: its common prefix and suffix are
	// kept equal and the rest becomes one Delete and one Insert. That
	// finishing pass takes time linear in the remaining input and is not
	// charged, so a call never fails for lack of work; the result is
	// correct but not minimal (Script.Minimal is false). The result
	// depends only on the inputs and the options, never on the clock or
	// machine load. Zero means DefaultMaxWork.
	MaxWork int64

	// The fields below apply to Text and Unified, which compare
	// text. Slices ignores them; to compare elements loosely, map them
	// to keys first.

	// IgnoreCase makes letters that differ only in case compare equal,
	// using Unicode simple case folding (diff -i). Bytes that are not
	// valid UTF-8 are compared as they are.
	IgnoreCase bool

	// Space chooses which white space differences to ignore. Zero means
	// SpaceExact. A value that is not one of the Space constants gives
	// ErrInvalid.
	Space Space

	// StripCR makes a line ending "\r\n" equal to the same line ending
	// "\n" (diff --strip-trailing-cr).
	StripCR bool
}

// Slices compares two sequences and returns the edit script that turns a
// (the old sequence) into b (the new one). The script's edits are element
// indices into a and b.
//
// Slices returns a *LimitError (ErrTooLarge) if either slice has more
// than MaxElements elements and ErrInvalid for an invalid Algorithm; it
// does not fail otherwise. The text fields of Options (IgnoreCase, Space, StripCR)
// are ignored.
//
// Elements are compared with ==. When T is an interface type and an
// element's dynamic type is not comparable (a slice, map or func),
// Slices panics, as using it as a map key would.
//
// Slices does not keep or modify a and b. It is safe to call from
// several goroutines at once, including on the same slices.
func Slices[T comparable](a, b []T, opt *Options) (Script, error) {
	o, err := opt.resolve()
	if err != nil {
		return Script{}, err
	}
	if len(a) > o.MaxElements || len(b) > o.MaxElements {
		return Script{}, &LimitError{Limit: "MaxElements", Max: int64(o.MaxElements)}
	}
	ia, ib, work := intern(a, b, o.MaxWork)
	return compare(ia, ib, o, work), nil
}

// resolve returns a copy of o with the defaults filled in, or an error
// wrapping ErrInvalid for an option out of range.
func (o *Options) resolve() (Options, error) {
	var r Options
	if o != nil {
		r = *o
	}
	if r.Algorithm != Myers {
		return r, fmt.Errorf("%w: unknown Options.Algorithm %d", ErrInvalid, r.Algorithm)
	}
	if r.Space > SpaceAll {
		return r, fmt.Errorf("%w: unknown Options.Space %d", ErrInvalid, r.Space)
	}
	r.MaxElements = limit(r.MaxElements, DefaultMaxElements, math.MaxInt)
	r.MaxCost = limit(r.MaxCost, DefaultMaxCost, math.MaxInt)
	r.MaxWork = limit(r.MaxWork, DefaultMaxWork, math.MaxInt64)
	return r, nil
}

// limit resolves a limit option: zero means def, a negative value no
// limit (none, the largest value of the field's type).
func limit[T int | int64](v, def, none T) T {
	switch {
	case v == 0:
		return def
	case v < 0:
		return none
	}
	return v
}

// intern maps the elements of a and b to small integers, equal elements
// to equal integers, charging one work unit per element. It returns the
// budget left.
func intern[T comparable](a, b []T, work int64) (ia, ib []int, left int64) {
	ids := make(map[T]int, len(a))
	ia = make([]int, len(a))
	ib = make([]int, len(b))
	for i, x := range a {
		id, ok := ids[x]
		if !ok {
			id = len(ids)
			ids[x] = id
		}
		ia[i] = id
	}
	for i, x := range b {
		id, ok := ids[x]
		if !ok {
			id = len(ids)
			ids[x] = id
		}
		ib[i] = id
	}
	return ia, ib, work - int64(len(a)) - int64(len(b))
}
