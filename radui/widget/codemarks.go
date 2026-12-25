package widget

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Limits on what a CodeEditor keeps of marks and decorations, which
// often come from another program (a language server, a debugger):
// more than codeMarkLimit marks or decorations in one set are dropped,
// and a tip is cut to codeTipLimit bytes.
const (
	codeMarkLimit = 100_000
	codeTipLimit  = 4096
)

// codeBracketScan is how far MatchingBracket looks for the matching
// bracket, in bytes either way.
const codeBracketScan = 1 << 20

// GutterMarkKind is what a GutterMark shows in a CodeEditor's gutter.
type GutterMarkKind uint8

const (
	// GutterBreakpoint is a filled circle, in the theme's Danger colour.
	GutterBreakpoint GutterMarkKind = iota + 1
	// GutterError marks a line that has an error: a cross, in Danger.
	GutterError
	// GutterWarning marks a line that has a warning: a triangle, in
	// Warning.
	GutterWarning
	// GutterInfo marks a line that has a note: a ring, in Accent.
	GutterInfo
	// GutterAdded is a change bar at the right of the gutter for an
	// added line, in Success.
	GutterAdded
	// GutterModified is a change bar for a changed line, in Accent.
	GutterModified
	// GutterDeleted is a short Danger bar at the top of the line, where
	// lines were removed just above it.
	GutterDeleted
)

// icon reports whether k is drawn in the marker column (else it is a
// change bar).
func (k GutterMarkKind) icon() bool { return k >= GutterBreakpoint && k <= GutterInfo }

// GutterMark is a mark in a CodeEditor's gutter on one line: a
// breakpoint, a diagnostic or a change bar (SetGutterMarks).
type GutterMark struct {
	// Line is the zero-based line.
	Line int
	Kind GutterMarkKind
	// Color, if not transparent, replaces the kind's theme colour.
	Color gfx.Color
	// Tip, if set, shows when the pointer rests on the line's gutter,
	// below the tips of other marks on the line. While a closed fold
	// hides the line, see SetGutterMarks.
	Tip string
}

// CodeDecoration styles a range of a CodeEditor's text
// (SetDecorations): a diagnostic's wavy underline, a search result's
// background, the line a debugger stopped at.
type CodeDecoration struct {
	// Start and End are byte offsets: the range [Start, End).
	Start, End int
	// Style is how the range looks; its Start and End are ignored, and
	// Bold and Italic do nothing in the monospace text.
	Style TextStyle
	// WholeLine fills every line the range touches with
	// Style.Background, from the gutter to the right edge, behind the
	// text, in place of the range's own background.
	WholeLine bool
	// Tip, if set, shows when the pointer rests on the range (on its
	// lines, for WholeLine).
	Tip string
}

// codeMark is a GutterMark at the offset off, which follows edits.
type codeMark struct {
	off int
	m   GutterMark
}

type codeMarkSet struct {
	name  string
	marks []codeMark // by off
	// diags are the places in marks of each of codeDiagKinds, to find
	// those a closed fold hides without going through them all. Edits
	// move the offsets of marks, never their order.
	diags [len(codeDiagKinds)][]int32
}

// codeDiagKinds are the kinds of mark that say something is wrong with a
// line, the most severe first. The first line of a closed fold shows
// them for the lines it hides.
var codeDiagKinds = [...]GutterMarkKind{GutterError, GutterWarning, GutterInfo}

// diagsIn returns the places in s.marks of the marks of kind
// codeDiagKinds[k] at offsets [lo, hi].
func (s *codeMarkSet) diagsIn(k, lo, hi int) []int32 {
	d := s.diags[k]
	d = d[sort.Search(len(d), func(i int) bool { return s.marks[d[i]].off >= lo }):]
	return d[:sort.Search(len(d), func(i int) bool { return s.marks[d[i]].off > hi })]
}

// codeDeco is a CodeDecoration whose range follows edits.
type codeDeco struct {
	start, end int
	d          CodeDecoration
}

type codeDecoSet struct {
	name   string
	decos  []codeDeco // by start
	maxEnd []int      // maxEnd[i] is the largest end of decos[:i+1]; nil when stale
}

// codeBracketCache is the last MatchingBracket answer.
type codeBracketCache struct {
	valid bool
	caret int
	ver   uint64
	ok    bool
	a, b  int
}

// codeAdjust moves offset off through change ch as a buffer.Mark with
// bias After (after true) or Before would move.
func codeAdjust(off int, ch buffer.Change, after bool) int {
	end := ch.Off + ch.Removed
	switch {
	case off < ch.Off:
		return off
	case off >= end && (off > ch.Off || ch.Removed > 0):
		return off + ch.Inserted - ch.Removed
	case after:
		return ch.Off + ch.Inserted
	}
	return ch.Off
}

// codeCutTip cuts s to codeTipLimit bytes, at a character boundary.
func codeCutTip(s string) string {
	if len(s) <= codeTipLimit {
		return s
	}
	n := codeTipLimit
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// adjustMarks moves the marks, decorations and tokens through a change to
// the buffer.
func (c *CodeEditor) adjustMarks(ch buffer.Change) {
	for _, s := range c.markSets {
		for i := range s.marks {
			s.marks[i].off = codeAdjust(s.marks[i].off, ch, true)
		}
	}
	for _, s := range c.decoSets {
		for i := range s.decos {
			d := &s.decos[i]
			d.start = codeAdjust(d.start, ch, true)
			d.end = max(d.start, codeAdjust(d.end, ch, false))
		}
		s.maxEnd = nil
	}
	c.tokens.change(c.buf, ch)
}

// clearMarks drops every mark, decoration and token (SetText).
func (c *CodeEditor) clearMarks() {
	c.markSets, c.decoSets, c.tokens = nil, nil, nil
	c.folds, c.foldWant = nil, nil
	c.hints, c.hintCols = nil, 0
	c.lenses, c.lensHot, c.lensDown, c.lensRight = nil, nil, nil, 0
	c.recountFolds()
}

// SetGutterMarks replaces the gutter marks of the set called set with
// marks; nil or none removes the set. Sets keep apart marks that come
// from different places, such as "breakpoints", "diagnostics" and
// "changes", so each can be replaced on its own.
//
// A mark stays with its line's text as lines are inserted or removed
// above it; when its line is removed it moves to the line where the
// removal was. Marks on lines past the end are dropped, as are marks
// past the 100 000th in one set; a Tip is cut to 4 KiB. SetText removes
// every set. A breakpoint or diagnostic shows in the marker column
// (MarkerColumn) or, without it, colours the line number; where several
// are on a line the first kind of GutterBreakpoint, GutterError,
// GutterWarning and GutterInfo shows.
//
// The errors, warnings and notes of lines that a closed fold hides show
// on the fold's first line. The gutter there shows the most severe of
// them and the line's own mark (a breakpoint of its own still goes
// first), the "…" takes the colour of the most severe hidden one, and
// resting the pointer on either shows their Tips after their line
// numbers: up to five, the most severe first, then "+" and how many more
// are hidden. Hidden breakpoints and change bars do not show. Marks are
// not given to assistive technology, on these lines or others.
func (c *CodeEditor) SetGutterMarks(set string, marks []GutterMark) {
	c.flush()
	i := slices.IndexFunc(c.markSets, func(s *codeMarkSet) bool { return s.name == set })
	if len(marks) == 0 {
		if i >= 0 {
			c.markSets = slices.Delete(c.markSets, i, i+1)
		}
		c.Invalidate()
		return
	}
	n := c.buf.LineCount()
	s := &codeMarkSet{name: set, marks: make([]codeMark, 0, min(len(marks), codeMarkLimit))}
	for _, m := range marks {
		if len(s.marks) == codeMarkLimit {
			break
		}
		if m.Line < 0 || m.Line >= n {
			continue
		}
		m.Tip = codeCutTip(m.Tip)
		s.marks = append(s.marks, codeMark{off: c.buf.LineStart(m.Line), m: m})
	}
	sort.SliceStable(s.marks, func(a, b int) bool { return s.marks[a].off < s.marks[b].off })
	for j, m := range s.marks {
		if k := slices.Index(codeDiagKinds[:], m.m.Kind); k >= 0 {
			s.diags[k] = append(s.diags[k], int32(j))
		}
	}
	if i >= 0 {
		c.markSets[i] = s
	} else {
		c.markSets = append(c.markSets, s)
	}
	c.Invalidate()
}

// GutterMarks returns the marks of set where they are now, their Line
// moved by the edits since SetGutterMarks, in line order.
func (c *CodeEditor) GutterMarks(set string) []GutterMark {
	c.flush()
	for _, s := range c.markSets {
		if s.name != set {
			continue
		}
		out := make([]GutterMark, len(s.marks))
		for i, m := range s.marks {
			out[i] = m.m
			out[i].Line = c.buf.LineOf(m.off)
		}
		return out
	}
	return nil
}

// SetDecorations replaces the decorations of the set called set with
// decos; nil or none removes the set. Sets keep apart decorations from
// different places, such as "diagnostics" and "debugger". Decorations
// are drawn in set order, later ones over earlier ones, over the
// styler's colours and under a FindBar's matches.
//
// A decoration's range follows edits: text inserted inside it widens it,
// text inserted at either end does not, and a range whose text is
// deleted becomes empty and shows nothing. Offsets are clamped to the
// text; decorations past the 100 000th in one set are dropped, and a
// Tip is cut to 4 KiB. SetText removes every set.
func (c *CodeEditor) SetDecorations(set string, decos []CodeDecoration) {
	c.flush()
	i := slices.IndexFunc(c.decoSets, func(s *codeDecoSet) bool { return s.name == set })
	var old *codeDecoSet
	if i >= 0 {
		old = c.decoSets[i]
	}
	var s *codeDecoSet
	if len(decos) > 0 {
		s = &codeDecoSet{name: set, decos: make([]codeDeco, 0, min(len(decos), codeMarkLimit))}
		for _, d := range decos[:min(len(decos), codeMarkLimit)] {
			a, b := c.runeOff(c.clampOff(min(d.Start, d.End))), c.runeOff(c.clampOff(max(d.Start, d.End)))
			d.Tip = codeCutTip(d.Tip)
			s.decos = append(s.decos, codeDeco{start: a, end: b, d: d})
		}
		sort.SliceStable(s.decos, func(a, b int) bool { return s.decos[a].start < s.decos[b].start })
	}
	switch {
	case s == nil && i >= 0:
		c.decoSets = slices.Delete(c.decoSets, i, i+1)
	case s != nil && i >= 0:
		c.decoSets[i] = s
	case s != nil:
		c.decoSets = append(c.decoSets, s)
	}
	// Lay out again the cached lines whose decorations changed.
	for ln := range c.rows {
		ls, le := c.buf.LineStart(ln), c.buf.LineEnd(ln)
		hit := false
		for _, x := range []*codeDecoSet{old, s} {
			if x != nil && !hit {
				x.each(ls, le, func(*codeDeco) { hit = true })
			}
		}
		if hit {
			c.restyleRow(ln)
		}
	}
	c.Invalidate()
}

// restyleRow lays line ln out again if it is cached, after its styles but
// not its text changed.
func (c *CodeEditor) restyleRow(ln int) {
	// A line laid out in chunks takes its new styles chunk by chunk (as
	// an edit in it does), so new diagnostics in a long line do not lay
	// the whole line out again.
	if r := c.rows[ln]; r != nil && r.pieces != nil && r.tabs == nil && r.shift == 0 && c.rowFace == c.face() {
		if st, lazy := c.lineStyles(ln, c.lineText(ln)); !lazy {
			n := c.buf.LineEnd(ln) - c.buf.LineStart(ln)
			c.restyleLong(r, st, n, c.rowFace)
			r.marks, r.styled = codeMarks(st, n), len(st) > 0
			return
		}
	}
	c.dropRow(ln)
}

// Decorations returns the decorations of set with their ranges where
// they are now, moved by the edits since SetDecorations, in order of
// their start.
func (c *CodeEditor) Decorations(set string) []CodeDecoration {
	c.flush()
	for _, s := range c.decoSets {
		if s.name != set {
			continue
		}
		out := make([]CodeDecoration, len(s.decos))
		for i, d := range s.decos {
			out[i] = d.d
			out[i].Start, out[i].End = d.start, d.end
		}
		return out
	}
	return nil
}

// index builds maxEnd.
func (s *codeDecoSet) index() {
	if s.maxEnd != nil {
		return
	}
	s.maxEnd = make([]int, len(s.decos))
	m := 0
	for i, d := range s.decos {
		m = max(m, d.end)
		s.maxEnd[i] = m
	}
}

// each calls f, in order of their start, with the decorations that
// touch bytes [lo, hi]: that end after lo, or that are empty and lie in
// it.
func (s *codeDecoSet) each(lo, hi int, f func(d *codeDeco)) {
	s.index()
	j := sort.Search(len(s.decos), func(i int) bool { return s.decos[i].start > hi })
	k := j
	for k > 0 && s.maxEnd[k-1] >= lo {
		k--
	}
	for i := k; i < j; i++ {
		if d := &s.decos[i]; d.end > lo || d.start >= lo {
			f(d)
		}
	}
}

// decoStyles layers the decorations of line i, whose text is src, over
// styles.
func (c *CodeEditor) decoStyles(i int, src string, styles []TextStyle) []TextStyle {
	if len(c.decoSets) == 0 {
		return styles
	}
	ls := c.buf.LineStart(i)
	le := ls + len(src)
	var layers [][]TextStyle
	if len(styles) > 0 {
		layers = append(layers, styles)
	}
	for _, s := range c.decoSets {
		s.each(ls, le, func(d *codeDeco) {
			st := d.d.Style
			if d.d.WholeLine {
				st.Background = gfx.Color{}
			}
			st.Start, st.End = max(d.start, ls)-ls, min(d.end, le)-ls
			if st.End > st.Start && st != (TextStyle{Start: st.Start, End: st.End}) {
				layers = append(layers, []TextStyle{st})
			}
		})
	}
	return layerStyles(src, layers)
}

// lineBands returns the background of each line from first to last
// that a WholeLine decoration fills (transparent for none).
func (c *CodeEditor) lineBands(first, last int) []gfx.Color {
	var out []gfx.Color
	lo, hi := c.buf.LineStart(first), c.buf.LineEnd(last)
	for _, s := range c.decoSets {
		s.each(lo, hi, func(d *codeDeco) {
			if !d.d.WholeLine || d.d.Style.Background.A == 0 {
				return
			}
			if out == nil {
				out = make([]gfx.Color, c.lineIndex(last)-c.lineIndex(first)+1)
			}
			a := max(first, c.buf.LineOf(d.start))
			b := min(last, c.buf.LineOf(d.end))
			if d.end > d.start && d.end == c.buf.LineStart(b) && b > a {
				b-- // ends at a line start: that line is not in it
			}
			if c.lineHidden(a) {
				a = c.nextLine(c.shownLine(a))
			}
			for ln := a; ln <= b; ln = c.nextLine(ln) {
				out[c.lineIndex(ln)-c.lineIndex(first)] = d.d.Style.Background
			}
		})
	}
	return out
}

// codeLineMarks is what the gutter shows for one line.
type codeLineMarks struct {
	icon    GutterMarkKind
	iconCol gfx.Color
	bar     GutterMarkKind // GutterAdded or GutterModified
	barCol  gfx.Color
	del     bool
	delCol  gfx.Color
}

func codeKindColor(t *Theme, k GutterMarkKind) gfx.Color {
	switch k {
	case GutterBreakpoint, GutterError, GutterDeleted:
		return t.Danger
	case GutterWarning:
		return t.Warning
	case GutterAdded:
		return t.Success
	}
	return t.Accent
}

// codeMarkColor is the colour m is drawn in.
func codeMarkColor(t *Theme, m GutterMark) gfx.Color {
	if m.Color.A != 0 {
		return m.Color
	}
	return codeKindColor(t, m.Kind)
}

// hiddenBy returns the offsets [lo, hi] of the lines that a closed fold
// hides after the shown line ln; ok is false when none does.
func (c *CodeEditor) hiddenBy(ln int) (lo, hi int, ok bool) {
	next := c.nextLine(ln)
	if next <= ln+1 {
		return 0, 0, false
	}
	return c.buf.LineStart(ln + 1), c.buf.LineEnd(next - 1), true
}

// hiddenDiag returns the most severe error, warning or note on the lines
// that a closed fold hides after the shown line ln: of equals, the first
// of the first set.
func (c *CodeEditor) hiddenDiag(ln int) (GutterMark, bool) {
	if len(c.markSets) == 0 {
		return GutterMark{}, false
	}
	lo, hi, ok := c.hiddenBy(ln)
	if !ok {
		return GutterMark{}, false
	}
	for k := range codeDiagKinds {
		for _, s := range c.markSets {
			if in := s.diagsIn(k, lo, hi); len(in) > 0 {
				return s.marks[in[0]].m, true
			}
		}
	}
	return GutterMark{}, false
}

// gutterMarks returns the marks of the lines shown from first to last,
// one entry each, or nil when there are none. The first line of a closed
// fold has the diagnostics of the lines it hides too.
func (c *CodeEditor) gutterMarks(t *Theme, first, last int) []codeLineMarks {
	var out []codeLineMarks
	entry := func(ln int) *codeLineMarks {
		if out == nil {
			out = make([]codeLineMarks, c.lineIndex(last)-c.lineIndex(first)+1)
		}
		return &out[c.lineIndex(ln)-c.lineIndex(first)]
	}
	lo, hi := c.buf.LineStart(first), c.buf.LineEnd(last)
	for _, s := range c.markSets {
		j := sort.Search(len(s.marks), func(i int) bool { return s.marks[i].off >= lo })
		for j < len(s.marks) && s.marks[j].off <= hi {
			m := s.marks[j].m
			ln := c.buf.LineOf(s.marks[j].off)
			if c.lineHidden(ln) {
				// On past the fold in one step, however many marks
				// it hides.
				next := c.nextLine(c.shownLine(ln))
				if next >= c.buf.LineCount() {
					break
				}
				start := c.buf.LineStart(next)
				j += sort.Search(len(s.marks)-j, func(i int) bool { return s.marks[j+i].off >= start })
				continue
			}
			j++
			col := codeMarkColor(t, m)
			lm := entry(ln)
			switch {
			case m.Kind.icon():
				if lm.icon == 0 || m.Kind < lm.icon {
					lm.icon, lm.iconCol = m.Kind, col
				}
			case m.Kind == GutterAdded || m.Kind == GutterModified:
				lm.bar, lm.barCol = m.Kind, col
			case m.Kind == GutterDeleted:
				lm.del, lm.delCol = true, col
			}
		}
	}
	if c.nClosed > 0 {
		// After the lines' own marks, which win over hidden equals.
		for ln := first; ln <= last; ln = c.nextLine(ln) {
			if m, ok := c.hiddenDiag(ln); ok {
				if lm := entry(ln); lm.icon == 0 || m.Kind < lm.icon {
					lm.icon, lm.iconCol = m.Kind, codeMarkColor(t, m)
				}
			}
		}
	}
	return out
}

// markerW is the width of the marker column, or 0 without one.
func (c *CodeEditor) markerW() float64 {
	if !c.MarkerColumn {
		return 0
	}
	return math.Ceil(c.lineH())
}

// markerX is the left edge of the marker column.
func (c *CodeEditor) markerX() float64 {
	if c.s.rtl() {
		return barWide + barGap
	}
	return 0
}

// paintGutterMarks draws marks, of the lines shown from first on; oy is
// the top of line 0.
func (c *CodeEditor) paintGutterMarks(p *Painter, marks []codeLineMarks, first int, oy float64) {
	lh := c.lineH()
	gw := c.gutterW()
	mx, mw := c.markerX(), c.markerW()
	const bw = 3.0
	bx := gw - 1 - c.foldColW() - bw
	if !c.HideLineNumbers {
		bx -= math.Max(0, (c.cellW()-bw)/2)
	}
	for k, ln := 0, first; k < len(marks); k, ln = k+1, c.nextLine(ln) {
		lm := marks[k]
		ly := oy + c.lineTop(ln)
		if lm.bar != 0 {
			p.Fill(gfx.Rect{X: bx, Y: ly, W: bw, H: lh}, lm.barCol)
		}
		if lm.del {
			p.Fill(gfx.Rect{X: bx - 2, Y: ly - 1, W: bw + 4, H: 2}, lm.delCol)
		}
		if lm.icon == 0 || mw == 0 {
			continue
		}
		cx, cy := mx+mw/2, ly+lh/2
		rad := math.Max(2, math.Min(mw, lh)*0.3)
		col := lm.iconCol
		switch lm.icon {
		case GutterBreakpoint:
			p.FillCircle(cx, cy, rad, col)
		case GutterError:
			d := rad * 0.8
			p.Line(cx-d, cy-d, cx+d, cy+d, 2, col)
			p.Line(cx-d, cy+d, cx+d, cy-d, 2, col)
		case GutterWarning:
			p.Polyline([]gfx.Point{{X: cx, Y: cy - rad}, {X: cx + rad, Y: cy + rad*0.8}, {X: cx - rad, Y: cy + rad*0.8}, {X: cx, Y: cy - rad}}, 1.5, col)
		default:
			p.StrokeCircle(cx, cy, rad, 1.5, col)
		}
	}
}

// gutterClick handles a press in the marker column.
func (c *CodeEditor) gutterClick(e *PointerEvent) bool {
	mx := c.markerX()
	if !c.MarkerColumn || e.Pos.X < mx || e.Pos.X >= mx+c.markerW() {
		return false
	}
	_, oy := c.origin()
	ln, ok := c.rowAt(e.Pos.Y - oy)
	if !ok || c.OnGutterClick == nil {
		return e.Button == window.ButtonLeft
	}
	c.OnGutterClick(ln, e.Button)
	return true
}

// --- tips ---

// codeHiddenTips is the most tips of hidden diagnostics one tooltip
// lists.
const codeHiddenTips = 5

// hiddenTips returns the tips of the errors, warnings and notes that a
// closed fold hides after the shown line ln, each after its line number,
// the most severe first; with more than it lists, "+" and their number
// last. It returns none when no hidden mark has a tip.
func (c *CodeEditor) hiddenTips(ln int) []string {
	lo, hi, ok := c.hiddenBy(ln)
	if !ok {
		return nil
	}
	var tips []string
	total, said := 0, 0
	for k := range codeDiagKinds {
		for _, s := range c.markSets {
			in := s.diagsIn(k, lo, hi)
			total += len(in)
			for _, i := range in {
				if len(tips) == codeHiddenTips {
					break
				}
				m := &s.marks[i]
				if m.m.Tip == "" {
					continue
				}
				said++
				if tip := strconv.Itoa(c.buf.LineOf(m.off)+1) + ": " + m.m.Tip; !slices.Contains(tips, tip) {
					tips = append(tips, tip)
				}
			}
		}
	}
	if len(tips) > 0 && total > said {
		tips = append(tips, "+"+strconv.Itoa(total-said))
	}
	return tips
}

// tipAt returns the tips of the marks or decorations at p, in the
// editor's coordinates.
func (c *CodeEditor) tipAt(p gfx.Point) string {
	if c.Theme() == nil {
		return ""
	}
	_, oy := c.origin()
	ln, ok := c.rowAt(p.Y - oy)
	if !ok {
		return ""
	}
	var tips []string
	add := func(s string) {
		if s != "" && !slices.Contains(tips, s) {
			tips = append(tips, s)
		}
	}
	ls, le := c.buf.LineStart(ln), c.buf.LineEnd(ln)
	if h, ok := c.hintUnder(p); ok {
		return h.tip
	}
	if p.X < c.gutterW() {
		for _, s := range c.markSets {
			j := sort.Search(len(s.marks), func(i int) bool { return s.marks[i].off >= ls })
			for ; j < len(s.marks) && s.marks[j].off <= le; j++ {
				add(s.marks[j].m.Tip)
			}
		}
		tips = append(tips, c.hiddenTips(ln)...)
	} else {
		if _, ok := c.foldHit(p); ok {
			if hidden := c.hiddenTips(ln); len(hidden) > 0 {
				return strings.Join(hidden, "\n")
			}
		}
		off := c.offsetAt(p)
		for _, s := range c.decoSets {
			s.each(ls, le, func(d *codeDeco) {
				if d.d.WholeLine || (d.start <= off && off < d.end) {
					add(d.d.Tip)
				}
			})
		}
	}
	return strings.Join(tips, "\n")
}

// hoverTip shows the tip under the pointer after it rests, as the
// Root shows Base.Tooltip.
func (c *CodeEditor) hoverTip(p gfx.Point) {
	r := c.root
	if r == nil || c.Tooltip != "" {
		return
	}
	s := ""
	if len(c.markSets) > 0 || len(c.decoSets) > 0 || len(c.hints) > 0 {
		s = c.tipAt(p)
	}
	// No tip over a popup of the editor's, the completion list included.
	// The tip under a press or an opening popup stays away until the
	// pointer has been off it.
	if s != c.tipMuted {
		c.tipMuted = ""
	}
	if s == c.tipMuted || c.comp != nil && c.comp.layer != nil || r.tipHeld(c) {
		s = ""
	}
	mine := r.tipFor == Widget(c)
	if s == c.tipText && (mine || s == "") {
		return
	}
	c.tipText = s
	if mine || s != "" {
		r.hideTooltip()
	}
	if s == "" {
		return
	}
	_, oy := c.origin()
	lh := c.lineH()
	ln, _ := c.rowAt(p.Y - oy)
	ly := oy + c.lineTop(ln)
	wr := c.WindowRect()
	anchor := gfx.Rect{X: wr.X + p.X, Y: wr.Y + ly - 2, H: lh + 4}
	r.tipFor = c
	r.tipTimer = r.After(600*time.Millisecond, func() {
		r.tipTimer = nil
		if r.tipFor != Widget(c) || c.root != r || c.tipText != s || r.tipHeld(c) {
			return
		}
		r.tipLayer = &Layer{Widget: newTooltip(s), Anchor: anchor, passive: true, Owner: c}
		r.Push(r.tipLayer)
	})
}

// --- brackets ---

// codeBracketPair returns the other bracket of b and whether b opens.
func codeBracketPair(b byte) (other byte, opens, ok bool) {
	switch b {
	case '(':
		return ')', true, true
	case '[':
		return ']', true, true
	case '{':
		return '}', true, true
	case ')':
		return '(', false, true
	case ']':
		return '[', false, true
	case '}':
		return '{', false, true
	}
	return 0, false, false
}

// MatchingBracket returns the offsets of the bracket next to the caret,
// one of ()[]{}, and of the bracket that matches it, the opening one
// first. The bracket after the caret is tried before the one before it.
// Brackets of the other kinds are not counted, nor are brackets in
// strings and comments told apart; the match is looked for within a
// megabyte of the caret. ok is false when there is no bracket next to
// the caret or no match for it. Unless NoBracketMatch is set, the
// editor draws a box around both.
func (c *CodeEditor) MatchingBracket() (open, close int, ok bool) {
	c.flush()
	p := c.caret.Offset()
	v := c.buf.Version()
	if b := c.brk; b.valid && b.caret == p && b.ver == v {
		return b.a, b.b, b.ok
	}
	c.brk = codeBracketCache{valid: true, caret: p, ver: v}
	snap := c.buf.Snapshot()
	for _, q := range []int{p, p - 1} {
		if q < 0 || q >= snap.Len() {
			continue
		}
		other, opens, isB := codeBracketPair(snap.ByteAt(q))
		if !isB {
			continue
		}
		if m := codeScanBracket(snap, q, snap.ByteAt(q), other, opens); m >= 0 {
			c.brk.ok = true
			c.brk.a, c.brk.b = min(q, m), max(q, m)
		}
		break
	}
	return c.brk.a, c.brk.b, c.brk.ok
}

// codeScanBracket looks for the bracket that matches the one, self, at
// q: forward for an opening one, backward for a closing one. It
// returns -1 when there is none within codeBracketScan bytes.
func codeScanBracket(snap buffer.Snapshot, q int, self, other byte, forward bool) int {
	depth := 0
	if forward {
		pos := q + 1
		for ch := range snap.Chunks(pos, q+1+codeBracketScan) {
			for i, b := range ch {
				switch b {
				case self:
					depth++
				case other:
					if depth == 0 {
						return pos + i
					}
					depth--
				}
			}
			pos += len(ch)
		}
		return -1
	}
	end := q
	for ch := range snap.ChunksBackward(max(0, q-codeBracketScan), q) {
		start := end - len(ch)
		for i := len(ch) - 1; i >= 0; i-- {
			switch ch[i] {
			case self:
				depth++
			case other:
				if depth == 0 {
					return start + i
				}
				depth--
			}
		}
		end = start
	}
	return -1
}

// paintBracket draws the box around a matched bracket at off on line
// ln, laid out as row, whose top is y.
func (c *CodeEditor) paintBracket(p *Painter, row *codeRow, ln, off int, ox, y float64) {
	x0, x1 := c.spanX(row, ln, off, off+1)
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	if x1-x0 < 1 {
		return
	}
	lh := c.lineH()
	r := gfx.Rect{X: ox + x0, Y: y + 1, W: x1 - x0, H: lh - 2}
	p.Fill(r, p.Theme.Text.WithAlpha(22))
	p.StrokeRound(r, 2, 1, p.Theme.TextMuted.WithAlpha(170))
}

// --- go to line ---

// GoToLine puts the caret at the start of line (zero-based, clamped to
// the text) and scrolls the line to the middle of the view.
func (c *CodeEditor) GoToLine(line int) { c.goTo(line, 0) }

// goTo puts the caret on line at column col, counted in characters,
// and centres the line.
func (c *CodeEditor) goTo(line, col int) {
	c.flush()
	line = max(0, min(line, c.buf.LineCount()-1))
	off := c.buf.LineStart(line)
	if col > 0 {
		off = c.buf.Snapshot().OffsetUnits(buffer.Pos{Line: line, Col: col}, buffer.Runes)
	}
	c.buf.Seal()
	c.caret.Set(off)
	c.anchor.Set(off)
	c.hasPrefer = false
	c.showCaret()
	c.checkCompletions()
	if c.Theme() != nil && !c.rect.Empty() {
		lh := c.lineH()
		c.ScrollTo(gfx.Point{X: c.s.off.X, Y: c.lineTop(line) + lh/2 + c.pad() - c.rect.H/2})
	}
	c.sync(true)
	c.resetBlink()
	c.selMoved()
}

// ShowGoToLine opens a small field at the top of the editor that asks
// for a line number, as the gutter shows it, or line:column; Enter goes
// there (GoToLine), Escape or a click elsewhere closes the field. Its
// name and placeholder are the Root's Strings.GoToLine and
// GoToLinePlaceholder. Bind it to a key or menu item of the
// application's (Ctrl+G in many editors, where a FindBar does not use
// it for the next match). It does nothing while the editor is not in a
// Root or the field is already open.
func (c *CodeEditor) ShowGoToLine() {
	r := c.root
	if r == nil || c.goClose != nil {
		return
	}
	str := r.Strings()
	f := NewTextField("")
	f.Label = str.GoToLine
	f.Placeholder = str.GoToLinePlaceholder
	f.MinW = 220
	f.Filter = func(ch rune) bool { return ch >= '0' && ch <= '9' || ch == ':' }
	f.OnSubmit = func(s string) {
		ln, col, ok := codeParseGoTo(s)
		if !ok || c.goClose == nil {
			return
		}
		c.goClose()
		c.goTo(ln-1, col-1)
	}
	wr := c.WindowRect()
	anchor := gfx.Rect{X: wr.X + wr.W/2, Y: wr.Y + 4, W: 1, H: 1}
	c.goClose = r.showPopover(c, f, anchor, window.PopupBelow, func() { c.goClose = nil })
}

// codeParseGoTo parses "line" or "line:column", both from 1.
func codeParseGoTo(s string) (line, col int, ok bool) {
	ls, cs, hasCol := strings.Cut(strings.TrimSpace(s), ":")
	line, err := strconv.Atoi(ls)
	if err != nil || line < 1 {
		return 0, 0, false
	}
	col = 1
	if hasCol && cs != "" {
		col, err = strconv.Atoi(cs)
		if err != nil || col < 1 {
			return 0, 0, false
		}
	}
	return line, col, true
}
