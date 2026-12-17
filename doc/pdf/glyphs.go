package pdf

import (
	"strconv"
	"strings"
	"sync"
)

var (
	glyphOnce  sync.Once
	glyphMap   map[string]string
	zapfMap    map[string]string
	encOnce    sync.Once
	encodings  map[string]*[256]string
	metricOnce sync.Once
	metrics    map[string]map[string]float64
	fixedWidth map[string]float64
)

func loadGlyphs() {
	glyphMap = make(map[string]string, 4600)
	zapfMap = make(map[string]string, 250)
	for _, line := range strings.Split(glyphListData, "\n") {
		m := glyphMap
		if strings.HasPrefix(line, "z:") {
			m, line = zapfMap, line[2:]
		}
		name, codes, ok := strings.Cut(line, ";")
		if !ok {
			continue
		}
		var s []rune
		for _, h := range strings.Fields(codes) {
			v, err := strconv.ParseUint(h, 16, 32)
			if err == nil {
				s = append(s, rune(v))
			}
		}
		if _, dup := m[name]; !dup {
			m[name] = string(s)
		}
	}
}

// maxGlyphName is the longest glyph name glyphUnicode reads: the PDF
// implementation limit for a name (ISO 32000-1 Annex C, 127 bytes), so at
// most 31 UTF-16 units from a "uni" name.
const maxGlyphName = 127

// glyphUnicode maps a glyph name to text by the Adobe Glyph List
// specification: AGL names, uniXXXX sequences, uXXXX[XX], with suffixes
// after a period dropped and ligatures split on underscores.
//
// A name longer than maxGlyphName gives no text: it is called for every
// glyph shown, and a "uni" name of any length would map one code to any
// amount of text, parsed again for each glyph (#387).
func glyphUnicode(name string) string {
	if len(name) > maxGlyphName {
		return ""
	}
	glyphOnce.Do(loadGlyphs)
	if s, ok := glyphMap[name]; ok {
		return s
	}
	if i := strings.IndexByte(name, '.'); i > 0 {
		name = name[:i]
	} else if i == 0 {
		return ""
	}
	if strings.Contains(name, "_") {
		var b strings.Builder
		for _, part := range strings.Split(name, "_") {
			b.WriteString(glyphComponent(part))
		}
		return b.String()
	}
	return glyphComponent(name)
}

func glyphComponent(name string) string {
	if s, ok := glyphMap[name]; ok {
		return s
	}
	if strings.HasPrefix(name, "uni") && len(name) >= 7 && (len(name)-3)%4 == 0 {
		var s []rune
		for i := 3; i < len(name); i += 4 {
			v, err := strconv.ParseUint(name[i:i+4], 16, 32)
			if err != nil || (v >= 0xd800 && v <= 0xdfff) {
				return ""
			}
			s = append(s, rune(v))
		}
		return string(s)
	}
	if strings.HasPrefix(name, "u") && len(name) >= 5 && len(name) <= 7 {
		v, err := strconv.ParseUint(name[1:], 16, 32)
		if err == nil && v <= 0x10ffff && !(v >= 0xd800 && v <= 0xdfff) {
			return string(rune(v))
		}
	}
	return ""
}

// zapfUnicode maps ZapfDingbats glyph names (a1, a2...) to Unicode.
func zapfUnicode(name string) string {
	glyphOnce.Do(loadGlyphs)
	return zapfMap[name]
}

func encoding(name string) *[256]string {
	encOnce.Do(func() {
		encodings = map[string]*[256]string{}
		for k, v := range encodingData {
			var t [256]string
			for i, n := range strings.Fields(v) {
				if i < 256 && n != "." {
					t[i] = n
				}
			}
			encodings[k] = &t
		}
	})
	return encodings[name]
}

func loadMetrics() {
	metrics = map[string]map[string]float64{}
	fixedWidth = map[string]float64{}
	for font, data := range metricsData {
		if w, err := strconv.ParseFloat(data, 64); err == nil {
			fixedWidth[font] = w
			continue
		}
		m := map[string]float64{}
		for _, p := range strings.Fields(data) {
			n, w, _ := strings.Cut(p, "=")
			v, _ := strconv.ParseFloat(w, 64)
			m[n] = v
		}
		metrics[font] = m
	}
}

// standardWidth returns the AFM width of a glyph of a standard 14 font.
func standardWidth(font, glyph string) (float64, bool) {
	metricOnce.Do(loadMetrics)
	if w, ok := fixedWidth[font]; ok {
		return w, true
	}
	w, ok := metrics[font][glyph]
	return w, ok
}

// standardFont maps a font name to one of the standard 14, accepting the
// common aliases (Arial, Times New Roman, Courier New and their
// styles). It returns "" for other fonts.
func standardFont(base string) string {
	if i := strings.IndexByte(base, '+'); i == 6 {
		base = base[7:]
	}
	n := strings.ReplaceAll(base, " ", "")
	style := ""
	if i := strings.IndexAny(n, ",-"); i >= 0 {
		n, style = n[:i], n[i+1:]
	}
	family := ""
	switch strings.TrimSuffix(strings.TrimSuffix(n, "MT"), "PS") {
	case "Helvetica", "Arial", "ArialNarrow", "Helv", "LiberationSans", "NimbusSans", "NimbusSanL":
		family = "Helvetica"
	case "Times", "TimesNewRoman", "TimesRoman", "TimesNewRomanPS", "LiberationSerif", "NimbusRoman", "NimbusRomNo9L":
		family = "Times"
	case "Courier", "CourierNew", "CourierNewPS", "LiberationMono", "NimbusMono", "NimbusMonL":
		family = "Courier"
	case "Symbol", "SymbolMT":
		return "Symbol"
	case "ZapfDingbats", "Dingbats", "ZapfDingbatsITC":
		return "ZapfDingbats"
	default:
		return ""
	}
	s := strings.ToLower(style)
	bold := strings.Contains(s, "bold") || strings.Contains(s, "black") || strings.Contains(s, "heavy")
	italic := strings.Contains(s, "italic") || strings.Contains(s, "oblique")
	if family == "Times" {
		switch {
		case bold && italic:
			return "Times-BoldItalic"
		case bold:
			return "Times-Bold"
		case italic:
			return "Times-Italic"
		}
		return "Times-Roman"
	}
	switch {
	case bold && italic:
		return family + "-BoldOblique"
	case bold:
		return family + "-Bold"
	case italic:
		return family + "-Oblique"
	}
	return family
}
