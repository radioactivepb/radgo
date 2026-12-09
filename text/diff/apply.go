package diff

import "strconv"

// ApplyOptions control Apply. Nil or the zero ApplyOptions mean GNU
// patch's defaults: hunks may move (offset) and may ignore up to
// DefaultFuzz context lines at each end (fuzz).
type ApplyOptions struct {
	// Fuzz is the most context lines a hunk may ignore at each end when
	// it does not match exactly (patch -F). Zero means DefaultFuzz; set
	// NoFuzz for exact matching.
	Fuzz int

	// NoFuzz requires every context line to match, as git apply does.
	NoFuzz bool

	// NoOffset requires each hunk to match at the line its header names
	// (after the shift of earlier hunks), never elsewhere.
	NoOffset bool

	// Reverse applies the patch backwards (patch -R).
	Reverse bool

	// Space chooses which white space differences context matching
	// ignores; SpaceChange is patch -l. Deleted lines that match only up
	// to white space are still removed. Zero means SpaceExact.
	Space Space

	// MaxLines caps the lines of the original text. Zero means
	// DefaultMaxElements.
	MaxLines int

	// MaxWork caps the line comparisons spent searching for the places
	// hunks fit; running out fails with an error wrapping ErrTooLarge.
	// Zero means DefaultMaxApplyWork.
	MaxWork int64
}

// Apply applies the hunks of f to text, as GNU patch does, and reports
// where each hunk went.
//
// Each hunk is tried first where its header says, shifted by the offset
// of the hunk before it, then at increasing distance from there; if it
// fits nowhere, the search repeats ignoring one context line at each end,
// then two, up to Fuzz. The search order, the handling of hunks at the
// start or end of the file and the choice between equally near places
// follow GNU patch 2.7, so the same patch lands on the same lines. Hunks apply in
// order and may not overlap the text an earlier hunk changed. A hunk that
// fits nowhere is rejected and the others still apply.
//
// When every hunk applies, Apply returns the result and a nil error. When
// some are rejected it returns the result with the others applied and a
// *RejectError (matching ErrRejected); res.Rejects gives a FilePatch of
// the rejected hunks for a .rej file. It returns ErrUnsupported for a
// Binary FilePatch, an error wrapping ErrTooLarge when text has more than
// opt.MaxLines lines or the search runs out of opt.MaxWork, and nil res
// with those errors.
//
// A file creation applies to empty text; a deletion gives empty text
// when it removes every line. Apply does not retain text or f.
func Apply(text []byte, f *FilePatch, opt *ApplyOptions) (res *ApplyResult, err error) {
	return nil, errUnimplemented
}

// An ApplyResult is the outcome of Apply.
type ApplyResult struct {
	// Text is the patched text.
	Text []byte

	// Hunks has one entry per hunk of the FilePatch, in order.
	Hunks []HunkResult
}

// Rejects returns a FilePatch with f's header and the hunks of f that
// were rejected, renumbered as GNU patch writes a .rej file, or nil if
// none were. f must be the FilePatch passed to Apply; Rejects panics if
// f has a different number of hunks than r.Hunks.
func (r *ApplyResult) Rejects(f *FilePatch) *FilePatch {
	panic("unimplemented")
}

// A HunkResult says how one hunk applied.
type HunkResult struct {
	// Applied is false when the hunk was rejected.
	Applied bool

	// Line is the 1-based line of the original text where the hunk's
	// first line matched; zero when rejected.
	Line int

	// Offset is how many lines from its header position the hunk
	// applied, after earlier hunks' offsets (negative is earlier), as
	// patch's "(offset N lines)".
	Offset int

	// Fuzz is the number of context lines ignored at each end, as
	// patch's "with fuzz N".
	Fuzz int

	// Reversed is set on a rejected hunk that would apply reversed, the
	// sign of a patch that is already applied (patch's "Reversed (or
	// previously applied) patch detected").
	Reversed bool
}

// A RejectError reports hunks Apply could not place. errors.Is(err,
// ErrRejected) is true for it.
type RejectError struct {
	Name   string // the FilePatch's Path(0)
	Hunks  []int  // 1-based numbers of the rejected hunks
	Total  int    // number of hunks in the FilePatch
	Reason string // empty, or "patch appears to be already applied"
}

// Error returns a message in the style of GNU patch, such as "diff:
// main.go: 2 out of 5 hunks failed".
func (e *RejectError) Error() string {
	s := "diff: " + e.Name + ": " + strconv.Itoa(len(e.Hunks)) + " out of " + strconv.Itoa(e.Total) + " hunks failed"
	if e.Reason != "" {
		s += ": " + e.Reason
	}
	return s
}

// Is reports whether target is ErrRejected.
func (e *RejectError) Is(target error) bool { return target == ErrRejected }
