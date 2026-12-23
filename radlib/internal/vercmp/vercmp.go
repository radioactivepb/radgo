// Package vercmp compares version strings. app/update exports it as
// Compare; app/install/setup uses it without app/update's network code.
package vercmp

import (
	"strconv"
	"strings"
)

// Compare compares two version strings by Semantic Versioning precedence
// and returns -1, 0 or +1. A leading "v" is ignored, missing components
// count as zero ("1.2" equals "1.2.0"), a pre-release sorts before its
// release ("1.0.0-rc.1" < "1.0.0"), and build metadata after "+" is
// ignored. Strings that are not semantic versions are compared
// component by component, numbers numerically, so "2024.10" > "2024.9".
func Compare(a, b string) int {
	a, b = Trim(a), Trim(b)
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
