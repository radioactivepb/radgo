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
func Compare(a, b Version) int {
	panic(errUnimplemented)
}

// CompareBuild is Compare with ties broken by build metadata, compared
// with the pre-release rules of section 11 (numeric identifiers
// numerically, a version without build metadata first), as node-semver's
// compareBuild. Identifiers that compare equal numerically but differ in
// text ("+01" and "+1") are then ordered by bytes, so CompareBuild
// returns 0 exactly when a == b, a total order. Use it to sort
// deterministically.
func CompareBuild(a, b Version) int {
	panic(errUnimplemented)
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
func Sort(vs []Version) {
	panic(errUnimplemented)
}

// Versions is a slice of versions that implements sort.Interface in
// ascending order of precedence (Compare). sort.Stable keeps versions of
// equal precedence in their input order; sort.Sort may not.
type Versions []Version

// Len returns len(vs).
func (vs Versions) Len() int { return len(vs) }

// Less reports whether vs[i] has lower precedence than vs[j].
func (vs Versions) Less(i, j int) bool { return Compare(vs[i], vs[j]) < 0 }

// Swap swaps vs[i] and vs[j].
func (vs Versions) Swap(i, j int) { vs[i], vs[j] = vs[j], vs[i] }
