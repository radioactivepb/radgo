package semver

import (
	"fmt"
	"strconv"
	"strings"
)

// Version is a Semantic Versioning 2.0.0 version number.
//
// The zero Version is 0.0.0 and is valid. A Version can only be built by
// this package (Parse, ParseWith, New, the With and Inc methods), so it
// always holds a valid version; there is no way to make an invalid one.
//
// Version is comparable, and == reports whether two versions are
// identical, build metadata included: 1.0.0+a != 1.0.0+b although they
// have the same precedence. Use Compare or Equal for precedence, as with
// time.Time, whose == also sees more than its Equal. Version can be a map
// key, and 1.0.0+a and 1.0.0+b are then distinct keys; use v.WithBuild()
// as the key to merge versions of equal precedence.
//
// Version is an immutable value and safe for concurrent use.
type Version struct {
	major, minor, patch uint64
	pre                 string // dot-separated pre-release identifiers, without "-"; "" if none
	build               string // dot-separated build identifiers, without "+"; "" if none
}

// New returns the version major.minor.patch with no pre-release or build
// metadata.
func New(major, minor, patch uint64) Version {
	return Version{major: major, minor: minor, patch: patch}
}

// Parse parses s as a strict SemVer 2.0.0 version, with the default
// limits. It is ParseWith(s, nil).
//
// For every s that Parse accepts, the result's String is s exactly.
//
// Errors are a *SyntaxError wrapping ErrInvalid, ErrTooLarge (s longer
// than DefaultMaxLength bytes) or ErrOverflow (a major, minor or patch
// number above math.MaxUint64).
func Parse(s string) (Version, error) {
	return ParseWith(s, nil)
}

// ParseWith parses s in the dialect and with the limits of opt; nil means
// Strict with the default limits. Errors are as for Parse; an unknown
// Dialect gives a *SyntaxError wrapping ErrUnsupported. Options fields
// that only apply to ranges are ignored.
func ParseWith(s string, opt *Options) (Version, error) {
	o := resolve(opt)
	return parseVersion(s, o.Dialect, o.MaxLength)
}

// MustParse is like Parse but panics with the error if s is not a strict
// version. It is meant for literals in code and tests.
func MustParse(s string) Version {
	v, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return v
}

// IsValid reports whether Parse accepts s.
func IsValid(s string) bool {
	_, err := Parse(s)
	return err == nil
}

// Major returns the major version number.
func (v Version) Major() uint64 { return v.major }

// Minor returns the minor version number.
func (v Version) Minor() uint64 { return v.minor }

// Patch returns the patch version number.
func (v Version) Patch() uint64 { return v.patch }

// Prerelease returns the pre-release identifiers joined by ".", without
// the leading "-", or "" if v has none. "1.0.0-rc.1" gives "rc.1".
func (v Version) Prerelease() string { return v.pre }

// Build returns the build metadata identifiers joined by ".", without the
// leading "+", or "" if v has none.
func (v Version) Build() string { return v.build }

// PrereleaseIdentifiers returns the pre-release identifiers, or nil if v
// has none. The slice is newly allocated.
func (v Version) PrereleaseIdentifiers() []string {
	return splitIDs(v.pre)
}

// BuildIdentifiers returns the build metadata identifiers, or nil if v
// has none. The slice is newly allocated.
func (v Version) BuildIdentifiers() []string {
	return splitIDs(v.build)
}

// IsPrerelease reports whether v has pre-release identifiers.
func (v Version) IsPrerelease() bool { return v.pre != "" }

// Core returns v without its pre-release identifiers and build metadata:
// the "normal version" major.minor.patch of section 2.
func (v Version) Core() Version { return New(v.major, v.minor, v.patch) }

// WithPrerelease returns v with its pre-release identifiers replaced by
// ids, keeping the build metadata. No ids removes the pre-release.
//
// Each identifier must be non-empty, use only ASCII letters, digits and
// "-", and have no leading zero if it is all digits (section 9). No
// length limit applies: the limits are for parsing untrusted strings.
// Errors wrap ErrInvalid; on error v is returned unchanged.
func (v Version) WithPrerelease(ids ...string) (Version, error) {
	for _, id := range ids {
		if !validPreID(id) {
			return v, fmt.Errorf("semver: invalid pre-release identifier %q: %w", id, ErrInvalid)
		}
	}
	w := v
	w.pre = strings.Join(ids, ".")
	return w, nil
}

// WithBuild returns v with its build metadata replaced by ids. No ids
// removes the build metadata. Each identifier must be non-empty and use
// only ASCII letters, digits and "-"; leading zeros are allowed (section
// 10). Errors are as for WithPrerelease.
func (v Version) WithBuild(ids ...string) (Version, error) {
	for _, id := range ids {
		if !validBuildID(id) {
			return v, fmt.Errorf("semver: invalid build identifier %q: %w", id, ErrInvalid)
		}
	}
	w := v
	w.build = strings.Join(ids, ".")
	return w, nil
}

// String returns v in the strict form of section 2, 9 and 10:
// "MAJOR.MINOR.PATCH", then "-" and the pre-release if any, then "+" and
// the build metadata if any. It never adds a "v".
func (v Version) String() string {
	return string(v.appendTo(make([]byte, 0, 16+len(v.pre)+len(v.build))))
}

// appendTo appends the strict form of v to b.
func (v Version) appendTo(b []byte) []byte {
	b = strconv.AppendUint(b, v.major, 10)
	b = append(b, '.')
	b = strconv.AppendUint(b, v.minor, 10)
	b = append(b, '.')
	b = strconv.AppendUint(b, v.patch, 10)
	if v.pre != "" {
		b = append(b, '-')
		b = append(b, v.pre...)
	}
	if v.build != "" {
		b = append(b, '+')
		b = append(b, v.build...)
	}
	return b
}

// Tag returns "v" followed by String: the form of git release tags and
// Go module versions ("v1.2.3"). For a version parsed with the GoModule
// dialect from a shorthand such as "v1.2", Tag returns the canonical
// "v1.2.0", as x/mod/semver.Canonical does, but keeps build metadata,
// which Canonical drops.
func (v Version) Tag() string {
	return "v" + v.String()
}

// MarshalText implements encoding.TextMarshaler. It returns String as
// bytes and never fails.
func (v Version) MarshalText() ([]byte, error) {
	return v.appendTo(nil), nil
}

// UnmarshalText implements encoding.TextUnmarshaler with Parse: the text
// must be a strict version within the default limits. On error *v is not
// changed. To accept "v1.2.3" in a configuration file, parse a string
// field with ParseWith instead.
func (v *Version) UnmarshalText(text []byte) error {
	w, err := Parse(string(text))
	if err != nil {
		return err
	}
	*v = w
	return nil
}
