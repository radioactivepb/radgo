// Package semver parses, compares, formats and increments Semantic
// Versioning 2.0.0 version numbers (https://semver.org/spec/v2.0.0.html)
// and matches them against npm-style version ranges such as "^1.2.3".
//
// EXPERIMENTAL, WORK IN PROGRESS: this package is an API sketch. Its
// functions are unimplemented: they panic or return an "unimplemented"
// error (see Status below). Do not use it yet.
//
// # When to use it
//
// Use it when the version strings you handle are, or are meant to be,
// semantic versions: release feeds and update checks, plugin or protocol
// compatibility ("this plugin needs host ^2.1"), package.json
// dependencies, git release tags ("v1.4.0") and Go module versions.
//
// # When not to use it
//
//   - Versions that are not SemVer: Debian and RPM package versions
//     ("1:2.30-1ubuntu1"), Python PEP 440 ("1.0.post1", "2.0rc1"),
//     Maven, CalVer ("2024.10") or Windows file versions with four
//     numbers. They order differently and this package rejects or
//     misorders them; use an implementation of that scheme.
//   - Only comparing two loose version strings from an update feed:
//     app/update.Compare already does that without parsing errors (it
//     accepts "V", missing parts and non-SemVer strings, which this
//     package rejects unless a lenient Dialect is asked for).
//   - Cargo requirements ("1.2.3" meaning "^1.2.3", "," for "and") and
//     Go's minimal version selection: not implemented here.
//   - Choosing a set of dependency versions (resolution): this package
//     only answers whether one version satisfies one range.
//
// # Quick start
//
//	import "git.radon.win/radon/radgo/radlib/internal/sketch/text/semver"
//
//	v, err := semver.Parse("1.4.0-rc.1+build.7")
//	if err != nil {
//		return err // *semver.SyntaxError: says what and where
//	}
//	fmt.Println(v.Major(), v.Minor(), v.Patch()) // 1 4 0
//	fmt.Println(v.Prerelease(), v.Build())       // rc.1 build.7
//	fmt.Println(v)                               // 1.4.0-rc.1+build.7
//
//	// Order: 1.4.0-rc.1 comes before 1.4.0.
//	fmt.Println(v.Less(semver.MustParse("1.4.0"))) // true
//
//	// Git tags and Go module versions start with "v": ask for it.
//	t, err := semver.ParseWith("v1.4", &semver.Options{Dialect: semver.GoModule})
//	if err != nil {
//		return err
//	}
//	fmt.Println(t, t.Tag()) // 1.4.0 v1.4.0
//
//	// Ranges, with npm's meaning.
//	r := semver.MustParseRange("^1.2.3 || >=2.5.0 <3")
//	fmt.Println(r.Contains(semver.MustParse("1.9.0"))) // true
//	fmt.Println(r.Contains(semver.MustParse("2.0.0"))) // false
//
//	// Next versions.
//	next, err := v.Inc(semver.Minor, "")
//	if err != nil {
//		return err // ErrOverflow past math.MaxUint64
//	}
//	fmt.Println(next) // 1.4.0: the release of 1.4.0-rc.1
//
// # Versions
//
// A [Version] is a small immutable value: major, minor and patch numbers
// (uint64), pre-release identifiers ("rc.1") and build metadata
// ("build.7"). It can only hold a valid version; its zero value is 0.0.0.
// [Parse] accepts exactly the grammar of the specification (its
// Backus-Naur form and the regular expression it suggests), and for
// every string it accepts, String gives back the same string.
//
// Versions order by the precedence of section 11 of the specification
// ([Compare], [Version.Compare], [Version.Less], [Version.Equal]): major,
// then minor, then patch numerically; a pre-release before its release;
// pre-release identifiers compared one by one, numbers numerically and
// below words. Build metadata does not affect precedence, but == does
// see it: 1.0.0+a and 1.0.0+b have equal precedence and are not ==.
// [CompareBuild] orders by build metadata too and agrees with ==; [Sort]
// uses it so that sorting is deterministic.
//
// [Version.Inc] gives the next major, minor, patch or pre-release
// version, with the same results as npm's "semver inc".
//
// # Lenient parsing
//
// Real version strings are often not strict SemVer: git tags and Go
// module versions start with "v" ("v1.2.3", "v1.2"), and npm accepts a
// leading "v" and, in its loose mode, more. [ParseWith] takes a [Dialect]
// in [Options] that names the convention to accept: Strict (the zero
// value), NPM, NPMLoose or GoModule. Lenience is therefore always asked
// for by name. Every dialect produces the same Version, and String always
// writes the strict form ("v1.2" becomes "1.2.0").
//
// # Ranges
//
// [ParseRange] reads the range syntax of npm's node-semver 7.x, the most
// widely used SemVer constraint syntax:
//
//	1.2.3, =1.2.3      exactly 1.2.3
//	>1.2.3 <=2.0.0     comparators, blank means "and"
//	1.x, 1.2.*, *      wildcards ("x-ranges"); "" is the same as "*"
//	~1.2.3             >=1.2.3 <1.3.0-0: patch updates
//	^1.2.3             >=1.2.3 <2.0.0-0: compatible updates
//	^0.2.3             >=0.2.3 <0.3.0-0: below 1.0.0 the minor is major
//	1.2.3 - 2.0.0      >=1.2.3 <=2.0.0
//	^1.2 || ^2.0       either
//
// A version with a pre-release matches only a range that names a
// pre-release of the same major.minor.patch: "^1.2.3" does not match
// "1.3.0-rc.1", but ">=1.3.0-rc.0 <2" does. Options.IncludePrerelease
// turns that rule off. [Range.Contains] tests one version;
// [Range.MaxSatisfying] picks the newest of a list.
//
// # Errors
//
// Parse errors are a [*SyntaxError] with the byte offset and a message.
// Every error matches one of [ErrInvalid] (bad syntax), [ErrTooLarge]
// (over a limit), [ErrOverflow] (a number past math.MaxUint64) or
// [ErrUnsupported] (not defined by the dialect) with errors.Is. Bad input
// never panics; only the Must functions panic, by design.
//
// # Limits
//
// Parsing is linear in the input and bounded, so untrusted strings are
// safe: a version longer than [DefaultMaxLength] bytes, and a range
// longer than [DefaultMaxRangeLength] bytes or with more than
// [DefaultMaxComparators] comparators, fail with an error wrapping
// [ErrTooLarge]; Options can change the limits. A major, minor or patch
// number above math.MaxUint64 is an error wrapping [ErrOverflow], never a
// wrapped-around value; so is incrementing past it. Numeric pre-release
// identifiers have no numeric limit: they are compared as digit strings,
// which the specification's numeric order allows without conversion.
//
// # Concurrency and memory
//
// Version, Range and Comparator are immutable values and safe for
// concurrent use. No function keeps a reference to its arguments; slices
// returned (identifiers, Range.Sets) are newly allocated and belong to
// the caller. The package has no global state.
//
// # Status
//
// Experimental: API sketch only. No stub silently does nothing:
//
//   - Panic with "semver: unimplemented" (no error result): Compare,
//     CompareBuild, Sort, IsValid, Version.String,
//     Version.PrereleaseIdentifiers, Version.BuildIdentifiers,
//     Comparator.Matches, Comparator.String, Range.Contains,
//     Range.MaxSatisfying, Range.MinSatisfying, Range.Sets, Range.String,
//     and the String methods of Part, Dialect and Op. Version.Compare,
//     Version.Less, Version.Equal and Version.Tag call these and panic
//     too.
//   - Return an error matching errors.ErrUnsupported (the standard
//     library's, not this package's ErrUnsupported): Parse, ParseWith,
//     ParseRange, Version.Inc, Version.IncMajor, Version.IncMinor,
//     Version.IncPatch, Version.WithPrerelease, Version.WithBuild,
//     Version.MarshalText and Version.UnmarshalText. MustParse and MustParseRange panic with that
//     error.
//   - Implemented: New, the Version accessors (Major, Minor, Patch,
//     Prerelease, Build, IsPrerelease, Core), Range.IncludePrerelease and
//     the SyntaxError methods.
//
// Conformance is planned against the semver.org
// specification examples, the specification's regular expression as an
// oracle, node-semver 7.x's test fixtures and golang.org/x/mod/semver.
package semver
