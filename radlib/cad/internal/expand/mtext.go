package expand

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// MText is multiline text with formatting codes.
type MText struct {
	Style     drawing.Style
	TextStyle string
	// Value is the text with its formatting codes, \U+XXXX among them, in
	// UTF-8.
	Value string
	// M maps the text's own coordinates, x along the lines and y up with
	// the insertion point at the origin, to those of the holder.
	M Matrix
	// Height is the height of the letters, in the text's own coordinates
	// as all lengths here. Zero means that of the text style.
	Height float64
	// Width is where lines break; 0 for only where the text says so.
	Width float64
	// Attach is where the insertion point is: 1 to 3 top left, centre and
	// right, 4 to 6 middle, 7 to 9 bottom.
	Attach int
	// Spacing is the line spacing factor (0 means 1). With Exact, tall
	// letters do not push lines apart.
	Spacing float64
	Exact   bool
	// Drawn is the height the text took in the program that saved it, or
	// 0 when not known. It tells how many lines there are.
	Drawn float64
}

// lineAdvance is the distance of two baselines at spacing 1, in text
// heights.
const lineAdvance = 5.0 / 3

// look is how a stretch of the text is formatted.
type look struct {
	height, width, oblique float64
	aci                    int // 0 for the text's own colour
	color                  drawing.Color
	hasColor, shx          bool
	align                  byte // 'l', 'c', 'r', or 0 for that of the attachment
}

type glyph struct {
	r    rune // '\n' ends a line
	look int32
}

// layout returns one Text for each line that shows something, in the
// text's own coordinates. ok is false when there are more than limit.
//
// Where lines wrap depends on the font, which is not at hand: the letters
// are taken to be as wide as Arial's, or a little wider for AutoCAD's
// stroke fonts. If the drawn height is known, the lines are wrapped to
// give it.
func (t *MText) layout(s Style, limit int) (out []*drawing.Text, ok bool) {
	h := t.Height
	if !(h > 0) {
		h = s.Height
	}
	first := look{height: h, width: s.Width, oblique: s.Oblique, shx: s.SHX}
	if !(first.width > 0) {
		first.width = 1
	}
	gs, looks := parse(t.Value, first)
	spacing := t.Spacing
	if !(spacing > 0) {
		spacing = 1
	}
	stretch := 1.0
	if t.Drawn > 0 && t.Width > 0 && h > 0 && evenHeight(looks) {
		// The height drawn is that of the first line, the steps, and a
		// part of a step for what hangs below the last line.
		if n := math.Round((t.Drawn/h-1)/(lineAdvance*spacing)) + 1; n >= 1 && n < 1e6 {
			stretch = t.stretch(gs, looks, int(n))
		}
	}

	col, row := 0, 0
	if t.Attach >= 1 && t.Attach <= 9 {
		col, row = (t.Attach-1)%3, (t.Attach-1)/3
	}
	var y, total float64
	n := 0
	t.wrap(gs, looks, stretch, func(from, to int) {
		lh := lineHeight(gs[from:to], looks, h)
		if n == 0 {
			y = -lh
		} else if t.Exact {
			y -= lineAdvance * spacing * h
		} else {
			y -= lineAdvance * spacing * lh
		}
		n++
		if len(out) > limit {
			return
		}
		if e := t.line(gs[from:to], looks, col, y); e != nil {
			out = append(out, e)
		}
	})
	total = -y
	if len(out) > limit {
		return nil, false
	}
	for _, e := range out {
		switch row {
		case 1:
			e.Insert.Y += total / 2
		case 2:
			e.Insert.Y += total
		}
		e.Align = e.Insert
	}
	return out, true
}

// line returns the Text of a line with its baseline at y, or nil when it
// shows nothing.
func (t *MText) line(gs []glyph, looks []look, col int, y float64) *drawing.Text {
	var b strings.Builder
	at := -1
	for i, g := range gs {
		if at < 0 && !unicode.IsSpace(g.r) {
			at = i
		}
		if g.r == '\u00a0' {
			g.r = ' '
		}
		b.WriteRune(g.r)
	}
	if at < 0 {
		return nil
	}
	l := looks[gs[at].look]
	e := &drawing.Text{Style: t.Style, TextStyle: t.TextStyle, Height: l.height, Oblique: l.oblique, Insert: drawing.Point{Y: y}}
	if l.width != 1 {
		e.WidthScale = l.width
	}
	switch {
	case l.hasColor:
		e.ACI, e.Color, e.TrueColor = drawing.NearestACI(l.color), l.color, true
	case l.aci != 0:
		e.ACI, e.Color, e.TrueColor = l.aci, drawing.Color{}, false
		if l.aci > 0 && l.aci < 256 {
			e.Color = drawing.ACIColor(l.aci)
		}
	}
	align := col
	if i := strings.IndexByte("lcr", l.align); l.align != 0 && i >= 0 && i != col && t.Width > 0 {
		// The box spans Width; the insertion point is at col of it.
		align = i
		e.Insert.X = t.Width * float64(i-col) / 2
	}
	e.HAlign = drawing.HAlign(align) // 0, 1 and 2: left, centre, right
	e.Value = b.String()
	if align != 0 {
		e.Value = strings.TrimLeftFunc(e.Value, unicode.IsSpace)
	}
	e.Value = strings.TrimRightFunc(e.Value, unicode.IsSpace)
	return e
}

func lineHeight(gs []glyph, looks []look, h float64) float64 {
	top := 0.0
	for _, g := range gs {
		if g.r != '\n' {
			top = math.Max(top, looks[g.look].height)
		}
	}
	if top == 0 {
		top = h
		if len(gs) > 0 {
			top = looks[gs[0].look].height
		}
	}
	return top
}

func evenHeight(looks []look) bool {
	for _, l := range looks {
		if l.height != looks[0].height {
			return false
		}
	}
	return true
}

// stretch finds the factor nearest to 1 on the letters' widths that wraps
// the text into n lines, or 1 if there is none.
func (t *MText) stretch(gs []glyph, looks []look, n int) float64 {
	for i := 0; i <= 10; i++ {
		for _, f := range [2]float64{1 + float64(i)*0.05, 1 - float64(i)*0.05} {
			lines := 0
			t.wrap(gs, looks, f, func(_, _ int) { lines++ })
			if lines == n {
				return f
			}
		}
	}
	return 1
}

// wrap calls f with the range of glyphs of each line, without the line
// break and the spaces it wrapped at.
func (t *MText) wrap(gs []glyph, looks []look, stretch float64, f func(from, to int)) {
	from, space := 0, -1 // start of the line, its last space
	var x, afterSpace float64
	for i := 0; i < len(gs); i++ {
		g := gs[i]
		if g.r == '\n' {
			f(from, i)
			from, space, x, afterSpace = i+1, -1, 0, 0
			continue
		}
		l := &looks[g.look]
		w := advance(g.r, l.shx) * l.height * l.width * stretch
		x += w
		afterSpace += w
		if g.r == ' ' {
			space, afterSpace = i, 0
			continue
		}
		if t.Width <= 0 || x <= t.Width*(1+1e-9) {
			continue
		}
		switch {
		case space > from:
			f(from, space)
			from, x = space+1, afterSpace
			space = -1
		case ideograph(g.r) && i > from:
			f(from, i)
			from, x, afterSpace = i, w, w
		}
	}
	f(from, len(gs))
}

// ideograph reports whether r is of a script that breaks lines between
// any two letters.
func ideograph(r rune) bool {
	return r >= 0x2E80 && (r <= 0x9FFF || r >= 0xF900 && r <= 0xFAFF || r >= 0xFF00 && r <= 0xFF60 || r >= 0x20000 && r <= 0x3FFFF)
}

// arial is the advance of the characters from space to ~ in thousandths
// of the font size, the same in Arial and Helvetica.
var arial = [...]uint16{
	278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
	556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584,
}

// advance returns the width of a character in text heights: capitals are
// 0.716 of the font size high.
func advance(r rune, shx bool) float64 {
	w := 556.0
	switch {
	case shx && ideograph(r):
		return 1.2
	case r >= ' ' && int(r-' ') < len(arial):
		w = float64(arial[r-' '])
	case r == '\u00a0':
		w = 278
	case ideograph(r) || r >= 0xAC00 && r <= 0xD7A3:
		w = 1000
	}
	if shx {
		w *= 1.2
	}
	return w / 716
}

// parse splits the text from its formatting codes.
func parse(s string, first look) ([]glyph, []look) {
	looks := []look{first}
	cur := first
	var stack []look
	const maxStack = 1024
	semicolon := strings.LastIndexByte(s, ';')
	deeper := 0 // braces open beyond maxStack
	gs := make([]glyph, 0, len(s))
	put := func(r rune) {
		if looks[len(looks)-1] != cur {
			looks = append(looks, cur)
		}
		gs = append(gs, glyph{r, int32(len(looks) - 1)})
	}
	for i := 0; i < len(s); {
		switch c := s[i]; c {
		case '{':
			if len(stack) < maxStack {
				stack = append(stack, cur)
			} else {
				deeper++
			}
			i++
		case '}':
			if deeper > 0 {
				deeper--
			} else if n := len(stack); n > 0 {
				align := cur.align // of the paragraph, not of the group
				cur, stack = stack[n-1], stack[:n-1]
				cur.align = align
			}
			i++
		case '\\':
			i++
			if i == len(s) {
				put('\\')
				break
			}
			c = s[i]
			i++
			switch c {
			case 'P', 'N', 'X':
				put('\n')
			case '~':
				put('\u00a0')
			case '\\', '{', '}':
				put(rune(c))
			case 'L', 'l', 'O', 'o', 'K', 'k':
			case 'M':
				if r, ok := multibyte(s[i:]); ok {
					put(r)
					i += len("+nXXXX")
				}
			case 'U':
				r, n := UnicodeEscape(s[i-2:])
				if n == 0 {
					put('\\')
					i--
					break
				}
				if r >= ' ' {
					put(r)
				}
				i += n - 2
			case 'S':
				i += stacked(s[i:], gs, put)
			case 'A', 'C', 'c', 'F', 'f', 'H', 'p', 'Q', 'T', 'W':
				if i > semicolon {
					break // no value: leave out the letter only
				}
				end := strings.IndexByte(s[i:], ';')
				cur.set(c, s[i:i+end])
				i += end + 1
			default: // not a code
				put('\\')
				i--
			}
		case '^':
			// A control character: ^J is a line feed, ^I a tab.
			i++
			if i == len(s) {
				put('^')
				break
			}
			switch c := s[i]; {
			case c == 'J':
				put('\n')
			case c == 'I':
				put(' ')
			case c == ' ':
				put('^')
			case c == 'M':
			default:
				put('^')
				continue
			}
			i++
		case '\n':
			put('\n')
			i++
		case '\t':
			put(' ')
			i++
		default:
			r, n := utf8.DecodeRuneInString(s[i:])
			if r >= ' ' {
				put(r)
			}
			i += n
		}
	}
	return gs, looks
}

// set takes the formatting code c with its value.
func (l *look) set(c byte, v string) {
	number := func() (f float64, relative, ok bool) {
		v = strings.TrimSpace(v)
		n := strings.TrimRight(v, "xX")
		f, err := strconv.ParseFloat(n, 64)
		return f, len(n) < len(v), err == nil && finite(f)
	}
	scale := func(old float64) float64 {
		f, relative, ok := number()
		if relative {
			f *= old
		}
		if !ok || !(f > 0) || !finite(f) {
			return old
		}
		return f
	}
	switch c {
	case 'H':
		l.height = scale(l.height)
	case 'W':
		l.width = scale(l.width)
	case 'Q':
		if f, _, ok := number(); ok && math.Abs(f) < 90 {
			l.oblique = f
		}
	case 'C':
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < 0 || n > 256 {
			return
		}
		if n == 0 {
			n = drawing.ACIByBlock
		}
		l.aci, l.hasColor = n, false
	case 'c':
		// The red byte is the lowest.
		if n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 32); err == nil {
			l.color, l.hasColor = drawing.Color{R: uint8(n), G: uint8(n >> 8), B: uint8(n >> 16)}, true
		}
	case 'F', 'f':
		name, _, _ := strings.Cut(v, "|")
		name, _, _ = strings.Cut(name, ",")
		l.shx = c == 'F' || strings.HasSuffix(strings.ToLower(name), ".shx")
	case 'p':
		for _, f := range strings.Split(v, ",") {
			f = strings.TrimLeft(f, "x")
			if len(f) == 2 && f[0] == 'q' {
				l.align = 0
				if strings.IndexByte("lcr", f[1]) >= 0 {
					l.align = f[1]
				}
			}
		}
	}
}

// multibyte decodes the \M+nXXXX form of a character, given what follows
// the M.
func multibyte(s string) (rune, bool) {
	if len(s) < 6 || s[0] != '+' {
		return 0, false
	}
	names := map[byte]string{'1': "shift_jis", '2': "big5", '3': "euc-kr", '5': "gbk"}
	name := names[s[1]]
	n, err := strconv.ParseUint(s[2:6], 16, 16)
	if name == "" || err != nil {
		return 0, false
	}
	b := []byte{byte(n >> 8), byte(n)}
	if b[0] == 0 {
		b = b[1:]
	}
	rs := []rune(textenc.Lookup(name).DecodeString(b))
	if len(rs) != 1 || rs[0] < ' ' {
		return 0, false
	}
	return rs[0], true
}

// stacked puts a fraction or a tolerance, "1/2;" after \S, on the line as
// 1/2, and returns how much of s it took. The parts are divided by /, #
// or, for two lines without a bar, ^, which becomes a space.
func stacked(s string, before []glyph, put func(rune)) int {
	if n := len(before); n > 0 && len(s) > 0 && s[0] != ' ' && before[n-1].r >= '0' && before[n-1].r <= '9' {
		if !strings.HasPrefix(s, "^") {
			put(' ') // 3 1/2, not 31/2
		}
	}
	divided := false
	above := false // something stands before the divider
	for i := 0; i < len(s); {
		if !divided && s[i] != '^' {
			above = true
		}
		switch c := s[i]; {
		case c == ';':
			return i + 1
		case c == '\\' && i+1 < len(s):
			r, n := utf8.DecodeRuneInString(s[i+1:])
			if r >= ' ' {
				put(r)
			}
			i += 1 + n
		case !divided && (c == '/' || c == '#'):
			divided = true
			put('/')
			i++
		case !divided && c == '^':
			divided = true
			i++
			if i < len(s) && s[i] == ' ' {
				i++
			}
			if above && i < len(s) && s[i] != ';' {
				put(' ')
			}
		default:
			r, n := utf8.DecodeRuneInString(s[i:])
			if r >= ' ' {
				put(r)
			}
			i += n
		}
	}
	return len(s)
}

// UnicodeEscape decodes the \U+XXXX that s begins with, and returns the
// character and its length in s, or 0 if there is none. Two that are the
// halves of a surrogate pair, as written for characters beyond the BMP,
// are one.
func UnicodeEscape(s string) (rune, int) {
	const size = len(`\U+XXXX`)
	unit := func(s string) (rune, bool) {
		if len(s) < size || !strings.HasPrefix(s, `\U+`) {
			return 0, false
		}
		n, err := strconv.ParseUint(s[3:size], 16, 32)
		return rune(n), err == nil
	}
	r, ok := unit(s)
	if !ok {
		return 0, 0
	}
	if r >= 0xD800 && r < 0xDC00 {
		if lo, ok := unit(s[size:]); ok && lo >= 0xDC00 && lo < 0xE000 {
			return 0x10000 + (r-0xD800)<<10 + (lo - 0xDC00), 2 * size
		}
	}
	return r, size
}
