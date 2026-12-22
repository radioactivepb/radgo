package widget

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
)

// TextFormat is a set of inline formats of a RichEditor's text.
//
// Experimental: new in 0.3; RichEditor's API may grow or change before
// it is declared stable.
type TextFormat uint8

// Inline formats.
//
// Experimental: new in 0.3, with TextFormat.
const (
	FormatBold TextFormat = 1 << iota
	FormatItalic
	FormatStrikethrough
	FormatCode
)

// MaxRichIndent is how deep RichEditor nests lists. A Markdown list
// nested deeper is kept as source.
//
// Experimental: new in 0.3, with RichEditor.
const MaxRichIndent = 8

// ParagraphFormat is the block-level format of one paragraph of a
// RichEditor. The zero value is a plain paragraph.
//
// Experimental: new in 0.3; fields may be added before it is declared
// stable.
type ParagraphFormat struct {
	// Kind is BlockParagraph, BlockHeading, BlockItem or BlockCode;
	// other kinds read as BlockParagraph.
	Kind BlockKind
	// Level is a heading's level, 1 to 6.
	Level int
	// Indent is a list item's depth, 0 to MaxRichIndent-1, or, with
	// Continue, the depth of the item a paragraph or code line belongs
	// to.
	Indent int
	// Continue makes a paragraph or code line part of the list item
	// before it at depth Indent (a second paragraph of the item) rather
	// than a block of its own.
	Continue bool
	// Ordered, Task and Checked describe a list item.
	Ordered, Task, Checked bool
	// Quote puts the paragraph inside a block quote.
	Quote bool
	// Lang is a code block's language ("go" in "```go").
	Lang string
	// Source reports a paragraph kept as Markdown source (a table, raw
	// HTML, a footnote, a structure RichEditor cannot edit): it is
	// shown in monospace and edited as plain Markdown. Setting a
	// format turns it into plain text. Read only.
	Source bool

	// src groups the paragraphs of one kept-source block.
	src int
	// first marks the first line of a code block and qfirst the first
	// paragraph of a quote read from Markdown, so two in a row stay
	// apart.
	first, qfirst bool
	// start is the number an ordered list read from Markdown starts at,
	// on its first item; 0 means 1.
	start int
}

// normal returns f with the fields its Kind does not use cleared.
func (f ParagraphFormat) normal() ParagraphFormat {
	switch f.Kind {
	case BlockHeading:
		f.Level = min(max(f.Level, 1), 6)
		f.Indent, f.Continue, f.Ordered, f.Task, f.Checked, f.Lang = 0, false, false, false, false, ""
	case BlockItem:
		f.Level, f.Continue, f.Lang = 0, false, ""
		if !f.Task {
			f.Checked = false
		}
	case BlockCode:
		f.Level, f.Ordered, f.Task, f.Checked = 0, false, false, false
	default:
		f.Kind = BlockParagraph
		f.Level, f.Ordered, f.Task, f.Checked, f.Lang = 0, false, false, false, ""
	}
	if f.Kind != BlockItem && !f.Continue {
		f.Indent = 0
	}
	f.Indent = min(max(f.Indent, 0), MaxRichIndent-1)
	if !f.Source {
		f.src = 0
	}
	return f
}

// richRun is a formatted stretch of a RichEditor's text: byte offsets
// into the whole text, never across a '\n'. Unformatted text has no run.
type richRun struct {
	start, end int
	f          TextFormat
	link       any          // a link's target, or nil
	img        *InlineImage // a picture: the text is U+FFFC
	alt        string       // a picture's alternative text
	title      string       // a link's title, from Markdown
	imgTitle   string       // a picture's title, from Markdown
	raw        bool         // raw HTML or a footnote reference, written as it is
}

// same reports whether r and o look and act the same, so they can
// merge when they touch. Pictures and raw HTML never merge: each is one
// thing, which an edit changes or leaves alone as a whole.
func (r richRun) same(o richRun) bool {
	return r.f == o.f && !r.raw && !o.raw && r.img == nil && o.img == nil && linkEq(r.link, o.link) && r.title == o.title && r.imgTitle == o.imgTitle
}

// plain reports a run that formats nothing.
func (r richRun) plain() bool { return r.f == 0 && r.link == nil && r.img == nil && !r.raw }

// linkEq compares link targets without panicking on uncomparable ones.
func linkEq(a, b any) (eq bool) {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	defer func() {
		if recover() != nil {
			eq = false
		}
	}()
	return a == b
}

// richSrc is a kept-source block: the text it was read from and the
// tree it parsed to, used while the text is unchanged.
type richSrc struct {
	text  string
	index int // which top-level block of richDoc.orig it is
}

// richDoc is a RichEditor's model beside the editor's text: a format
// per '\n' paragraph and sorted, non-overlapping runs.
type richDoc struct {
	paras []ParagraphFormat
	runs  []richRun
	srcs  map[int]*richSrc
	srcN  int
	// orig is the Markdown last read, whose blocks kept source points
	// into, refs its link reference definitions, and opt the syntax it
	// is read and written with.
	orig, refs string
	opt        *markdown.Options
}

// richState is a snapshot of a richDoc for undo.
type richState struct {
	paras []ParagraphFormat
	runs  []richRun
}

func (d *richDoc) state() any {
	return &richState{paras: append([]ParagraphFormat(nil), d.paras...), runs: append([]richRun(nil), d.runs...)}
}

// stateSize returns about how many bytes of memory state s takes.
func (d *richDoc) stateSize(s any) int {
	st := s.(*richState)
	return len(st.paras)*int(unsafe.Sizeof(ParagraphFormat{})) + len(st.runs)*int(unsafe.Sizeof(richRun{}))
}

func (d *richDoc) restore(s any) {
	st := s.(*richState)
	d.paras = append(d.paras[:0], st.paras...)
	d.runs = append(d.runs[:0], st.runs...)
}

// paraStart returns the offset where paragraph p starts in text.
func paraStart(text string, p int) int {
	i := 0
	for ; p > 0; p-- {
		k := strings.IndexByte(text[i:], '\n')
		if k < 0 {
			return len(text)
		}
		i += k + 1
	}
	return i
}

// paraBounds returns paragraph p's byte range in text, '\n' excluded.
func paraBounds(text string, p int) (int, int) {
	a := paraStart(text, p)
	b := strings.IndexByte(text[a:], '\n')
	if b < 0 {
		return a, len(text)
	}
	return a, a + b
}

// richParaOf returns the paragraph holding offset i.
func richParaOf(text string, i int) int { return strings.Count(text[:i], "\n") }

// changed updates the model after text[a:b] of the old text became s
// (text is the new text): runs after the edit move, runs inside it are
// cut, and s gets format ins (split at its line breaks). Paragraphs
// joined by a deleted '\n' keep the first one's format; paragraphs made
// by an inserted '\n' take the format of the one split (unticked).
//
// del is the text deleted. When it ends with a line break and starts at
// a paragraph's start, the paragraph was deleted whole: the one after
// it keeps its own format.
func (d *richDoc) changed(text string, a, b int, del, s string, ins richRun) {
	delta := len(s) - (b - a)
	// Paragraphs: the model still has the old text's; the line breaks
	// the edit removed are the difference.
	pa := strings.Count(text[:a], "\n")
	added := strings.Count(s, "\n")
	removed := max(0, len(d.paras)-(strings.Count(text, "\n")+1-added))
	if pa < len(d.paras) {
		keep := d.paras[pa]
		if removed > 0 && strings.HasSuffix(del, "\n") && (a == 0 || text[a-1] == '\n') && pa+removed < len(d.paras) {
			gone := d.paras[pa]
			keep = d.paras[pa+removed]
			// It takes over where a list, code block or quote starts.
			if gone.start > 0 && keep.start == 0 {
				keep.start = gone.start
			}
			keep.first = keep.first || gone.first
			keep.qfirst = keep.qfirst || gone.qfirst
		}
		tail := append([]ParagraphFormat(nil), d.paras[min(len(d.paras), pa+1+removed):]...)
		d.paras = d.paras[:pa+1]
		d.paras[pa] = keep
		for k := 0; k < added; k++ {
			n := keep
			n.Checked, n.first, n.qfirst, n.start = false, false, false, 0
			n.Source, n.src = false, 0
			if keep.Source {
				n = keep
			}
			d.paras = append(d.paras, n)
		}
		d.paras = append(d.paras, tail...)
	}
	// Runs.
	var out []richRun
	for _, r := range d.runs {
		switch {
		case r.end <= a:
			out = append(out, r)
		case r.start >= b:
			r.start += delta
			r.end += delta
			out = append(out, r)
		default:
			if r.raw && r.start <= a && b <= r.end && rawWhole(text[r.start:r.end+delta]) {
				// An edit inside a tag or footnote reference that
				// leaves one.
				r.end += delta
				out = append(out, r)
				ins = richRun{}
				continue
			}
			// Overlaps [a, b): keep the parts outside it. What is left
			// of a tag is no longer HTML but text.
			r.raw = false
			if r.start < a {
				l := r
				l.end = a
				if l.img == nil {
					out = append(out, l)
				}
			}
			if r.end > b {
				rr := r
				rr.start, rr.end = b+delta, r.end+delta
				if rr.img == nil {
					out = append(out, rr)
				}
			}
		}
	}
	d.runs = out
	if s != "" && !ins.plain() {
		for i := 0; i < len(s); {
			k := strings.IndexByte(s[i:], '\n')
			end := len(s)
			if k >= 0 {
				end = i + k
			}
			if end > i {
				r := ins
				r.start, r.end = a+i, a+end
				d.addRun(r)
			}
			if k < 0 {
				break
			}
			i = end + 1
		}
	}
	d.normalize(text)
}

// rawInline matches one HTML tag or footnote reference, or one with its
// name still to be typed.
var rawInline = regexp.MustCompile(`^(?:<(?:[A-Za-z][A-Za-z0-9-]*(?: +[A-Za-z_:][A-Za-z0-9_.:-]*(?:="[^"<>]*")?)*)? */?>|</(?:[A-Za-z][A-Za-z0-9-]*)? *>|\[\^[^\[\]\s]*\])$`)

// rawWhole reports whether s can be written to Markdown as it is, as
// raw HTML or a footnote reference.
func rawWhole(s string) bool {
	return !strings.ContainsAny(s, "\n\u2028\uFFFC") && rawInline.MatchString(s)
}

// addRun inserts r, which must not overlap a run, in order.
func (d *richDoc) addRun(r richRun) {
	k := sort.Search(len(d.runs), func(k int) bool { return d.runs[k].start >= r.end })
	d.runs = append(d.runs, richRun{})
	copy(d.runs[k+1:], d.runs[k:])
	d.runs[k] = r
}

// normalize fixes the model's invariants against text: one format per
// paragraph, runs sorted, inside the text, on rune boundaries, never
// across a line break, without plain or empty runs, touching equal runs
// merged, pictures exactly on a U+FFFC.
func (d *richDoc) normalize(text string) {
	np := strings.Count(text, "\n") + 1
	for len(d.paras) < np {
		d.paras = append(d.paras, ParagraphFormat{})
	}
	d.paras = d.paras[:np]
	sort.SliceStable(d.runs, func(i, j int) bool { return d.runs[i].start < d.runs[j].start })
	// A new slice: a run across line breaks becomes several.
	out := make([]richRun, 0, len(d.runs))
	last := 0
	for _, r := range d.runs {
		r.start, r.end = max(r.start, last), min(r.end, len(text))
		for r.start < r.end && !utf8.RuneStart(text[r.start]) {
			r.start++
		}
		for r.end < len(text) && r.end > r.start && !utf8.RuneStart(text[r.end]) {
			r.end++
		}
		if r.start >= r.end || r.plain() {
			continue
		}
		if r.img != nil && text[r.start:r.end] != "\uFFFC" {
			continue
		}
		// Split at line breaks.
		for r.start < r.end {
			k := strings.IndexByte(text[r.start:r.end], '\n')
			piece := r
			if k >= 0 {
				piece.end = r.start + k
			}
			if piece.end > piece.start {
				if n := len(out); n > 0 && out[n-1].end == piece.start && out[n-1].same(piece) {
					out[n-1].end = piece.end
				} else {
					out = append(out, piece)
				}
			}
			if k < 0 {
				break
			}
			r.start += k + 1
		}
		last = max(last, r.end)
	}
	d.runs = out
	for i := range d.paras {
		d.paras[i] = d.paras[i].normal()
	}
}

// runsIn returns the runs inside [a, b).
func (d *richDoc) runsIn(a, b int) []richRun {
	i := sort.Search(len(d.runs), func(k int) bool { return d.runs[k].end > a })
	var out []richRun
	for ; i < len(d.runs) && d.runs[i].start < b; i++ {
		out = append(out, d.runs[i])
	}
	return out
}

// runAt returns the run holding offset i (start <= i < end).
func (d *richDoc) runAt(i int) (richRun, bool) {
	k := sort.Search(len(d.runs), func(k int) bool { return d.runs[k].end > i })
	if k < len(d.runs) && d.runs[k].start <= i {
		return d.runs[k], true
	}
	return richRun{}, false
}

// formatAt returns the format of the text at [a, b): the formats every
// character has (all of them for an empty range at a's run).
func (d *richDoc) formatAt(text string, a, b int) TextFormat {
	if a >= b {
		r, _ := d.runAt(a)
		return r.f
	}
	all := TextFormat(0xff)
	pos := a
	for _, r := range d.runsIn(a, b) {
		if r.start > pos && strings.Trim(text[pos:r.start], "\n") != "" {
			return 0
		}
		all &= r.f
		pos = r.end
	}
	if pos < b && strings.Trim(text[pos:b], "\n") != "" {
		return 0
	}
	if pos == a {
		return 0
	}
	return all
}

// apply changes every character in [a, b), line breaks left alone, with
// fn, splitting runs at a and b. A picture or raw HTML only partly in
// [a, b) is left as it is.
func (d *richDoc) apply(text string, a, b int, fn func(r *richRun)) {
	if a >= b {
		return
	}
	var out []richRun
	pos := a
	add := func(r richRun) { out = append(out, r) }
	for _, r := range d.runs {
		if r.end <= a || r.start >= b {
			add(r)
			continue
		}
		if r.start > pos {
			gap := richRun{start: pos, end: r.start}
			fn(&gap)
			add(gap)
		}
		if (r.img != nil || r.raw) && (r.start < a || r.end > b) {
			add(r) // whole or not at all
			pos = min(r.end, b)
			continue
		}
		if r.start < a {
			l := r
			l.end = a
			add(l)
		}
		m := r
		m.start, m.end = max(r.start, a), min(r.end, b)
		fn(&m)
		add(m)
		if r.end > b {
			rr := r
			rr.start = b
			add(rr)
		}
		pos = min(r.end, b)
	}
	if pos < b {
		gap := richRun{start: pos, end: b}
		fn(&gap)
		add(gap)
	}
	d.runs = out
	d.normalize(text)
}

// toggle sets format f on [a, b), or clears it when all of [a, b)
// already has it.
func (d *richDoc) toggle(text string, a, b int, f TextFormat) {
	on := d.formatAt(text, a, b)&f != f
	d.apply(text, a, b, func(r *richRun) {
		if r.img != nil || r.raw {
			return
		}
		if on {
			r.f |= f
		} else {
			r.f &^= f
		}
	})
}

// setLink links [a, b) to target; nil removes links.
func (d *richDoc) setLink(text string, a, b int, target any) {
	d.apply(text, a, b, func(r *richRun) {
		r.link, r.title = target, ""
	})
}

// linkAt returns the link around offset i and its range: the run at i,
// or ending at i, extended over touching runs with the same target.
func (d *richDoc) linkAt(i int) (target any, a, b int, ok bool) {
	k := sort.Search(len(d.runs), func(k int) bool { return d.runs[k].end > i })
	if k == len(d.runs) || d.runs[k].start > i || d.runs[k].link == nil {
		if k > 0 && d.runs[k-1].end == i && d.runs[k-1].link != nil {
			k--
		} else {
			return nil, 0, 0, false
		}
	}
	t := d.runs[k].link
	lo, hi := k, k
	for lo > 0 && d.runs[lo-1].end == d.runs[lo].start && linkEq(d.runs[lo-1].link, t) {
		lo--
	}
	for hi+1 < len(d.runs) && d.runs[hi+1].start == d.runs[hi].end && linkEq(d.runs[hi+1].link, t) {
		hi++
	}
	return t, d.runs[lo].start, d.runs[hi].end, true
}

// setParas sets the format of paragraphs pa..pb with fn.
func (d *richDoc) setParas(text string, pa, pb int, fn func(f *ParagraphFormat)) {
	for p := pa; p <= pb && p < len(d.paras); p++ {
		f := d.paras[p]
		wasSrc := f.Source
		fn(&f)
		if wasSrc {
			f.Source = false // a format turns kept source into plain text
		}
		d.paras[p] = f
	}
	d.stripCode(text, pa, pb)
}

// stripCode takes the inline formats and links off the runs in code and
// kept-source paragraphs pa to pb, which have none, in one pass over the
// runs with a paragraph counter beside it, and normalizes.
func (d *richDoc) stripCode(text string, pa, pb int) {
	p, pos := 0, 0
	for i := range d.runs {
		r := &d.runs[i]
		for p < len(d.paras) {
			k := strings.IndexByte(text[pos:], '\n')
			if k < 0 || pos+k >= r.start {
				break
			}
			pos += k + 1
			p++
		}
		if p >= pa && p <= pb && p < len(d.paras) && (d.paras[p].Kind == BlockCode || d.paras[p].Source) && r.img == nil && !r.raw {
			r.f, r.link = 0, nil
		}
	}
	d.normalize(text)
}

// plainText returns text for people: hard breaks as '\n', pictures as
// their alternative text.
func (d *richDoc) plainText(text string, a, b int) string {
	return strings.ReplaceAll(d.altText(text, a, b), "\u2028", "\n")
}

// altText returns text[a:b] with pictures as their alternative text.
func (d *richDoc) altText(text string, a, b int) string {
	return d.replacePictures(text, a, b, func(r richRun) string { return r.alt })
}

// replacePictures returns text[a:b] with fn's text for each picture.
func (d *richDoc) replacePictures(text string, a, b int, fn func(r richRun) string) string {
	var sb strings.Builder
	pos := a
	for _, r := range d.runsIn(a, b) {
		if r.img == nil {
			continue
		}
		sb.WriteString(text[pos:r.start])
		sb.WriteString(fn(r))
		pos = r.end
	}
	sb.WriteString(text[pos:b])
	return sb.String()
}

// cleanInput makes typed or pasted text safe for the model: valid
// UTF-8, no U+FFFC (pictures come only through InsertImage), CR LF and
// CR as '\n'.
func cleanInput(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if !strings.ContainsAny(s, "\uFFFC\r") {
		return s
	}
	s = strings.ReplaceAll(s, "\uFFFC", "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}
