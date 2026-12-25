package svg

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// Text becomes geometry at Build time: a <text> element turns into a
// Group (with Text set) holding one Path per styled span, plus Paths for
// text decorations. This file collects the characters, applies the
// white space rules and resolves per-character positions and chunks;
// layout.go shapes and places the glyphs.

// textEl is the <text> element or one of its <tspan>, <a> or
// <textPath> descendants.
type textEl struct {
	e      *Element
	s      *cascade.Style
	parent int // index in the element list, -1 for the <text> element
	// first and last are the element's pieces [first, last); start and
	// end its characters, once known.
	first, last int
	start, end  int
	hidden      bool      // display: none, failed conditions or no path: counted, not drawn
	path        bool      // a <textPath>
	flow        *flowPath // a textPath's path
	depth       int       // nesting inside the text element
	// textLength, when the element has one, and whether lengthAdjust
	// is spacingAndGlyphs.
	hasLength  bool
	textLength float64
	glyphsToo  bool
}

// textPiece is one run of character data.
type textPiece struct {
	el       int
	runes    []rune
	preserve bool // its white space stays
}

// textDoc is a collected <text> element.
type textDoc struct {
	els    []textEl
	pieces []textPiece
	n      int // characters
	// Per-character absolute positions (NaN for none), relative shifts
	// and rotations.
	x, y, dx, dy, rotate []float64
	inh                  []textInh
	line                 lineDirection // for the whole element, as in resvg
	// over is set when the raw text is far past the character budget.
	over bool
}

// collectText gathers e's characters and elements.
func (c *conv) collectText(e *Element, s *cascade.Style) *textDoc {
	d := &textDoc{}
	d.els = append(d.els, textEl{e: e, s: s, parent: -1})
	// raw counts the characters before white space handling. Past
	// rawMax the text cannot fit the budget even after collapsing, so
	// collection stops before the copies are made.
	raw, rawMax := 0, math.MaxInt
	if left := *c.textChars; left < (math.MaxInt-1<<16)/4 {
		rawMax = 4*left + 1<<16
	}
	var cases caser
	var walk func(idx int)
	walk = func(idx int) {
		el, preserve := d.els[idx].e, keepsSpaces(d.els[idx].s)
		for _, ct := range el.Content {
			if d.over {
				return
			}
			if ct.Child == nil {
				if ct.Text != "" {
					raw += utf8.RuneCountInString(ct.Text)
					if raw > rawMax {
						d.over = true
						return
					}
					d.pieces = append(d.pieces, textPiece{el: idx, runes: []rune(cases.transform(ct.Text, d.els[idx].s)), preserve: preserve})
				}
				continue
			}
			ch := ct.Child
			if ch.Space != NS {
				continue
			}
			switch ch.Name {
			case "tspan", "a":
			case "textPath":
				// textPath must be a direct child of text.
				if idx != 0 {
					continue
				}
			default:
				continue
			}
			c.spendRepeat(ch)
			if !c.spend() {
				return
			}
			cs := c.st.style(ch, d.els[idx].s)
			hidden := d.els[idx].hidden || ident(cs, "display") == "none" || !c.conditionsPass(ch)
			te := textEl{e: ch, s: cs, parent: idx, first: len(d.pieces), hidden: hidden, path: ch.Name == "textPath", depth: d.els[idx].depth + 1}
			if te.path && !hidden {
				// A textPath without a usable path is skipped with its
				// content, as in resvg.
				fp, ok := c.textPathFlow(te)
				te.flow, te.hidden = fp, !ok
			}
			d.els = append(d.els, te)
			ci := len(d.els) - 1
			walk(ci)
			d.els[ci].last = len(d.pieces)
		}
	}
	walk(0)
	if d.over {
		return d
	}
	d.els[0].last = len(d.pieces)
	d.whiteSpace()

	// Character ranges.
	starts := make([]int, len(d.pieces)+1)
	for i, p := range d.pieces {
		starts[i+1] = starts[i] + len(p.runes)
	}
	d.n = starts[len(d.pieces)]
	for i := range d.els {
		d.els[i].start, d.els[i].end = starts[d.els[i].first], starts[d.els[i].last]
	}
	return d
}

// keepsSpaces reports whether an element's text keeps its white space:
// xml:space="preserve", or white-space.
func keepsSpaces(s *cascade.Style) bool {
	switch ident(s, "white-space-collapse") {
	case "preserve", "preserve-spaces", "break-spaces":
		return true
	}
	return false
}

// A caser applies text-transform to the text of an element after another.
type caser struct {
	inWord bool
}

func (cr *caser) transform(text string, s *cascade.Style) string {
	how := ""
	for _, v := range s.Value("text-transform") {
		if v.Type == css.Ident {
			switch h := strings.ToLower(v.Value); h {
			case "uppercase", "lowercase", "capitalize":
				how = h
			}
		}
	}
	switch how {
	case "uppercase":
		text = strings.ReplaceAll(strings.ToUpper(text), "\u00df", "SS")
	case "lowercase":
		text = strings.ToLower(text)
	}
	if how != "capitalize" {
		if text != "" {
			r, _ := utf8.DecodeLastRuneInString(text)
			cr.inWord = inWord(r)
		}
		return text
	}
	return strings.Map(func(r rune) rune {
		was := cr.inWord
		cr.inWord = inWord(r)
		if !was {
			return unicode.ToTitle(r)
		}
		return r
	}, text)
}

func inWord(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r) || r == '\'' || r == '\u2019'
}

// whiteSpace applies the xml:space rules as resvg does (matching
// Chrome): tabs and line breaks become spaces, and with the default
// value runs of spaces collapse to one inside each run of character
// data. Across runs, a space at the end of one and the start of the
// next is kept once: the later one is dropped when the next run is
// nested deeper, else the earlier one. The text's leading and trailing
// spaces are dropped.
func (d *textDoc) whiteSpace() {
	for i := range d.pieces {
		p := &d.pieces[i]
		out := p.runes[:0]
		prev := rune(0)
		for _, r := range p.runes {
			switch r {
			case '\r', '\n', '\t':
				r = ' '
			}
			if !p.preserve && r == ' ' && prev == ' ' {
				continue
			}
			prev = r
			out = append(out, r)
		}
		p.runes = out
	}
	ps := d.pieces
	if len(ps) == 1 {
		p := &ps[0]
		if !p.preserve {
			if len(p.runes) > 0 && p.runes[0] == ' ' {
				p.runes = p.runes[1:]
			}
			if n := len(p.runes); n > 0 && p.runes[n-1] == ' ' {
				p.runes = p.runes[:n-1]
			}
		}
		return
	}
	depth := func(p *textPiece) int { return d.els[p.el].depth }
	first := func(p *textPiece) rune {
		if len(p.runes) == 0 {
			return 0
		}
		return p.runes[0]
	}
	last := func(p *textPiece) rune {
		if len(p.runes) == 0 {
			return 0
		}
		return p.runes[len(p.runes)-1]
	}
	dropFirst := func(p *textPiece) { p.runes = p.runes[1:] }
	dropLast := func(p *textPiece) { p.runes = p.runes[:len(p.runes)-1] }
	lastNonEmpty := -1
	for i := 0; i+1 < len(ps); i++ {
		i1 := i
		if len(ps[i1].runes) == 0 && lastNonEmpty >= 0 {
			i1 = lastNonEmpty
		}
		p1, p2 := &ps[i1], &ps[i+1]
		c1, c2, c3, c4 := first(p1), last(p1), first(p2), last(p2)
		if depth(p1) < depth(p2) {
			if c3 == ' ' && !p2.preserve {
				dropFirst(p2)
			}
		} else if c2 == ' ' && c3 == ' ' {
			if !p1.preserve && !p2.preserve {
				dropLast(p1)
			} else if p1.preserve && !p2.preserve {
				dropFirst(p2)
			}
		}
		isFirst, isLast := i == 0, i == len(ps)-2
		if isFirst && c1 == ' ' && !p1.preserve && len(p1.runes) > 0 {
			if first(p1) == ' ' {
				dropFirst(p1)
			}
		}
		// resvg makes this an else of the check above, which keeps the
		// trailing space of two runs that start with one; Chrome drops
		// it.
		if isLast && c4 == ' ' && len(p2.runes) > 0 && !p2.preserve {
			if last(p2) == ' ' {
				dropLast(p2)
			}
		}
		if isLast && c2 == ' ' && len(p1.runes) > 0 && len(p2.runes) == 0 && last(p1) == ' ' {
			dropLast(p1)
		}
		if i1 != lastNonEmpty && hasNonSpace(p1.runes) {
			lastNonEmpty = i1
		}
	}
}

// positions resolves the x, y, dx, dy and rotate lists. Each element's
// list applies to its own characters, descendants included, with the
// innermost element winning; characters are code points.
func (c *conv) positions(d *textDoc) {
	nan := func() []float64 {
		v := make([]float64, d.n)
		for i := range v {
			v[i] = math.NaN()
		}
		return v
	}
	d.x, d.y, d.dx, d.dy = nan(), nan(), nan(), nan()
	d.rotate = make([]float64, d.n)
	for _, el := range d.els {
		count := el.end - el.start
		if count == 0 {
			continue
		}
		if !el.path {
			for _, l := range []struct {
				name string
				ax   axis
				dst  []float64
			}{{"x", axisX, d.x}, {"y", axisY, d.y}, {"dx", axisX, d.dx}, {"dy", axisY, d.dy}} {
				vs := c.lengthList(el.e, l.name, el.s, l.ax, count)
				copy(l.dst[el.start:], vs)
			}
		}
	}
	c.rotations(d)
}

// rotations resolves the rotate lists. An element's list sets its
// characters in order and its last value repeats to the end of the
// element; an inner element wins. Elements are visited innermost
// last-created first, and each character is set once: next skips over
// the characters already set, so deep nesting stays linear.
func (c *conv) rotations(d *textDoc) {
	next := make([]int32, d.n+1)
	for i := range next {
		next[i] = int32(i)
	}
	find := func(i int) int {
		r := i
		for int(next[r]) != r {
			r = int(next[r])
		}
		for int(next[i]) != r {
			n := int(next[i])
			next[i] = int32(r)
			i = n
		}
		return r
	}
	set := func(i int, v float64) {
		if find(i) == i {
			d.rotate[i] = v
			next[i] = int32(i + 1)
		}
	}
	for k := len(d.els) - 1; k >= 0; k-- {
		el := d.els[k]
		count := el.end - el.start
		if count == 0 {
			continue
		}
		v, ok := el.e.attr("rotate")
		if !ok {
			continue
		}
		rs, ok := parseNumbersN(v, count)
		if !ok || len(rs) == 0 {
			continue
		}
		i := 0
		for ; i < len(rs); i++ {
			set(el.start+i, rs[i])
		}
		last := rs[len(rs)-1]
		for j := find(el.start + i); j < el.end; j = find(j) {
			set(j, last)
		}
	}
}

// hasNonSpace reports whether rs holds a rune that is not white space.
func hasNonSpace(rs []rune) bool {
	for _, r := range rs {
		if !unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

// lengthList reads at most limit entries of a list of lengths. The rest
// of the list is not looked at: it has no characters to apply to. A list
// with an invalid entry among those read is ignored.
func (c *conv) lengthList(e *Element, name string, s *cascade.Style, ax axis, limit int) []float64 {
	v, ok := e.attr(name)
	if !ok {
		return nil
	}
	sep := func(r rune) bool { return r == ',' || isXMLSpace(r) }
	var out []float64
	for len(out) < limit {
		v = strings.TrimLeftFunc(v, sep)
		if v == "" {
			break
		}
		f := v
		if i := strings.IndexFunc(v, sep); i >= 0 {
			f = v[:i]
		}
		v = v[len(f):]
		l, ok := c.attrLength(f, s, ax)
		c.listEntries++
		if !ok || math.IsNaN(l) || math.IsInf(l, 0) {
			return nil
		}
		out = append(out, l)
	}
	return out
}

func isXMLSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }

// textSpan is a run of a chunk's characters from one text piece.
type textSpan struct {
	st         *spanStyle
	start, end int // in the chunk's characters
}

// textChunk is a run of characters laid out together: a new chunk
// starts at each character with an absolute x or y.
type textChunk struct {
	x, y   float64 // NaN: continue from the previous chunk
	anchor string
	runes  []rune
	// pos is each character's index for the dx, dy and rotate lists.
	// As in resvg, whose reference images agree with Chrome here, it
	// counts only the characters that are laid out: characters of
	// display: none spans take list entries when the lists are
	// assigned, but not when they are read.
	pos   []int
	spans []textSpan
	// flow is the text path the chunk follows, nil for a straight line.
	flow *flowPath
}

// chunks splits the visible characters into chunks and spans.
func (c *conv) chunks(d *textDoc, styles []*spanStyle) []*textChunk {
	var out []*textChunk
	pos, drawn := 0, 0
	var flow *flowPath // the previous drawn character's text path
	for _, p := range d.pieces {
		st := styles[p.el]
		if st == nil {
			pos += len(p.runes)
			continue
		}
		pf := d.inh[p.el].flow
		newSpan := true
		for _, r := range p.runes {
			// A chunk starts at an absolute position and where a text
			// path starts or ends.
			if !math.IsNaN(d.x[pos]) || !math.IsNaN(d.y[pos]) || len(out) == 0 || pf != flow {
				out = append(out, &textChunk{x: d.x[pos], y: d.y[pos], anchor: st.anchor, flow: pf})
				newSpan = true
				flow = pf
			}
			ch := out[len(out)-1]
			if newSpan {
				ch.spans = append(ch.spans, textSpan{st: st, start: len(ch.runes)})
				newSpan = false
			}
			ch.runes = append(ch.runes, r)
			ch.pos = append(ch.pos, drawn)
			drawn++
			ch.spans[len(ch.spans)-1].end = len(ch.runes)
			pos++
		}
	}
	return out
}

// text resolves a <text> element.
func (c *conv) text(e *Element, s *cascade.Style, out *Group) {
	if c.opts.Fonts == nil {
		return
	}
	d := c.collectText(e, s)
	d.line = writingDirection(s)
	if d.over {
		*c.textChars = 0
		return
	}
	if d.n == 0 {
		return
	}
	if *c.textChars < d.n {
		*c.textChars = 0
		return
	}
	*c.textChars -= d.n
	c.positions(d)
	c.inherit(d)
	styles := make([]*spanStyle, len(d.els))
	for i, el := range d.els {
		if !el.hidden {
			styles[i] = c.spanStyle(d, i)
		}
	}
	chunks := c.chunks(d, styles)
	var all strings.Builder
	for _, p := range d.pieces {
		all.WriteString(string(p.runes))
	}
	g := c.group(e, s)
	g.Text = all.String()
	bbox, ok := c.layoutText(d, chunks, g)
	if !ok || len(g.Children) == 0 && !c.hasFilter(g) {
		delete(c.pending, g)
		return
	}
	if c.bounds == nil {
		c.bounds = map[*Group]gfx.Rect{}
	}
	c.bounds[g] = bbox
	if !c.finish(g) {
		return
	}
	out.Children = append(out.Children, g)
}

// cssIdents lists a value's identifiers in lower case.
func cssIdents(vs []css.Value) []string {
	var out []string
	for _, v := range vs {
		if v.Type == css.Ident {
			out = append(out, strings.ToLower(v.Value))
		}
	}
	return out
}
