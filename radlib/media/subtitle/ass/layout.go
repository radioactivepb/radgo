package ass

import (
	"math"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/shape"
	"git.radon.win/radon/radgo/radlib/unicode/bidi"
)

// This file follows the text layout in libass' ass_render.c and ass_shaper.c
// (ISC licence, see NOTICE).

// glyph is a character, or a drawing, of an event. A character that a font
// draws as several glyphs has the others in next.
type glyph struct {
	look
	r      rune
	skip   bool
	space  bool // at the end of a line: takes no room
	run    bool // begins a new look
	rotate bool // lies on its side, in a font for vertical text
	brk    uint8

	isDrawing bool
	drawing   string
	drawScale int32
	pbo       float64

	file   *fontFile
	id     sfnt.GlyphID
	script string
	group  int // what is shaped together

	shape    *shapeOutline
	zoom     dvec // from the outline to the screen
	off      dvec
	box      rect
	pos      vec
	shift    vec // from the point that it turns around
	offset   vec
	advance  vec
	cluster  vec // the advances of all glyphs of the character
	asc      int32
	desc     int32
	fix      float64
	spacing6 int32
	clear0   uint8 // transparency without the fade, of the letters
	clear1   uint8 // and of those not sung yet
	fade     int32

	effect      effect
	effectTime  int32
	effectSkip  int32
	effectReset bool

	next *glyph
}

const (
	softBreak = 1
	hardBreak = 2

	drawingRune = 0xfffc
)

type textLine struct{ asc, desc float64 }

type box struct{ x0, y0, x1, y1 float64 }

// layout is an event's text on its way to the screen.
type layout struct {
	*state
	g      []glyph
	lines  []textLine
	levels []uint8
	order  []int // by place on the line, which character

	whole     bool // the base direction comes from the text
	height    float64
	borderTop float64
	borderBot float64
	borderW   float64
}

// reset sets what \r resets to a style.
func (s *state) reset(st *style) {
	s.style = st
	s.look = look{
		font: s.font, size: st.size, c: st.c,
		shadowX: st.shadow, shadowY: st.shadow, frz: st.angle,
		scaleX: st.scaleX, scaleY: st.scaleY,
		border: st.border, borderX: st.outline, borderY: st.outline,
		spacing: st.spacing, italic: st.italic, bold: st.bold,
		underline: st.underline, strikeout: st.strikeout,
	}
	s.family, s.encoding = st.font, st.encoding
	s.pickFont()
}

// read turns an event's text into glyphs.
func (l *layout) read(text string, limit int) {
	s := l.state
	if i := strings.IndexByte(text, 0); i >= 0 {
		text = text[:i]
	}
	lastEnd := strings.LastIndexByte(text, '}')
	for p := 0; p < len(text) && len(l.g) < limit; {
		var g glyph
		switch {
		case text[p] == '{' && p < lastEnd:
			q := p + strings.IndexByte(text[p:], '}')
			s.tags(text[p+1:q], 1, 0)
			p = q + 1
			continue
		case s.drawing > 0:
			q := p
			if text[q] == '{' {
				q++
			}
			if i := strings.IndexByte(text[q:], '{'); i >= 0 {
				q += i
			} else {
				q = len(text)
			}
			g.isDrawing, g.drawing = true, text[p:q]
			g.drawScale, g.pbo = s.drawing, s.pbo
			g.r = drawingRune
			p = q
		default:
			var n int
			g.r, n = nextRune(text[p:], s.wrap)
			p += n
		}
		g.look = s.look
		g.fade = s.fade
		g.clear0, g.clear1 = uint8(s.c[0]), uint8(s.c[1])
		for i, c := range g.c {
			g.c[i] = faded(c, s.fade)
		}
		g.effect, g.effectTime, g.effectSkip, g.effectReset = s.effect, s.effectTime, s.effectSkip, s.effectReset
		s.effect, s.effectTime, s.effectSkip, s.effectReset = noEffect, 0, 0, false
		// Letters are sized by the picture's height in both directions.
		g.size = math.Abs(s.size * s.screen.y)
		g.rotate = s.font.vertical && g.r >= 0x2f1 && !g.isDrawing
		g.fix = 1
		if !g.isDrawing {
			g.spacing6 = d6(s.spacing * s.screen.x / s.r.par * s.scaleX)
			g.fix = fontSize / g.size
			g.scaleX *= g.size / fontSize
			g.scaleY *= g.size / fontSize
		}
		l.g = append(l.g, g)
	}
}

// nextRune reads a character or an escape.
func nextRune(s string, wrap int32) (rune, int) {
	if s[0] == '\t' {
		return ' ', 1
	}
	if s[0] == '\\' && len(s) > 1 {
		switch s[1] {
		case 'N':
			return '\n', 2
		case 'n':
			if wrap == 2 {
				return '\n', 2
			}
			return ' ', 2
		case 'h':
			return 0xa0, 2
		case '{', '}':
			return rune(s[1]), 2
		}
	}
	return utf8.DecodeRuneInString(s)
}

// split marks where the look changes.
func (l *layout) split() {
	last := noEffect
	for i := range l.g {
		g := &l.g[i]
		if i == 0 {
			g.run = true
		} else {
			p := &l.g[i-1]
			g.run = g.effectTime != 0 || g.effect != noEffect && g.effect != last ||
				g.isDrawing || p.isDrawing || g.look != p.look
		}
		if g.effect != noEffect || i == 0 {
			last = g.effect
		}
	}
}

// ignorable are the characters that a font shaper hides.
func ignorable(r rune) bool {
	switch r >> 8 {
	case 0:
		return r == 0xad
	case 3:
		return r == 0x34f
	case 6:
		return r == 0x61c
	case 0x17:
		return r == 0x17b4 || r == 0x17b5
	case 0x18:
		return r >= 0x180b && r <= 0x180e
	case 0x20:
		return r >= 0x200b && r <= 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2060 && r <= 0x206f
	case 0xfe:
		return r >= 0xfe00 && r <= 0xfe0f || r == 0xfeff
	case 0xff:
		return r >= 0xfff0 && r <= 0xfff8
	case 0x1d1:
		return r >= 0x1d173 && r <= 0x1d17a
	}
	return r >= 0xe0000 && r <= 0xe0fff
}

// groups finds the scripts and fonts of the text and what to shape together.
func (l *layout) groups() {
	common := func(s string) bool { return s == "Zyyy" || s == "Zinh" }
	last, back := "", false
	for i := range l.g {
		g := &l.g[i]
		g.script = "Latn"
		if g.r >= 0x80 || g.r|0x20 < 'a' || g.r|0x20 > 'z' {
			g.script = shape.ScriptOf(g.r)
		}
		if !common(g.script) {
			last = g.script
		} else if last != "" && last != "Zzzz" {
			g.script = last
		} else {
			back = true
		}
	}
	last = ""
	for i := len(l.g) - 1; i >= 0 && back; i-- {
		if g := &l.g[i]; !common(g.script) {
			last = g.script
		} else if last != "" && last != "Zzzz" {
			g.script = last
		}
	}
	n := 0
	for i := range l.g {
		g := &l.g[i]
		g.skip = ignorable(g.r)
		if !g.isDrawing && !g.skip && len(g.font.fonts) > 0 {
			fg := l.r.glyph(g.font, g.r)
			g.file, g.id = g.font.fonts[fg.font], fg.id
		}
		if i > 0 {
			p := &l.g[i-1]
			switch {
			case p.font != g.font || !g.skip && p.file != g.file || p.script != g.script ||
				g.run || !l.whole && g.spacing != 0 || p.rotate != g.rotate:
				n++
			case g.skip:
				g.file = p.file
			}
		} else if g.skip && len(g.font.fonts) > 0 {
			g.file = g.font.fonts[0]
		}
		g.group = n
	}
}

// embed finds the direction of every character.
func (l *layout) embed() {
	n := len(l.g)
	l.levels = append(l.levels[:0], make([]uint8, n)...)
	l.order = l.order[:0]
	plain := !l.whole
	for i := range l.g {
		l.order = append(l.order, i)
		if r := l.g[i].r; r >= 0x590 && r != drawingRune {
			plain = false
		}
	}
	if plain {
		return
	}
	dir := bidi.LeftToRight
	if l.whole {
		dir = bidi.Auto
	}
	// Each look is a text of its own, unless the base direction is the
	// text's: then it is all one, as far as the line goes.
	var b strings.Builder
	start := 0
	for i := range l.g {
		r := l.g[i].r
		if bidi.LookupClass(r) == bidi.ON {
			// A neutral that isn't a bracket: VSFilter knows no pairs of
			// them, and scripts are written for that.
			b.WriteByte('!')
		} else {
			b.WriteRune(r)
		}
		if r != '\n' && i != n-1 && (l.whole || !l.g[i+1].run && l.g[i].spacing == 0) {
			continue
		}
		res := bidi.Resolve(b.String(), dir)
		for j := range min(res.Len(), i+1-start) {
			l.levels[start+j] = res.Level(j)
		}
		b.Reset()
		start = i + 1
	}
}

// reorder puts the characters of each line in the order they are seen in.
func (l *layout) reorder() {
	n := len(l.g)
	start := 0
	for i := range l.g {
		if i != n-1 && l.g[i+1].brk == 0 && (l.whole || !l.g[i+1].run && l.g[i].spacing == 0) {
			continue
		}
		lv := l.levels[start : i+1]
		ord := l.order[start : i+1]
		start = i + 1
		hi, lo, base := uint8(0), uint8(255), uint8(0)
		for _, v := range lv {
			hi, lo = max(hi, v), min(lo, v|1)
		}
		if hi == 0 {
			continue
		}
		if l.whole {
			base = l.paragraph(i)
		}
		for j := len(lv) - 1; j >= 0; j-- {
			if !trailing(l.g[ord[j]].r) {
				break
			}
			lv[j] = base
		}
		for v := hi; v >= max(lo, 1); v-- {
			for j := 0; j < len(lv); j++ {
				if lv[j] < v {
					continue
				}
				k := j
				for k < len(lv) && lv[k] >= v {
					k++
				}
				for a, b := j, k-1; a < b; a, b = a+1, b-1 {
					ord[a], ord[b] = ord[b], ord[a]
				}
				j = k
			}
		}
	}
}

// trailing reports whether r goes to the end of the line with the white space
// there, as rule L1 of Unicode's bidirectional algorithm has it.
func trailing(r rune) bool {
	switch bidi.LookupClass(r) {
	case bidi.WS, bidi.S, bidi.B, bidi.BN, bidi.LRE, bidi.RLE, bidi.LRO, bidi.RLO, bidi.PDF,
		bidi.LRI, bidi.RLI, bidi.FSI, bidi.PDI:
		return true
	}
	return false
}

// paragraph is the base direction around the character i: that of the first
// letter that has one.
func (l *layout) paragraph(i int) uint8 {
	for i > 0 && l.g[i-1].r != '\n' {
		i--
	}
	for ; i < len(l.g) && l.g[i].r != '\n'; i++ {
		switch bidi.LookupClass(l.g[i].r) {
		case bidi.L:
			return 0
		case bidi.R, bidi.AL:
			return 1
		}
	}
	return 0
}

// languages are those a script is typical for. Fonts have other shapes for
// some.
var languages = map[string]string{
	"Arab": "ar", "Armn": "hy", "Beng": "bn", "Cyrl": "ru", "Deva": "hi",
	"Geor": "ka", "Grek": "el", "Gujr": "gu", "Guru": "pa", "Hang": "ko",
	"Hebr": "he", "Hira": "ja", "Kana": "ja", "Knda": "kn", "Laoo": "lo",
	"Latn": "en", "Mlym": "ml", "Mong": "mn", "Orya": "or", "Syrc": "syr",
	"Taml": "ta", "Telu": "te", "Thai": "th", "Tibt": "bo", "Ethi": "am",
	"Khmr": "km", "Mymr": "my", "Sinh": "si", "Thaa": "dv", "Nkoo": "nko",
}

// shapeText picks the glyphs.
func (l *layout) shapeText() {
	n := len(l.g)
	text := l.r.runes[:0]
	for i := range l.g {
		text = append(text, l.g[i].r)
		l.g[i].skip = true
	}
	l.r.runes = text
	joiner := func(i int) bool { return text[i] == 0x200c || text[i] == 0x200d }
	for i := 0; i < n; i++ {
		g := &l.g[i]
		if g.isDrawing {
			g.skip = false
			continue
		}
		from := i
		for i < n-1 && l.g[i+1].group == g.group && l.levels[i+1] == l.levels[from] {
			i++
		}
		if g.file == nil {
			continue
		}
		opt := shape.Options{Direction: shape.LTR, Script: g.script, Language: l.sc.language, WorkLeft: &l.r.shapeWork}
		if l.levels[from]&1 != 0 {
			opt.Direction = shape.RTL
		}
		if opt.Language == "" {
			opt.Language = languages[g.script]
		}
		if !l.sc.kerning {
			opt.Features = append(opt.Features, shape.Feature{Tag: "kern"})
		}
		if g.spacing != 0 {
			opt.Features = append(opt.Features, shape.Feature{Tag: "liga"}, shape.Feature{Tag: "clig"})
		}
		if g.font.vertical {
			opt.Features = append(opt.Features, shape.Feature{Tag: "vert", Value: 1}, shape.Feature{Tag: "vkna", Value: 1})
		}
		if l.whole {
			opt.PreContext, opt.PostContext = text[:from], text[i+1:]
		} else {
			if from > 0 && !g.run && joiner(from-1) {
				opt.PreContext = text[from-1 : from]
			}
			if i < n-1 && !l.g[i+1].run && joiner(i+1) {
				opt.PostContext = text[i+1 : i+2]
			}
		}
		k := g.file.scale
		var last, tail *glyph
		for _, sg := range shape.Shape(g.file.shape, text[from:i+1], &opt) {
			root := &l.g[from+sg.Cluster]
			p := root
			if root.skip {
				root.skip = false
			} else {
				if root != last {
					// Glyphs of a character follow each other. If they
					// don't, this is rare.
					for tail = root; tail.next != nil; {
						tail = tail.next
					}
				}
				c := *tail
				tail.next = &c
				p = &c
			}
			last, tail = root, p
			p.id = sg.ID
			adv := float64(sg.XAdvance) * k
			if p.rotate {
				adv = float64(p.file.vertAdvance(sg.ID))
			} else if w := g.file.sf.AdvanceWidth(sg.ID); adv != 0 {
				adv += g.file.width(int(w)) - float64(w)*k
			}
			p.offset = vec{round(float64(sg.XOffset) * k * p.scaleX), round(-float64(sg.YOffset) * k * p.scaleY)}
			p.advance = vec{round(adv * p.scaleX), round(-float64(sg.YAdvance) * k * p.scaleY)}
			root.cluster.x += p.advance.x
			root.cluster.y += p.advance.y
		}
	}
}

// outlines finds the outline of every glyph and its size.
func (l *layout) outlines() {
	for i := range l.g {
		for g := &l.g[i]; g != nil; g = g.next {
			l.outline(g)
		}
		g := &l.g[i]
		// Slanted letters reach into the upright ones after them.
		if i > 0 && l.g[i-1].italic != 0 && g.italic == 0 {
			b := i - 1
			for b > 0 && l.g[b].box.x1 == l.g[b].box.x0 && l.g[b].italic != 0 {
				b--
			}
			if o := &l.g[b]; o.box.x1 > o.cluster.x {
				o.cluster.x = o.box.x1
			}
		}
		g.cluster.x += g.spacing6
	}
}

func (l *layout) outline(g *glyph) {
	var asc, desc float64
	switch {
	case g.isDrawing:
		g.shape = l.r.drawing(g.drawing)
		if g.shape == nil {
			return
		}
		w := 0.0
		if n := (g.drawScale - 1) & 31; n < 31 {
			w = 1 / float64(int32(1)<<n)
		}
		g.zoom = dvec{g.scaleX * w * l.screen.x / l.r.par, g.scaleY * w * l.screen.y}
		desc = math.Trunc(64 * g.pbo)
		asc = float64(g.shape.asc) - desc
		g.off.y = -asc * g.zoom.y
	case g.file != nil:
		flags := g.font.flags(g.file)
		if g.underline {
			flags |= glyphUnderline
		}
		if g.strikeout {
			flags |= glyphStrike
		}
		if g.rotate {
			flags |= glyphRotate
		}
		g.shape = l.r.letter(g.file, g.id, flags)
		g.zoom = dvec{g.scaleX, g.scaleY}
		asc, desc = float64(g.file.asc), float64(g.file.desc)
	default:
		return
	}
	b := g.shape.box
	g.box = rect{
		round(float64(b.x0)*g.zoom.x + g.off.x), round(float64(b.y0)*g.zoom.y + g.off.y),
		round(float64(b.x1)*g.zoom.x + g.off.x), round(float64(b.y1)*g.zoom.y + g.off.y),
	}
	if g.isDrawing {
		g.advance = vec{round(float64(g.shape.advance) * g.zoom.x), 0}
		g.cluster = g.advance
	}
	g.asc, g.desc = round(asc*g.zoom.y), round(desc*g.zoom.y)
}

// pens places the glyphs on one endless line.
func (l *layout) pens() {
	var pen vec
	for i := range l.g {
		p := pen
		for g := &l.g[i]; g != nil; g = g.next {
			g.pos = p
			p.x += g.advance.x
			p.y += g.advance.y
		}
		pen.x += l.g[i].cluster.x
		pen.y += l.g[i].cluster.y
	}
}

// wrapText breaks the lines that are wider than width.
func (l *layout) wrapText(width float64) {
	g := l.g
	lines := 1
	start, space := 0, -1
	for i := range g {
		kind, at := uint8(0), -1
		if g[i].r == '\n' {
			kind, at = hardBreak, i
		} else if g[i].r != ' ' && l.wrap != 2 && space >= 0 &&
			fromD6(g[i].box.x1+g[i].pos.x-g[start].box.x0-g[start].pos.x) >= width {
			kind, at = softBreak, space
		}
		if g[i].r == ' ' {
			space = i
		}
		if at >= 0 && at+1 < len(g) {
			g[at+1].brk = kind
			space = -1
			start = at + 1
			lines++
		}
	}
	if l.wrap != 1 {
		for n := 0; n < 256 && l.balance(); n++ {
		}
	}
	l.trim()
	l.measure(lines)
	l.linePens()
}

// balance moves words from the end of a line to the next where that makes
// the two more alike.
func (l *layout) balance() bool {
	g := l.g
	changed := false
	lastLetter := func(from, to int) int {
		for to--; to > from && g[to].r == ' '; to-- {
		}
		return to
	}
	span := func(a, b int) float64 { return fromD6(g[b].box.x1 + g[b].pos.x - g[a].box.x0 - g[a].pos.x) }
	s1, s2, s3 := -1, -1, 0
	for i := 0; i <= len(g); i++ {
		if i < len(g) && g[i].brk == 0 {
			continue
		}
		s1, s2, s3 = s2, s3, i
		if s1 < 0 || s2 >= len(g) || g[s2].brk != softBreak {
			continue
		}
		e1 := lastLetter(s1, s2)
		w := e1
		for w > s1 && g[w].r != ' ' {
			w--
		}
		n1 := w
		for n1 > s1 && g[n1].r == ' ' {
			n1--
		}
		if g[w].r == ' ' {
			w++
		}
		if w == s1 {
			continue
		}
		e2 := lastLetter(s2, s3)
		if math.Abs(span(s1, n1)-span(w, e2)) < math.Abs(span(s1, e1)-span(s2, e2)) {
			g[w].brk, g[s2].brk = softBreak, 0
			s2 = w
			changed = true
		}
	}
	return changed
}

// trim takes the white space around line breaks out.
func (l *layout) trim() {
	g := l.g
	drop := func(i int) { g[i].skip, g[i].space = true, true }
	white := func(i int) bool { return (g[i].r == ' ' || g[i].r == '\n') && g[i].brk == 0 }
	for i := len(g) - 1; i > 0 && white(i); i-- {
		drop(i)
	}
	i := 0
	for ; i < len(g) && white(i); i++ {
		drop(i)
	}
	if i < len(g) {
		g[i].run = true
	}
	for i := 0; i < len(g); i++ {
		if g[i].brk == 0 {
			continue
		}
		for j := i - 1; j > 0 && white(j); j-- {
			drop(j)
		}
		j := i
		if g[i].r == ' ' || g[i].r == '\n' {
			drop(i)
			for j++; j < len(g) && white(j); j++ {
				drop(j)
			}
			i = j - 1
		}
		if j < len(g) {
			g[j].run = true
		}
	}
}

// measure finds the height of the lines.
func (l *layout) measure(lines int) {
	l.lines = l.lines[:0]
	l.height, l.borderW = 0, 0
	var asc, desc int32
	var bx, by float64
	scale, blank := 0.5/64, true
	end := func() {
		ln := textLine{scale * float64(asc), scale * float64(desc)}
		l.lines = append(l.lines, ln)
		l.height += ln.asc + ln.desc
		l.borderBot = math.Trunc(l.edge.y*by + 0.5)
		if len(l.lines) == 1 {
			l.borderTop = l.borderBot
		}
		l.borderW = max(l.borderW, math.Trunc(l.edge.x*bx+0.5))
	}
	for i := range l.g {
		g := &l.g[i]
		if g.brk != 0 {
			end()
			asc, desc, bx, by = 0, 0, 0, 0
			scale, blank = 0.5/64, true
		}
		// White space counts only on a line with nothing else.
		if blank && !g.space {
			blank = false
			asc, desc, bx, by = 0, 0, 0, 0
		} else if !blank && g.space {
			continue
		}
		asc, desc = max(asc, g.asc), max(desc, g.desc)
		bx, by = max(bx, g.borderX), max(by, g.borderY)
		if g.r != '\n' {
			scale = 1.0 / 64
		}
	}
	end()
}

// linePens moves the glyphs to their lines.
func (l *layout) linePens() {
	g := l.g
	i := 0
	for i < len(g)-1 && g[i].skip {
		i++
	}
	x, y := -g[i].pos.x, 0.0
	line := 0
	for i := 0; i < len(g); i++ {
		if g[i].brk != 0 {
			for i < len(g)-1 && g[i].skip && g[i].r != '\n' {
				i++
			}
			y += l.lines[line].desc + l.lines[line+1].asc
			line++
			x = -g[i].pos.x
		}
		g[i].pos.x += x
		g[i].pos.y += d6(y)
	}
}

// sing works out which letters are sung at this time. effectTime becomes
// the place where the sweep has got to.
func (l *layout) sing() {
	g := l.g
	var timing, skip int32
	kind := noEffect
	start := -1
	reset := false
	now := int64(l.now)
	for i := 0; i <= len(g); i++ {
		if i < len(g) && !g[i].run {
			if g[i].effectReset {
				reset, skip = true, 0
			}
			skip += g[i].effectSkip
			continue
		}
		from := start
		start = i
		if from < 0 {
			continue
		}
		s := &g[from]
		if s.effect != noEffect {
			kind = s.effect
		}
		if kind == noEffect {
			continue
		}
		if s.effectReset {
			timing = 0
		}
		t0 := int64(timing) + int64(s.effectSkip)
		t1 := t0 + int64(s.effectTime)
		timing = skip
		if !reset {
			timing += int32(t1)
		}
		skip, reset = 0, false
		if kind != karaokeFill {
			t1 = t0
		}
		l.moves(t0, max(t1, t0))
		const far = 100000000
		x := int32(far)
		switch {
		case now < t0:
			x = -far
		case now < t1:
			a, b := from, i-1
			for a < b && g[a].skip {
				a++
			}
			for a < b && g[b].skip {
				b--
			}
			x0, x1 := g[a].pos.x, g[b].pos.x+g[b].advance.x
			k := float64(now-t0) / float64(t1-t0)
			if z := math.Mod(s.frz, 360); z > 90 && z < 270 {
				// Upside down: sweep from the right.
				k = 1 - k
				for j := from; j < i; j++ {
					for p := &g[j]; p != nil; p = p.next {
						p.c[0], p.c[1] = p.c[1], p.c[0]
					}
				}
			}
			x = x0 + round(float64(x1-x0)*k)
		}
		for j := from; j < i; j++ {
			for p := &g[j]; p != nil; p = p.next {
				p.effect, p.effectTime = kind, x-g[j].pos.x
			}
		}
	}
}

// visual places the glyphs in the order they are seen in.
func (l *layout) visual() {
	var pen vec
	line := 0
	for i, o := range l.order {
		if l.g[i].brk != 0 {
			pen.x = 0
			pen.y += d6(l.lines[line].desc) + d6(l.lines[line+1].asc)
			line++
		}
		g := &l.g[o]
		if g.skip {
			continue
		}
		p := pen
		pen.x += g.cluster.x
		pen.y += g.cluster.y
		for ; g != nil; g = g.next {
			g.pos = vec{g.offset.x + p.x, g.offset.y + p.y}
			p.x += g.advance.x
			p.y += g.advance.y
		}
	}
}

// alignLines moves the lines left and right within width.
func (l *layout) alignLines(width float64) {
	g := l.g
	h := l.align & 3
	just := int32(0)
	if l.scroll == scrollLeft || l.scroll == scrollRight {
		just, h = h, 1
	}
	each := func(f func(from, to int, w float64)) {
		w, from := 0.0, 0
		for i := 0; i <= len(g); i++ {
			if i == len(g) || g[i].brk != 0 {
				f(from, i, w)
				w, from = 0, i
			}
			if i < len(g) && !g[i].skip && g[i].r != '\n' && g[i].r != 0 {
				w += fromD6(g[i].cluster.x)
			}
		}
	}
	widest := 0.0
	each(func(_, _ int, w float64) { widest = max(widest, w) })
	each(func(from, to int, w float64) {
		x := 0.0
		switch {
		case h == 1 && just == 3:
			x = widest - w
		case h == 1 && just == 2:
			x = (widest - w) / 2
		case h == 3:
			x = width - w
		case h == 2:
			x = (width - w) / 2
		}
		dx := d6(x)
		for i := from; i < to; i++ {
			for p := &g[i]; p != nil; p = p.next {
				p.pos.x += dx
			}
		}
	})
}

// bounds is the box that the text is placed and turned by.
func (l *layout) bounds() box {
	b := box{32000, -l.lines[0].asc, -32000, 0}
	b.y1 = b.y0 + l.height
	for i := range l.g {
		if g := &l.g[i]; !g.skip {
			x := fromD6(g.pos.x)
			b.x0, b.x1 = min(b.x0, x), max(b.x1, x+fromD6(g.cluster.x))
		}
	}
	return b
}

// shear moves letters up and down for \fay.
func (l *layout) shear() {
	y := int32(0)
	for i, o := range l.order {
		if l.g[i].brk != 0 || l.g[i].run {
			y = 0
		}
		g := &l.g[o]
		if g.scaleX == 0 || g.scaleY == 0 {
			g.skip = true
		}
		if g.skip {
			continue
		}
		for p := g; p != nil; p = p.next {
			p.pos.y += y
		}
		y = toInt(float64(y) + g.fay/g.scaleX*g.scaleY*float64(g.cluster.x))
	}
}

// basePoint is the point of the box that is placed at the event's position.
func (l *layout) basePoint(b box) (x, y float64) {
	switch l.align & 3 {
	case 1:
		x = b.x0
	case 2:
		x = (b.x0 + b.x1) / 2
	case 3:
		x = b.x1
	}
	switch l.align & 12 {
	case alignTop:
		y = b.y0
	case alignMiddle:
		y = (b.y0 + b.y1) / 2
	case 0:
		y = b.y1
	}
	return x, y
}
