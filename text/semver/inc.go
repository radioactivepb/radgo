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

	// Prerelease: on a release, as PrePatch (1.2.3 -> 1.2.4-pre.0). On
	// a pre-release, the last numeric identifier is incremented
	// (1.2.4-pre.0 -> 1.2.4-pre.1, 1.2.4-alpha.9.beta ->
	// 1.2.4-alpha.10.beta), or ".0" is appended if there is none; if
	// preid is given and the pre-release does not start with it, the
	// pre-release becomes preid + ".0" (1.2.4-alpha.3 with "beta" ->
	// 1.2.4-beta.0).
	Prerelease

	// Release removes the pre-release: 1.2.4-rc.1 -> 1.2.4. On a
	// release it returns an error wrapping ErrInvalid, as node-semver's
	// "release" returns null.
	Release
)

// String returns the part's node-semver name: "major", "minor", "patch",
// "premajor", "preminor", "prepatch", "prerelease" or "release", or
// "Part(n)" for an unknown value.
func (p Part) String() string {
	panic(errUnimplemented)
}

// Inc returns v incremented as p describes. preid, which may be empty, is
// the pre-release prefix for PreMajor, PreMinor, PrePatch and
// Prerelease; it may hold several identifiers ("alpha.1") and is ignored
// for the other parts. The result never has build metadata.
//
// Numeric pre-release identifiers are incremented as decimal strings, so
// they cannot overflow. Errors wrap ErrOverflow (a major, minor or patch
// number at math.MaxUint64 would wrap), ErrInvalid (an unknown p, an
// invalid preid, Release on a release) or ErrTooLarge (the result is over
// the default limits). On error v is returned unchanged.
func (v Version) Inc(p Part, preid string) (Version, error) {
	panic(errUnimplemented)
}

// IncMajor is Inc(Major, "").
func (v Version) IncMajor() (Version, error) { return v.Inc(Major, "") }

// IncMinor is Inc(Minor, "").
func (v Version) IncMinor() (Version, error) { return v.Inc(Minor, "") }

// IncPatch is Inc(Patch, "").
func (v Version) IncPatch() (Version, error) { return v.Inc(Patch, "") }
