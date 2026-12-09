package diff

import "time"

// UnifiedOptions control Unified. Nil or the zero UnifiedOptions mean the
// defaults: Myers, three lines of context, a GNU-style header without
// timestamps.
type UnifiedOptions struct {
	// Options choose the algorithm, limits and line comparison.
	Options

	// Context is the number of unchanged lines shown around each change
	// (diff -U). Zero means DefaultContext; set NoContext for none.
	Context int

	// NoContext shows no unchanged lines (diff -U0), whatever Context
	// says.
	NoContext bool

	// Section, when not nil, picks the lines that start a section, such
	// as a function definition; each hunk header then shows the last such
	// line above the hunk (diff -F, diff -p, git's funcname). FuncLine is
	// GNU diff's -p rule.
	Section func(line string) bool

	// OldTime and NewTime, when not zero, are written as timestamps on
	// the "---" and "+++" lines in diff's format, in their own location.
	// They are ignored when Git is set.
	OldTime, NewTime time.Time

	// Git writes git's header: "diff --git", an "index" line with blob
	// names computed from the contents, and "new file mode" or "deleted
	// file mode" when a name is "/dev/null". Names are written as given;
	// pass "a/..." and "b/..." for git's default prefixes.
	Git bool

	// Mode is the file mode written in git headers. Zero means 0o100644.
	Mode uint32

	// Abbrev is the number of hex digits of the blob names on the "index"
	// line. Zero means 7, as git diff --no-index prints.
	Abbrev int
}

// Unified compares the lines of a and b and returns the differences as a
// FilePatch with the given names, as diff -u and git diff do. Equal inputs
// give a FilePatch with no hunks. A last line without "\n" is marked "\
// No newline at end of file" when written.
//
// The FilePatch applies to a with Apply, giving b. Unified does not retain
// a or b. It returns an error wrapping ErrTooLarge if either input has
// more than opt.MaxElements lines.
func Unified(oldName, newName string, a, b []byte, opt *UnifiedOptions) (*FilePatch, error) {
	return nil, errUnimplemented
}

// FuncLine reports whether line starts with a letter, "_" or "$", GNU
// diff's -p (--show-c-function) rule for the start of a C function. Use it
// as UnifiedOptions.Section.
func FuncLine(line string) bool {
	if line == "" {
		return false
	}
	c := line[0]
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$'
}
