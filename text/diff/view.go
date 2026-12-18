package diff

// A NumberedLine is a hunk line with its line numbers in the old and the
// new text, for showing a hunk with a line-number gutter.
type NumberedLine struct {
	Line

	// OldLine and NewLine are the 1-based numbers of the line in the old
	// and the new text: both for an Equal line, only OldLine for a Delete
	// line and only NewLine for an Insert line. The other is zero.
	OldLine, NewLine int
}

// Numbered returns the hunk's lines with their line numbers, in order,
// for a unified view: one row per line, with an old and a new gutter.
// It counts from OldStart and NewStart and does not check the hunk; the
// numbers of an invalid hunk (see FilePatch.WriteTo) are meaningless.
func (h *Hunk) Numbered() []NumberedLine {
	out := make([]NumberedLine, len(h.Lines))
	o, n := h.oldBegin()+1, h.newBegin()+1
	for i, l := range h.Lines {
		nl := NumberedLine{Line: l}
		if l.Op != Insert {
			nl.OldLine = o
			o++
		}
		if l.Op != Delete {
			nl.NewLine = n
			n++
		}
		out[i] = nl
	}
	return out
}

// A Row is one row of a side-by-side view of a hunk: an old line on the
// left, a new line on the right, or both.
type Row struct {
	// Changed is false for an unchanged (context) line, which appears on
	// both sides with the same text, and true otherwise.
	Changed bool

	// OldLine and NewLine are the 1-based line numbers of the two sides;
	// zero means that side of the row is empty.
	OldLine, NewLine int

	// Old and New are the texts of the two sides with their line ends;
	// empty when that side is empty. A text without a final "\n" is the
	// last line of a file that does not end in a newline.
	Old, New string
}

// SideBySide returns the hunk as rows for a two-column view. Context
// lines fill both columns. Within each run of changes, the n-th deleted
// line is paired with the n-th inserted line, so a replaced line sits
// next to its replacement (compare the pair with Text and Words to
// highlight the changed words); the longer side's extra lines get rows
// with the other column empty. Like Numbered, it does not check the hunk.
func (h *Hunk) SideBySide() []Row {
	lines := h.Numbered()
	rows := make([]Row, 0, len(lines))
	for i := 0; i < len(lines); {
		l := lines[i]
		if l.Op == Equal {
			rows = append(rows, Row{OldLine: l.OldLine, NewLine: l.NewLine, Old: l.Text, New: l.Text})
			i++
			continue
		}
		j := i
		for j < len(lines) && lines[j].Op != Equal {
			j++
		}
		var dels, ins []NumberedLine
		for _, c := range lines[i:j] {
			if c.Op == Delete {
				dels = append(dels, c)
			} else {
				ins = append(ins, c)
			}
		}
		for k := range max(len(dels), len(ins)) {
			r := Row{Changed: true}
			if k < len(dels) {
				r.OldLine, r.Old = dels[k].OldLine, dels[k].Text
			}
			if k < len(ins) {
				r.NewLine, r.New = ins[k].NewLine, ins[k].Text
			}
			rows = append(rows, r)
		}
		i = j
	}
	return rows
}
