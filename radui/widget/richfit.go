package widget

import "strings"

// What a paragraph's format cannot hold: code has no pictures, whose
// alternative text stands in, and a heading below level 2 no line
// breaks, which Markdown has no form for. Text that goes into such a
// paragraph, or whose paragraph becomes one, is changed in the same
// undo step, so that what shows is what is saved.

const hardBreak = "\u2028"

// oneLineHeading reports a heading that Markdown writes on one line.
func oneLineHeading(f ParagraphFormat) bool {
	return !f.Source && f.Kind == BlockHeading && f.Level > 2
}

// unfit returns the edits of text t[a:b] that a paragraph of format f
// needs, in order.
func (d *richDoc) unfit(t string, a, b int, f ParagraphFormat) []richEdit {
	var out []richEdit
	switch {
	case f.Source:
	case f.Kind == BlockCode:
		for _, r := range d.runsIn(a, b) {
			if r.img != nil && r.start >= a && r.end <= b {
				out = append(out, richEdit{a: r.start, b: r.end, s: r.alt, lo: r.start, hi: r.end})
			}
		}
	case oneLineHeading(f):
		for i := a; ; {
			k := strings.Index(t[i:b], hardBreak)
			if k < 0 {
				break
			}
			i += k + len(hardBreak)
			x := i - len(hardBreak)
			out = append(out, richEdit{a: x, b: i, s: " ", lo: x, hi: i})
		}
	}
	return out
}

// fitAll changes what the paragraphs of t cannot hold, in the model too,
// and returns the new text and where offset at is in it. The pictures'
// text is left out when room, given the new text, says that it is too
// long.
func (d *richDoc) fitAll(t string, at int, room func(string) bool) (string, int) {
	var edits []richEdit
	var ins []richRun
	a := 0
	for _, f := range d.paras {
		b := len(t)
		if k := strings.IndexByte(t[a:], '\n'); k >= 0 {
			b = a + k
		}
		for _, ch := range d.unfit(t, a, b, f) {
			ch, r := d.insertAs(t, ch)
			if banded(f) {
				r = richRun{}
			}
			edits, ins = append(edits, ch), append(ins, r)
		}
		if a = b + 1; a > len(t) {
			break
		}
	}
	if len(edits) == 0 {
		return t, at
	}
	n := spliced(t, 0, len(t), edits)
	if !room(n) {
		for i := range edits {
			edits[i].s = ""
		}
		n = spliced(t, 0, len(t), edits)
	}
	d.runs = d.replacedRuns(t, edits, ins)
	d.normalize(n)
	return n, movedBy(edits, at)
}

// fit is richHook.fit: an edit that joins the rest of a paragraph to one
// of another format takes that rest along, changed to fit.
func (e *RichEditor) fit(a, b int, s string) (int, string) {
	if e.exact {
		e.exact = false
		return b, s
	}
	t := e.area.ed.text
	p := richParaOf(t, a)
	joins := strings.Contains(t[a:b], "\n")
	if joins && strings.HasSuffix(t[a:b], "\n") && (a == 0 || t[a-1] == '\n') {
		p, joins = richParaOf(t, b), false // whole paragraphs go: see changed
	}
	if p >= len(e.doc.paras) {
		return b, s
	}
	f := e.doc.paras[p]
	if oneLineHeading(f) && !strings.Contains(s, "\n") {
		s = strings.ReplaceAll(s, hardBreak, " ")
	}
	if !joins {
		return b, s
	}
	end := len(t)
	if k := strings.IndexByte(t[b:], '\n'); k >= 0 {
		end = b + k
	}
	edits := e.doc.unfit(t, b, end, f)
	if len(edits) == 0 {
		return b, s
	}
	last := edits[len(edits)-1].b
	out := s + spliced(t, b, last, edits)
	if !e.area.ed.fits(a, last, out) {
		for i := range edits {
			edits[i].s = "" // no room for the pictures' text
		}
		out = s + spliced(t, b, last, edits)
	}
	return last, out
}

// flattenBreaks writes the hard line breaks in s[from:to] as spaces and
// moves the runs, which are in s, with the text.
func flattenBreaks(s string, runs []richRun, from, to int) (string, []richRun) {
	var at []int // where the breaks were
	for i := from; ; {
		k := strings.Index(s[i:to], hardBreak)
		if k < 0 {
			break
		}
		at = append(at, i+k)
		i += k + len(hardBreak)
	}
	if len(at) == 0 {
		return s, runs
	}
	const less = len(hardBreak) - len(" ")
	moved := func(i int) int {
		n := 0
		for _, k := range at {
			if k < i {
				n++
			}
		}
		return i - n*less
	}
	out := make([]richRun, len(runs))
	for i, r := range runs {
		r.start, r.end = moved(r.start), moved(r.end)
		out[i] = r
	}
	return s[:from] + strings.ReplaceAll(s[from:to], hardBreak, " ") + s[to:], out
}
