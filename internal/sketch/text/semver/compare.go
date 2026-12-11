package semver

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
//
// Not implemented yet: it panics with "semver: unimplemented".
func Compare(a, b Version) int {
	panic(unimplemented)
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
//
// Not implemented yet: it panics with "semver: unimplemented".
func CompareBuild(a, b Version) int {
	panic(unimplemented)
}

// Compare returns Compare(v, w).
//
// Not implemented yet: it panics with "semver: unimplemented".
func (v Version) Compare(w Version) int { return Compare(v, w) }

// Less reports whether v has lower precedence than w.
//
// Not implemented yet: it panics with "semver: unimplemented".
func (v Version) Less(w Version) bool { return Compare(v, w) < 0 }

// Equal reports whether v and w have the same precedence, that is, are
// equal apart from build metadata. Use == to compare build metadata too.
//
// Not implemented yet: it panics with "semver: unimplemented".
func (v Version) Equal(w Version) bool { return Compare(v, w) == 0 }

// Sort sorts vs in ascending order by CompareBuild, so that versions of
// equal precedence come out in a fixed order whatever their input order.
// For a stable sort by precedence alone, use
// slices.SortStableFunc(vs, Compare).
//
// Not implemented yet: it panics with "semver: unimplemented".
func Sort(vs []Version) {
	panic(unimplemented)
}
