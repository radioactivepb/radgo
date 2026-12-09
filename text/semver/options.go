package semver

// Default limits, used when the matching Options field is zero.
const (
	// DefaultMaxLength is the default limit on a version string, in
	// bytes; the same as node-semver's MAX_LENGTH.
	DefaultMaxLength = 256

	// DefaultMaxIdentifiers is the default limit on the number of
	// pre-release plus build identifiers in one version.
	DefaultMaxIdentifiers = 64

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
// differs. String and MarshalText always write the strict form, so a
// lenient input does not round-trip byte for byte.
type Dialect uint8

// The dialects.
const (
	// Strict accepts exactly SemVer 2.0.0 section 2, 9 and 10: the BNF
	// of the specification and its suggested regular expression. No
	// leading "v", no surrounding blanks, no leading zeros in numbers or
	// numeric pre-release identifiers, no missing parts.
	Strict Dialect = iota

	// NPM accepts what node-semver 7.x accepts without the loose flag:
	// Strict plus surrounding blanks and one leading "v". In ranges it
	// also accepts "=" and blanks between an operator and its version.
	NPM

	// NPMLoose accepts what node-semver 7.x accepts with {loose: true}:
	// any run of leading "v", "=" and blanks, leading zeros in numbers
	// (dropped), and a pre-release without its hyphen ("1.2.3beta").
	NPMLoose

	// GoModule accepts what golang.org/x/mod/semver.IsValid accepts:
	// a required leading "v", and the shorthands "vMAJOR" and
	// "vMAJOR.MINOR" (without pre-release or build), which mean
	// "vMAJOR.0.0" and "vMAJOR.MINOR.0". "+incompatible" is ordinary
	// build metadata. Unlike x/mod, numbers above math.MaxUint64 are
	// an error wrapping ErrOverflow. GoModule has no range syntax:
	// ParseRange returns an error wrapping ErrUnsupported.
	GoModule
)

// String returns the dialect's name: "strict", "npm", "npm-loose" or
// "go-module", or "Dialect(n)" for an unknown value.
func (d Dialect) String() string {
	panic(errUnimplemented)
}

// Options controls parsing. A nil *Options, and the zero Options, mean
// the Strict dialect with the default limits. Functions copy what they
// need; changing an Options afterwards changes nothing already parsed.
//
// Negative limits are treated as zero, that is, as the default. An
// unknown Dialect makes every parse fail with an error wrapping
// ErrUnsupported.
type Options struct {
	// Dialect selects the accepted syntax. Zero is Strict.
	Dialect Dialect

	// MaxLength limits a version string, in bytes, before any blanks
	// are trimmed. Zero means DefaultMaxLength.
	MaxLength int

	// MaxIdentifiers limits the number of pre-release plus build
	// identifiers in one version. Zero means DefaultMaxIdentifiers.
	MaxIdentifiers int

	// MaxRangeLength limits a range string, in bytes. Zero means
	// DefaultMaxRangeLength. Versions inside a range are also held to
	// MaxLength and MaxIdentifiers.
	MaxRangeLength int

	// MaxComparators limits the comparators of a range after
	// desugaring. Zero means DefaultMaxComparators.
	MaxComparators int

	// IncludePrerelease makes a range match pre-release versions by
	// precedence alone, as node-semver's {includePrerelease: true}.
	// False (the default) applies node-semver's rule: a version with a
	// pre-release matches only if some comparator in the same ||
	// alternative names a pre-release of the same major.minor.patch.
	// As in node-semver it also changes desugaring: the lower bound of
	// an x-range or partial hyphen range gets "-0" ("1.x" becomes
	// ">=1.0.0-0 <2.0.0-0"). Only ParseRange reads it.
	IncludePrerelease bool
}
