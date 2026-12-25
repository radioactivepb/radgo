// Package vercmp compares version strings. app/update exports it as
// Compare; app/install/setup uses it without app/update's network code.
package vercmp

import (
	"cmp"
	"strconv"
	"strings"
)

// Compare compares two version strings by Semantic Versioning precedence
// and returns -1, 0 or +1. A leading "v" is ignored, missing components
// count as zero ("1.2" equals "1.2.0"), a pre-release sorts before its
// release ("1.0.0-rc.1" < "1.0.0"), and build metadata after "+" is
// ignored. Strings that are not semantic versions are compared
// component by component, numbers numerically, so "2024.10" > "2024.9".
//
// The suffix git describe adds between tags is the one exception to
// Semantic Versioning: "1.2.0-3-g1a2b3c4", "1.2.0-dirty" and both
// together come after 1.2.0, not before it, ordered by the number of
// commits.
func Compare(a, b string) int {
	x, y := split(Trim(a)), split(Trim(b))
	if c := precedence(x.tag, y.tag); c != 0 {
		return c
	}
	if c := cmp.Compare(x.commits, y.commits); c != 0 {
		return c
	}
	if c := strings.Compare(x.hash, y.hash); c != 0 {
		return c
	}
	switch {
	case x.dirty == y.dirty:
		return 0
	case x.dirty:
		return 1
	}
	return -1
}

// Release returns the version v was built from, trimmed and without the
// suffix git describe adds between tags, and whether v had one.
func Release(v string) (tag string, between bool) {
	d := split(Trim(v))
	return d.tag, d.commits > 0 || d.dirty
}

// described is a version taken apart into the tag it names and what git
// describe wrote after it.
type described struct {
	tag     string
	commits uint64 // commits since the tag
	hash    string // of the commit built, when commits > 0
	dirty   bool   // built with uncommitted changes
}

func split(v string) described {
	d := described{}
	d.tag, d.dirty = strings.CutSuffix(v, "-dirty")
	i := strings.LastIndex(d.tag, "-g")
	if i < 0 {
		return d
	}
	hash := d.tag[i+2:]
	if len(hash) < 4 || strings.Trim(hash, "0123456789abcdef") != "" {
		return d
	}
	j := strings.LastIndexByte(d.tag[:i], '-')
	if j < 0 {
		return d
	}
	n, err := strconv.ParseUint(d.tag[j+1:i], 10, 64)
	if err != nil {
		return d
	}
	d.tag = d.tag[:j]
	if n > 0 { // git describe --long on the tag itself writes 0
		d.commits, d.hash = n, hash
	}
	return d
}

// precedence is Semantic Versioning's order of two trimmed versions.
func precedence(a, b string) int {
	ac, apre, _ := strings.Cut(a, "-")
	bc, bpre, _ := strings.Cut(b, "-")
	if c := compareDotted(ac, bc, true); c != 0 {
		return c
	}
	switch {
	case apre == "" && bpre == "":
		return 0
	case apre == "":
		return 1
	case bpre == "":
		return -1
	}
	return compareDotted(apre, bpre, false)
}

// Trim cuts what Compare ignores: spaces, a leading "v" and build metadata.
func Trim(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	v, _, _ = strings.Cut(v, "+")
	return v
}

// compareDotted compares dot-separated identifiers. In the release part
// missing components are zero; in a pre-release a longer list wins.
func compareDotted(a, b string, release bool) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(as), len(bs)); i++ {
		var x, y string
		switch {
		case i < len(as) && i < len(bs):
			x, y = as[i], bs[i]
		case !release && i >= len(as):
			return -1
		case !release:
			return 1
		case i < len(as):
			x, y = as[i], "0"
		default:
			x, y = "0", bs[i]
		}
		if c := compareIdent(x, y); c != 0 {
			return c
		}
	}
	return 0
}

func compareIdent(x, y string) int {
	xn, xerr := strconv.ParseUint(x, 10, 64)
	yn, yerr := strconv.ParseUint(y, 10, 64)
	switch {
	case xerr == nil && yerr == nil:
		if xn != yn {
			if xn < yn {
				return -1
			}
			return 1
		}
		return 0
	case xerr == nil: // numeric identifiers sort before alphanumeric ones
		return -1
	case yerr == nil:
		return 1
	}
	return strings.Compare(x, y)
}
