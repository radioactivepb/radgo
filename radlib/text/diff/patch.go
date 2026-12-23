package diff

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// A Patch is a unified diff of one or more files: the output of diff -u,
// diff -ruN, git diff or git format-patch, as Parse reads it or as a
// caller builds it.
//
// A Patch is plain data with no hidden state: build one, change it, or get
// one from Parse. It may be read from several goroutines at once while
// nobody changes it. The zero Patch has no files and writes nothing.
type Patch struct {
	// Preamble is the text before the first file, such as a commit
	// message or mail headers, verbatim with its line ends. Empty for
	// none.
	Preamble string

	// Files are the per-file patches in order.
	Files []*FilePatch

	// Trailer is the text after the last hunk that belongs to no file,
	// such as git format-patch's "-- \n2.43.0\n" signature, verbatim.
	Trailer string
}

// WriteTo writes p: the preamble, each file as FilePatch.WriteTo writes
// it, then the trailer. Parse of the output gives back an equal Patch.
//
// It returns the number of bytes written and the first error: a write
// error, or an error wrapping ErrInvalid (before anything is written) if
// a FilePatch is invalid as described at FilePatch.WriteTo.
func (p *Patch) WriteTo(w io.Writer) (int64, error) {
	for i, f := range p.Files {
		if err := f.validate(); err != nil {
			return 0, fmt.Errorf("%w: file %d: %s", ErrInvalid, i+1, strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": "))
		}
	}
	var b strings.Builder
	b.WriteString(p.Preamble)
	for _, f := range p.Files {
		f.write(&b)
	}
	b.WriteString(p.Trailer)
	n, err := io.WriteString(w, b.String())
	return int64(n), err
}

// String returns p as WriteTo writes it, or a message starting with
// "diff: " if p is invalid. It is meant for tests and debugging.
func (p *Patch) String() string {
	var b strings.Builder
	if _, err := p.WriteTo(&b); err != nil {
		return err.Error()
	}
	return b.String()
}

// A FilePatch is the change to one file: a header that names the file
// and the hunks that change its lines.
//
// A FilePatch is plain data, like Patch. The zero FilePatch has no names
// and no hunks; WriteTo writes nothing for it.
type FilePatch struct {
	// Before is text that came before this file's header and belongs to
	// no hunk, verbatim with line ends, such as diff -r's
	// "diff -ruN a/x b/x" command line or its "Only in" notes. Empty for
	// none.
	Before string

	// OldName and NewName are the file names on the "---" and "+++"
	// lines (or on the "diff --git" line when those lines are absent),
	// with quoting removed and prefixes such as "a/" kept. "/dev/null"
	// stands for a file that does not exist on that side.
	OldName, NewName string

	// OldStamp and NewStamp are the text after the tab that follows a
	// name on the "---" and "+++" lines, verbatim; usually a timestamp
	// such as "2026-12-09 10:00:00.000000000 -0600". Empty for none (git
	// never writes one). ParseTimestamp reads the usual formats;
	// FormatTimestamp writes diff's.
	OldStamp, NewStamp string

	// Git is set for a patch in git's format, which starts with a
	// "diff --git" line and may have the extended header lines that the
	// fields below describe. Those fields are zero for other patches,
	// except Created and Deleted.
	Git bool

	// OldMode and NewMode are file modes such as 0o100644, from the "old
	// mode", "new mode", "new file mode", "deleted file mode" and "index"
	// lines; zero when not given.
	OldMode, NewMode uint32

	// OldHash and NewHash are the hexadecimal object names on the
	// "index" line, possibly abbreviated; empty when not given.
	OldHash, NewHash string

	// Created and Deleted say the file is new or removed. Parse sets
	// them from git's "new file mode" and "deleted file mode" lines, from
	// a "/dev/null" name, and, as diff -N writes missing files, from a
	// timestamp at the Unix epoch (1970-01-01 00:00:00 UTC, in any time
	// zone) on a side whose every hunk has an empty range ("-0,0" or
	// "+0,0").
	Created, Deleted bool

	// Renamed and Copied say NewName was renamed or copied from OldName
	// (git's "rename from/to" and "copy from/to" lines).
	Renamed, Copied bool

	// Similarity and Dissimilarity are the percentages of git's
	// "similarity index" and "dissimilarity index" lines; zero when not
	// given.
	Similarity, Dissimilarity int

	// Binary is set for a binary file: a "Binary files ... differ" line
	// or a "GIT binary patch" section, whose data Parse skips. A Binary
	// FilePatch has no hunks; Apply returns ErrUnsupported for it.
	Binary bool

	// Extra holds git extended header lines this package does not know,
	// verbatim and without their line ends, so WriteTo can keep them.
	Extra []string

	// Hunks are the changes, in increasing line order, not overlapping.
	Hunks []*Hunk
}

// Path returns the name of the file the patch changes with strip leading
// path components removed, as patch -p does: NewName, or OldName when
// NewName is "/dev/null". Components are separated by "/" and runs of "/"
// count as one. It returns "" if strip removes the whole name.
//
// Path panics if strip is negative.
func (f *FilePatch) Path(strip int) string {
	if strip < 0 {
		panic("diff: FilePatch.Path with negative strip")
	}
	name := f.NewName
	if name == devNull {
		name = f.OldName
	}
	for range strip {
		i := strings.IndexByte(name, '/')
		if i < 0 {
			return ""
		}
		name = strings.TrimLeft(name[i:], "/")
	}
	return name
}

// Reverse returns a new FilePatch that undoes f: old and new swapped in
// the header and in every hunk, Delete and Insert lines exchanged,
// Created and Deleted exchanged. f is not modified and the result shares
// no memory with it. Applying f and then f.Reverse() gives back the text
// f was applied to.
func (f *FilePatch) Reverse() *FilePatch {
	r := *f
	r.OldName, r.NewName = f.NewName, f.OldName
	r.OldStamp, r.NewStamp = f.NewStamp, f.OldStamp
	r.OldMode, r.NewMode = f.NewMode, f.OldMode
	r.OldHash, r.NewHash = f.NewHash, f.OldHash
	r.Created, r.Deleted = f.Deleted, f.Created
	r.Extra = append([]string(nil), f.Extra...)
	r.Hunks = make([]*Hunk, len(f.Hunks))
	for i, h := range f.Hunks {
		rh := &Hunk{
			OldStart: h.NewStart, OldLines: h.NewLines,
			NewStart: h.OldStart, NewLines: h.OldLines,
			Section: h.Section,
			Lines:   make([]Line, 0, len(h.Lines)),
		}
		// Swap the ops, keeping deletions before insertions within each
		// run of changed lines, as diff writes them.
		for j := 0; j < len(h.Lines); {
			if h.Lines[j].Op == Equal {
				rh.Lines = append(rh.Lines, h.Lines[j])
				j++
				continue
			}
			k := j
			for k < len(h.Lines) && h.Lines[k].Op != Equal {
				k++
			}
			for _, l := range h.Lines[j:k] {
				if l.Op == Insert {
					rh.Lines = append(rh.Lines, Line{Delete, l.Text})
				}
			}
			for _, l := range h.Lines[j:k] {
				if l.Op != Insert {
					rh.Lines = append(rh.Lines, Line{Insert, l.Text})
				}
			}
			j = k
		}
		r.Hunks[i] = rh
	}
	return &r
}

// WriteTo writes f in unified format.
//
// Without Git, it writes the "---" and "+++" lines (each name followed
// by a tab and its stamp when the stamp is not empty) and the hunks; a
// FilePatch with no hunks writes nothing, as diff writes nothing for
// equal files.
//
// With Git, it writes git's header in git's order: "diff --git" with
// both names (for a "/dev/null" side, git writes the other side's name
// there, so WriteTo uses that name with its first path component
// replaced by the "a" or "b" of the side, as in "a/x" and "b/x"), "old mode"/"new mode" or "new file mode"/"deleted file mode",
// "similarity index" or "dissimilarity index", "rename from/to" or "copy
// from/to" (names without their first path component, such as "a/"),
// then "index" (with the mode at its end only when the mode is
// unchanged and the file neither created nor deleted), then Extra. The
// "---" and "+++" lines follow only when there are hunks; a name that
// contains a space is followed by a tab on them, as git writes it. A git
// FilePatch that changes nothing (no hunks, not Binary, Created, Deleted,
// Renamed or Copied, equal modes, no Extra) writes nothing, as git diff
// writes nothing for equal files. A Binary FilePatch writes a "Binary
// files ... differ" line in place of hunks.
//
// Names that contain a double quote, a backslash, a control character
// or a byte outside ASCII are written in double quotes with C-style
// escapes (octal for other bytes), as diff and git do; without Git, names
// containing a space are quoted too.
//
// A hunk's line counts must match its lines, hunks must be in order and
// not overlap, every Line must have an Op of Equal, Delete or Insert, and
// a Line's Text must end in its only "\n", except the last line of the
// old or new side in the last hunk, which may lack it. Names must not be
// empty when there is something to write, stamps, hashes and Extra lines
// must not contain line breaks, and both hashes or neither must be set. Otherwise WriteTo writes nothing and
// returns an error wrapping ErrInvalid. It returns the number of bytes
// written and the first write error.
func (f *FilePatch) WriteTo(w io.Writer) (int64, error) {
	if err := f.validate(); err != nil {
		return 0, err
	}
	var b strings.Builder
	f.write(&b)
	n, err := io.WriteString(w, b.String())
	return int64(n), err
}

// String returns f as WriteTo writes it, or a message starting with
// "diff: " if f is invalid. It is meant for tests and debugging.
func (f *FilePatch) String() string {
	var b strings.Builder
	if _, err := f.WriteTo(&b); err != nil {
		return err.Error()
	}
	return b.String()
}

// A Hunk is one block of changes, written
// "@@ -OldStart,OldLines +NewStart,NewLines @@ Section".
//
// Line numbers are 1-based. When OldLines is zero, OldStart is the line
// after which the new lines go, so it is zero only at the top of the
// file; the same holds for NewStart when NewLines is zero.
//
// The zero Hunk is an empty hunk at the top of the file; WriteTo rejects
// it with ErrInvalid because a hunk must have at least one line.
type Hunk struct {
	OldStart, OldLines int
	NewStart, NewLines int

	// Section is the text after the closing "@@ " of the hunk line,
	// usually the line that starts the enclosing function (see
	// UnifiedOptions.Section); empty for none.
	Section string

	// Lines are the hunk's lines in order. OldLines must equal the number
	// of Equal and Delete lines, and NewLines the number of Equal and
	// Insert lines.
	Lines []Line
}

// A Line is one line of a hunk. The zero Line is an Equal line with an
// empty Text; WriteTo rejects it with ErrInvalid, since every line holds
// at least its line end or, for a last line without one, a character.
type Line struct {
	// Op is Equal for an unchanged (context) line, written with a leading
	// " "; Delete for a removed line, "-"; Insert for an added line, "+".
	Op Op

	// Text is the line with its line end. A Text without a final "\n" is
	// the last line of a file that does not end in a newline; it is
	// written followed by the line "\ No newline at end of file", and
	// Parse turns that marker back into a Text without "\n". Carriage
	// returns are part of the text.
	Text string
}

// ParseOptions control Parse. A nil *ParseOptions or the zero
// ParseOptions means the defaults.
//
// A MaxSize of zero means DefaultMaxPatchSize, a negative one no limit,
// for trusted input only.
type ParseOptions struct {
	// MaxSize is the largest input Parse accepts, in bytes; a larger one
	// gives a *LimitError (ErrTooLarge) before anything is parsed. Zero
	// means DefaultMaxPatchSize.
	MaxSize int64

	// KeepCR keeps the carriage returns of a patch whose lines end in
	// "\r\n". By default, when a file header line ends in "\r\n", Parse
	// removes one trailing "\r" from every line of that file's section,
	// as patch does for patches that went through mail or Windows
	// editors (patch --binary keeps them).
	KeepCR bool
}

// Parse reads a patch in unified format: diff -u and diff -ruN output,
// with or without timestamps, and git diff and git format-patch output
// with git's extended header lines and quoted names.
//
// Parse is lenient where patch is, so patches pasted from mail or chat
// still read: text before the first file goes to Preamble, text between
// files to FilePatch.Before, text after the last hunk to Trailer; a patch
// indented as a whole (every line starting with the same spaces or tabs
// as its first header line) has that indent removed; a context line that
// lost its leading space and is just a line end is read as an empty
// context line; carriage returns are removed as ParseOptions.KeepCR
// describes. "Binary files ... differ" lines and "GIT binary patch"
// sections give a Binary FilePatch without error.
//
// Parse is strict where leniency would misread: a hunk's lines must
// match its counts, line numbers must fit in an int, and the result must
// be a FilePatch that WriteTo accepts. Malformed input
// gives a *SyntaxError naming the line. Input larger than MaxSize gives a
// *LimitError (ErrTooLarge). A context diff ("***" file headers), a normal
// diff or an ed script gives an error wrapping ErrUnsupported.
//
// Parse copies what it keeps, so the result does not refer to data, and
// takes time linear in len(data). It is safe to call from several
// goroutines at once.
func Parse(data []byte, opt *ParseOptions) (*Patch, error) {
	var o ParseOptions
	if opt != nil {
		o = *opt
	}
	o.MaxSize = limit(o.MaxSize, DefaultMaxPatchSize, math.MaxInt64)
	if int64(len(data)) > o.MaxSize {
		return nil, &LimitError{Limit: "MaxSize", Max: o.MaxSize}
	}
	p := &parser{lines: SplitLines(string(data)), keepCR: o.KeepCR}
	return p.parse()
}

// A SyntaxError reports a malformed patch.
type SyntaxError struct {
	Line int    // 1-based line number in the patch
	Msg  string // what is wrong, in lower case
}

// Error returns "diff: line N: msg".
func (e *SyntaxError) Error() string {
	return "diff: line " + strconv.Itoa(e.Line) + ": " + e.Msg
}

// FormatTimestamp returns t as diff writes a timestamp on "---" and "+++"
// lines: "2006-01-02 15:04:05.000000000 -0700", in t's own location
// (pass t.In(loc) for another zone). Use it for FilePatch.OldStamp and
// NewStamp.
func FormatTimestamp(t time.Time) string {
	return t.Format("2006-01-02 15:04:05.000000000 -0700")
}

// ParseTimestamp reads a timestamp as found in FilePatch.OldStamp and
// NewStamp: diff's format with or without fractional seconds, and the
// traditional "Mon Jan  2 15:04:05 2006" format of older tools (read as
// UTC since it has no zone). It returns an error wrapping ErrInvalid for
// anything else.
func ParseTimestamp(s string) (time.Time, error) {
	// Go accepts fractional seconds after the seconds field even when the
	// layout has none.
	if t, err := time.Parse("2006-01-02 15:04:05 -0700", s); err == nil {
		return t, nil
	}
	if t, err := time.Parse("Mon Jan _2 15:04:05 2006", s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("%w: unknown timestamp format %q", ErrInvalid, s)
}
