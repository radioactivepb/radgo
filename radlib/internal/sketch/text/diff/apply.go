package diff

import "strconv"

// ApplyOptions control Apply. A nil *ApplyOptions or the zero
// ApplyOptions means patch's defaults: a hunk may apply some lines away
// from where its header says (offset) and may ignore up to DefaultFuzz
// unchanged lines at each end (fuzz). Apply copies what it needs.
type ApplyOptions struct {
	// Fuzz is the most context lines a hunk may ignore at each end when
	// it fits nowhere with all of them (patch -F). Zero means
	// DefaultFuzz; set NoFuzz to require every context line.
	Fuzz int

	// NoFuzz requires every context line of a hunk to match, as git
	// apply does.
	NoFuzz bool

	// NoOffset requires each hunk to fit at the line its header names,
	// moved only by how far earlier hunks moved, never searched for.
	NoOffset bool

	// Reverse applies the patch backwards, undoing it (patch -R).
	Reverse bool

	// IgnoreBlanks makes runs of spaces and tabs in the patch match any
	// non-empty run of spaces and tabs in the text, and ignores spaces
	// and tabs at line ends (patch -l). It applies to context lines and
	// to deleted lines; inserted lines are written as the patch has
	// them. Only spaces and tabs count, unlike Options.Space.
	IgnoreBlanks bool

	// MaxElements is the most lines the text may have; more gives a
	// *LimitError (ErrTooLarge). Zero means DefaultMaxElements.
	MaxElements int

	// MaxWork is the most line comparisons Apply may spend finding where
	// hunks fit, including the check for an already applied patch.
	// Running out gives a *LimitError (ErrTooLarge). Zero means
	// DefaultMaxApplyWork.
	MaxWork int64
}

// Apply applies the hunks of f to text and reports where each one went,
// following GNU patch 2.7's rules so that the same patch lands on the
// same lines:
//
//   - Each hunk is tried where its header says, moved by the offset of
//     the hunk before it; then at increasing distance from there; then
//     the whole search repeats ignoring one more context line at each end,
//     up to Fuzz.
//   - A hunk with fewer context lines before its change than after it
//     must start at the first line of the text, and one with fewer after
//     than before must end at its last line, since diff only cuts context
//     short at the ends of a file. Elsewhere it needs fuzz equal to the
//     difference.
//   - Hunks apply in order and never overlap text an earlier hunk
//     changed. A hunk that fits nowhere is rejected; the others still
//     apply.
//   - If the first hunk fits nowhere but would fit reversed, the patch
//     looks already applied: every hunk is rejected, nothing changes,
//     and HunkResult.Reversed and RejectError.Reason say so (patch
//     --forward behaves the same way).
//   - A file creation (f.Created) applies only to empty text. On other
//     text every hunk is rejected, with Reversed set when the text
//     already equals the file to be created.
//
// When every hunk applies, Apply returns the result and a nil error. When
// some are rejected it returns the result with the others applied and a
// *RejectError (ErrRejected); res.Rejects gives the rejected hunks as a
// FilePatch for a .rej file. Other errors come with a nil result: a
// *LimitError (ErrTooLarge) when text has more than MaxElements lines or
// the search runs out of MaxWork, ErrUnsupported for a Binary FilePatch,
// and ErrInvalid for a FilePatch that is invalid as described at
// FilePatch.WriteTo.
//
// Lines of text end at "\n". A patch line matches a text line only with
// the same line end, so a patch made on "\n" lines does not apply to
// "\r\n" text (patch behaves the same way); Parse removes the carriage
// returns a mailer added to a patch.
//
// Apply does not keep or modify text or f; res.Text is a new slice. It is
// safe to call from several goroutines at once.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func Apply(text []byte, f *FilePatch, opt *ApplyOptions) (res *ApplyResult, err error) {
	return nil, errUnimplemented
}

// An ApplyResult is the outcome of Apply. It is plain data owned by the
// caller and shares no memory with Apply's arguments.
type ApplyResult struct {
	// Text is the patched text.
	Text []byte

	// Hunks has one entry per hunk of the FilePatch, in order.
	Hunks []HunkResult
}

// Rejects returns a new FilePatch with f's header and the hunks of f
// that were rejected, renumbered as patch writes a .rej file: each hunk's
// new line numbers are moved by the offsets of the applied hunks before
// it. It returns nil if no hunk was rejected. Rejects does not modify r or
// f, so it may be called any number of times, also from several goroutines
// at once.
//
// f must be the FilePatch passed to Apply; Rejects panics if f has a
// different number of hunks than r.Hunks.
//
// Not implemented yet: it panics with "diff: unimplemented".
func (r *ApplyResult) Rejects(f *FilePatch) *FilePatch {
	panic(unimplemented)
}

// A HunkResult says how one hunk applied. The zero HunkResult is a
// rejected hunk.
type HunkResult struct {
	// Applied is false when the hunk was rejected.
	Applied bool

	// Line is the 1-based line of the patched text where the hunk's
	// first line ended up, the number patch prints in "Hunk #2 succeeded
	// at 31"; zero when rejected.
	Line int

	// Offset is how many lines away from its header's position the hunk
	// applied, after counting the lines earlier hunks added or removed;
	// negative means earlier in the file. Patch prints it as "(offset N
	// lines)".
	Offset int

	// Fuzz is the number of context lines ignored at each end, as patch
	// prints "with fuzz N".
	Fuzz int

	// Reversed is set on rejected hunks when the patch looks already
	// applied (see Apply).
	Reversed bool
}

// A RejectError reports hunks Apply could not place. It matches
// ErrRejected with errors.Is.
type RejectError struct {
	Name   string // f.Path(0) of the FilePatch
	Hunks  []int  // 1-based numbers of the rejected hunks, in order
	Total  int    // number of hunks in the FilePatch
	Reason string // empty, "patch appears to be already applied", or "file to be created already exists"
}

// Error returns a message in the style of patch, such as "diff: main.go:
// 2 out of 5 hunks failed".
func (e *RejectError) Error() string {
	s := "diff: " + e.Name + ": " + strconv.Itoa(len(e.Hunks)) + " out of " + strconv.Itoa(e.Total) + " hunks failed"
	if e.Reason != "" {
		s += ": " + e.Reason
	}
	return s
}

// Is reports whether target is ErrRejected.
func (e *RejectError) Is(target error) bool { return target == ErrRejected }
