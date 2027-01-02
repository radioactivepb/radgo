package subtitle

import (
	"image/color"
	"math"
	"strconv"
	"strings"
)

// assScript is what the sections before the events of an ASS script say.
type assScript struct {
	title        string
	resX, resY   float64
	wrapStyle    int
	styles       map[string]assStyle
	styleFormat  []string
	eventFormat  []string
	ssa          bool // a [V4 Styles] section: alignment is numbered the old way
	first        assStyle
	haveDefault  bool
	defaultStyle assStyle

	shared *ASSScript
	events int
}

type assStyle struct {
	style               Style
	align               Align
	left, right, bottom int // margins, in the script's pixels
}

// maxStyles bounds the styles of one script.
const maxStyles = 1 << 12

var (
	defaultStyleFormat    = []string{"name", "fontname", "fontsize", "primarycolour", "secondarycolour", "outlinecolour", "backcolour", "bold", "italic", "underline", "strikeout", "scalex", "scaley", "spacing", "angle", "borderstyle", "outline", "shadow", "alignment", "marginl", "marginr", "marginv", "encoding"}
	defaultSSAStyleFormat = []string{"name", "fontname", "fontsize", "primarycolour", "secondarycolour", "tertiarycolour", "backcolour", "bold", "italic", "borderstyle", "outline", "shadow", "alignment", "marginl", "marginr", "marginv", "alphalevel", "encoding"}
	defaultEventFormat    = []string{"layer", "start", "end", "style", "name", "marginl", "marginr", "marginv", "effect", "text"}
)

// ass reads a script and its events.
func (p *parser) ass(text string) *assScript {
	h := &assScript{styles: map[string]assStyle{}, shared: &ASSScript{}}
	section := ""
	var header strings.Builder
	var font fontText
	defer func() {
		font.end(h.shared)
		h.shared.Header = header.String()
	}()
	for text != "" {
		var line string
		line, text, _ = strings.Cut(text, "\n")
		line = strings.TrimLeft(line, " \t\uFEFF")
		if strings.HasPrefix(line, "[") {
			if end := strings.TrimRight(line, " \t"); strings.HasSuffix(end, "]") {
				section = strings.ToLower(end[1 : len(end)-1])
				if section == "v4 styles" {
					h.ssa = true
				}
				if section != "fonts" && section != "graphics" {
					header.WriteString(line)
					header.WriteByte('\n')
				}
				continue
			}
		}
		switch section {
		case "fonts":
			font.line(h.shared, line)
			continue
		case "graphics":
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(line, ";") {
			continue
		}
		if section != "events" || key == "Format" {
			header.WriteString(line)
			header.WriteByte('\n')
		}
		value = strings.TrimLeft(value, " \t")
		switch {
		case section == "events":
			switch key {
			case "Format":
				h.eventFormat = fields(value)
			case "Dialogue":
				c, ok := h.event(value, &p.runsLeft)
				if ok && !p.add(c) {
					return h
				}
			}
		default:
			h.header(section, key, value)
		}
	}
	return h
}

// header reads a line that is not part of the events.
func (h *assScript) header(section, key, value string) {
	switch section {
	case "script info":
		switch key {
		case "Title":
			h.title = strings.TrimSpace(value)
		case "PlayResX":
			h.resX = positive(value)
		case "PlayResY":
			h.resY = positive(value)
		case "WrapStyle":
			h.wrapStyle, _ = strconv.Atoi(strings.TrimSpace(value))
		}
	case "v4+ styles", "v4 styles":
		switch key {
		case "Format":
			h.styleFormat = fields(value)
		case "Style":
			h.addStyle(value)
		}
	}
}

func positive(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || !(v > 0 && v <= 1<<20) {
		return 0
	}
	return v
}

// fontSize returns a font size as Style has it: at most maxSize, which tags
// that enlarge the text step by step would pass otherwise.
func fontSize(v float64) float64 { return min(v, maxSize) }

// maxSize is the largest Style.Size, in heights of the picture.
const maxSize = 16

// size returns the size of the picture that the script's numbers are for.
func (h *assScript) size() (x, y float64) {
	x, y = h.resX, h.resY
	switch {
	case x == 0 && y == 0:
		return 384, 288
	case x == 0:
		return math.Round(y * 4 / 3), y
	case y == 0:
		return x, math.Round(x * 3 / 4)
	}
	return x, y
}

// fields splits a Format line into lower-case names.
func fields(s string) []string {
	f := strings.Split(s, ",")
	if len(f) > 64 {
		f = f[:64]
	}
	for i := range f {
		f[i] = strings.ToLower(strings.TrimSpace(f[i]))
	}
	return f
}

func (h *assScript) addStyle(value string) {
	if len(h.styles) >= maxStyles {
		return
	}
	format := h.styleFormat
	if format == nil {
		if format = defaultStyleFormat; h.ssa {
			format = defaultSSAStyleFormat
		}
	}
	parts := strings.SplitN(value, ",", len(format))
	s := assStyle{align: Bottom}
	name := ""
	_, resY := h.size()
	for i, v := range parts {
		v = strings.TrimSpace(v)
		switch format[i] {
		case "name":
			name = strings.TrimLeft(v, "*")
		case "fontname":
			s.style.Font = strings.TrimPrefix(v, "@")
		case "fontsize":
			s.style.Size = fontSize(positive(v) / resY)
		case "primarycolour":
			s.style.Color = assColor(v)
		case "outlinecolour", "tertiarycolour":
			s.style.Outline = assColor(v)
		case "backcolour":
			s.style.Back = assColor(v)
		case "bold":
			s.style.Bold = v != "0" && v != ""
		case "italic":
			s.style.Italic = v != "0" && v != ""
		case "underline":
			s.style.Underline = v != "0" && v != ""
		case "strikeout":
			s.style.Strike = v != "0" && v != ""
		case "alignment":
			if n, err := strconv.Atoi(v); err == nil {
				if h.ssa {
					s.align = ssaAlign(n)
				} else if n >= 1 && n <= 9 {
					s.align = Align(n)
				}
			}
		case "marginl":
			s.left = margin(v)
		case "marginr":
			s.right = margin(v)
		case "marginv":
			s.bottom = margin(v)
		}
	}
	if len(h.styles) == 0 {
		h.first = s
	}
	if name == "Default" {
		h.defaultStyle, h.haveDefault = s, true
	}
	h.styles[name] = s
}

func margin(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 1<<20 {
		return 0
	}
	return n
}

// ssaAlign turns the alignment of SSA and of the \a tag into the number
// pad's: 1 to 3 at the bottom, 5 to 7 at the top, 9 to 11 in the middle.
func ssaAlign(n int) Align {
	column := n&3 - 1
	if n < 1 || n > 11 || column < 0 {
		return Bottom
	}
	row := 0
	switch {
	case n&4 != 0:
		row = 2
	case n&8 != 0:
		row = 1
	}
	return Align(row*3 + column + 1)
}

// assColor parses "&HAABBGGRR", or the decimal number of old scripts. Alpha
// counts the wrong way round: 0 is opaque.
func assColor(s string) color.NRGBA {
	v, ok := assNumber(s)
	if !ok {
		return color.NRGBA{}
	}
	return nrgba(uint8(v), uint8(v>>8), uint8(v>>16), 255-uint8(v>>24))
}

func assNumber(s string) (uint32, bool) {
	s = strings.Trim(s, " \t")
	if h, ok := strings.CutPrefix(s, "&"); ok {
		h = strings.TrimSuffix(strings.TrimLeft(h, "Hh&"), "&")
		v, err := strconv.ParseUint(h, 16, 32)
		return uint32(v), err == nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	return uint32(v), err == nil && v >= math.MinInt32 && v <= math.MaxUint32
}

// event reads the fields of a Dialogue line.
func (h *assScript) event(value string, budget *int) (Cue, bool) {
	format := h.eventFormat
	if format == nil {
		format = defaultEventFormat
	}
	parts := strings.SplitN(value, ",", len(format))
	if len(parts) != len(format) {
		return Cue{}, false
	}
	var c Cue
	var f assEvent
	ok := 0
	for i, v := range parts {
		switch format[i] {
		case "start":
			if d, good := clock(strings.TrimSpace(v)); good {
				c.Start, ok = d, ok+1
			}
		case "end":
			if d, good := clock(strings.TrimSpace(v)); good {
				c.End, ok = d, ok+1
			}
		default:
			f.set(format[i], v)
		}
	}
	if ok != 2 {
		return Cue{}, false
	}
	h.cue(&c, f, budget)
	c.ASS.ReadOrder = h.events
	h.events++
	return c, true
}

// assEvent is the fields of an event that are not its times.
type assEvent struct {
	style, text         string
	layer               int
	left, right, bottom int
	raw                 ASSEvent
}

func (f *assEvent) set(name, v string) {
	switch name {
	case "layer":
		f.layer, _ = strconv.Atoi(strings.TrimSpace(v))
	case "style":
		f.style = strings.TrimLeft(strings.TrimSpace(v), "*")
		f.raw.Style = strings.TrimSpace(v)
	case "name", "actor":
		f.raw.Name = strings.TrimSpace(v)
	case "effect":
		f.raw.Effect = strings.TrimSpace(v)
	case "marginl":
		f.left = margin(strings.TrimSpace(v))
		f.raw.MarginL = number(v)
	case "marginr":
		f.right = margin(strings.TrimSpace(v))
		f.raw.MarginR = number(v)
	case "marginv":
		f.bottom = margin(strings.TrimSpace(v))
		f.raw.MarginV = number(v)
	case "text":
		f.text = v
	}
}

func (h *assScript) lookup(name string) assStyle {
	if s, ok := h.styles[name]; ok {
		return s
	}
	if h.haveDefault {
		return h.defaultStyle
	}
	if len(h.styles) > 0 {
		return h.first
	}
	return assStyle{align: Bottom}
}

// cue fills c from an event: its style and the override tags in its text.
func (h *assScript) cue(c *Cue, f assEvent, budget *int) {
	base := h.lookup(f.style)
	resX, resY := h.size()
	c.Layer = f.layer
	raw := f.raw
	raw.Script, raw.Layer, raw.Text = h.shared, f.layer, strings.TrimRight(f.text, " \t\r\n")
	c.ASS = &raw
	c.Align = base.align
	pick := func(event, style int, of float64) float64 {
		if event != 0 {
			style = event
		}
		return min(float64(style)/of, 1)
	}
	c.MarginLeft = pick(f.left, base.left, resX)
	c.MarginRight = pick(f.right, base.right, resX)
	c.MarginVertical = pick(f.bottom, base.bottom, resY)

	var b builder
	style := base.style
	aligned := false
	drawing := false
	wrap := h.wrapStyle
	s := f.text
	for s != "" {
		i := strings.IndexAny(s, `{\`)
		if i < 0 {
			if !drawing {
				b.add(s, style)
			}
			break
		}
		if !drawing {
			b.add(s[:i], style)
		}
		s = s[i:]
		if s[0] == '\\' {
			text, n := `\`, 1
			if len(s) > 1 {
				switch s[1] {
				case 'N':
					text, n = "\n", 2
				case 'n':
					// Only wrap style 2 breaks the line here.
					text, n = " ", 2
					if wrap == 2 {
						text = "\n"
					}
				case 'h':
					text, n = "\u00a0", 2
				}
			}
			if !drawing {
				b.add(text, style)
			}
			s = s[n:]
			continue
		}
		end := strings.IndexByte(s, '}')
		if end < 0 {
			if !drawing {
				b.add(s, style)
			}
			break
		}
		block := s[1:end]
		s = s[end+1:]
		for block != "" {
			var tag string
			tag, block = nextTag(block)
			switch {
			case tag == "":
			case strings.HasPrefix(tag, "pos(") || strings.HasPrefix(tag, "move("):
				_, args, _ := strings.Cut(tag, "(")
				a := strings.Split(strings.TrimSuffix(args, ")"), ",")
				if len(a) >= 2 && c.Position == nil {
					x, e1 := strconv.ParseFloat(strings.TrimSpace(a[0]), 64)
					y, e2 := strconv.ParseFloat(strings.TrimSpace(a[1]), 64)
					x, y = x/resX, y/resY
					// Animations start far outside the picture at times.
					if e1 == nil && e2 == nil && x > -8 && x < 8 && y > -8 && y < 8 {
						c.Position = &Point{x, y}
					}
				}
			case strings.HasPrefix(tag, "an"):
				if n, err := strconv.Atoi(tag[2:]); err == nil && n >= 1 && n <= 9 && !aligned {
					c.Align, aligned = Align(n), true
				}
			case strings.HasPrefix(tag, "a") && !strings.HasPrefix(tag, "alpha"):
				if n, err := strconv.Atoi(tag[1:]); err == nil && !aligned {
					c.Align, aligned = ssaAlign(n), true
				}
			case strings.HasPrefix(tag, "fn"):
				if style.Font = strings.TrimPrefix(strings.TrimSpace(tag[2:]), "@"); style.Font == "" || style.Font == "0" {
					style.Font = base.style.Font
				}
			case strings.HasPrefix(tag, "fs"):
				v := tag[2:]
				switch {
				case v == "" || v == "0":
					style.Size = base.style.Size
				case v[0] == '+' || v[0] == '-':
					// \fs+2 makes the font 20% larger.
					if n, err := strconv.ParseFloat(v, 64); err == nil && n > -10 && n < 1000 {
						style.Size = fontSize(style.Size * (1 + n/10))
					}
				default:
					// Not fsc (scale) or fsp (spacing).
					if n := positive(v); n > 0 {
						style.Size = fontSize(n / resY)
					}
				}
			case strings.HasPrefix(tag, "alpha"):
				setAlpha(&style.Color, tag[5:], base.style.Color)
				setAlpha(&style.Outline, tag[5:], base.style.Outline)
				setAlpha(&style.Back, tag[5:], base.style.Back)
			case strings.HasPrefix(tag, "1a"):
				setAlpha(&style.Color, tag[2:], base.style.Color)
			case strings.HasPrefix(tag, "3a"):
				setAlpha(&style.Outline, tag[2:], base.style.Outline)
			case strings.HasPrefix(tag, "4a"):
				setAlpha(&style.Back, tag[2:], base.style.Back)
			case strings.HasPrefix(tag, "c&") || tag == "c":
				setColor(&style.Color, tag[1:], base.style.Color)
			case strings.HasPrefix(tag, "1c"):
				setColor(&style.Color, tag[2:], base.style.Color)
			case strings.HasPrefix(tag, "3c"):
				setColor(&style.Outline, tag[2:], base.style.Outline)
			case strings.HasPrefix(tag, "4c"):
				setColor(&style.Back, tag[2:], base.style.Back)
			case strings.HasPrefix(tag, "r"):
				if name := tag[1:]; name == "" {
					style = base.style
				} else {
					style = h.lookup(name).style
				}
			case tag[0] == 'b' && isValue(tag[1:]):
				// \b1, \b0, or a font weight.
				n, _ := strconv.Atoi(tag[1:])
				style.Bold = n == 1 || n > 500
				if len(tag) == 1 {
					style.Bold = base.style.Bold
				}
			case tag[0] == 'i' && isValue(tag[1:]):
				style.Italic = tag == "i1" || tag == "i" && base.style.Italic
			case tag[0] == 'u' && isValue(tag[1:]):
				style.Underline = tag == "u1" || tag == "u" && base.style.Underline
			case tag[0] == 's' && isValue(tag[1:]):
				style.Strike = tag == "s1" || tag == "s" && base.style.Strike
			case tag[0] == 'p' && isValue(tag[1:]):
				n, _ := strconv.Atoi(tag[1:])
				drawing = n > 0
			case tag[0] == 'q' && isValue(tag[1:]):
				wrap, _ = strconv.Atoi(tag[1:])
			}
		}
	}
	b.finish(c, budget)
}

func isValue(s string) bool { return s == "" || isNumber(s) }

// nextTag cuts the first "\tag" from an override block. The brackets of a
// tag hold commas and, for \t, further tags, which are part of it. What is
// before the first backslash is a comment.
func nextTag(block string) (tag, rest string) {
	i := strings.IndexByte(block, '\\')
	if i < 0 {
		return "", ""
	}
	block = block[i+1:]
	depth := 0
	for j := range len(block) {
		switch block[j] {
		case '(':
			depth++
		case ')':
			depth--
		case '\\':
			if depth <= 0 {
				return strings.TrimRight(block[:j], " \t"), block[j:]
			}
		}
	}
	return strings.TrimRight(block, " \t"), ""
}

// setColor sets the red, green and blue of dst from "&Hbbggrr&"; without a
// value it goes back to the style's.
func setColor(dst *color.NRGBA, s string, base color.NRGBA) {
	v, ok := assNumber(s)
	if !ok {
		*dst = base
		return
	}
	a := dst.A
	if *dst == (color.NRGBA{}) {
		a = 255
	}
	*dst = nrgba(uint8(v), uint8(v>>8), uint8(v>>16), a)
}

// setAlpha sets how see-through dst is, from "&Haa&".
func setAlpha(dst *color.NRGBA, s string, base color.NRGBA) {
	v, ok := assNumber(s)
	if !ok {
		dst.A = base.A
		return
	}
	if *dst == (color.NRGBA{}) {
		*dst = color.NRGBA{255, 255, 255, 255}
	}
	dst.A = 255 - uint8(v)
}
