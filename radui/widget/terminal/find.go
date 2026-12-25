package terminal

import (
	"regexp"
	"sort"
	"time"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/findword"
	"git.radon.win/radon/radgo/radui/widget/internal/termhook"
)

// markDelay is how often the highlighted matches are worked out again
// while the text changes.
const markDelay = 300 * time.Millisecond

// maxMarks bounds the find matches highlighted at once.
const maxMarks = 10000

func init() {
	termhook.FindTargets = append(termhook.FindTargets, func(w any) (termhook.FindTarget, bool) {
		switch t := w.(type) {
		case *Output:
			return &finder{c: t.c, w: t}, true
		case *View:
			return &finder{c: t.c, w: t}, true
		}
		return nil, false
	})
}

// markSpan is a find match to highlight: the cells from a to b, b not
// included (column boundaries on stable lines); cur marks the match the
// FindBar has selected.
type markSpan struct {
	a, b vt.Pos
	cur  bool
}

// covers reports whether the span holds the cell at ln, col.
func (s markSpan) covers(ln int64, col int) bool {
	p := vt.Pos{Line: ln, Col: col}
	return !p.Less(s.a) && p.Less(s.b)
}

// markAt returns how the cell at p is marked: 0 not, 1 as a match, 2 as the
// selected one.
func (m *findMarks) markAt(p vt.Pos) int { return markOf(m.line(p.Line), p) }

// markOf is findMarks.markAt with the spans of p's line.
func markOf(spans []markSpan, p vt.Pos) int {
	n := 0
	for _, s := range spans {
		if s.covers(p.Line, p.Col) {
			if s.cur {
				return 2
			}
			n = 1
		}
	}
	return n
}

// findMarks are the highlighted matches, in order, worked out for the
// text version ver.
type findMarks struct {
	at    time.Time    // when the spans were worked out
	later *widget.Root // where a look again is scheduled
	re    *regexp.Regexp
	cur   [2]int
	ver   uint64
	ok    bool
	spans []markSpan
}

// line returns the spans that touch stable line ln.
func (m *findMarks) line(ln int64) []markSpan {
	i := sort.Search(len(m.spans), func(i int) bool { return m.spans[i].b.Line >= ln })
	j := i
	for j < len(m.spans) && m.spans[j].a.Line <= ln {
		j++
	}
	return m.spans[i:j]
}

// textMap is the searchable text of the history and screen: logical
// lines (rows joined across soft wraps) separated by '\n', with
// trailing blanks dropped. rows[i] is the offset where stable line
// first+i starts.
type textMap struct {
	ver   uint64
	ok    bool
	first int64
	text  []byte
	rows  []int
}

// rowText appends the text of line l to b; keep reports whether
// trailing blanks are kept (the row is soft-wrapped).
func (c *core) rowText(b []byte, l []vt.Cell, keep bool) []byte {
	start := len(b)
	for _, cell := range l {
		if cell.Width == 0 || cell.Spacer() {
			continue
		}
		if cell.Rune == 0 {
			b = append(b, ' ')
			continue
		}
		b = append(b, c.scr.CellText(cell)...)
	}
	if !keep {
		for len(b) > start && b[len(b)-1] == ' ' {
			b = b[:len(b)-1]
		}
	}
	return b
}

// textMap returns the text map for the current screen, building it when
// the screen changed.
func (c *core) textMap() *textMap {
	m := &c.tmap
	if m.ok && m.ver == c.ver {
		return m
	}
	m.ok, m.ver = true, c.ver
	m.first = c.scr.FirstLine()
	last := c.scr.LastLine()
	m.text, m.rows = m.text[:0], m.rows[:0]
	for ln := m.first; ln <= last; ln++ {
		l := c.scr.AbsLine(ln)
		m.rows = append(m.rows, len(m.text))
		w := wrapped(l)
		m.text = c.rowText(m.text, l, w)
		if !w && ln < last {
			m.text = append(m.text, '\n')
		}
	}
	// Blank lines at the end (an unused screen) are not text.
	end := len(m.text)
	for end > 0 && m.text[end-1] == '\n' {
		end--
	}
	m.text = m.text[:end]
	// Rows past the text (blank rows at the end) are not mapped: an
	// offset at the end of the text is on the last row that has text.
	k := 0
	for k+1 < len(m.rows) && m.rows[k+1] < end {
		k++
	}
	m.rows = m.rows[:k+1]
	return m
}

// posAt converts byte offset off of the text to a column boundary. Inside
// a cell's text (a cluster's, or that of a block of sized text) it is the
// one after the cell, or with start set the one before it.
func (c *core) posAt(m *textMap, off int, start bool) vt.Pos {
	off = max(0, min(off, len(m.text)))
	i := sort.Search(len(m.rows), func(i int) bool { return m.rows[i] > off }) - 1
	i = max(i, 0)
	ln := m.first + int64(i)
	at := m.rows[i]
	l := c.scr.AbsLine(ln)
	for col, cell := range l {
		if cell.Width == 0 || cell.Spacer() {
			continue
		}
		n := 1
		if cell.Rune != 0 {
			n = len(c.scr.CellText(cell))
		}
		// The other cells of a block have no text, and no boundary.
		if n > 0 && (at >= off || start && at+n > off) {
			return vt.Pos{Line: ln, Col: col}
		}
		at += n
	}
	return vt.Pos{Line: ln, Col: min(len(l), c.cols)}
}

// offsetAt converts a column boundary to a byte offset of the text.
func (c *core) offsetAt(m *textMap, p vt.Pos) int {
	i := int(p.Line - m.first)
	if i < 0 {
		return 0
	}
	if i >= len(m.rows) {
		return len(m.text)
	}
	at := m.rows[i]
	end := len(m.text)
	if i+1 < len(m.rows) {
		end = m.rows[i+1]
	}
	for col, cell := range c.scr.AbsLine(p.Line) {
		if col >= p.Col {
			break
		}
		if cell.Width == 0 || cell.Spacer() {
			continue
		}
		n := 1
		if cell.Rune != 0 {
			n = len(c.scr.CellText(cell))
		}
		at += n
	}
	return min(at, end)
}

// updateMarks works out the highlighted matches when the text changed.
func (c *core) updateMarks() {
	fm := &c.findMark
	if fm.re == nil || (fm.ok && fm.ver == c.ver) {
		return
	}
	// While output streams in, look again at most every markDelay: the
	// spans are on stable lines, so the old ones stay on their text.
	if fm.ok && time.Since(fm.at) < markDelay {
		if r := c.base.Root(); r != nil && fm.later != r {
			fm.later = r
			r.After(markDelay, func() {
				fm.later = nil
				c.refresh()
			})
		}
		return
	}
	fm.ok, fm.ver, fm.at = true, c.ver, time.Now()
	fm.spans = fm.spans[:0]
	m := c.textMap()
	// Line by line, as the FindBar matches, so ^ and $ mean the same.
	f := finder{c: c}
	f.Lines(0, func(ls int, line []byte) bool {
		for _, loc := range findword.All(fm.re, line, maxMarks-len(fm.spans)) {
			if loc[0] == loc[1] {
				continue
			}
			a, b := ls+loc[0], ls+loc[1]
			fm.spans = append(fm.spans, markSpan{
				a: c.posAt(m, a, true), b: c.posAt(m, b, false),
				cur: a == fm.cur[0] && b == fm.cur[1],
			})
		}
		return len(fm.spans) < maxMarks
	})
}

// finder is the FindBar's view of a terminal widget.
type finder struct {
	c *core
	w any
	// shown is the match Show last selected in the text of version ver,
	// and sel the text of the cells it selected, which is more when a
	// match starts or ends inside a cell.
	shown, sel [2]int
	ver        uint64
}

func (f *finder) Lines(from int, fn func(int, []byte) bool) {
	m := f.c.textMap()
	t := m.text
	from = max(0, min(from, len(t)))
	ls := from
	for ls > 0 && t[ls-1] != '\n' {
		ls--
	}
	for {
		i := ls
		for i < len(t) && t[i] != '\n' {
			i++
		}
		if !fn(ls, t[ls:i]) || i >= len(t) {
			return
		}
		ls = i + 1
	}
}

func (f *finder) Length() int { return len(f.c.textMap().text) }

func (f *finder) Text(a, b int) string {
	t := f.c.textMap().text
	a, b = max(0, min(a, len(t))), max(0, min(b, len(t)))
	if a >= b {
		return ""
	}
	return string(t[a:b])
}

func (f *finder) Selection() (int, int) {
	c := f.c
	m := c.textMap()
	if c.sel.empty() || c.sel.block {
		o := c.offsetAt(m, vt.Pos{Line: c.firstShown()})
		return o, o
	}
	lo, hi := c.sel.ordered()
	a, b := c.offsetAt(m, lo), c.offsetAt(m, hi)
	if a < b && f.sel == [2]int{a, b} && f.ver == c.ver {
		return f.shown[0], f.shown[1]
	}
	return a, b
}

func (f *finder) Show(s, e int) {
	c := f.c
	m := c.textMap()
	a, b := c.posAt(m, s, s < e), c.posAt(m, e, false)
	c.sel = selection{on: true, a: a, b: b, wa: a, wb: b}
	f.shown, f.sel, f.ver = [2]int{s, e}, [2]int{c.offsetAt(m, a), c.offsetAt(m, b)}, c.ver
	c.reveal(a.Line)
	c.refresh()
}

func (f *finder) Mark(re *regexp.Regexp, cur [2]int) {
	f.c.findMark = findMarks{re: re, cur: cur, spans: f.c.findMark.spans[:0], later: f.c.findMark.later}
	f.c.refresh()
}

func (f *finder) Watch(fn func()) func() {
	f.c.watch = fn
	return func() {
		f.c.watch = nil
		f.c.tmap = textMap{} // free the text copy
	}
}

func (f *finder) Widget() any { return f.w }

func (f *finder) SendsPrimaryF() bool { return f.c.sendsKeys }
