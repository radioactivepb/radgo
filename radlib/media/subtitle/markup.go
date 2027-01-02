package subtitle

import (
	"image/color"
	"strings"
)

// builder puts together the text of a cue and the styles of its pieces.
type builder struct {
	text strings.Builder
	runs []struct {
		end   int // in text
		style Style
	}
}

func (b *builder) add(s string, style Style) {
	if s == "" {
		return
	}
	b.text.WriteString(s)
	n := len(b.runs)
	if n > 0 && (b.runs[n-1].style == style || n >= maxCueRuns) {
		b.runs[n-1].end = b.text.Len()
		return
	}
	b.runs = append(b.runs, struct {
		end   int
		style Style
	}{b.text.Len(), style})
}

// finish sets c's Text and Runs, without the blank space at the ends of
// lines and the empty lines at the ends of the text. budget is how many runs
// the file may still have.
func (b *builder) finish(c *Cue, budget *int) {
	all := b.text.String()
	from, to := 0, len(all)
	for from < to && isSpace(all[from]) {
		from++
	}
	for to > from && isSpace(all[to-1]) {
		to--
	}
	if len(all) > 2*(to-from)+256 {
		// Don't hold on to megabytes of blanks for a word.
		all = strings.Clone(all[from:to])
		for i := range b.runs {
			b.runs[i].end = min(max(b.runs[i].end-from, 0), to-from)
		}
		from, to = 0, len(all)
	}
	c.Text = all[from:to]
	styled := false
	for _, r := range b.runs {
		if r.style != (Style{}) {
			styled = true
		}
	}
	if !styled || c.Text == "" || *budget < len(b.runs) {
		return
	}
	start := 0
	var font, own string
	for _, r := range b.runs {
		// A font's name is a part of the file or packet, which must not stay
		// for it.
		if r.style.Font != font {
			font, own = r.style.Font, strings.Clone(r.style.Font)
		}
		r.style.Font = own
		a, z := max(start, from), min(r.end, to)
		start = r.end
		if a < z {
			c.Runs = append(c.Runs, Run{all[a:z], r.style})
		}
	}
	*budget -= len(c.Runs)
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }

// nrgba returns a colour from red, green, blue and alpha, keeping a wholly
// transparent one apart from one that is not set.
func nrgba(r, g, b, a uint8) color.NRGBA {
	if a == 0 {
		return color.NRGBA{255, 255, 255, 0}
	}
	return color.NRGBA{r, g, b, a}
}

var namedColors = map[string]uint32{
	"white": 0xFFFFFF, "silver": 0xC0C0C0, "gray": 0x808080, "grey": 0x808080,
	"black": 0x000000, "red": 0xFF0000, "maroon": 0x800000, "yellow": 0xFFFF00,
	"olive": 0x808000, "lime": 0x00FF00, "green": 0x008000, "aqua": 0x00FFFF,
	"cyan": 0x00FFFF, "teal": 0x008080, "blue": 0x0000FF, "navy": 0x000080,
	"fuchsia": 0xFF00FF, "magenta": 0xFF00FF, "purple": 0x800080, "orange": 0xFFA500,
}

// htmlColor parses a colour as the font tags of SRT files write it: a name,
// or six hexadecimal digits with or without "#".
func htmlColor(s string) (color.NRGBA, bool) {
	if v, ok := namedColors[strings.ToLower(s)]; ok {
		return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}, true
	}
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return color.NRGBA{}, false
	}
	var v uint32
	for i := range len(s) {
		d, ok := hexDigit(s[i])
		if !ok {
			return color.NRGBA{}, false
		}
		v = v<<4 | uint32(d)
	}
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}, true
}

func hexDigit(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// attribute returns the value of name="value" in the inside of a tag.
func attribute(tag, name string) string {
	low := strings.ToLower(tag)
	for from := 0; ; {
		i := strings.Index(low[from:], name)
		if i < 0 {
			return ""
		}
		i += from
		from = i + len(name)
		if i > 0 && !isSpace(tag[i-1]) {
			continue
		}
		rest := strings.TrimLeft(tag[from:], " \t")
		rest, ok := strings.CutPrefix(rest, "=")
		if !ok {
			continue
		}
		rest = strings.TrimLeft(rest, " \t")
		if rest != "" && (rest[0] == '"' || rest[0] == '\'') {
			v, _, _ := strings.Cut(rest[1:], rest[:1])
			return v
		}
		if j := strings.IndexAny(rest, " \t"); j >= 0 {
			return rest[:j]
		}
		return rest
	}
}

// vttColors are the colour classes that WebVTT defines.
var vttColors = map[string]color.NRGBA{
	"white": {255, 255, 255, 255}, "lime": {0, 255, 0, 255}, "cyan": {0, 255, 255, 255},
	"red": {255, 0, 0, 255}, "yellow": {255, 255, 0, 255}, "magenta": {255, 0, 255, 255},
	"blue": {0, 0, 255, 255}, "black": {0, 0, 0, 255},
}
