package diff

import (
	"io"
	"strconv"
	"time"
)

// A Patch is a unified diff of one or more files, as written by diff -u,
// diff -ruN and git diff or git format-patch.
//
// A Patch is plain data: build one, change it, or get one from Parse. It
// may be read from several goroutines at once if none changes it.
type Patch struct {
	// Preamble is the text before the first file, such as a commit
	// message or mail headers, verbatim. Empty for none.
	Preamble string

	// Files are the per-file patches in order.
	Files []*FilePatch

	// Trailer is the text after the last hunk that belongs to no file,
	// such as git format-patch's "-- \n2.43.0\n" signature, verbatim.
	Trailer string
}

// WriteTo writes p in unified format: the preamble, each file, then the
// trailer. Parse(output) gives back an equal Patch. It returns the bytes
// written and the first write error.
func (p *Patch) WriteTo(w io.Writer) (int64, error) {
	return 0, errUnimplemented
}

// String returns p in unified format, as WriteTo writes it.
func (p *Patch) String() string { return "" }

// A FilePatch is the change to one file: its header and hunks.
//
// The zero FilePatch has no names or hunks; WriteTo writes it as an
// empty "--- \n+++ \n" header.
type FilePatch struct {
	// OldName and NewName are the file names of the "---" and "+++" lines
	// (or of the "diff --git" line when those are absent), unquoted from
	// git's C-style quoting, with prefixes such as "a/" kept. "/dev/null"
	// stands for a file that does not exist on that side.
	OldName, NewName string

	// OldTime and NewTime are the timestamps of a GNU-style header
	// ("--- name\t2026-12-09 10:00:00.000000000 -0600"), zero when the
	// header has none. WriteTo writes them in their own location.
	OldTime, NewTime time.Time

	// Git is set for a patch in git's format: a "diff --git" line and
	// extended header lines. The fields below are git's and are zero
	// otherwise.
	Git bool

	// OldMode and NewMode are the file modes from "old mode", "new mode",
	// "new file mode", "deleted file mode" or the "index" line, such as
	// 0o100644; zero when not given.
	OldMode, NewMode uint32

	// OldHash and NewHash are the (possibly abbreviated) hexadecimal blob
	// names of the "index" line; empty when not given.
	OldHash, NewHash string

	// Created and Deleted say the file is new or removed (git's "new file
	// mode" and "deleted file mode", or a "/dev/null" name).
	Created, Deleted bool

	// Renamed and Copied say NewName was renamed or copied from OldName
	// ("rename from/to", "copy from/to"); Similarity is the percentage
	// from "similarity index", zero when not given.
	Renamed, Copied bool
	Similarity      int

	// Binary is set for "Binary files ... differ" and "GIT binary patch"
	// sections. Such a FilePatch has no hunks and Apply returns
	// ErrUnsupported for it.
	Binary bool

	// Extra holds the lines before the "---" line that this package does
	// not interpret, verbatim and without their newlines, so WriteTo
	// keeps them: unknown git extended headers, and text between the
	// previous file and this one such as diff -r's "diff -ruN a/x b/x"
	// command lines and "Only in" notes.
	Extra []string

	// Hunks are the changes, in increasing line order.
	Hunks []*Hunk
}

// Path returns the name of the file the patch applies to with strip
// leading path components removed, as patch -p does: NewName, or OldName
// when NewName is "/dev/null". It returns "" if strip removes the whole
// name. A negative strip panics.
func (f *FilePatch) Path(strip int) string {
	panic("unimplemented")
}

// Reverse returns a new FilePatch that undoes f: old and new swapped in
// the header and in every hunk, insertions and deletions exchanged. f is
// not modified. Applying f then f.Reverse() gives back the original text.
func (f *FilePatch) Reverse() *FilePatch {
	panic("unimplemented")
}

// WriteTo writes f's header and hunks in unified format: git's header
// when f.Git is set, GNU's otherwise. It returns the bytes written and the
// first write error.
func (f *FilePatch) WriteTo(w io.Writer) (int64, error) {
	return 0, errUnimplemented
}

// String returns f in unified format, as WriteTo writes it.
func (f *FilePatch) String() string { return "" }

// A Hunk is one "@@ -OldStart,OldLines +NewStart,NewLines @@ Section"
// block.
//
// Line numbers are 1-based, as in the header. When OldLines is zero,
// OldStart is the line after which the new lines go (zero for the start
// of the file); likewise NewStart when NewLines is zero.
type Hunk struct {
	OldStart, OldLines int
	NewStart, NewLines int

	// Section is the text after the closing "@@ ", such as the enclosing
	// function name (diff -p, git's funcname); empty for none.
	Section string

	// Lines are the hunk's lines in order. OldLines must equal the
	// number of Equal and Delete lines and NewLines the number of Equal
	// and Insert lines.
	Lines []Line
}

// A Line is one line of a hunk.
type Line struct {
	// Op is Equal for a context line (" "), Delete ("-") or Insert ("+").
	Op Op

	// Text is the line's content including its terminator. A line
	// without a final "\n" is the last line of a file that has no newline
	// at its end; it is written followed by "\ No newline at end of
	// file", and Parse gives it back from that marker. Carriage returns
	// are kept.
	Text string
}

// ParseOptions control Parse. Nil or the zero ParseOptions mean the
// defaults.
type ParseOptions struct {
	// MaxSize caps the input in bytes; larger input fails with an error
	// wrapping ErrTooLarge before anything is parsed. Zero means
	// DefaultMaxPatchSize.
	MaxSize int64
}

// Parse reads a patch in unified format: GNU diff -u and diff -ruN output
// (with or without timestamps, "Binary files" lines), and
// git diff and format-patch output with their extended headers ("diff
// --git", "index", modes, renames, copies, similarity, quoted names).
// Text before the first file header goes to Preamble and text after the
// last hunk to Trailer, so mail and commit messages around a patch are
// accepted. CRLF line ends in the patch are kept as part of each line's
// Text.
//
// Hunk line counts must match their headers. Parse returns a
// *SyntaxError for malformed input (counts that do not match, a hunk
// outside a file, a bad header), an error wrapping ErrTooLarge if data is
// longer than opt.MaxSize, and an error wrapping ErrUnsupported for
// context diffs ("***" headers), normal and ed diffs. "GIT binary patch"
// data is skipped and recorded as Binary.
//
// Parse copies what it keeps; the result does not alias data. It runs in
// time linear in len(data).
func Parse(data []byte, opt *ParseOptions) (*Patch, error) {
	return nil, errUnimplemented
}

// A SyntaxError reports a malformed patch.
type SyntaxError struct {
	Line int    // 1-based line of the patch
	Msg  string // what is wrong, lower case
}

// Error returns "diff: line N: msg".
func (e *SyntaxError) Error() string {
	return "diff: line " + strconv.Itoa(e.Line) + ": " + e.Msg
}
