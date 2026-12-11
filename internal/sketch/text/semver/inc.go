package semver

// Part names how Inc changes a version. The names and results follow
// node-semver's inc so that its fixtures apply; see each constant. The
// zero Part is not valid.
type Part uint8

// The parts Inc can increment. In the examples, "pre" is Inc's preid.
const (
	// Major: 1.2.3 -> 2.0.0. A pre-release of a major release is
	// released instead: 2.0.0-rc.1 -> 2.0.0, but 2.1.0-rc.1 -> 3.0.0.
	Major Part = iota + 1

	// Minor: 1.2.3 -> 1.3.0. 1.3.0-rc.1 -> 1.3.0, 1.3.1-rc.1 -> 1.4.0.
	Minor

	// Patch: 1.2.3 -> 1.2.4. A pre-release is released: 1.2.4-rc.1 ->
	// 1.2.4.
	Patch

	// PreMajor: 1.2.3 -> 2.0.0-pre.0 (2.0.0-0 with an empty preid).
	PreMajor

	// PreMinor: 1.2.3 -> 1.3.0-pre.0.
	PreMinor

	// PrePatch: 1.2.3 -> 1.2.4-pre.0.
	PrePatch

	// Prerelease, as node-semver 7.7.2. On a release, first as Patch.
	// Then the last numeric pre-release identifier is incremented, or
	// ".0" appended if there is none (1.2.4-pre.0 -> 1.2.4-pre.1,
	// 1.2.4-alpha.9.beta -> 1.2.4-alpha.10.beta, 1.2.3 -> 1.2.4-0).
	// Then, if preid is not empty, the pre-release is replaced by
	// preid + ".0" unless its first identifier equals preid and its
	// second is numeric (1.2.4-beta.3 with "beta" -> 1.2.4-beta.4).
	//
	// With a preid the result can be lower than or equal to v:
	// 1.2.4-beta.0 with "alpha" gives 1.2.4-alpha.0, and 1.2.4-alpha.x
	// with "alpha" gives 1.2.4-alpha.0. A dotted preid never equals one
	// identifier, so it always resets: 1.2.4-alpha.1.0 with "alpha.1"
	// gives 1.2.4-alpha.1.0 again. Dotted preids are accepted because
	// node-semver accepts them and its fixtures use them.
	Prerelease

	// Release removes the pre-release: 1.2.4-rc.1 -> 1.2.4. On a
	// release it returns an error wrapping ErrInvalid, as node-semver's
	// "release" returns null.
	Release
)

// String returns the part's node-semver name: "major", "minor", "patch",
// "premajor", "preminor", "prepatch", "prerelease" or "release", or
// "Part(n)" for an unknown value.
//
// Not implemented yet: it panics with "semver: unimplemented".
func (p Part) String() string {
	panic(unimplemented)
}

// Inc returns v incremented as p describes. preid, which may be empty, is
// the pre-release prefix for PreMajor, PreMinor, PrePatch and
// Prerelease; it may hold several identifiers ("alpha.1") and is ignored
// for the other parts. The result never has build metadata.
//
// The result is greater than v except for Prerelease with a preid (see
// Prerelease). Numeric pre-release identifiers are incremented as
// decimal strings, so they cannot overflow, and no length limit applies.
// Errors wrap ErrOverflow (a major, minor or patch number at
// math.MaxUint64 would wrap) or ErrInvalid (an unknown p, a preid that
// is not dot-separated valid pre-release identifiers, Release on a
// release). On error v is returned unchanged.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (v Version) Inc(p Part, preid string) (Version, error) {
	return v, errUnimplemented
}

// IncMajor is Inc(Major, "").
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (v Version) IncMajor() (Version, error) { return v.Inc(Major, "") }

// IncMinor is Inc(Minor, "").
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (v Version) IncMinor() (Version, error) { return v.Inc(Minor, "") }

// IncPatch is Inc(Patch, "").
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (v Version) IncPatch() (Version, error) { return v.Inc(Patch, "") }
