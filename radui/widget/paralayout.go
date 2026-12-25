package widget

import (
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/bidi"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// paraLayout is an editor's text laid out one paragraph (line of
// source text) at a time. Paragraphs are shaped separately and cached
// by their text, so an edit reshapes only the paragraph it touches, and
// painting draws only the paragraphs in view. Offsets and coordinates
// are those of the whole text, as with one text.Layout.
type paraLayout struct {
	Text          string
	Width, Height float64
	paras         []paraBox

	lines []text.Line // whole-text lines, built on first use
	refs  []lineRef
}

type paraBox struct {
	paraEntry
	start int // byte offset of the paragraph in Text
	y     float64
	// x shifts the paragraph right: a rich paragraph's start-side
	// indent when it runs left to right (richPara.indent), and in an
	// unwrapped text the white space that ends a right-to-left one.
	x float64
}

// paraEntry is one paragraph laid out: plain, or styled by a
// TextStyler (rich, with its wavy marks).
type paraEntry struct {
	lay   *text.Layout
	rich  *text.RichLayout
	marks []wavyMark
}

type lineRef struct{ para, k int }

// paraCache keeps paragraph layouts between edits.
type paraCache struct {
	face *text.Face
	o    text.Options
	m    map[string]paraEntry
	// neutral says which paragraphs with no strong character to take
	// a direction from are laid out right to left, for an editor in a
	// right-to-left layout. Other paragraphs take their direction from
	// their text (first strong character, rule P2).
	neutral    neutralDir
	cacheNeutr neutralDir // neutral when m was filled
}

// neutralDir is the direction of paragraphs with no strong character.
type neutralDir uint8

const (
	// neutralLTR lays them out left to right, as bidi.Auto does (rule
	// P3 with a left-to-right default).
	neutralLTR neutralDir = iota
	// neutralRTLEmpty lays out only empty paragraphs right to left, so
	// their caret is at the right; numbers and other text with no
	// letters stay left to right ("-5", "12 34"), as HTML's dir=auto
	// does. For one-line fields, which mostly hold values.
	neutralRTLEmpty
	// neutralRTLAll lays out every such paragraph right to left (empty
	// lines, numbers), as Qt's QTextEdit does in a right-to-left
	// document. For running text (TextArea).
	neutralRTLAll
)

// rtl reports whether paragraph para, laid out with direction Auto,
// is laid out right to left instead of by bidi.Auto's default.
func (d neutralDir) rtl(para string) bool {
	switch d {
	case neutralRTLEmpty:
		return para == ""
	case neutralRTLAll:
		return !hasStrong(para)
	}
	return false
}

// hasStrong reports whether s has a strongly directional character
// (bidi class L, R or AL), which an Auto paragraph takes its direction
// from. As rule P2 says, characters between an isolate initiator (LRI,
// RLI, FSI) and its matching PDI do not count.
func hasStrong(s string) bool {
	depth := 0
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		if r < 0x80 {
			if depth == 0 && r|0x20 >= 'a' && r|0x20 <= 'z' {
				return true
			}
			continue
		}
		switch r {
		case '\u2066', '\u2067', '\u2068': // LRI, RLI, FSI
			depth++
			continue
		case '\u2069': // PDI
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 {
			continue
		}
		switch bidi.LookupClass(r) {
		case bidi.L, bidi.R, bidi.AL:
			return true
		}
	}
	return false
}

// paraStyle styles paragraphs for paraCache.layout: styles returns the
// styles of paragraph i (nil for plain), faceFor the bold and italic
// faces.
type paraStyle struct {
	styles  func(i int, para string) []TextStyle
	faceFor func(bold, italic bool) *text.Face
	// rich, if set, gives paragraph i its own spans, indent and
	// spacing instead (RichEditor); nil from it means plain.
	rich func(i int, para string) *richPara
}

// richPara is one paragraph of rich text for paraCache.layout.
type richPara struct {
	// spans cover the paragraph's text exactly, an inline box (picture)
	// standing for its U+FFFC.
	spans []text.Span
	// key tells apart paragraphs whose text is the same but whose spans
	// differ; layouts are cached by text and key.
	key string
	// indent is the start-side indent and above the extra space above
	// the paragraph (not the first), in logical pixels.
	indent, above float64
	// marks are the wavy underlines, in offsets of the paragraph.
	marks []wavyMark
	// ltr lays the paragraph out left to right, whatever its text and the
	// layout direction are: code and Markdown kept as source.
	ltr bool
}

// richKey encodes a rich paragraph for the cache, apart from every
// plain and styled key (see paraKey): "\x00r", then the indent, then
// the key and the text, each after its length.
func richKey(para string, rp *richPara, fell bool) string {
	b := make([]byte, 0, len(para)+len(rp.key)+32)
	b = append(b, 0, 'r')
	if fell {
		b[1] = 'f'
	}
	if rp.ltr {
		b = append(b, 'l')
	}
	b = strconv.AppendFloat(b, rp.indent, 'g', -1, 64)
	b = append(b, ',')
	b = strconv.AppendInt(b, int64(len(rp.key)), 10)
	b = append(b, ':')
	b = append(b, rp.key...)
	b = strconv.AppendInt(b, int64(len(para)), 10)
	b = append(b, ':')
	b = append(b, para...)
	return string(b)
}

// richSpans returns spans to lay paragraph para out with: the hook's,
// when their text is para's (an inline box's span holding U+FFFC) and
// one of them has a face, so lines have a height; otherwise para in the
// base face f, so offsets always match the editor's text, and fell set.
func richSpans(para string, spans []text.Span, f *text.Face) (_ []text.Span, fell bool) {
	plain := []text.Span{{Text: para, Style: text.Style{Face: f}}}
	n, faced := 0, false
	for _, sp := range spans {
		if n+len(sp.Text) > len(para) || para[n:n+len(sp.Text)] != sp.Text ||
			sp.Style.Inline != nil && sp.Text != text.ObjectReplacement {
			return plain, true
		}
		n += len(sp.Text)
		faced = faced || sp.Style.Face != nil
	}
	if n != len(para) || len(spans) == 0 {
		return plain, len(spans) > 0
	}
	if !faced {
		spans = append([]text.Span(nil), spans...)
		spans[0].Style.Face = f
	}
	return spans, false
}

// layout lays s out, reusing cached paragraphs. Cached layouts are
// dropped when the face or options change, and paragraphs not in s are
// forgotten. st, if not nil, styles the paragraphs.
func (c *paraCache) layout(f *text.Face, s string, o text.Options, st *paraStyle) *paraLayout {
	if c.face != f || c.o != o || c.cacheNeutr != c.neutral {
		c.face, c.o, c.m, c.cacheNeutr = f, o, nil, c.neutral
	}
	old := c.m
	next := make(map[string]paraEntry, len(old)+1)
	pl := &paraLayout{Text: s}
	spacing := o.LineSpacing
	if spacing <= 0 {
		spacing = 1
	}
	start := 0
	for {
		end := strings.IndexByte(s[start:], '\n')
		para := s[start:]
		if end >= 0 {
			para = s[start : start+end]
		}
		var styles []TextStyle
		var rp *richPara
		if st != nil && st.rich != nil {
			rp = st.rich(len(pl.paras), para)
		} else if st != nil {
			styles = st.styles(len(pl.paras), para)
		}
		key := paraKey(para, styles)
		var spans []text.Span
		if rp != nil {
			// The spans are checked before the key is made, so a
			// layout in the base face (spans that do not spell the
			// text) is cached apart from the styled one.
			var fell bool
			spans, fell = richSpans(para, rp.spans, f)
			if fell {
				rp.marks = nil
			}
			key = richKey(para, rp, fell)
		}
		e, ok := next[key]
		if !ok {
			e, ok = old[key]
			if !ok {
				po := o
				if rp != nil && rp.ltr {
					po.Dir = bidi.LeftToRight
				} else if po.Dir == bidi.Auto && c.neutral.rtl(para) {
					po.Dir = bidi.RightToLeft
				}
				if rp != nil {
					if po.MaxWidth > 0 {
						po.MaxWidth = max(1, po.MaxWidth-rp.indent)
					}
					e.rich = text.LayoutRich(spans, po)
					e.lay = e.rich.Layout
					e.marks = rp.marks
				} else if len(styles) > 0 {
					spans, marks := styledSpans(para, styles, f, st.faceFor)
					e.rich = text.LayoutRich(spans, po)
					e.lay, e.marks = e.rich.Layout, marks
				} else {
					e.lay = f.Layout(para, po)
				}
			}
			next[key] = e
		}
		lay := e.lay
		y := 0.0
		if n := len(pl.paras); n > 0 {
			// Space the paragraphs as one layout spaces its lines: the
			// previous paragraph's last baseline, then its descent, the
			// larger line gap of the two lines' faces and this one's
			// ascent, times the line spacing. Stacking paragraph heights
			// instead lost the line gap (and the spacing) between
			// paragraphs, so fonts with a line gap, such as macOS's, put
			// every paragraph after the first too high (#82); taking the
			// base face's gap for styled lines spaced them unlike one
			// rich layout (#103).
			prev := pl.paras[n-1]
			last := prev.lay.Lines[len(prev.lay.Lines)-1]
			first := lay.Lines[0]
			gap := max(last.LineGap, first.LineGap)
			y = prev.y + last.Y + (last.Descent+gap+first.Ascent)*spacing - first.Y
			if rp != nil {
				y += rp.above
			}
		}
		x := 0.0
		if o.MaxWidth <= 0 {
			// The white space at the end of a right-to-left paragraph hangs
			// off its left edge (text.Line.Width leaves it out). At the left
			// of an unwrapped text nothing could scroll there, so the
			// paragraph makes room for it.
			for k := range lay.Lines {
				for _, r := range lay.Lines[k].Runs {
					x = max(x, -(lay.Lines[k].X + r.X))
				}
			}
		}
		if rp != nil && (o.MaxWidth <= 0 || len(lay.Lines) == 0 || !lay.Lines[0].RTL) {
			// A right-to-left paragraph is laid out narrower and set at
			// the right (AlignStart), so its indent is on the right.
			x += rp.indent
		}
		pl.paras = append(pl.paras, paraBox{paraEntry: e, start: start, y: y, x: x})
		pl.Height = y + lay.Height
		pl.Width = max(pl.Width, x+lay.Width)
		if end < 0 {
			break
		}
		start += end + 1
	}
	c.m = next
	return pl
}

// paraAt returns the paragraph holding offset i.
func (l *paraLayout) paraAt(i int) int {
	return max(0, sort.Search(len(l.paras), func(k int) bool { return l.paras[k].start > i })-1)
}

// paraAtY returns the paragraph at height y.
func (l *paraLayout) paraAtY(y float64) int {
	k := sort.Search(len(l.paras), func(k int) bool { return l.paras[k].y+l.paras[k].lay.Height > y })
	return min(k, len(l.paras)-1)
}

// Caret is text.Layout.Caret for the whole text.
func (l *paraLayout) Caret(i int) (x, top, bottom float64) {
	p := l.paras[l.paraAt(i)]
	x, top, bottom = p.lay.Caret(min(i-p.start, len(p.lay.Text)))
	return x + p.x, top + p.y, bottom + p.y
}

// Index is text.Layout.Index for the whole text.
func (l *paraLayout) Index(x, y float64) int {
	p := l.paras[l.paraAtY(y)]
	return p.start + p.lay.Index(x-p.x, y-p.y)
}

// ClusterAt is text.Layout.ClusterAt for the whole text.
func (l *paraLayout) ClusterAt(x, y float64) (start, end int, ok bool) {
	p := l.paras[l.paraAtY(y)]
	start, end, ok = p.lay.ClusterAt(x-p.x, y-p.y)
	return p.start + start, p.start + end, ok
}

// line returns paragraph p's line k in whole-text terms: offsets and
// baseline shifted, and the paragraph's line break counted in its last
// line, as one text.Layout would.
func (l *paraLayout) line(p, k int) text.Line {
	b := l.paras[p]
	ln := b.lay.Lines[k]
	ln.Start += b.start
	ln.End += b.start
	ln.Y += b.y
	ln.X += b.x
	if k == len(b.lay.Lines)-1 && p < len(l.paras)-1 {
		ln.End++ // the '\n'
	}
	return ln
}

// Lines returns every line of the text, as text.Layout.Lines.
func (l *paraLayout) Lines() []text.Line {
	if l.lines == nil {
		for p, b := range l.paras {
			for k := range b.lay.Lines {
				l.lines = append(l.lines, l.line(p, k))
				l.refs = append(l.refs, lineRef{p, k})
			}
		}
	}
	return l.lines
}

// LineCarets is text.Layout.LineCarets for a line of Lines.
func (l *paraLayout) LineCarets(k int) []float64 {
	l.Lines()
	r := l.refs[k]
	b := l.paras[r.para]
	cs := b.lay.LineCarets(r.k)
	if b.x != 0 {
		cs = append([]float64(nil), cs...)
		for i := range cs {
			cs[i] += b.x
		}
	}
	return cs
}

// LineEnd is text.Layout.LineEnd for a line of Lines.
func (l *paraLayout) LineEnd(k int) int {
	l.Lines()
	r := l.refs[k]
	return l.paras[r.para].start + l.paras[r.para].lay.LineEnd(r.k)
}

// lineAt returns the line holding offset i: the first whose end is
// past i, or the last line.
func (l *paraLayout) lineAt(i int) text.Line {
	p := l.paraAt(i)
	n := len(l.paras[p].lay.Lines)
	for k := 0; k < n; k++ {
		ln := l.line(p, k)
		if i < ln.End || ln.End == len(l.Text) {
			return ln
		}
	}
	return l.line(p, n-1)
}

// visible calls fn for the paragraphs that meet the band [top, bottom)
// of layout coordinates.
func (l *paraLayout) visible(top, bottom float64, fn func(p int)) {
	for p := l.paraAtY(top); p < len(l.paras) && l.paras[p].y < bottom; p++ {
		fn(p)
	}
}

// draw paints the paragraphs in the band [top, bottom) with the
// layout's top left at (x, y). drawRich, if not nil, draws a rich
// paragraph's text at (x, y) in place of DrawRich; start is the
// paragraph's offset.
func (l *paraLayout) draw(pt *Painter, x, y float64, c gfx.Color, top, bottom float64, drawRich func(rich *text.RichLayout, x, y float64, start int)) {
	l.visible(top, bottom, func(p int) {
		b := l.paras[p]
		if b.rich != nil {
			if drawRich != nil {
				drawRich(b.rich, x+b.x, y+b.y, b.start)
			} else {
				pt.Text.DrawRich(pt.Canvas, b.rich, x+b.x, y+b.y, c)
			}
			l.drawWavy(pt, x+b.x, y, p)
		} else {
			pt.DrawLayout(b.lay, x+b.x, y+b.y, c)
		}
	})
}
