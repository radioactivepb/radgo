package text

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
)

// script is a script that the fonts of fallbackFamilies may lack.
type script struct {
	lang    string // a language written in it, as fontconfig names it
	letters string // a font for the script has all of these
	// families are fonts for the script, best first: macOS's, Windows's,
	// then Linux ones for systems whose configuration names none.
	families []string
}

// fallbackScripts are the scripts a font is looked for by, where the
// fonts of fallbackFamilies have none for them. They are the scripts of
// the languages fontconfig knows. Simplified Chinese comes before
// Japanese, as in fallbackFamilies.
var fallbackScripts = []script{
	{"hy", "ԱԲաբգ", []string{"Mshtakan", "Noto Sans Armenian"}},
	{"ka", "აბგდე", []string{"Helvetica Neue", "Noto Sans Georgian"}},
	{"he", "אבגדה", nil},
	{"ar", "ابتجحخ", nil},
	{"syr", "ܐܒܓܕܗ", []string{"Noto Sans Syriac", "Segoe UI Historic", "Estrangelo Edessa"}},
	{"dv", "ހށނރަ", []string{"Noto Sans Thaana", "MV Boli"}},
	{"nqo", "ߊߋߌߐߓ", []string{"Noto Sans NKo", "Ebrima"}},
	{"hi", "अकखगि्", nil},
	{"bn", "অকখগি্", []string{".SF Bangla", "Kohinoor Bangla", "Bangla Sangam MN", "Nirmala UI", "Noto Sans Bengali"}},
	{"pa", "ਅਕਖਗਿ੍", []string{".SF Gurmukhi", "Mukta Mahee", "Gurmukhi Sangam MN", "Nirmala UI", "Noto Sans Gurmukhi"}},
	{"gu", "અકખગિ્", []string{".SF Gujarati", "Kohinoor Gujarati", "Gujarati Sangam MN", "Nirmala UI", "Noto Sans Gujarati"}},
	{"or", "ଅକଖଗି୍", []string{".SF Odia", "Noto Sans Oriya", "Oriya Sangam MN", "Nirmala UI"}},
	{"ta", "அகஙசி்", []string{".SF Tamil", "Tamil Sangam MN", "Nirmala UI", "Noto Sans Tamil"}},
	{"te", "అకఖగి్", []string{".SF Telugu", "Kohinoor Telugu", "Telugu Sangam MN", "Nirmala UI", "Noto Sans Telugu"}},
	{"kn", "ಅಕಖಗಿ್", []string{".SF Kannada", "Noto Sans Kannada", "Kannada Sangam MN", "Nirmala UI"}},
	{"ml", "അകഖഗി്", []string{".SF Malayalam", "Malayalam Sangam MN", "Nirmala UI", "Noto Sans Malayalam"}},
	{"si", "අකගචි්", []string{"Sinhala Sangam MN", "Nirmala UI", "Noto Sans Sinhala"}},
	{"th", "กขคงิ", nil},
	{"lo", "ກຂຄງິ", nil},
	{"km", "កខគងិ្", nil},
	{"my", "ကခဂငိ်", []string{"Noto Sans Myanmar"}},
	{"bo", "ཀཁགངིྐ", []string{"Kokonor", "Kailasa", "Microsoft Himalaya", "Noto Serif Tibetan"}},
	{"am", "ሀለመሰረ", []string{"Kefa III", "Kefa", "Ebrima", "Noto Sans Ethiopic"}},
	{"chr", "ᎠᎡᎢᎣᎤ", []string{"Galvji", "Plantagenet Cherokee", "Gadugi", "Noto Sans Cherokee"}},
	{"iu", "ᐃᐅᐊᐱᐳ", []string{"Euphemia UCAS", "Gadugi", "Noto Sans Canadian Aboriginal"}},
	{"ber-ma", "ⴰⴱⴳⴷⴻ", []string{"Noto Sans Tifinagh", "Ebrima"}},
	{"sat", "ᱚᱛᱜᱝᱞ", []string{"Noto Sans Ol Chiki", "Nirmala UI"}},
	{"mni", "ꯀꯁꯂꯃꯤ", []string{"Noto Sans Meetei Mayek", "Nirmala UI"}},
	{"ii", "ꀀꀁꀂꀃꀄ", []string{"Noto Sans Yi", "Microsoft Yi Baiti"}},
	{"mn-cn", "ᠠᠡᠢᠣᠤ", []string{"Noto Sans Mongolian", "Mongolian Baiti"}},
	{"zh-cn", "们这国说时", nil},
	{"zh-tw", "們這國說時", nil},
	{"ja", "あいカキ日本", nil},
	{"ko", "가나다한글", nil},
}

// scriptFonts returns fonts for the scripts of fallbackScripts that none
// of fonts has. Those for the fewest scripts come first, so that a font
// with many scripts (such as FreeSans), needed for one of them, does not
// draw the others in place of the fonts found for those. The scripts with
// Han characters count as one: their fonts stay in the table's order.
func (c *Catalog) scriptFonts(fonts []*Font, weight int) []*Font {
	var out []*Font
	for _, sc := range fallbackScripts {
		if hasScript(fonts, sc.letters) {
			continue
		}
		if f, ok := c.scriptFont(sc, weight); ok && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	scripts := map[*Font]int{}
	for _, f := range out {
		han := 0
		for _, sc := range fallbackScripts {
			switch {
			case !hasScript([]*Font{f}, sc.letters):
			case slices.Contains([]string{"zh-cn", "zh-tw", "ja", "ko"}, sc.lang):
				han = 1
			default:
				scripts[f]++
			}
		}
		scripts[f] += han
	}
	slices.SortStableFunc(out, func(a, b *Font) int { return cmp.Compare(scripts[a], scripts[b]) })
	return out
}

// scriptFont returns the installed font closest to weight to draw sc
// with. On Linux the fonts the system's configuration names for the
// language come first, as `fc-match sans-serif:lang=...` picks them, then
// sc.families, then any font that has the letters, but never lastFamily.
func (c *Catalog) scriptFont(sc script, weight int) (*Font, bool) {
	fam, known := c.scripts[sc.lang]
	if known && fam == "" {
		return nil, false
	}
	fams := []string{fam}
	if !known {
		fams = append(sysfont.Preferred("sans-serif", sc.lang), sc.families...)
	}
	if c.scripts == nil {
		c.scripts = map[string]string{}
	}
	if c.index == nil {
		c.index = sysfont.NewIndex(slices.DeleteFunc(slices.Clone(c.all), func(f sysfont.Font) bool {
			return strings.EqualFold(f.Family, lastFamily) // loadStyle adds it
		}), nil)
	}
	index := c.index
	var bad []sysfont.Font
	for {
		f, ok := index.MatchText(sc.letters, fams, weight, false)
		if !ok {
			c.scripts[sc.lang] = ""
			return nil, false
		}
		if fo, err := c.open(f.Path, f.Index, weight); err == nil && fo.tellsApart(sc.letters) {
			c.scripts[sc.lang] = f.Family
			return fo, true
		}
		// Not a font to draw this script with: go on without it, among
		// the fonts that have the first letter.
		bad = append(bad, f)
		first, _ := utf8.DecodeRuneInString(sc.letters)
		index = sysfont.NewIndex(slices.DeleteFunc(c.index.Fonts(first), func(g sysfont.Font) bool {
			return slices.Contains(bad, g)
		}), nil)
	}
}

// hasScript reports whether one of fonts has all letters.
func hasScript(fonts []*Font, letters string) bool {
	return slices.ContainsFunc(fonts, func(f *Font) bool {
		for _, r := range letters {
			if !f.Has(r) {
				return false
			}
		}
		return true
	})
}

// tellsApart reports whether f has a glyph of its own for each of
// letters. A last resort font, such as macOS's, has every character and
// draws those of one script as the same box.
func (f *Font) tellsApart(letters string) bool {
	var seen []sfnt.GlyphID
	for _, r := range letters {
		g := f.Sfnt().GlyphIndex(r)
		if g == 0 || slices.Contains(seen, g) {
			return false
		}
		seen = append(seen, g)
	}
	return true
}
