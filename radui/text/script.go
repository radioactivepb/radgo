package text

import (
	"cmp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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

// The fonts made for each kind of Han characters (see hanKinds), macOS's,
// Windows's, then Linux ones. A font listed here for one region is not
// taken for another on the word of the system's configuration.
var (
	hansFamilies = []string{"PingFang SC", "Hiragino Sans GB", "Heiti SC", "Microsoft YaHei UI", "Microsoft YaHei",
		"Noto Sans CJK SC", "Noto Sans SC", "Source Han Sans SC", "Source Han Sans CN",
		"WenQuanYi Zen Hei", "WenQuanYi Micro Hei", "Droid Sans Fallback"}
	hantFamilies = []string{"PingFang TC", "PingFang HK", "Hiragino Sans CNS", "Heiti TC",
		"Microsoft JhengHei UI", "Microsoft JhengHei",
		"Noto Sans CJK TC", "Noto Sans TC", "Source Han Sans TC", "Source Han Sans TW",
		"Noto Sans CJK HK", "Noto Sans HK", "Source Han Sans HK"}
	jaFamilies = []string{"Hiragino Sans", "Yu Gothic UI", "Meiryo UI", "Noto Sans CJK JP", "Noto Sans JP",
		"Source Han Sans JP", "IPAPGothic", "IPAGothic", "TakaoPGothic", "VL PGothic", "VL Gothic"}
	koFamilies = []string{"Apple SD Gothic Neo", "Malgun Gothic", "Noto Sans CJK KR", "Noto Sans KR",
		"Source Han Sans KR", "NanumGothic", "UnDotum"}
	hkFamilies = []string{"PingFang HK", "PingFang MO", "Noto Sans CJK HK", "Noto Sans HK", "Source Han Sans HK"}
)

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

// hanScripts are the kinds of Han characters (see hanKinds) with the
// fonts made for them. Those of fallbackScripts name none, so that nothing
// changes for users whose languages are written without Han characters.
var hanScripts = []script{
	{"zh-cn", "们这国说时", hansFamilies},
	{"zh-tw", "們這國說時", hantFamilies},
	{"zh-hk", "們這國說時", slices.Concat(hkFamilies, hantFamilies)},
	{"ja", "あいカキ日本", jaFamilies},
	{"ko", "가나다한글", koFamilies},
}

// scriptFonts returns fonts for the scripts of fallbackScripts that none
// of fonts has. Those for the fewest scripts come first, so that a font
// with many scripts (such as FreeSans), needed for one of them, does not
// draw the others in place of the fonts found for those. The scripts with
// Han characters count as one: their fonts stay in the table's order.
func (c *Catalog) scriptFonts(fonts []*Font, weight int) []*Font {
	var out []*Font
	missing := slices.DeleteFunc(slices.Clone(fallbackScripts), func(sc script) bool { return hasScript(fonts, sc.letters) })
	c.preferScripts(missing)
	for _, sc := range missing {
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

// preferScripts asks for the families that the system's configuration names
// for the languages of scripts, for scriptFont, several at a time: each
// looks into some fonts, and a program's first picture waits for all.
func (c *Catalog) preferScripts(scripts []script) {
	scripts = slices.DeleteFunc(slices.Clone(scripts), func(sc script) bool {
		_, known := c.scripts[sc.lang]
		_, asked := c.preferred[sc.lang]
		return known || asked
	})
	fams := make([][]string, len(scripts))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(len(scripts), runtime.GOMAXPROCS(0), 8) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := int(next.Add(1)) - 1; i < len(scripts); i = int(next.Add(1)) - 1 {
				fams[i] = sysfont.Preferred("sans-serif", scripts[i].lang)
			}
		}()
	}
	wg.Wait()
	if c.preferred == nil {
		c.preferred = map[string][]string{}
	}
	for i, sc := range scripts {
		c.preferred[sc.lang] = fams[i]
	}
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
		c.preferScripts([]script{sc})
		fams = slices.Concat(c.preferred[sc.lang], sc.families)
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

// hanFamilies returns the families to draw Han characters with for the
// user's languages, best first: none where the order of fallbackFamilies
// serves them.
func (c *Catalog) hanFamilies(weight int) []string {
	kinds := hanKinds(userLanguages())
	// Simplified Chinese comes first in that order already, where one of
	// its fonts is installed.
	if n := len(kinds); n > 0 && kinds[n-1] == "zh-cn" && c.hasListedHans() {
		kinds = kinds[:n-1]
	}
	var out []string
	for _, kind := range kinds {
		fam, known := c.han[kind]
		if !known {
			if c.han == nil {
				c.han = map[string]string{}
			}
			fam = c.hanFamily(kind, weight)
			c.han[kind] = fam
		}
		if fam != "" {
			out = append(out, fam)
		}
	}
	return out
}

// hasListedHans reports whether a font made for Simplified Chinese that
// fallbackFamilies has is installed.
func (c *Catalog) hasListedHans() bool {
	return slices.ContainsFunc(c.all, func(f sysfont.Font) bool {
		return madeFor(f.Family, hansFamilies) && madeFor(f.Family, fallbackFamilies)
	})
}

// hanFamily returns the installed family for the Han characters of kind,
// or "" for none. Unlike scriptFont it does not take any font that has
// the letters: that would not be one for the user's region.
func (c *Catalog) hanFamily(kind string, weight int) string {
	sc := hanScripts[slices.IndexFunc(hanScripts, func(s script) bool { return s.lang == kind })]
	// own are the families the configuration may name for kind: for Hong
	// Kong not Taiwan's, which would pass over an installed font of its
	// own.
	own := sc.families
	if kind == "zh-hk" {
		own = hkFamilies
	}
	match := func(fam string) (string, bool) {
		f, ok := sysfont.Match(c.all, []string{fam}, hanWeight(fam, weight), false)
		if !ok || strings.EqualFold(f.Family, lastFamily) {
			return "", false
		}
		// Only the character map is read to pass over a font without the
		// letters; opening it reads the whole file.
		if _, ok = sysfont.NewIndex([]sysfont.Font{f}, nil).MatchText(sc.letters, nil, weight, false); !ok {
			return "", false
		}
		fo, err := c.open(f.Path, f.Index, weight)
		return f.Family, err == nil && fo.tellsApart(sc.letters)
	}
	// PingFang has shapes for Macau beside Hong Kong's.
	if kind == "zh-hk" && readsMacau(userLanguages()) {
		if fam, ok := match("PingFang MO"); ok {
			return fam
		}
	}
	// What the system's configuration names for the language, as
	// scriptFont asks it, unless that is another region's font:
	// WenQuanYi's configuration names it for every language.
	others := slices.Concat(hansFamilies, hantFamilies, hkFamilies, jaFamilies, koFamilies)
	for _, name := range sysfont.Preferred("sans-serif", kind) {
		if madeFor(name, others) && !madeFor(name, own) {
			continue
		}
		if fam, ok := match(name); ok {
			return fam
		}
	}
	for _, name := range sc.families {
		if fam, ok := match(name); ok {
			return fam
		}
	}
	return ""
}

// hanWeight returns the weight to ask a font of the user's own language
// for where weight is wanted. The regular weights of macOS's Hiragino Sans
// (W3) and Heiti (Light) call themselves 300, and Match would take the
// heavier W4 and Medium for 400.
func hanWeight(family string, weight int) int {
	if weight == 400 && madeFor(family, []string{"Hiragino Sans", "Heiti TC", "Heiti SC"}) {
		return 300
	}
	return weight
}

// madeFor reports whether family is one of families.
func madeFor(family string, families []string) bool {
	return slices.ContainsFunc(families, func(f string) bool { return strings.EqualFold(f, family) })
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
