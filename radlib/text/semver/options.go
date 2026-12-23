package semver

import "math"

import "strconv"

// Default limits, used when the matching Options field is zero. Limits
// apply only when parsing strings (ParseWith, ParseRange and the
// UnmarshalText methods), not to versions built with New, the With
// methods or Inc, and not to formatting.
const (
	// DefaultMaxLength is the default limit on a version string, in
	// bytes; the same as node-semver's MAX_LENGTH. It also bounds the
	// number of identifiers, since each takes at least two bytes.
	DefaultMaxLength = 256

	// DefaultMaxRangeLength is the default limit on a range string, in
	// bytes.
	DefaultMaxRangeLength = 4096

	// DefaultMaxComparators is the default limit on the number of
	// comparators in a range after desugaring, summed over all its ||
	// alternatives. "^1.2.3" counts as two.
	DefaultMaxComparators = 256
)

// Dialect names a version syntax convention. The zero value is Strict.
//
// Every dialect parses to the same Version; only what is accepted
// differs. Version.String and Version.MarshalText always write the
// strict form, so a lenient input does not round-trip byte for byte.
//
// "Blanks" below means the ASCII whitespace bytes space, tab, line feed,
// vertical tab, form feed and carriage return. node-semver trims and
// collapses JavaScript's \s, which also covers Unicode spaces such as
// U+00A0 and U+FEFF; this package rejects those (a listed difference in
// DESIGN.md).
//
// Each constant says what the dialect accepts for a version, through
// ParseWith, and for the versions inside a range, through ParseRange.
type Dialect uint8

// The dialects.
const (
	// Strict accepts exactly SemVer 2.0.0 sections 2, 9 and 10 for a
	// version: the BNF of the specification and its suggested regular
	// expression. No leading "v", no blanks, no leading zeros in
	// numbers or numeric pre-release identifiers, no missing parts.
	//
	// For ranges, Strict is node-semver 7.x's default range grammar,
	// exactly as NPM: SemVer itself defines no ranges, and node's
	// grammar already allows "v1.2.3", "=1.2.3", ">= 1.2.3" and
	// partial versions such as "1.2". So ParseRange(s, nil) accepts
	// what node-semver's new Range(s) accepts.
	Strict Dialect = iota

	// NPM accepts what node-semver 7.x's valid(s) accepts without the
	// loose flag: Strict plus surrounding blanks and one leading "v"
	// ("=1.2.3" is not a version there, only a range). For ranges, NPM
	// is the same as Strict.
	NPM

	// NPMLoose accepts what node-semver 7.x accepts with
	// {loose: true}: any run of leading "v", "=" and blanks, leading
	// zeros in numbers and in numeric pre-release identifiers (always
	// dropped: "1.2.3-0123" is 1.2.3-123; node-semver keeps the zeros
	// of identifiers of 2^53 or more, a listed difference), and a
	// pre-release without its hyphen ("1.2.3beta"). For ranges it is
	// node-semver's loose range grammar, except that node-semver
	// silently drops comparators it cannot parse ("1.2.3 junk" is
	// "1.2.3") where ParseRange returns an error (a listed difference).
	NPMLoose

	// GoModule accepts what golang.org/x/mod/semver.IsValid accepts:
	// a required leading "v", and the shorthands "vMAJOR" and
	// "vMAJOR.MINOR" (without pre-release or build), which mean
	// "vMAJOR.0.0" and "vMAJOR.MINOR.0". "+incompatible" is ordinary
	// build metadata. Unlike x/mod, numbers above math.MaxUint64 are
	// an error wrapping ErrOverflow. Go modules have no range syntax
	// (minimal version selection uses plain versions), so ParseRange
	// returns an error wrapping ErrUnsupported.
	GoModule
)

// String returns the dialect's name: "strict", "npm", "npm-loose" or
// "go-module", or "Dialect(n)" for an unknown value.
func (d Dialect) String() string {
	switch d {
	case Strict:
		return "strict"
	case NPM:
		return "npm"
	case NPMLoose:
		return "npm-loose"
	case GoModule:
		return "go-module"
	}
	return "Dialect(" + strconv.Itoa(int(d)) + ")"
}

// Options controls parsing. A nil *Options, and the zero Options, mean
// the Strict dialect with the default limits. Functions copy what they
// need; changing an Options afterwards changes nothing already parsed.
//
// A limit (MaxLength, MaxRangeLength, MaxComparators) of zero means its
// default, a negative one no limit, for trusted input only. An
// unknown Dialect makes every parse fail with an error wrapping
// ErrUnsupported.
type Options struct {
	// Dialect selects the accepted syntax. Zero is Strict.
	Dialect Dialect

	// MaxLength limits a version string, in bytes, before any blanks
	// are trimmed. Zero means DefaultMaxLength. Versions inside a range
	// are also held to it.
	MaxLength int

	// MaxRangeLength limits a range string, in bytes. Zero means
	// DefaultMaxRangeLength.
	MaxRangeLength int

	// MaxComparators limits the comparators of a range after
	// desugaring. Zero means DefaultMaxComparators.
	MaxComparators int

	// IncludePrerelease is node-semver's {includePrerelease: true}.
	// Only ParseRange reads it, and it changes both matching and
	// desugaring:
	//
	//   - Matching: a range matches pre-release versions by precedence
	//     alone. When false (the default), node-semver's rule applies:
	//     a version with a pre-release matches only if some comparator
	//     in the same || alternative names a pre-release of the same
	//     major.minor.patch.
	//   - Lower bounds get "-0": x-ranges ("1.x" is ">=1.0.0-0
	//     <2.0.0-0"), partial carets and carets on 0.x ("^1.2" is
	//     ">=1.2.0-0 <2.0.0-0", "^0.2.3" is ">=0.2.3-0 <0.3.0-0"; "^1.2.3"
	//     is unchanged), and the lower end of a hyphen range without a
	//     pre-release. Tildes are unchanged, as in node-semver 7.7.2.
	//   - A hyphen range's full upper end without a pre-release becomes
	//     exclusive: "1.2.3 - 2.3.4" is ">=1.2.3-0 <2.3.5-0". If the
	//     patch number is math.MaxUint64 this is an error wrapping
	//     ErrOverflow (node-semver also rejects it).
	//   - ">=0.0.0-0" means any version and is dropped from a set, where
	//     without IncludePrerelease ">=0.0.0" is.
	IncludePrerelease bool
}

// limit resolves a limit option: zero means def, a negative value no
// limit.
func limit(v, def int) int {
	switch {
	case v == 0:
		return def
	case v < 0:
		return math.MaxInt
	}
	return v
}

// resolve returns a copy of opt with the limits filled in.
func resolve(opt *Options) Options {
	var o Options
	if opt != nil {
		o = *opt
	}
	o.MaxLength = limit(o.MaxLength, DefaultMaxLength)
	o.MaxRangeLength = limit(o.MaxRangeLength, DefaultMaxRangeLength)
	o.MaxComparators = limit(o.MaxComparators, DefaultMaxComparators)
	return o
}
