package text

import (
	"math"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/bidi"
	"git.radon.win/radon/radgo/radlib/unicode/linebreak"
)

// Align is the horizontal alignment of lines within the layout width.
type Align uint8

const (
	AlignStart  Align = iota // left for left-to-right paragraphs, right for right-to-left
	AlignCenter              // centered
	AlignEnd                 // right for left-to-right paragraphs, left for right-to-left
	AlignLeft                // always left
	AlignRight               // always right
)

// Options control Layout.
type Options struct {
	// MaxWidth is the width lines wrap at, in logical pixels. 0 means
	// lines only break at line separators.
	MaxWidth float64
	Align    Align
	// Dir is the base direction of each paragraph. The zero value, Auto,
	// takes it from the paragraph's first strong character.
	Dir bidi.Direction
	// Truncate keeps the text on one line: if it is wider than MaxWidth,
	// it is cut at a grapheme boundary and ends with an ellipsis.
	Truncate bool
	// LineSpacing scales the distance between baselines; 0 means 1.
	LineSpacing float64
}

// Line is one laid-out line.
type Line struct {
	Runs            []Run   // in visual order; each Run.X is relative to the line's X
	X               float64 // left edge of the line's ink after alignment
	Y               float64 // baseline, from the top of the layout
	Width           float64 // advance width without trailing white space
	Ascent, Descent float64
	// LineGap is the extra space the line's faces ask for between
	// lines (the largest Metrics.LineGap among them). The gap between
	// two lines is the larger of their LineGaps, before Options.LineSpacing.
	LineGap    float64
	Start, End int  // byte range of the line in Layout.Text, line separator included
	RTL        bool // the paragraph is right to left
}

// Layout is text broken into lines and shaped, ready to draw or measure.
type Layout struct {
	// Text is the laid-out text. It differs from the input only when
	// Options.Truncate shortened it.
	Text  string
	Lines []Line
	// Width is the widest line, or MaxWidth when that is set and the
	// alignment is not AlignStart/AlignLeft. Height runs from the top of
	// the first line to the bottom of the last.
	Width, Height float64
	face          *Face
}

// Layout shapes s and breaks it into lines.
func (f *Face) Layout(s string, o Options) *Layout {
	var lines []shapedLine
	if o.Truncate && o.MaxWidth > 0 {
		// Most text that may be cut short fits, so it is shaped as it is
		// drawn first: lists and tables do this for each cell that
		// scrolls into view.
		if ln, ok := f.oneLine(s, o.Dir); ok {
			if run := ln.Runs; len(run) == 0 || run[0].Advance <= o.MaxWidth {
				lines = []shapedLine{ln}
			} else {
				s = f.shorten(s, o.MaxWidth, &run[0])
			}
		} else {
			s = f.truncate(s, o)
		}
	}
	l := &Layout{Text: s, face: f}
	// Text with nothing at or above U+0590 has no right-to-left
	// characters or bidi controls, so unless the caller forces a
	// right-to-left base direction every line is one left-to-right run.
	res := resolve(s, o.Dir)
	var paras []bidi.Paragraph
	if res != nil {
		paras = res.Paragraphs()
	}
	maxW := o.MaxWidth
	if o.Truncate {
		maxW = 0
	}
	if lines == nil {
		if ln, ok := f.oneLine(s, o.Dir); ok && maxW <= 0 {
			lines = []shapedLine{ln}
		} else {
			lines = f.wrapLines(s, res, maxW)
		}
	}
	m := f.Metrics()
	spacing := o.LineSpacing
	if spacing <= 0 {
		spacing = 1
	}
	y := 0.0
	pi := 0 // paragraph of the current line; lines and paragraphs both run forward
	for i, sl := range lines {
		ln := sl.Line
		se := [2]int{ln.Start, ln.End}
		for pi+1 < len(paras) && se[0] >= paras[pi].End {
			pi++
		}
		// An empty last line, after a final line separator, takes the
		// direction of the paragraph before it.
		if len(paras) > 0 && (se[0] < paras[pi].End || se[0] == len(s) && se[0] > 0) {
			ln.RTL = paras[pi].Level&1 == 1
		} else if s == "" && o.Dir == bidi.RightToLeft {
			ln.RTL = true // empty text has no paragraph; the forced direction still holds
		}
		if ln.RTL {
			// Trailing spaces sit at the visual left of a right-to-left
			// line; shift them out so the ink is what gets aligned.
			for k := range ln.Runs {
				ln.Runs[k].X -= sl.trailing
			}
		}
		if i == 0 {
			y = ln.Ascent
		} else {
			prev := l.Lines[i-1]
			y += (prev.Descent + m.LineGap + ln.Ascent) * spacing
		}
		ln.Y = y
		l.Width = max(l.Width, ln.Width)
		l.Lines = append(l.Lines, ln)
	}
	if o.MaxWidth > 0 && o.Align != AlignLeft && !(o.Align == AlignStart && allLTR(l.Lines)) {
		l.Width = max(l.Width, o.MaxWidth)
	}
	for i := range l.Lines {
		ln := &l.Lines[i]
		free := l.Width - ln.Width
		switch o.Align {
		case AlignCenter:
			ln.X = free / 2
		case AlignRight:
			ln.X = free
		case AlignStart:
			if ln.RTL {
				ln.X = free
			}
		case AlignEnd:
			if !ln.RTL {
				ln.X = free
			}
		}
	}
	last := l.Lines[len(l.Lines)-1]
	l.Height = last.Y + last.Descent
	return l
}

// belowHebrew reports whether every character of s is below U+0590, the
// start of the first right-to-left block. UTF-8 encodes those in at most
// two bytes with a lead byte below 0xD6. An ellipsis at the end, as
// Options.Truncate puts there, has no direction and doesn't count.
func belowHebrew(s string) bool {
	s = strings.TrimSuffix(s, "…")
	for i := 0; i < len(s); i++ {
		if s[i] >= 0xD6 {
			return false
		}
	}
	return true
}

func allLTR(ls []Line) bool {
	for _, l := range ls {
		if l.RTL {
			return false
		}
	}
	return true
}

// resolve returns the bidi levels of s, or nil when every line of s is
// one left-to-right run: nothing at or above U+0590 means no
// right-to-left characters or bidi controls, unless dir forces a
// right-to-left base direction.
func resolve(s string, dir bidi.Direction) *bidi.Result {
	if dir == bidi.RightToLeft || !belowHebrew(s) {
		return bidi.Resolve(s, dir)
	}
	return nil
}

// lineEnds are the characters that wrap always breaks a line at.
const lineEnds = "\r\n\v\f\u2028\u2029\u0085"

// oneLine returns s shaped as its only line, if it is short and can be
// nothing but one left-to-right run without a line break.
func (f *Face) oneLine(s string, dir bidi.Direction) (ln shapedLine, ok bool) {
	if len(s) > 256 || dir == bidi.RightToLeft || !belowHebrew(s) || strings.ContainsAny(s, lineEnds) {
		return ln, false
	}
	return f.shapeLine(s, nil, 0, len(s)), true
}

// shapedLine is a line as it is drawn: shaped in its bidi runs, with
// Runs, Width, Ascent, Descent and LineGap set. trailing is the width of
// its trailing white space, which Width leaves out.
type shapedLine struct {
	Line
	trailing float64
}

// shapeLine shapes line [start, end) of s as Layout draws it. res holds
// the bidi levels of s, nil for text that is all left to right.
func (f *Face) shapeLine(s string, res *bidi.Result, start, end int) shapedLine {
	m := f.Metrics()
	ln := shapedLine{Line: Line{Start: start, End: end, Ascent: m.Ascent, Descent: m.Descent, LineGap: m.LineGap}}
	vis := trimNewline(s, start, end)
	ink := trimSpace(s, start, vis)
	if vis <= start {
		return ln
	}
	runs := []bidi.Run{{Start: start, End: vis}}
	if res != nil {
		runs = res.VisualRuns(start, vis)
	}
	x := 0.0
	for _, r := range runs {
		run := f.shape(s, r.Start, r.End, res != nil && r.RTL(), nil)
		run.X = x
		x += run.Advance
		var lastFont *Font
		for _, g := range run.Glyphs {
			if g.Cluster >= ink {
				ln.trailing += g.Advance
			}
			if g.Font != lastFont {
				lastFont = g.Font
				fm := f.lineMetrics(g.Font)
				ln.Ascent, ln.Descent = max(ln.Ascent, fm.Ascent), max(ln.Descent, fm.Descent)
			}
		}
		ln.Runs = append(ln.Runs, run)
	}
	ln.Width = x - ln.trailing
	return ln
}

// wrapper is what wrap needs from a layout: a quick estimate to find
// where a line might end, and the line shaped as it is drawn to decide.
type wrapper struct {
	// over estimates whether s[start:ink] is wider than w. pos is the
	// start of the segment that ink ends; the estimate may use what
	// advance was told about s[start:pos].
	over func(start, pos, ink int, w float64) bool
	// slack is how far, in pixels, over's estimate may be off from the
	// width as drawn: an estimate within slack of the limit is checked
	// against the line as drawn before breaking.
	slack float64
	// forced returns where to break s[pos:ink], a stretch with no break
	// opportunity that is wider than the line: a cluster boundary after
	// pos, or ink or past it when the rest fits.
	forced func(pos, ink int) int
	// advance says s[pos:vis] joined the line. Optional.
	advance func(pos, vis int)
	// newLine says a line starts at p, never before the last one.
	newLine func(p int)
	// shape shapes line [start, end) as it is drawn.
	shape func(start, end int) shapedLine
}

// wrap breaks s into lines at its mandatory breaks and, when maxW is
// positive, greedily at break opportunities so that lines fit maxW. It
// returns the lines shaped as they are drawn.
//
// The estimate (w.over) finds where a line would overflow, and the
// line as drawn has the last word (radui-go issue #112): the estimate
// measures a stretch in one piece, but a line is drawn in bidi runs and
// shaped from its own start, so kerning and itemization can differ from
// it where runs meet. A line whose drawn width is over maxW is cut back
// to its last break opportunity that fits (or its first one, when none
// does), so a line is wider than maxW only when it has no break
// opportunity. A break where the estimate is within w.slack of maxW is
// taken only when the line with the next word, as drawn, is wider than
// maxW, so lines do not break early unless the estimate is off by more
// than the slack. Each line is shaped once more than it is drawn only
// in those close calls.
func wrap(s string, maxW float64, w wrapper) []shapedLine {
	type seg struct {
		start, end int
		mandatory  bool
	}
	var segs []seg
	pos := 0
	for sg := range linebreak.SegmentsOptions(s, &lbOptions) {
		segs = append(segs, seg{pos, pos + len(sg.Text), sg.Mandatory})
		pos += len(sg.Text)
	}
	var out []shapedLine
	start := 0
	var opps []int // break opportunities inside the current line
	// commit ends the current line at end, or at an earlier break
	// opportunity if the line is too wide as drawn, and returns where
	// it ended.
	commit := func(end int) int {
		ln := w.shape(start, end)
		if maxW > 0 && ln.Width > maxW && len(opps) > 0 {
			k := len(opps) - 1
			for ; k > 0; k-- {
				if ln = w.shape(start, opps[k]); ln.Width <= maxW {
					break
				}
			}
			if k == 0 {
				ln = w.shape(start, opps[0])
			}
			end = opps[k]
		}
		out = append(out, ln)
		start, opps = end, opps[:0]
		w.newLine(start)
		return end
	}
	// rewind returns the index of the segment that starts at p.
	rewind := func(p int) int {
		return sort.Search(len(segs), func(i int) bool { return segs[i].start >= p })
	}
	for i := 0; i <= len(segs); i++ {
		if i == len(segs) {
			if e := commit(len(s)); e < len(s) {
				i = rewind(e) - 1
				continue
			}
			break
		}
		pos, end := segs[i].start, segs[i].end
		vis := trimNewline(s, pos, end)
		ink := trimSpace(s, pos, vis)
		if maxW > 0 {
			// White space never starts a line: it hangs off the end of the
			// one before, however far past the edge that already is.
			if pos > start && pos < ink {
				if w.over(start, pos, ink, maxW) && (w.over(start, pos, ink, maxW+w.slack) || w.shape(start, end).Width > maxW) {
					if e := commit(pos); e < pos {
						i = rewind(e) - 1
						continue
					}
				} else {
					opps = append(opps, pos)
				}
			}
			// A single segment wider than the line is broken between
			// grapheme clusters, measuring only about a line past the
			// start, so a megabyte with no break opportunity (a data
			// URL, say) still wraps in linear time.
			for pos == start && pos < ink && w.over(pos, pos, ink, maxW) {
				c := w.forced(pos, ink)
				if c >= ink {
					break
				}
				out = append(out, w.shape(start, c))
				pos, start = c, c
				w.newLine(start)
			}
			if w.advance != nil {
				w.advance(pos, vis)
			}
		}
		if segs[i].mandatory && (end < len(s) || trimNewline(s, segs[i].start, end) != end) {
			if e := commit(end); e < end {
				i = rewind(e) - 1
				continue
			}
		}
	}
	return out
}

// wrapLines returns the lines of s shaped as drawn, wrapping at maxW
// when it is positive. res holds the bidi levels of s, or nil.
func (f *Face) wrapLines(s string, res *bidi.Result, maxW float64) []shapedLine {
	var m *measurer
	if maxW > 0 {
		m = newMeasurer(f, s)
	}
	return wrap(s, maxW, wrapper{
		over: func(start, pos, ink int, w float64) bool {
			_, all := m.fit(start, ink, w)
			return !all
		},
		slack: f.Size / 2,
		forced: func(pos, ink int) int {
			c, all := m.fit(pos, ink, maxW)
			if all {
				return ink
			}
			if c == pos {
				c = pos + firstGrapheme(s[pos:]) // at least one cluster
			}
			return c
		},
		newLine: func(p int) {
			if m != nil {
				m.startLine(p)
			}
		},
		shape: func(start, end int) shapedLine { return f.shapeLine(s, res, start, end) },
	})
}

// breakLines returns the byte ranges of the lines of s, wrapping at
// maxWidth when it is positive, with the paragraph direction taken from
// the text. Text ending in a line separator gets an empty last line,
// where a caret after it belongs.
func breakLines(f *Face, s string, maxWidth float64) [][2]int {
	var out [][2]int
	for _, ln := range f.wrapLines(s, resolve(s, bidi.Auto), maxWidth) {
		out = append(out, [2]int{ln.Start, ln.End})
	}
	return out
}

// fitEnds returns where the grapheme clusters at the start of s end that
// fit in w, in order, and always the first. It is an estimate: the running
// total leaves out kerning across the edges of the blocks it shapes and
// counts the kern after the last cluster, so it can be a cluster off either
// way. whole is all of s shaped left to right, or nil.
func fitEnds(f *Face, s string, w float64, whole *Run) []int {
	// Shape a block of clusters at a time and stop at the first block
	// that overflows, so the cost depends on what fits, not on len(s).
	const block = 64
	var fit []int
	pos, x := 0, 0.0
	for pos < len(s) {
		var ends []int
		end := pos
		for g := range graphemes(s[pos:]) {
			end += len(g)
			ends = append(ends, end)
			if len(ends) == block && whole == nil {
				break
			}
		}
		var run Run
		if whole != nil {
			run = *whole
		} else {
			run = f.shape(s, pos, end, false, nil)
		}
		k := 0
		for _, e := range ends {
			for k < len(run.Glyphs) && run.Glyphs[k].Cluster < e {
				k++
			}
			adv := run.Advance
			if k < len(run.Glyphs) {
				adv = run.Glyphs[k].X - run.Glyphs[k].lean
			}
			if len(fit) > 0 && x+adv > w {
				return fit
			}
			fit = append(fit, e)
		}
		x += run.Advance
		pos = end
	}
	return fit
}

// settle corrects an estimate of fitEnds: it returns the end of the last
// cluster of s for which fits holds, or least if that is further.
func settle(s string, fit []int, least int, fits func(end int) bool) int {
	n := 0
	if len(fit) > 0 {
		n = fit[len(fit)-1]
	}
	if n > least && !fits(n) {
		for len(fit) > 0 {
			fit = fit[:len(fit)-1]
			n = 0
			if len(fit) > 0 {
				n = fit[len(fit)-1]
			}
			if n <= least || fits(n) {
				break
			}
		}
		return max(n, least)
	}
	for n = max(n, least); n < len(s); {
		next := n + firstGrapheme(s[n:])
		if !fits(next) {
			break
		}
		n = next
	}
	return n
}

// fitGraphemes returns the byte length of the longest run of whole
// grapheme clusters at the start of s that fits in w, at least one.
func fitGraphemes(f *Face, s string, w float64) int {
	return settle(s, fitEnds(f, s, w, nil), firstGrapheme(s), func(end int) bool { return f.Advance(s[:end]) <= w })
}

// truncate shortens s to fit on one line of o.MaxWidth with an ellipsis.
func (f *Face) truncate(s string, o Options) string {
	if i := strings.IndexAny(s, lineEnds); i >= 0 {
		s = s[:i] + "…"
	}
	// Measure only as much as could fit: a window title or a label may
	// be handed a megabyte of text, and this runs on every redraw.
	if n := fitGraphemes(f, s, o.MaxWidth); n >= len(s) && f.Advance(s) <= o.MaxWidth {
		return s
	}
	return f.shorten(s, o.MaxWidth, nil)
}

// shorten returns as much of s, which is wider than w, as fits in w with
// an ellipsis after it. whole is s shaped left to right, or nil.
func (f *Face) shorten(s string, w float64, whole *Run) string {
	if t, ok := strings.CutSuffix(s, "…"); ok {
		s, whole = t, nil
	}
	w -= f.Advance("…")
	n := settle(s, fitEnds(f, s, w, whole), 0, func(end int) bool {
		return f.Advance(s[:trimSpace(s, 0, end)]) <= w
	})
	return s[:trimSpace(s, 0, n)] + "…"
}

// trimNewline returns end moved back over a trailing line separator.
func trimNewline(s string, start, end int) int {
	if end > start && s[end-1] == '\n' {
		end--
		if end > start && s[end-1] == '\r' {
			end--
		}
		return end
	}
	if end > start {
		r, n := utf8.DecodeLastRuneInString(s[start:end])
		switch r {
		case '\r', '\v', '\f', 0x85, 0x2028, 0x2029:
			return end - n
		}
	}
	return end
}

// trimSpace returns end moved back over trailing white space.
func trimSpace(s string, start, end int) int {
	for end > start {
		r, n := utf8.DecodeLastRuneInString(s[start:end])
		if !unicode.IsSpace(r) {
			break
		}
		end -= n
	}
	return end
}

// Caret returns the position of a text cursor before byte offset i of
// Layout.Text: x, and the top and bottom of the line, relative to the
// layout's top left.
func (l *Layout) Caret(i int) (x, top, bottom float64) {
	ln := l.lineAt(i)
	top, bottom = ln.Y-ln.Ascent, ln.Y+ln.Descent
	xs := l.carets(ln)
	if k := i - ln.Start; k >= 0 && k < len(xs) && !math.IsNaN(xs[k]) {
		return xs[k], top, bottom
	}
	return ln.endX(), top, bottom
}

// LineCarets returns the caret position, relative to the layout's left
// edge, before each byte offset of line k's visible text: element i is
// for offset Lines[k].Start+i, through the end of the text before the
// line break. Offsets inside a grapheme cluster are NaN. It is one pass
// over the line, for callers that need many positions (accessibility).
func (l *Layout) LineCarets(k int) []float64 { return l.carets(&l.Lines[k]) }

// LineEnd returns the end of line k's visible text: its End without a
// trailing line break.
func (l *Layout) LineEnd(k int) int {
	ln := &l.Lines[k]
	return trimNewline(l.Text, ln.Start, ln.End)
}

// endX is where the caret goes at the end of the line's text: past its
// trailing white space, which Width leaves out (so alignment places
// the ink) but which a caret after a typed space or tab must step over
// (radui-go issue #83). Trailing space hangs off the line's end: to the
// right of a left-to-right line, to the left of a right-to-left one.
func (ln *Line) endX() float64 {
	if len(ln.Runs) == 0 {
		return ln.X
	}
	if ln.RTL {
		x := ln.Runs[0].X
		for _, r := range ln.Runs[1:] {
			x = min(x, r.X)
		}
		return ln.X + min(x, 0)
	}
	x := 0.0
	for _, r := range ln.Runs {
		x = max(x, r.X+r.Advance)
	}
	return ln.X + max(x, ln.Width)
}

// carets returns the caret position before each byte offset of the
// line's visible text, NaN where there is no grapheme boundary. A
// cluster's caret is at its leading edge (left in left-to-right runs,
// right in right-to-left ones), taken over all its glyphs so marks
// drawn before their base in visual order do not move it. Boundaries
// inside a ligature (the shaper made one glyph of "ffi") divide the
// ligature's width evenly.
func (l *Layout) carets(ln *Line) []float64 { return l.edges(ln, nil) }

// edges is carets. If trail is not nil, it has the same length as the
// result, and edges sets the element of each grapheme that has a width to
// the grapheme's other edge.
func (l *Layout) edges(ln *Line, trail []float64) []float64 {
	vis := trimNewline(l.Text, ln.Start, ln.End)
	xs := make([]float64, vis-ln.Start+1)
	for i := range xs {
		xs[i] = math.NaN()
	}
	type ext struct{ lo, hi float64 }
	var keys []int
	exts := map[int]ext{}
	for ri := range ln.Runs {
		r := &ln.Runs[ri]
		if len(r.Glyphs) == 0 && r.Start >= ln.Start && r.Start < vis && l.Text[r.Start:r.End] == ObjectReplacement {
			// An inline box (RichLayout): one character with no
			// glyphs, its caret at its leading edge.
			x := ln.X + r.X
			if r.RTL {
				x += r.Advance
			}
			xs[r.Start-ln.Start] = x
			if trail != nil {
				trail[r.Start-ln.Start] = 2*(ln.X+r.X) + r.Advance - x
			}
			continue
		}
		keys = keys[:0]
		clear(exts)
		for _, g := range r.Glyphs {
			pen := ln.X + r.X + g.X - g.dx
			e, ok := exts[g.Cluster]
			if !ok {
				keys = append(keys, g.Cluster)
				e = ext{pen, pen + g.Advance}
			}
			e.lo, e.hi = min(e.lo, pen), max(e.hi, pen+g.Advance)
			exts[g.Cluster] = e
		}
		slices.Sort(keys)
		for ki, c := range keys {
			next := r.End
			if ki+1 < len(keys) {
				next = keys[ki+1]
			}
			next = min(next, vis)
			if c < ln.Start || c >= next {
				continue
			}
			e := exts[c]
			// The grapheme boundaries the cluster covers. A grapheme
			// the shaper drew nothing for (ZWSP, a soft hyphen, LRM)
			// takes none of the width: the caret before it and the
			// one after it are in the same place (issue #182).
			n, all := 0, 0
			for b := c; b < next; {
				g := max(1, firstGrapheme(l.Text[b:next]))
				if !shaperDrops(l.Text[b : b+g]) {
					n++
				}
				all++
				b += g
			}
			skip := n > 0
			if !skip {
				n = all
			}
			k := 0
			for b := c; b < next; {
				g := max(1, firstGrapheme(l.Text[b:next]))
				f := float64(k) / float64(n)
				if r.RTL {
					xs[b-ln.Start] = e.hi - (e.hi-e.lo)*f
				} else {
					xs[b-ln.Start] = e.lo + (e.hi-e.lo)*f
				}
				if !skip || !shaperDrops(l.Text[b:b+g]) {
					if w := (e.hi - e.lo) / float64(n); trail != nil && r.RTL {
						trail[b-ln.Start] = xs[b-ln.Start] - w
					} else if trail != nil {
						trail[b-ln.Start] = xs[b-ln.Start] + w
					}
					k++
				}
				b += g
			}
		}
	}
	// The end of the line's text: where the caret goes after it.
	if x := ln.endX(); math.IsNaN(xs[len(xs)-1]) {
		xs[len(xs)-1] = x
	}
	// A grapheme boundary no glyph cluster covers: the shaper removed
	// what follows it (a default-ignorable character at the start of a
	// run, where no earlier cluster takes it in, or a run of nothing
	// else). Its caret is where the next one in the text is: the
	// leading edge of what comes after, so the start of a line is
	// always a caret position (issue #182).
	line := l.Text[ln.Start:vis]
	var gaps []int
	for b := 0; b < len(line); b += max(1, firstGrapheme(line[b:])) {
		if math.IsNaN(xs[b]) {
			gaps = append(gaps, b)
		} else if len(gaps) > 0 {
			for _, g := range gaps {
				xs[g] = xs[b]
			}
			gaps = gaps[:0]
		}
	}
	for _, g := range gaps {
		xs[g] = xs[len(xs)-1]
	}
	return xs
}

// shaperDrops reports whether every character of s is one the shaper
// removes (Face.shape sets RemoveDefaultIgnorables): the set is
// font/shape's, which follows HarfBuzz.
func shaperDrops(s string) bool {
	for _, r := range s {
		switch {
		case r == 0xAD, r == 0x34F, r == 0x61C,
			r >= 0x17B4 && r <= 0x17B5,
			r >= 0x180B && r <= 0x180F,
			r >= 0x200B && r <= 0x200F,
			r >= 0x202A && r <= 0x202E,
			r >= 0x2060 && r <= 0x206F,
			r >= 0xFE00 && r <= 0xFE0F, r == 0xFEFF,
			r >= 0xFFF0 && r <= 0xFFF8,
			r >= 0x1D173 && r <= 0x1D17A,
			r >= 0xE0000 && r <= 0xE0FFF:
		default:
			return false
		}
	}
	return s != ""
}

// lineAt returns the line holding byte offset i; offsets past a line's
// separator belong to the next line.
func (l *Layout) lineAt(i int) *Line {
	for k := range l.Lines {
		if i < l.Lines[k].End {
			return &l.Lines[k]
		}
	}
	return &l.Lines[len(l.Lines)-1]
}

// Index returns the byte offset of the caret position nearest to the point
// (x, y), relative to the layout's top left: the start or the end of the
// character drawn there, whichever edge of it is nearer, in text of both
// directions. Past the ends of the line it is where the line starts or ends
// in reading order: to the right of a left-to-right line, or to the left of
// a right-to-left one, the end, whatever the direction of the word there.
func (l *Layout) Index(x, y float64) int {
	ln := l.lineAtY(y)
	lineEnd := trimNewline(l.Text, ln.Start, ln.End)
	// The caret position of every offset on the line, found in one pass
	// over its glyphs; asking Caret per cluster is quadratic on a long
	// line.
	lead, trail := l.boxes(ln)
	// The end of a line wrapped where it hangs white space is the next
	// line's start, and Caret draws it there: the nearest place on this
	// line is before the white space, as the editor's End key puts it
	// (issue #83 moved endX past that white space).
	last := lineEnd
	if lineEnd == ln.End && lineEnd < len(l.Text) && trimSpace(l.Text, ln.Start, lineEnd) < lineEnd {
		last = ln.Start
		for i := ln.Start; i < lineEnd; i += max(1, firstGrapheme(l.Text[i:lineEnd])) {
			last = i
		}
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for i := range lead {
		if !math.IsNaN(trail[i]) {
			lo, hi = min(lo, lead[i], trail[i]), max(hi, lead[i], trail[i])
		}
	}
	if x < lo || x >= hi {
		if (x < lo) == ln.RTL {
			return last
		}
		return ln.Start
	}
	if c, ok := l.clusterIn(ln, lead, trail, x); ok {
		if near := x <= (c.lo+c.hi)/2; near != c.rtl || c.end > last {
			return c.start
		}
		return c.end
	}
	// Between the characters.
	best, bestD := ln.Start, math.Inf(1)
	for i, cx := range lead[:last-ln.Start+1] {
		if d := math.Abs(cx - x); d < bestD { // false for NaN, no caret position
			best, bestD = ln.Start+i, d
		}
	}
	return best
}

// lineAtY returns the line at height y, or the nearest one.
func (l *Layout) lineAtY(y float64) *Line {
	for k := range l.Lines {
		if y < l.Lines[k].Y+l.Lines[k].Descent {
			return &l.Lines[k]
		}
	}
	return &l.Lines[len(l.Lines)-1]
}

// ClusterAt returns the byte range of the character (grapheme cluster)
// drawn at x in the line at y, or ok false when there is none, such as past
// the end of the line. Where Index finds the caret position nearest to a
// point, which on the far half of a character is behind it, ClusterAt finds
// the character itself, in text of both directions.
func (l *Layout) ClusterAt(x, y float64) (start, end int, ok bool) {
	ln := l.lineAtY(y)
	lead, trail := l.boxes(ln)
	c, ok := l.clusterIn(ln, lead, trail, x)
	return c.start, c.end, ok
}

// boxes returns the two edges of each character of the line: where the
// caret before it goes, as carets, and the other one, NaN at a byte that
// starts nothing with a width.
func (l *Layout) boxes(ln *Line) (lead, trail []float64) {
	trail = make([]float64, trimNewline(l.Text, ln.Start, ln.End)-ln.Start+1)
	for i := range trail {
		trail[i] = math.NaN()
	}
	return l.edges(ln, trail), trail
}

// cluster is a character (grapheme cluster) as drawn: its bytes, its left
// and right edges, and whether it reads right to left.
type cluster struct {
	start, end int
	lo, hi     float64
	rtl        bool
}

// clusterIn finds the character drawn at x in ln, whose boxes are lead and
// trail.
func (l *Layout) clusterIn(ln *Line, lead, trail []float64, x float64) (cluster, bool) {
	vis := ln.Start + len(lead) - 1
	for i := ln.Start; i < vis; {
		n := max(1, firstGrapheme(l.Text[i:vis]))
		c := cluster{start: i, end: i + n, lo: math.Inf(1), hi: math.Inf(-1)}
		in := false
		// The font may draw one character as several clusters of glyphs, each
		// with its box at a byte of its own. Comparing with NaN, for a byte
		// with no box, is false.
		for j := i - ln.Start; j < i-ln.Start+n; j++ {
			a, b := lead[j], trail[j]
			if a < b || b < a {
				c.lo, c.hi, c.rtl = min(c.lo, a, b), max(c.hi, a, b), b < a
			}
			in = in || a <= x && x < b || b <= x && x < a
		}
		if in {
			return c, true
		}
		i += n
	}
	return cluster{}, false
}
