package subtitle

import (
	"strings"
)

// ASSEvent is the line of an ASS or SSA script that a Cue was read from, with
// its override tags. Package subtitle/ass draws it with all of its styling.
//
// Experimental: new in 1.5.
type ASSEvent struct {
	// Script is what the events of a file or track share.
	Script *ASSScript
	// ReadOrder is the event's place among those of the script. Of events in
	// the same Layer, later ones are drawn over earlier ones.
	ReadOrder int
	Layer     int
	// Style and Name are the style's name and that of who speaks.
	Style, Name string
	// MarginL, MarginR and MarginV are in the script's pixels. 0 means
	// those of the style.
	MarginL, MarginR, MarginV int
	Effect                    string
	Text                      string
}

// ASSScript is what the events of an ASS or SSA script share.
//
// Experimental: new in 1.5.
type ASSScript struct {
	// Header is the script without its events and attachments: the sections
	// [Script Info] and [V4+ Styles], and the order of the events' fields.
	Header string
	// Fonts are those in the script's [Fonts].
	Fonts []Font
}

// Font is a font file that comes with subtitles.
//
// Experimental: new in 1.5.
type Font struct {
	// Name is what the file is called. It needn't be the font's name.
	Name string
	// Data is a TrueType or OpenType font, or a collection of them. It must
	// not be changed.
	Data []byte
}

// maxFonts bounds the fonts in one script.
const maxFonts = 256

// fontText collects the lines of a [Fonts] section.
type fontText struct {
	name string
	text strings.Builder
}

func (f *fontText) line(s *ASSScript, line string) {
	if name, ok := strings.CutPrefix(line, "fontname:"); ok {
		f.end(s)
		f.name = strings.TrimSpace(name)
		return
	}
	if f.name != "" {
		f.text.WriteString(strings.TrimRight(line, " \t"))
	}
}

// end decodes the font: each character stands for 6 bits.
func (f *fontText) end(s *ASSScript) {
	text, name := f.text.String(), f.name
	f.name = ""
	f.text.Reset()
	if name == "" || len(text) < 4 || len(text)%4 == 1 || len(s.Fonts) >= maxFonts {
		return
	}
	data := make([]byte, 0, len(text)/4*3+2)
	for ; len(text) >= 2; text = text[min(4, len(text)):] {
		var v uint32
		n := min(4, len(text))
		for i := range 4 {
			v <<= 6
			if i < n {
				v |= uint32(text[i]-33) & 63
			}
		}
		data = append(data, []byte{byte(v >> 16), byte(v >> 8), byte(v)}[:n-1]...)
	}
	s.Fonts = append(s.Fonts, Font{Name: name, Data: data})
}

// number reads the number that s begins with, as scripts are read elsewhere.
func number(s string) int {
	s = strings.TrimLeft(s, " \t")
	neg := strings.HasPrefix(s, "-")
	if neg || strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	n := 0
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9' && n < 1<<24; i++ {
		n = n*10 + int(s[i]-'0')
	}
	if neg {
		return -n
	}
	return n
}
