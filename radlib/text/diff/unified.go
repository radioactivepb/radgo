package diff

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"
)

// UnifiedOptions control Unified. A nil *UnifiedOptions or the zero
// UnifiedOptions means the defaults: Myers, three lines of context, a
// plain (non-git) header without timestamps. Unified copies what it
// needs; changing the options afterwards has no effect.
//
// The limits are those of Options, where a negative value means no
// limit; a negative Context or Abbrev, which are not limits, means the
// default, as zero does.
type UnifiedOptions struct {
	// Options choose the algorithm, the limits and how lines compare.
	// See Unified for what the comparison options do to the patch.
	Options

	// Context is the number of unchanged lines shown before and after
	// each change, which lets Apply find the place even when the file
	// has changed elsewhere (diff -U). Zero or negative means
	// DefaultContext; set NoContext for none.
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
	// "index" line. Zero or negative means 7, as git diff --no-index
	// writes.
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
func Unified(oldName, newName string, a, b []byte, opt *UnifiedOptions) (*FilePatch, error) {
	var uo UnifiedOptions
	if opt != nil {
		uo = *opt
	}
	o, err := uo.Options.resolve()
	if err != nil {
		return nil, err
	}
	if count(a, Lines) > o.MaxElements || count(b, Lines) > o.MaxElements {
		return nil, &LimitError{Limit: "MaxElements", Max: int64(o.MaxElements)}
	}
	context := uo.Context
	if context <= 0 {
		context = DefaultContext
	}
	if uo.NoContext {
		context = 0
	}
	la, lb := SplitLines(string(a)), SplitLines(string(b))
	s := tokenScript(la, lb, o)

	f := &FilePatch{OldName: oldName, NewName: newName, Git: uo.Git}
	if uo.Git {
		f.Created, f.Deleted = oldName == devNull, newName == devNull
		f.OldMode, f.NewMode = uo.OldMode, uo.NewMode
		if f.OldMode == 0 {
			f.OldMode = 0o100644
		}
		if f.NewMode == 0 {
			f.NewMode = 0o100644
		}
		if f.Created {
			f.OldMode = 0
		}
		if f.Deleted {
			f.NewMode = 0
		}
		abbrev := uo.Abbrev
		if abbrev <= 0 {
			abbrev = 7
		}
		f.OldHash = gitHash(uo.OldHash, a, f.Created, abbrev)
		f.NewHash = gitHash(uo.NewHash, b, f.Deleted, abbrev)
		if f.OldHash == f.NewHash && f.OldMode != f.NewMode {
			f.OldHash, f.NewHash = "", "" // a mode-only change has no index line
		}
	} else {
		f.OldStamp, f.NewStamp = uo.OldStamp, uo.NewStamp
	}

	section := uo.Section
	limit := 40
	if uo.Git {
		limit = 80
		if section == nil {
			section = FuncLine
		}
	}
	if uo.NoSection {
		section = nil
	}
	sec, secLine := "", 0 // last section line found and where to look next

	for _, g := range s.Group(context) {
		first, last := g[0], g[len(g)-1]
		h := &Hunk{
			OldStart: first.AStart + 1, OldLines: last.AEnd - first.AStart,
			NewStart: first.BStart + 1, NewLines: last.BEnd - first.BStart,
		}
		if h.OldLines == 0 {
			h.OldStart--
		}
		if h.NewLines == 0 {
			h.NewStart--
		}
		if section != nil {
			for ; secLine < first.AStart; secLine++ {
				if l := trimEOL(la[secLine]); section(l) {
					sec = l
				}
			}
			h.Section = sectionText(sec, limit)
		}
		for _, e := range g {
			switch e.Op {
			case Equal:
				for _, l := range la[e.AStart:e.AEnd] {
					h.Lines = append(h.Lines, Line{Equal, l})
				}
			case Delete:
				for _, l := range la[e.AStart:e.AEnd] {
					h.Lines = append(h.Lines, Line{Delete, l})
				}
			case Insert:
				for _, l := range lb[e.BStart:e.BEnd] {
					h.Lines = append(h.Lines, Line{Insert, l})
				}
			}
		}
		f.Hunks = append(f.Hunks, h)
	}
	if len(f.Hunks) > 0 || uo.Git {
		// Copy the lines so the FilePatch does not keep a or b alive.
		for _, h := range f.Hunks {
			for i := range h.Lines {
				h.Lines[i].Text = strings.Clone(h.Lines[i].Text)
			}
		}
	}
	return f, nil
}

// sectionText cuts a section line to limit bytes, without splitting a
// UTF-8 sequence, and drops trailing white space, as diff and git do.
func sectionText(s string, limit int) string {
	// A hunk line has no room for a line break, and a lone carriage
	// return is one to what reads the patch.
	if i := strings.IndexByte(s, '\r'); i >= 0 {
		s = s[:i]
	}
	if len(s) > limit {
		s = s[:limit]
		for len(s) > 0 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return strings.TrimRight(s, " \t\v\f\r")
}

// gitHash returns the abbreviated object name for the index line: the
// given one, all zeros for a missing file, or the SHA-1 blob name of data.
func gitHash(given string, data []byte, missing bool, abbrev int) string {
	h := given
	switch {
	case missing:
		h = strings.Repeat("0", 40)
	case h == "":
		sum := sha1.New()
		fmt.Fprintf(sum, "blob %d\x00", len(data))
		sum.Write(data)
		h = hex.EncodeToString(sum.Sum(nil))
	}
	if len(h) > abbrev {
		h = h[:abbrev]
	}
	return h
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
