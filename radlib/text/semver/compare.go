package semver

import (
	"cmp"
	"slices"
	"strings"
)

// Compare returns -1 if a has lower precedence than b, +1 if higher, and
// 0 if they have the same precedence, by section 11 of the
// specification:
//
//   - major, minor and patch compare numerically, in that order;
//   - a version with a pre-release is lower than the same version
//     without one;
//   - pre-releases compare identifier by identifier from the left:
//     numeric identifiers numerically (by length, then digits, so there
//     is no size limit), alphanumeric ones in ASCII order, a numeric one
//     lower than an alphanumeric one, and a shorter list lower when all
//     its identifiers equal the start of the longer one;
//   - build metadata is ignored.
//
// Compare is a total preorder: it is reflexive, antisymmetric up to
// equal precedence, and transitive. Its signature suits slices.SortFunc
// and slices.BinarySearchFunc.
func Compare(a, b Version) int {
	if c := cmp.Compare(a.major, b.major); c != 0 {
		return c
	}
	if c := cmp.Compare(a.minor, b.minor); c != 0 {
		return c
	}
	if c := cmp.Compare(a.patch, b.patch); c != 0 {
		return c
	}
	switch {
	case a.pre == b.pre:
		return 0
	case a.pre == "":
		return 1
	case b.pre == "":
		return -1
	}
	return compareIDs(a.pre, b.pre, false)
}

// compareIDs compares dot-separated identifier lists by section 11.4:
// identifier by identifier, numeric ones numerically and below
// alphanumeric ones, alphanumeric ones in ASCII order, and a list that is
// a prefix of the other first. With zeros, numeric identifiers may have
// leading zeros, which are skipped (build metadata).
func compareIDs(a, b string, zeros bool) int {
	for a != "" && b != "" {
		var x, y string
		x, a, _ = strings.Cut(a, ".")
		y, b, _ = strings.Cut(b, ".")
		if c := compareID(x, y, zeros); c != 0 {
			return c
		}
	}
	switch {
	case a == "" && b == "":
		return 0
	case a == "":
		return -1
	}
	return 1
}

// compareID compares two identifiers; see compareIDs.
func compareID(x, y string, zeros bool) int {
	xn, yn := allDigits(x), allDigits(y)
	switch {
	case xn && yn:
		if zeros {
			x, y = stripZeros(x), stripZeros(y)
		}
		if c := cmp.Compare(len(x), len(y)); c != 0 {
			return c
		}
		return strings.Compare(x, y)
	case xn:
		return -1
	case yn:
		return 1
	}
	return strings.Compare(x, y)
}

// CompareBuild is Compare with ties broken by build metadata, so that
// it returns 0 exactly when a == b: a total order, for deterministic
// sorting. Build metadata is compared like node-semver's compareBuild:
// a version without build metadata first, then identifier by identifier
// with the rules of section 11.4 (a shorter list first when it is a
// prefix). Build identifiers may have leading zeros, so an all-digit
// identifier compares numerically after its leading zeros are skipped
// (by length, then digits, with no size limit), and identifiers that are
// numerically equal but differ in text ("+01" and "+1") are finally
// ordered by bytes, compared only after all identifiers have tied
// numerically.
func CompareBuild(a, b Version) int {
	if c := Compare(a, b); c != 0 {
		return c
	}
	switch {
	case a.build == b.build:
		return 0
	case a.build == "":
		return -1
	case b.build == "":
		return 1
	}
	if c := compareIDs(a.build, b.build, true); c != 0 {
		return c
	}
	return strings.Compare(a.build, b.build)
}

// Compare returns Compare(v, w).
func (v Version) Compare(w Version) int { return Compare(v, w) }

// Less reports whether v has lower precedence than w.
func (v Version) Less(w Version) bool { return Compare(v, w) < 0 }

// Equal reports whether v and w have the same precedence, that is, are
// equal apart from build metadata. Use == to compare build metadata too.
func (v Version) Equal(w Version) bool { return Compare(v, w) == 0 }

// Sort sorts vs in ascending order by CompareBuild, so that versions of
// equal precedence come out in a fixed order whatever their input order.
// For a stable sort by precedence alone, use
// slices.SortStableFunc(vs, Compare).
func Sort(vs []Version) {
	slices.SortFunc(vs, CompareBuild)
}
