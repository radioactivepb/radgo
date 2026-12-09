package semver

// Op is a comparison operator in a Comparator. The zero Op is not valid.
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
	panic(errUnimplemented)
}

// Comparator is one primitive comparison, such as ">=1.2.3", that a
// Range is made of after desugaring.
type Comparator struct {
	Op      Op
	Version Version
}

// Matches reports whether v satisfies the comparison by precedence alone
// (Compare), ignoring the pre-release rule that Range.Contains applies.
// A Comparator with an unknown Op matches nothing.
func (c Comparator) Matches(v Version) bool {
	panic(errUnimplemented)
}

// String returns the comparator as Range.String writes it: the operator
// (none for OpEQ) followed by the version, with no blank between them.
func (c Comparator) String() string {
	panic(errUnimplemented)
}

// Range is a parsed node-semver version range: a union (||) of
// intersections (blank-separated) of comparators, kept in desugared form.
//
// The zero Range matches no version and its String is "<0.0.0-0". It is
// not the same as the parsed empty range or "*", which match every
// version (but, without IncludePrerelease, no pre-release).
//
// A Range is immutable and safe for concurrent use.
type Range struct {
	sets              [][]Comparator // nil: the zero Range, matches nothing
	includePrerelease bool
}

// ParseRange parses s as a node-semver 7.x range, in the dialect and
// with the limits of opt; nil means the Strict dialect (versions inside
// the range written without "v") with the default limits.
//
// The grammar is node-semver's (https://github.com/npm/node-semver,
// "Ranges"):
//
//	range-set  = range ( "||" range )*
//	range      = hyphen | simple ( " " simple )* | ""
//	hyphen     = partial " - " partial
//	simple     = primitive | partial | tilde | caret
//	primitive  = ( "<" | ">" | ">=" | "<=" | "=" ) partial
//	partial    = xr ( "." xr ( "." xr qualifier? )? )?
//	xr         = "x" | "X" | "*" | number
//	tilde      = ( "~" | "~>" ) partial
//	caret      = "^" partial
//
// Desugaring follows node-semver exactly, including its upper bounds
// with "-0" ("^1.2.3" is ">=1.2.3 <2.0.0-0", "~0.2" is
// ">=0.2.0 <0.3.0-0", "^0.0.3" is ">=0.0.3 <0.0.4-0"), and Range.String
// returns the same text as node-semver's Range.range, so its range-parse
// fixtures apply directly. An empty string, "*", "x" and "X" match any
// version.
//
// Errors are a *SyntaxError wrapping ErrInvalid, ErrTooLarge (s over
// MaxRangeLength bytes, more than MaxComparators comparators, a version
// over MaxLength or MaxIdentifiers), ErrOverflow (a number above
// math.MaxUint64, including one produced by desugaring, such as the
// upper bound of "^18446744073709551615.0.0") or ErrUnsupported (the
// GoModule dialect, or an unknown one).
func ParseRange(s string, opt *Options) (Range, error) {
	panic(errUnimplemented)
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
// patch as v. Build metadata, of v and in r, is ignored.
func (r Range) Contains(v Version) bool {
	panic(errUnimplemented)
}

// Max returns the highest-precedence version in vs that r contains, and
// false if there is none. Of versions with equal precedence the first in
// vs is returned. It is node-semver's maxSatisfying.
func (r Range) Max(vs []Version) (Version, bool) {
	panic(errUnimplemented)
}

// Min returns the lowest-precedence version in vs that r contains, and
// false if there is none. Of versions with equal precedence the first in
// vs is returned. It is node-semver's minSatisfying.
func (r Range) Min(vs []Version) (Version, bool) {
	panic(errUnimplemented)
}

// Sets returns the desugared comparators: one slice per || alternative,
// each holding comparators that must all match. "*" gives one empty
// alternative; the zero Range gives nil. The slices are newly allocated.
func (r Range) Sets() [][]Comparator {
	panic(errUnimplemented)
}

// IncludePrerelease reports whether r was parsed with
// Options.IncludePrerelease.
func (r Range) IncludePrerelease() bool { return r.includePrerelease }

// String returns the desugared range as node-semver's Range.range does:
// comparators joined by " ", alternatives by "||", "" for "*". The zero
// Range gives "<0.0.0-0", which parses to a Range that also matches
// nothing. For any other Range, ParseRange of the result with the same
// IncludePrerelease gives a Range with the same Sets.
func (r Range) String() string {
	panic(errUnimplemented)
}

// MarshalText implements encoding.TextMarshaler. It returns String and
// never fails. The text loses IncludePrerelease and the original
// spelling.
func (r Range) MarshalText() ([]byte, error) {
	return []byte(r.String()), nil
}

// UnmarshalText implements encoding.TextUnmarshaler with
// ParseRange(string(text), nil). On error *r is not changed.
func (r *Range) UnmarshalText(text []byte) error {
	q, err := ParseRange(string(text), nil)
	if err != nil {
		return err
	}
	*r = q
	return nil
}
