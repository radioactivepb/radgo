package diff

import "strconv"

// Three-way merge is stage 3 of this package: the API below is planned
// and documented, but Merge3 and Merge return ErrUnsupported until it is
// implemented.

// A RegionKind classifies a Region of a three-way comparison.
type RegionKind uint8

// The region kinds. The zero RegionKind is Unchanged.
const (
	Unchanged     RegionKind = iota // all three sides agree
	ChangedOurs                     // only ours differs from base
	ChangedTheirs                   // only theirs differs from base
	ChangedBoth                     // ours and theirs made the same change
	Conflict                        // ours and theirs made different changes
)

// String returns the kind's name in lower case, such as "conflict", or
// "RegionKind(n)".
func (k RegionKind) String() string {
	switch k {
	case Unchanged:
		return "unchanged"
	case ChangedOurs:
		return "ours"
	case ChangedTheirs:
		return "theirs"
	case ChangedBoth:
		return "both"
	case Conflict:
		return "conflict"
	}
	return "RegionKind(" + strconv.Itoa(int(k)) + ")"
}

// A Region is one part of a three-way comparison: base[BaseStart:BaseEnd],
// ours[OursStart:OursEnd] and theirs[TheirsStart:TheirsEnd], as element
// indices. Regions cover all three sequences in order without gaps, and
// no Region is empty in all three. The zero Region is an empty Unchanged
// region at the start.
type Region struct {
	Kind                   RegionKind
	BaseStart, BaseEnd     int
	OursStart, OursEnd     int
	TheirsStart, TheirsEnd int
}

// Merge3 (stage 3, not implemented yet) compares two versions, ours and
// theirs, with base, the version both started from, and returns the
// regions in order. Each version is compared with base; where only one
// side changed something, the region is ChangedOurs or ChangedTheirs;
// where both changed the same base elements (or inserted at the same
// place) the region is ChangedBoth if the changes are identical and
// Conflict otherwise. Changes from the two sides that touch or overlap
// form one region.
//
// Merge3 returns a *LimitError (ErrTooLarge) if an input has more than
// MaxElements elements, and ErrInvalid or ErrUnsupported for the
// Algorithm as Slices does. Elements compare as in Slices, including the
// panic for incomparable dynamic types. Merge3 does not keep or modify
// its arguments and is safe to call from several goroutines at once.
func Merge3[T comparable](base, ours, theirs []T, opt *Options) ([]Region, error) {
	return nil, ErrUnsupported
}

// A ConflictStyle chooses how Merge writes conflicts.
type ConflictStyle uint8

// The conflict styles. The zero ConflictStyle is StyleMerge.
const (
	// StyleMerge writes ours and theirs:
	//
	//	<<<<<<< ours
	//	...
	//	=======
	//	...
	//	>>>>>>> theirs
	StyleMerge ConflictStyle = iota

	// StyleDiff3 also writes the base text after "||||||| base", as
	// diff3 -m and git's merge.conflictStyle=diff3 do.
	StyleDiff3
)

// A Favor resolves conflicts without markers, as git merge-file's
// --ours, --theirs and --union do.
type Favor uint8

// The favors. The zero Favor writes conflict markers.
const (
	FavorNone   Favor = iota // write conflict markers
	FavorOurs                // take ours
	FavorTheirs              // take theirs
	FavorUnion               // take ours followed by theirs
)

// MergeOptions control Merge. A nil *MergeOptions or the zero
// MergeOptions means the defaults: Myers, StyleMerge, markers of
// DefaultMarkerSize with no labels. Merge copies what it needs.
type MergeOptions struct {
	// Options choose the algorithm, limits and line comparison of the
	// two underlying diffs against base.
	Options

	// Style chooses how conflicts are written. Zero means StyleMerge;
	// other values than the ConflictStyle constants give ErrInvalid.
	Style ConflictStyle

	// Favor resolves conflicts instead of marking them. Zero means
	// FavorNone; other values than the Favor constants give ErrInvalid.
	Favor Favor

	// OursLabel, BaseLabel and TheirsLabel are written after the markers,
	// separated by a space ("<<<<<<< HEAD"), usually a branch or file
	// name; empty writes the bare marker. A label containing a newline
	// gives ErrInvalid.
	OursLabel, BaseLabel, TheirsLabel string

	// MarkerSize is the number of characters in each marker. Zero means
	// DefaultMarkerSize.
	MarkerSize int
}

// A MergeResult is the outcome of Merge. It is plain data owned by the
// caller and shares no memory with Merge's arguments.
type MergeResult struct {
	// Text is the merged text, with conflict markers unless Favor
	// resolved them.
	Text []byte

	// Conflicts is the number of conflicts (marked or resolved by
	// Favor); zero means a clean merge.
	Conflicts int

	// Regions are the line regions Text was built from, as Merge3 returns
	// them for the inputs' lines.
	Regions []Region
}

// Merge (stage 3, not implemented yet) merges the lines of ours and
// theirs, two versions of base, as diff3 -m and git merge-file do:
// changes made by one side are taken, identical changes by both sides are
// taken once, and different changes to the same lines are written between
// conflict markers (or resolved by Favor). A conflict is not an error:
// check res.Conflicts.
//
// Merge returns a *LimitError (ErrTooLarge) if an input has more than
// MaxElements lines and ErrInvalid for an invalid option. It does not
// keep or modify its arguments; res.Text is a new slice. It is safe to
// call from several goroutines at once.
func Merge(base, ours, theirs []byte, opt *MergeOptions) (*MergeResult, error) {
	return nil, ErrUnsupported
}
