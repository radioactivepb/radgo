package semver

import (
	"slices"
	"strconv"
)

// Op is a comparison operator in a Comparator. The zero Op is not valid:
// a Comparator holding it matches nothing.
type Op uint8

// The comparison operators.
const (
	OpEQ Op = iota + 1 // "=", written as nothing by Range.String
	OpLT               // "<"
	OpLE               // "<="
	OpGT               // ">"
	OpGE               // ">="
)

// String returns the operator as written in a range: "=", "<", "<=", ">"
// or ">=", or "Op(n)" for an unknown value.
func (o Op) String() string {
	switch o {
	case OpEQ:
		return "="
	case OpLT:
		return "<"
	case OpLE:
		return "<="
	case OpGT:
		return ">"
	case OpGE:
		return ">="
	}
	return "Op(" + strconv.Itoa(int(o)) + ")"
}

// Comparator is one primitive comparison, such as ">=1.2.3", that a
// Range is made of after desugaring. It is a plain value, safe for
// concurrent use. The zero Comparator (Op 0) matches nothing.
//
// A Comparator from Range.Sets never has build metadata: ParseRange drops
// it, as node-semver does. A Comparator built by hand may have some;
// Matches ignores it and String writes it.
type Comparator struct {
	Op      Op      // the operator; 0 is not valid and matches nothing
	Version Version // the version compared against, by precedence
}

// Matches reports whether v satisfies the comparison by precedence alone
// (Compare, so build metadata is ignored), without the pre-release rule
// that Range.Contains applies. A Comparator with an unknown Op matches
// nothing.
func (c Comparator) Matches(v Version) bool {
	d := Compare(v, c.Version)
	switch c.Op {
	case OpEQ:
		return d == 0
	case OpLT:
		return d < 0
	case OpLE:
		return d <= 0
	case OpGT:
		return d > 0
	case OpGE:
		return d >= 0
	}
	return false
}

// String returns the comparator as Range.String writes it: the operator
// (none for OpEQ) followed by the version, with no blank between them.
// Build metadata of the version, which only a hand-built Comparator can
// have, is written as well.
func (c Comparator) String() string {
	return string(c.appendTo(nil))
}

func (c Comparator) appendTo(b []byte) []byte {
	if c.Op != OpEQ {
		b = append(b, c.Op.String()...)
	}
	return c.Version.appendTo(b)
}

// Range is a parsed node-semver version range: a union (||) of
// intersections (blank-separated) of comparators, kept in the desugared,
// normalized form described at ParseRange.
//
// The zero Range matches no version and its String is "<0.0.0-0". It is
// not the same as a range parsed from "" or "*": those match every
// version, except that without IncludePrerelease they match no
// pre-release (a pre-release needs a comparator naming the same
// major.minor.patch, and "*" names none).
//
// Range has neither MarshalText nor UnmarshalText: its text form cannot
// carry IncludePrerelease, so a round trip through text could change
// what it matches. Store the source string and the option, and call
// ParseRange when loading. (Text methods with an encoding that keeps the
// option may be added later.)
//
// A Range is immutable and safe for concurrent use. It is not
// comparable with ==; compare String and IncludePrerelease instead.
type Range struct {
	sets              [][]Comparator // nil: the zero Range, matches nothing
	includePrerelease bool
}

// ParseRange parses s as a node-semver 7.x range, in the dialect and
// with the limits of opt. nil means the Strict dialect with the default
// limits, which for ranges is node-semver's default grammar: versions
// inside a range may be written "v1.2.3" or "=1.2.3" and partially
// ("1.2"), and a blank may follow an operator (">= 1.2.3"). See Dialect
// for NPMLoose and GoModule.
//
// The grammar is node-semver's range.bnf, verbatim:
//
//	range-set  ::= range ( logical-or range ) *
//	logical-or ::= ( ' ' ) * '||' ( ' ' ) *
//	range      ::= hyphen | simple ( ' ' simple ) * | ''
//	hyphen     ::= partial ' - ' partial
//	simple     ::= primitive | partial | tilde | caret
//	primitive  ::= ( '<' | '>' | '>=' | '<=' | '=' ) partial
//	partial    ::= xr ( '.' xr ( '.' xr qualifier ? )? )?
//	xr         ::= 'x' | 'X' | '*' | nr
//	nr         ::= '0' | [1-9] ( [0-9] ) *
//	tilde      ::= '~' partial
//	caret      ::= '^' partial
//	qualifier  ::= ( '-' pre )? ( '+' build )?
//	pre        ::= parts
//	build      ::= parts
//	parts      ::= part ( '.' part ) *
//	part       ::= nr | [-0-9A-Za-z]+
//
// As node-semver's implementation (wider than its BNF) does, it also
// accepts "~>" as tilde, an optional "v" or "=" before a version, blanks
// between an operator and its version, and any run of blanks where the
// BNF has one space.
//
// # Desugaring
//
// Tilde, caret, x-ranges, partial versions and hyphen ranges become
// primitive comparators exactly as in node-semver 7.7.2, with "-0" on
// exclusive upper bounds so that pre-releases of the next version are
// excluded: "^1.2.3" is ">=1.2.3 <2.0.0-0", "~1.2" is ">=1.2.0
// <1.3.0-0", "^0.0.3" is ">=0.0.3 <0.0.4-0", "1.x" is ">=1.0.0
// <2.0.0-0", ">1.2" is ">=1.3.0", "<=1.2" is "<1.3.0-0", "1.2 - 2" is
// ">=1.2.0 <3.0.0-0", "1.2.3 - 2.3.4" is ">=1.2.3 <=2.3.4", and ">*" or
// "<*" is "<0.0.0-0" (nothing). Options.IncludePrerelease changes some
// lower and hyphen upper bounds; see there.
//
// # Normalization
//
// Then, as node-semver's Range constructor, so that Range.String is
// byte-identical to node-semver's Range.range:
//
//   - build metadata is dropped from every version in the range, as
//     node-semver writes comparators without it: "1.2.3+b" is "1.2.3",
//     ">=1.2.3+b <2" is ">=1.2.3 <2.0.0-0", "1.2.3+a - 2.0.0+b" is
//     ">=1.2.3 <=2.0.0" (build metadata never affects matching anyway);
//   - blank runs collapse to one space and the ends are trimmed (ASCII
//     blanks only; node-semver's JavaScript \s also takes Unicode
//     spaces, which here are an error, a listed difference);
//   - in each set, ">=0.0.0" (">=0.0.0-0" with IncludePrerelease) is
//     replaced by "*"; a repeated comparator is kept once, at its first
//     position, judged after build metadata is dropped ("1.2.3+a
//     1.2.3+b" is "1.2.3"); "*" is dropped from a set that has other comparators;
//     a set containing "<0.0.0-0" becomes just "<0.0.0-0";
//   - with several alternatives, sets that are "<0.0.0-0" are dropped
//     (if all are, the first is kept), and if any remaining set is
//     exactly "*" the whole range becomes "*" (String "").
//
// Contradictory sets such as "1.2.3 2.0.0" are kept as written, as
// node-semver does; they just match nothing.
//
// Errors are a *SyntaxError wrapping ErrInvalid, ErrTooLarge (s over
// MaxRangeLength bytes, more than MaxComparators comparators, a version
// over MaxLength bytes), ErrOverflow (a number above math.MaxUint64,
// including one produced by desugaring, such as the upper bound of
// "^18446744073709551615.0.0") or ErrUnsupported (the GoModule dialect,
// or an unknown one). In the NPMLoose dialect an unparseable comparator
// is an error, where node-semver drops it silently.
//
// The returned Range shares no memory with s or opt.
func ParseRange(s string, opt *Options) (Range, error) {
	o := resolve(opt)
	return parseRange(s, &o)
}

// MustParseRange is like ParseRange(s, nil) but panics with the error if
// s is not a valid range. It is meant for literals in code and tests.
func MustParseRange(s string) Range {
	r, err := ParseRange(s, nil)
	if err != nil {
		panic(err)
	}
	return r
}

// Contains reports whether v satisfies r: whether, for some ||
// alternative, v matches every comparator in it, and, unless r was
// parsed with IncludePrerelease, v has no pre-release or some comparator
// of that alternative has a pre-release and the same major, minor and
// patch as v. Build metadata, of v and in r, is ignored. The zero Range
// contains nothing.
func (r Range) Contains(v Version) bool {
	for _, set := range r.sets {
		if r.setContains(set, v) {
			return true
		}
	}
	return false
}

// setContains is node-semver's testSet.
func (r Range) setContains(set []Comparator, v Version) bool {
	for _, c := range set {
		if !c.Matches(v) {
			return false
		}
	}
	if v.pre == "" || r.includePrerelease {
		return true
	}
	for _, c := range set {
		w := c.Version
		if w.pre != "" && w.major == v.major && w.minor == v.minor && w.patch == v.patch {
			return true
		}
	}
	return false
}

// MaxSatisfying returns the highest-precedence version in vs that r
// contains, and false if there is none (the zero Version is then
// returned). Of versions with equal precedence the first in vs is
// returned. vs is only read. It is node-semver's maxSatisfying.
func (r Range) MaxSatisfying(vs []Version) (Version, bool) {
	return r.pick(vs, 1)
}

// pick returns the first contained version of vs that no later one beats
// in direction dir (1: highest, -1: lowest).
func (r Range) pick(vs []Version, dir int) (Version, bool) {
	var best Version
	found := false
	for _, v := range vs {
		if !r.Contains(v) {
			continue
		}
		if !found || Compare(v, best)*dir > 0 {
			best, found = v, true
		}
	}
	return best, found
}

// MinSatisfying returns the lowest-precedence version in vs that r
// contains, and false if there is none (the zero Version is then
// returned). Of versions with equal precedence the first in vs is
// returned. vs is only read. It is node-semver's minSatisfying.
func (r Range) MinSatisfying(vs []Version) (Version, bool) {
	return r.pick(vs, -1)
}

// Sets returns the normalized comparators: one slice per || alternative,
// each holding comparators that must all match. "*" gives one empty
// alternative; the zero Range gives nil. The slices are newly allocated
// on each call, so the caller may modify them without affecting r.
func (r Range) Sets() [][]Comparator {
	if r.sets == nil {
		return nil
	}
	out := make([][]Comparator, len(r.sets))
	for i, set := range r.sets {
		out[i] = slices.Clone(set)
		if out[i] == nil {
			out[i] = []Comparator{}
		}
	}
	return out
}

// IncludePrerelease reports whether r was parsed with
// Options.IncludePrerelease. It is false for the zero Range.
func (r Range) IncludePrerelease() bool { return r.includePrerelease }

// String returns the normalized range as node-semver's Range.range does:
// comparators joined by " ", alternatives by "||" with no blanks, "" for
// "*". The zero Range gives "<0.0.0-0", which parses to a Range that
// also matches nothing. For any other Range, ParseRange of the result
// with the same Options gives a Range that contains exactly the same
// versions, and almost always the same Sets: the exception, as in
// node-semver, is a ">=0.0.0" comparator that was written in a form the
// normalization does not recognize as "*" (">=v0.0.0", or ">=00.0.0" in
// the NPMLoose dialect), which the second parse turns into "*". A third
// parse changes nothing. The text does not record IncludePrerelease.
func (r Range) String() string {
	if r.sets == nil {
		return nullSet
	}
	var b []byte
	for i, set := range r.sets {
		if i > 0 {
			b = append(b, "||"...)
		}
		for k, c := range set {
			if k > 0 {
				b = append(b, ' ')
			}
			b = c.appendTo(b)
		}
	}
	return string(b)
}
