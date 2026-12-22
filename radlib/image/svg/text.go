package svg

import (
	"math"
	"strings"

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
	hidden      bool // display: none or failed conditions: counted, not drawn
	path        bool // a <textPath>
}

// textPiece is one run of character data.
type textPiece struct {
	el       int
	runes    []rune
	preserve bool // xml:space="preserve"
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
}

// collectText gathers e's characters and elements.
func (c *conv) collectText(e *Element, s *cascade.Style) *textDoc {
	d := &textDoc{}
	d.els = append(d.els, textEl{e: e, s: s, parent: -1})
	var walk func(idx int, preserve bool)
	walk = func(idx int, preserve bool) {
		el := d.els[idx].e
		for _, ct := range el.Content {
			if ct.Child == nil {
				if ct.Text != "" {
					d.pieces = append(d.pieces, textPiece{el: idx, runes: []rune(ct.Text), preserve: preserve})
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
			if !c.spend() {
				return
			}
			cs := c.st.style(ch, d.els[idx].s)
			hidden := d.els[idx].hidden || ident(cs, "display") == "none" || !c.conditionsPass(ch)
			d.els = append(d.els, textEl{e: ch, s: cs, parent: idx, first: len(d.pieces), hidden: hidden, path: ch.Name == "textPath"})
			ci := len(d.els) - 1
			walk(ci, xmlSpace(ch, preserve))
			d.els[ci].last = len(d.pieces)
		}
	}
	walk(0, xmlSpace(e, inheritedSpace(e)))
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

// xmlSpace reads xml:space, defaulting to the enclosing value.
func xmlSpace(e *Element, def bool) bool {
	v, ok := e.Attrib(XMLNS, "space")
	if !ok {
		return def
	}
	return strings.TrimSpace(v) == "preserve"
}

// inheritedSpace is the xml:space value from e's ancestors.
func inheritedSpace(e *Element) bool {
	for p := e.parent; p != nil; p = p.parent {
		if v, ok := p.Attrib(XMLNS, "space"); ok {
			return strings.TrimSpace(v) == "preserve"
		}
	}
	return false
}

// whiteSpace applies the xml:space rules across the pieces, as Chrome
// and resvg do: tabs and line breaks become spaces; with the default
// value, runs of spaces collapse to one, across element boundaries too,
// and a leading and a trailing space are removed. Preserved text keeps
// its spaces.
func (d *textDoc) whiteSpace() {
	prevSpace := true // at the start, a default space is dropped
	lastP, lastI := -1, -1
	for pi := range d.pieces {
		p := &d.pieces[pi]
		out := p.runes[:0]
		for _, r := range p.runes {
			switch r {
			case '\r', '\n', '\t':
				r = ' '
			}
			if r == ' ' && prevSpace && !p.preserve {
				continue
			}
			out = append(out, r)
			prevSpace = r == ' '
			lastP, lastI = pi, len(out)-1
		}
		p.runes = out
	}
	if lastP >= 0 {
		p := &d.pieces[lastP]
		if !p.preserve && p.runes[lastI] == ' ' {
			p.runes = append(p.runes[:lastI], p.runes[lastI+1:]...)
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
	last := 0.0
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
				vs := c.lengthList(el.e, l.name, el.s, l.ax)
				for i := 0; i < len(vs) && i < count; i++ {
					l.dst[el.start+i] = vs[i]
				}
			}
		}
		if v, ok := el.e.attr("rotate"); ok {
			if rs, ok := parseNumbers(v); ok && len(rs) > 0 {
				for i := 0; i < count; i++ {
					if i < len(rs) {
						last = rs[i]
					}
					d.rotate[el.start+i] = last
				}
			}
		}
	}
}

// lengthList reads a list of lengths; an invalid list is ignored.
func (c *conv) lengthList(e *Element, name string, s *cascade.Style, ax axis) []float64 {
	v, ok := e.attr(name)
	if !ok {
		return nil
	}
	var out []float64
	for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || isXMLSpace(r) }) {
		l, ok := c.attrLength(f, s, ax)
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
}

// chunks splits the visible characters into chunks and spans.
func (c *conv) chunks(d *textDoc, styles []*spanStyle) []*textChunk {
	var out []*textChunk
	pos, drawn := 0, 0
	for _, p := range d.pieces {
		st := styles[p.el]
		if st == nil {
			pos += len(p.runes)
			if !d.els[p.el].hidden && d.inh[p.el].inPath {
				// textPath characters, laid out in the next slice, count.
				drawn += len(p.runes)
			}
			continue
		}
		newSpan := true
		for _, r := range p.runes {
			if !math.IsNaN(d.x[pos]) || !math.IsNaN(d.y[pos]) || len(out) == 0 {
				out = append(out, &textChunk{x: d.x[pos], y: d.y[pos], anchor: st.anchor})
				newSpan = true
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
	if c.opts.Fonts == nil || isVertical(e, s) {
		return
	}
	d := c.collectText(e, s)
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
		// Characters of a textPath and its content are counted but not
		// drawn for now.
		if !el.hidden && !d.inh[i].inPath {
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

// isVertical reports vertical writing modes, which are not supported:
// such text is left out.
func isVertical(e *Element, s *cascade.Style) bool {
	for p := e; p != nil; p = p.parent {
		if v, ok := p.attr("writing-mode"); ok {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "tb", "tb-rl", "vertical-rl", "vertical-lr", "sideways-rl", "sideways-lr":
				return true
			case "inherit":
				continue
			}
			return false
		}
	}
	return strings.HasPrefix(ident(s, "writing-mode"), "vertical") || strings.HasPrefix(ident(s, "writing-mode"), "sideways")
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
