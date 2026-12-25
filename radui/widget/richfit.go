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

// unfitAll is unfit for every paragraph of t.
func (d *richDoc) unfitAll(t string) []richEdit {
	var out []richEdit
	a := 0
	for _, f := range d.paras {
		b := len(t)
		if k := strings.IndexByte(t[a:], '\n'); k >= 0 {
			b = a + k
		}
		out = append(out, d.unfit(t, a, b, f)...)
		a = min(b+1, len(t))
	}
	return out
}

// richWide is an edit that fit widened: s in place of the text up to b,
// and then edits, in offsets of the text that gives.
type richWide struct {
	b     int
	s     string
	edits []richEdit
}

// fit is richHook.fit: an edit that joins the rest of a paragraph to one
// of another format takes that rest along, changed to fit.
func (e *RichEditor) fit(a, b int, s string) (int, string, int) {
	if e.exact {
		e.exact = false
		return b, s, len(s)
	}
	t := e.area.ed.text
	p := richParaOf(t, a)
	joins := strings.Contains(t[a:b], "\n")
	if joins && strings.HasSuffix(t[a:b], "\n") && (a == 0 || t[a-1] == '\n') {
		p, joins = richParaOf(t, b), false // whole paragraphs go: see changed
	}
	if p >= len(e.doc.paras) {
		return b, s, len(s)
	}
	f := e.doc.paras[p]
	if oneLineHeading(f) && !strings.Contains(s, "\n") {
		s = strings.ReplaceAll(s, hardBreak, " ")
	}
	if !joins {
		return b, s, len(s)
	}
	end := len(t)
	if k := strings.IndexByte(t[b:], '\n'); k >= 0 {
		end = b + k
	}
	edits := e.doc.unfit(t, b, end, f)
	if len(edits) == 0 {
		return b, s, len(s)
	}
	last := edits[len(edits)-1].b
	out := s + spliced(t, b, last, edits)
	if !e.area.ed.fits(a, last, out) {
		for i := range edits {
			edits[i].s = "" // no room for the pictures' text
		}
		out = s + spliced(t, b, last, edits)
	}
	for i, by := 0, len(s)-(b-a); i < len(edits); i++ {
		ch := &edits[i]
		ch.a, ch.b, ch.lo, ch.hi = ch.a+by, ch.b+by, ch.lo+by, ch.hi+by
	}
	e.wide = &richWide{b: b, s: s, edits: edits}
	return last, out, len(s)
}

// refit returns the runs for the text after edits, which unfit gave, to t.
func (d *richDoc) refit(t string, edits []richEdit) []richRun {
	ins := make([]richRun, len(edits))
	for i, ch := range edits {
		if r, ok := d.runAt(ch.a); ok && r.img == nil && !r.raw {
			ins[i] = richRun{f: r.f, link: r.link, title: r.title}
		}
	}
	return d.replacedRuns(t, edits, ins)
}

// fitPart makes s[from:to], a part of a paragraph with its runs, fit
// format f.
func fitPart(s string, runs []richRun, from, to int, f ParagraphFormat) (string, []richRun) {
	d := &richDoc{runs: runs}
	edits := d.unfit(s, from, to, f)
	if len(edits) == 0 {
		return s, runs
	}
	out := spliced(s, 0, len(s), edits)
	d.runs = d.refit(s, edits)
	d.normalize(out)
	return out, d.runs
}
