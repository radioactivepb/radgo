package semver

import (
	"math"
	"strconv"
	"strings"
)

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
func (p Part) String() string {
	if p >= Major && p <= Release {
		return partStrings[p-Major]
	}
	return "Part(" + strconv.Itoa(int(p)) + ")"
}

var partStrings = [...]string{"major", "minor", "patch", "premajor", "preminor", "prepatch", "prerelease", "release"}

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
func (v Version) Inc(p Part, preid string) (Version, error) {
	if p < Major || p > Release {
		return v, errorf(ErrInvalid, "unknown part %s", p)
	}
	pre := p == PreMajor || p == PreMinor || p == PrePatch || p == Prerelease
	if pre && preid != "" {
		for _, id := range strings.Split(preid, ".") {
			if !validPreID(id) {
				return v, errorf(ErrInvalid, "invalid pre-release identifier %q", preid)
			}
		}
	}
	w := v
	w.build = ""
	var ok bool
	switch p {
	case Major:
		if w.minor != 0 || w.patch != 0 || w.pre == "" {
			if w.major, ok = inc(w.major); !ok {
				return v, errorf(ErrOverflow, "major version %d cannot be incremented", v.major)
			}
		}
		w.minor, w.patch, w.pre = 0, 0, ""
	case Minor:
		if w.patch != 0 || w.pre == "" {
			if w.minor, ok = inc(w.minor); !ok {
				return v, errorf(ErrOverflow, "minor version %d cannot be incremented", v.minor)
			}
		}
		w.patch, w.pre = 0, ""
	case Patch:
		if w.pre == "" {
			if w.patch, ok = inc(w.patch); !ok {
				return v, errorf(ErrOverflow, "patch version %d cannot be incremented", v.patch)
			}
		}
		w.pre = ""
	case PreMajor:
		if w.major, ok = inc(w.major); !ok {
			return v, errorf(ErrOverflow, "major version %d cannot be incremented", v.major)
		}
		w.minor, w.patch, w.pre = 0, 0, ""
		w.pre = incPre(w.pre, preid)
	case PreMinor:
		if w.minor, ok = inc(w.minor); !ok {
			return v, errorf(ErrOverflow, "minor version %d cannot be incremented", v.minor)
		}
		w.patch, w.pre = 0, ""
		w.pre = incPre(w.pre, preid)
	case PrePatch, Prerelease:
		if p == PrePatch || w.pre == "" {
			if w.patch, ok = inc(w.patch); !ok {
				return v, errorf(ErrOverflow, "patch version %d cannot be incremented", v.patch)
			}
			w.pre = ""
		}
		w.pre = incPre(w.pre, preid)
	case Release:
		if w.pre == "" {
			return v, errorf(ErrInvalid, "%s is not a pre-release", v)
		}
		w.pre = ""
	}
	return w, nil
}

// inc returns n+1 and false if that overflows.
func inc(n uint64) (uint64, bool) {
	if n == math.MaxUint64 {
		return n, false
	}
	return n + 1, true
}

// incPre is node-semver's inc("pre", preid) on the pre-release pre.
func incPre(pre, preid string) string {
	var ids []string
	if pre == "" {
		ids = []string{"0"}
	} else {
		ids = strings.Split(pre, ".")
		i := len(ids) - 1
		for ; i >= 0; i-- {
			if allDigits(ids[i]) {
				ids[i] = incDecimal(ids[i])
				break
			}
		}
		if i < 0 {
			ids = append(ids, "0")
		}
	}
	if preid != "" {
		// node-semver keeps the pre-release when its first identifier
		// equals preid and its second is a number to JavaScript, which
		// isNaN tests; see jsNumber.
		if ids[0] != preid || len(ids) < 2 || !jsNumber(ids[1]) {
			return preid + ".0"
		}
	}
	return strings.Join(ids, ".")
}

// incDecimal adds one to a string of decimal digits without leading
// zeros.
func incDecimal(d string) string {
	b := []byte(d)
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] != '9' {
			b[i]++
			return string(b)
		}
		b[i] = '0'
	}
	return "1" + string(b)
}

// jsNumber reports whether JavaScript's Number(id) is not NaN for an
// identifier id ([0-9A-Za-z-]+): decimal integers with an optional "-"
// and exponent ("12", "-3", "1e5", "1E-5"), "Infinity" and "-Infinity",
// and the prefixed forms "0x1F", "0o17", "0b101". node-semver's
// Prerelease increment tests the second identifier with isNaN, so these
// count as numbers there.
func jsNumber(id string) bool {
	if len(id) > 2 && id[0] == '0' {
		var ok func(byte) bool
		switch id[1] {
		case 'x', 'X':
			ok = func(c byte) bool { return isDigit(c) || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F' }
		case 'o', 'O':
			ok = func(c byte) bool { return '0' <= c && c <= '7' }
		case 'b', 'B':
			ok = func(c byte) bool { return c == '0' || c == '1' }
		}
		if ok != nil {
			for i := 2; i < len(id); i++ {
				if !ok(id[i]) {
					return false
				}
			}
			return true
		}
	}
	s := strings.TrimPrefix(id, "-")
	if s == "Infinity" {
		return true
	}
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	if i == 0 {
		return false
	}
	if i == len(s) {
		return true
	}
	if s[i] != 'e' && s[i] != 'E' {
		return false
	}
	i++
	if i < len(s) && s[i] == '-' {
		i++
	}
	return allDigits(s[i:])
}

// IncMajor is Inc(Major, "").
func (v Version) IncMajor() (Version, error) { return v.Inc(Major, "") }

// IncMinor is Inc(Minor, "").
func (v Version) IncMinor() (Version, error) { return v.Inc(Minor, "") }

// IncPatch is Inc(Patch, "").
func (v Version) IncPatch() (Version, error) { return v.Inc(Patch, "") }
