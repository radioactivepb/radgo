package diff

// UnifiedOptions control Unified. A nil *UnifiedOptions or the zero
// UnifiedOptions means the defaults: Myers, three lines of context, a
// plain (non-git) header without timestamps. Unified copies what it
// needs; changing the options afterwards has no effect.
type UnifiedOptions struct {
	// Options choose the algorithm, the limits and how lines compare.
	// See Unified for what the comparison options do to the patch.
	Options

	// Context is the number of unchanged lines shown before and after
	// each change, which lets Apply find the place even when the file
	// has changed elsewhere (diff -U). Zero means DefaultContext; set
	// NoContext for none.
	Context int

	// NoContext shows no unchanged lines, whatever Context says
	// (diff -U0). Apply then has no unchanged lines to check a hunk's
	// place against, so use such patches only on the exact old text.
	NoContext bool

	// Section, when not nil, picks the lines that start a section of the
	// file, such as a function definition. Each hunk line then ends with
	// the last such line above the hunk (diff -F, diff -p, git's
	// "funcname"), cut to its first 40 bytes as diff does, or 80 bytes
	// with Git as git does. Section is called on the goroutine that
	// called Unified, with lines of a without their line ends.
	// When Git is set and Section is nil, FuncLine is used, as git does
	// by default; set NoSection to show none.
	Section func(line string) bool

	// NoSection shows no section text on hunk lines, even with Git.
	NoSection bool

	// OldStamp and NewStamp are written after the names on the "---" and
	// "+++" lines, separated by a tab; empty writes none. Use
	// FormatTimestamp to write a time as diff does. Ignored when Git is
	// set, since git writes no timestamps.
	OldStamp, NewStamp string

	// Git makes the FilePatch use git's format (FilePatch.Git): a
	// "diff --git" line, an "index" line, and "new file mode" or "deleted
	// file mode" when a name is "/dev/null". Names are used as given;
	// pass "a/..." and "b/..." for git's usual prefixes.
	Git bool

	// OldMode and NewMode are the file modes for git's header. Zero
	// means 0o100644 (a regular file that is not executable).
	OldMode, NewMode uint32

	// OldHash and NewHash are the object names for git's "index" line,
	// in hexadecimal. Empty means Unified computes git's SHA-1 blob name
	// of the content (the SHA-1 of "blob <length>\x00" followed by the
	// content), which is what git uses unless the repository uses
	// SHA-256; pass the names yourself for SHA-256 repositories. A
	// missing side ("/dev/null") always gets all zeros.
	OldHash, NewHash string

	// Abbrev is the number of hex digits of each object name on the
	// "index" line. Zero means 7, as git diff --no-index writes.
	Abbrev int
}

// Unified compares the lines of a and b (see SplitLines) and returns the
// differences as a FilePatch named oldName and newName, as diff -u and
// git diff do. Equal inputs give a FilePatch with no hunks. A last line
// without "\n" is written with the "\ No newline at end of file" marker.
//
// Applying the result to a with Apply gives b, with one exception: with
// IgnoreCase, Space or StripCR set, lines that compared equal are context
// lines taken from a, so Apply leaves a's version of them. The patch then
// gives b only up to the differences those options ignore.
//
// Unified returns a *LimitError (ErrTooLarge) if either input has more
// than MaxElements lines, ErrInvalid for an invalid option, and
// ErrUnsupported for an algorithm not implemented yet. The FilePatch
// copies the lines it holds and does not refer to a or b. Unified is safe
// to call from several goroutines at once.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func Unified(oldName, newName string, a, b []byte, opt *UnifiedOptions) (*FilePatch, error) {
	return nil, errUnimplemented
}

// FuncLine reports whether line starts with an ASCII letter, "_" or "$".
// That is how diff -p and git (by default) recognise the first line of a
// function in C-like code, which has no indentation. Use it as
// UnifiedOptions.Section.
func FuncLine(line string) bool {
	if line == "" {
		return false
	}
	c := line[0]
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$'
}
