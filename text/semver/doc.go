// Package semver parses, compares and formats Semantic Versioning 2.0.0
// version numbers (https://semver.org/spec/v2.0.0.html) and matches them
// against npm-style version ranges.
//
// # Versions
//
// A [Version] is a small immutable value: major, minor and patch numbers
// (uint64), pre-release identifiers and build metadata. [Parse] accepts
// exactly the grammar of the specification (its Backus-Naur form and the
// regular expression it suggests); anything else is an error.
//
//	v, err := semver.Parse("1.4.0-rc.1+build.7")
//	if err != nil {
//		return err
//	}
//	v.Major()      // 1
//	v.Prerelease() // "rc.1"
//	v.String()     // "1.4.0-rc.1+build.7", the input exactly
//
// Versions order by the precedence of section 11 of the specification:
// [Compare], [Version.Compare] and [Version.Less], with build metadata
// ignored. [CompareBuild] breaks ties on build metadata so that it agrees
// with ==; [Sort] and [Versions] sort slices.
//
// # Lenient parsing
//
// Real version strings often are not strict SemVer: git tags and Go
// module versions start with "v" ("v1.2.3", "v1.2"), and npm accepts a
// leading "v" or "=" and, in its loose mode, more. [ParseWith] takes a
// [Dialect] in [Options] that names the convention to accept; Strict is
// the zero value, so lenience is always asked for by name. Every dialect
// produces the same Version, and String always writes the strict form.
//
// # Ranges
//
// [ParseRange] reads the range syntax of npm's node-semver, the de facto
// standard for SemVer constraints: comparators (<, <=, >, >=, =), the
// x-range wildcards (1.x, 1.2.*, *), tilde (~1.2.3), caret (^1.2.3),
// hyphen ranges (1.2.3 - 2.0.0), whitespace for "and" and || for "or",
// together with node-semver's rule that a pre-release version matches
// only a range that names a pre-release of the same major.minor.patch.
//
//	r := semver.MustParseRange("^1.2.3 || >=2.5.0 <3")
//	r.Contains(semver.MustParse("1.9.0"))    // true
//	r.Contains(semver.MustParse("2.0.0"))    // false
//	r.Contains(semver.MustParse("1.3.0-rc")) // false: pre-release
//
// Cargo's requirement syntax (where "1.2.3" means "^1.2.3" and "," means
// "and") and Go's minimal version selection, which has no ranges, are not
// implemented; see DESIGN.md.
//
// # Limits
//
// Parsing is linear in the input and bounded: a version longer than
// [DefaultMaxLength] bytes or with more than [DefaultMaxIdentifiers]
// pre-release plus build identifiers, and a range longer than
// [DefaultMaxRangeLength] bytes or with more than [DefaultMaxComparators]
// comparators, fail with an error wrapping [ErrTooLarge]. A major, minor
// or patch number above math.MaxUint64 is an error wrapping
// [ErrOverflow], never a wrapped-around value; so is incrementing past it.
// Numeric pre-release identifiers have no numeric limit: they compare by
// length and then digit by digit, as the specification requires, without
// conversion.
//
// # Concurrency
//
// Version, Range and Comparator are immutable values and safe for
// concurrent use. The functions keep no state.
//
// # Status
//
// Experimental: API sketch only; every function panics with
// "unimplemented". Conformance is planned against the semver.org examples
// and regular expression lists, node-semver 7.x's test fixtures and
// golang.org/x/mod/semver (see DESIGN.md).
package semver
