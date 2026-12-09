package diff

import "strconv"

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
// ours[OursStart:OursEnd] and theirs[TheirsStart:TheirsEnd]. Regions
// cover all three sequences in order without gaps.
type Region struct {
	Kind                   RegionKind
	BaseStart, BaseEnd     int
	OursStart, OursEnd     int
	TheirsStart, TheirsEnd int
}

// Merge3 compares ours and theirs with their common ancestor base, as
// diff3 does, and returns the regions in order. Indices are element
// indices. Adjacent or overlapping changes from both sides form one
// Conflict region unless they are identical (ChangedBoth).
//
// Merge3 does not retain its arguments. It returns an error wrapping
// ErrTooLarge if any input is longer than opt.MaxElements.
func Merge3[T comparable](base, ours, theirs []T, opt *Options) ([]Region, error) {
	return nil, errUnimplemented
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

// MergeOptions control Merge. Nil or the zero MergeOptions mean the
// defaults: Myers, StyleMerge, markers of DefaultMarkerSize with no
// labels.
type MergeOptions struct {
	// Options choose the algorithm, limits and line comparison of the
	// two underlying diffs against base.
	Options

	// Style chooses the conflict layout. Zero means StyleMerge.
	Style ConflictStyle

	// Favor resolves conflicts instead of marking them. Zero means
	// FavorNone.
	Favor Favor

	// OursLabel, BaseLabel and TheirsLabel follow the markers after a
	// space ("<<<<<<< HEAD"); empty writes the bare marker.
	OursLabel, BaseLabel, TheirsLabel string

	// MarkerSize is the length of the markers. Zero means
	// DefaultMarkerSize.
	MarkerSize int

	// Refine shrinks each conflict by moving lines that ours and theirs
	// have in common at its start and end out of the markers, as git
	// merge-file does; without it conflicts are as diff3 -m reports them.
	Refine bool
}

// A MergeResult is the outcome of Merge.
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

// Merge merges the lines of ours and theirs, two versions of base, as
// diff3 -m and git merge-file do: changes from either side are taken,
// identical changes once, and different changes to the same lines are
// written between conflict markers (or resolved by opt.Favor). A
// conflict is not an error: check res.Conflicts.
//
// Merge does not retain its arguments. It returns an error wrapping
// ErrTooLarge if any input has more than opt.MaxElements lines.
func Merge(base, ours, theirs []byte, opt *MergeOptions) (*MergeResult, error) {
	return nil, errUnimplemented
}
