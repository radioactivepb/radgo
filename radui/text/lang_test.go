package text

import (
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/intl/locale"
)

// The tests' fonts must not depend on the language of the machine.
func TestMain(m *testing.M) {
	userLanguages = func() []string { return nil }
	os.Exit(m.Run())
}

// speaking makes langs the user's languages for the rest of the test.
func speaking(t *testing.T, langs ...string) {
	t.Helper()
	old := userLanguages
	userLanguages = func() []string { return langs }
	t.Cleanup(func() { userLanguages = old })
}

func TestHanKinds(t *testing.T) {
	for langs, want := range map[string]string{
		"":                 "",
		"en-US de ar hi":   "",
		"ja":               "ja",
		"ja-JP":            "ja",
		"ja-Latn":          "",
		"en-US ja-JP":      "ja",
		"ko-KR":            "ko",
		"zh":               "zh-cn",
		"zh-CN":            "zh-cn",
		"zh-SG":            "zh-cn",
		"zh-Hans-HK":       "zh-cn",
		"zh-TW":            "zh-tw",
		"zh-Hant":          "zh-tw",
		"zh-Hant-US":       "zh-tw",
		"zh-HK":            "zh-hk",
		"zh-Hant-MO":       "zh-hk",
		"yue":              "zh-hk",
		"yue-Hans-CN":      "zh-cn",
		"zh_TW":            "zh-tw",
		"ja en-US ja-JP":   "ja",
		"zh-TW zh-HK":      "zh-tw zh-hk",
		"ko ja zh-CN":      "ko ja zh-cn",
		"not!a tag zh-TW ": "zh-tw",
	} {
		if got := strings.Join(hanKinds(strings.Split(langs, " ")), " "); got != want {
			t.Errorf("hanKinds(%q) = %q, want %q", langs, got, want)
		}
	}
}

func TestEnvLanguages(t *testing.T) {
	for _, c := range []struct {
		env  map[string]string
		want []string
	}{
		{nil, nil},
		{map[string]string{"LANG": "ja_JP.UTF-8"}, []string{"ja-JP"}},
		{map[string]string{"LANG": "en_US.UTF-8", "LC_CTYPE": "zh_TW.UTF-8"}, []string{"en-US", "zh-TW"}},
		{map[string]string{"LC_ALL": "ko_KR", "LC_CTYPE": "zh_TW", "LANG": "ja_JP"}, []string{"ko-KR"}},
		{map[string]string{"LANG": "en_GB.UTF-8", "LANGUAGE": "ja:zh_HK::C:!:en"}, []string{"ja", "zh-HK", "en", "en-GB"}},
		{map[string]string{"LANG": "en_US.UTF-8", "LC_MESSAGES": "ja_JP.UTF-8"}, []string{"ja-JP", "en-US"}},
		{map[string]string{"LANG": "ja_JP.UTF-8", "LC_CTYPE": "C.UTF-8", "LANGUAGE": "ko"}, []string{"ko", "ja-JP"}},
		{map[string]string{"LANG": "C", "LANGUAGE": "ja"}, nil},
		{map[string]string{"LANG": "C.UTF-8", "LANGUAGE": "ja"}, nil},
		{map[string]string{"LC_ALL": "POSIX", "LANG": "ja_JP.UTF-8", "LANGUAGE": "ja"}, nil},
		{map[string]string{"LANGUAGE": "ja"}, nil},
		{map[string]string{"LANG": "sr_RS@latin"}, []string{"sr-Latn-RS"}},
	} {
		if got := envLanguages(func(k string) string { return c.env[k] }); !slices.Equal(got, c.want) {
			t.Errorf("%v: %q, want %q", c.env, got, c.want)
		}
	}
}

// The system's own answer, where it does not come from the environment:
// every Mac and Windows has a language.
func TestSystemLanguages(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("the environment's; see TestEnvLanguages")
	}
	langs := systemLanguages()
	if len(langs) == 0 {
		t.Fatal("no languages")
	}
	t.Log(langs)
	for _, l := range langs {
		if _, err := locale.Parse(l); err != nil {
			t.Errorf("%q: %v", l, err)
		}
	}
}

// Issue #287: the fonts for Han characters follow the user's languages.
func TestHanFontsByLanguage(t *testing.T) {
	// Every font has all the letters, as the pan-CJK fonts do, and what
	// only some of the real ones have: kana, Hangul, Bopomofo and
	// full-width punctuation.
	letters := ""
	for _, lang := range []string{"zh-cn", "zh-tw", "ja", "ko"} {
		for _, r := range lettersOf(t, lang) {
			if !strings.ContainsRune(letters, r) {
				letters += string(r)
			}
		}
	}
	const sc, jp, tc, hk, kr = "Noto Sans CJK SC", "Noto Sans CJK JP", "Noto Sans CJK TC", "Noto Sans CJK HK", "Noto Sans CJK KR"
	var fams []lettersFamily
	// Not in the order wanted of any.
	for _, name := range []string{hk, kr, jp, sc, tc, "Noto Sans"} {
		l := letters + "ㄅ，"
		if name == "Noto Sans" {
			l = "Aé"
		}
		fams = append(fams, lettersFamily{name, l, false})
	}
	c := lettersCatalog(t, fams...)
	family := func(f *Font) string {
		for _, inst := range c.all {
			if c.opened[inst.Path+"#0"] == f {
				return inst.Family
			}
		}
		return "?"
	}
	for _, tt := range []struct {
		langs []string
		want  []string // the Han fonts, in their order
	}{
		{nil, []string{sc, jp}},
		{[]string{"en-US"}, []string{sc, jp}},
		{[]string{"zh-CN"}, []string{sc, jp}},
		{[]string{"ja"}, []string{jp, sc}},
		{[]string{"en-US", "ja-JP"}, []string{jp, sc}},
		{[]string{"zh-TW"}, []string{tc, sc, jp}},
		{[]string{"zh-Hant-US"}, []string{tc, sc, jp}},
		{[]string{"zh-HK"}, []string{hk, sc, jp}},
		{[]string{"ko"}, []string{kr, sc, jp}},
		{[]string{"ko", "ja"}, []string{kr, jp, sc}},
		{[]string{"zh-CN", "ja"}, []string{sc, jp}},
		{[]string{"ja", "zh-CN"}, []string{jp, sc}},
	} {
		speaking(t, tt.langs...)
		c.han, c.scripts = nil, nil
		fonts, err := c.load([]string{"DejaVu Sans"}, 400)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range fonts {
			if name := family(f); strings.Contains(name, "CJK") {
				got = append(got, name)
			}
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%q: %q, want %q", tt.langs, got, tt.want)
		}
		face := NewFace(14, fonts...)
		for _, r := range "国們あカ가한ㄅ，" {
			if name := family(face.pick(string(r))); name != tt.want[0] {
				t.Errorf("%q: %c is drawn with %q, want %q", tt.langs, r, name, tt.want[0])
			}
		}
		if a, e := family(face.pick("a")), family(face.pick("é")); a != "DejaVu Sans" || e != "DejaVu Sans" {
			t.Errorf("%q: Latin is drawn with %q and %q", tt.langs, a, e)
		}
		// Where the list's own order serves, no font is looked for.
		if tt.want[0] == sc && len(tt.langs) < 2 && c.han != nil {
			t.Errorf("%q: looked for %v", tt.langs, c.han)
		}
	}
}

// A font that lacks Hangul or kana, as Hiragino Sans and Yu Gothic do,
// leaves them to another.
func TestHanFontsOtherScripts(t *testing.T) {
	ja, ko, zh := lettersOf(t, "ja"), lettersOf(t, "ko"), lettersOf(t, "zh-cn")
	c := lettersCatalog(t,
		lettersFamily{"Hiragino Sans", ja, false},
		lettersFamily{"Apple SD Gothic Neo", ko, false},
		lettersFamily{"Hiragino Sans GB", zh, false},
	)
	for _, lang := range []string{"ja", "zh-CN", "zh-TW"} {
		speaking(t, lang)
		c.han, c.scripts = nil, nil
		fonts, err := c.load([]string{"DejaVu Sans"}, 400)
		if err != nil {
			t.Fatal(err)
		}
		for script, want := range map[string]string{"ja": "Hiragino Sans", "ko": "Apple SD Gothic Neo", "zh-cn": "Hiragino Sans GB"} {
			if got := drawnWith(t, c, fonts, script); got != want {
				t.Errorf("%s: %s is drawn with %q, want %q", lang, script, got, want)
			}
		}
		if len(fonts) != 4 {
			t.Errorf("%s: %d fonts, want 4", lang, len(fonts))
		}
	}
}

// What a system's configuration names for a language is taken unless it
// is known as another region's font.
func TestHanFamilyNotOfAnotherRegion(t *testing.T) {
	all := ""
	for _, r := range lettersOf(t, "zh-cn") + lettersOf(t, "zh-tw") + lettersOf(t, "ja") {
		if !strings.ContainsRune(all, r) {
			all += string(r)
		}
	}
	c := lettersCatalog(t, lettersFamily{"WenQuanYi Zen Hei", all, false}, lettersFamily{"IPAPGothic", all, false})
	for kind, want := range map[string]string{"zh-cn": "WenQuanYi Zen Hei", "ja": "IPAPGothic", "zh-tw": "", "ko": ""} {
		if got := c.hanFamily(kind, 400); got != want {
			// The machine's configuration may rank them otherwise, but
			// never gives a region the other's font.
			t.Errorf("%s: %q, want %q", kind, got, want)
		}
	}
}

// The fonts a system really has for a region are found, also where they
// are not among the first named.
func TestHanFamilyInstalled(t *testing.T) {
	for _, tt := range []struct {
		kind      string
		installed []string
		want      string
	}{
		{"zh-tw", []string{"Hiragino Sans GB", "Heiti SC", "Heiti TC"}, "Heiti TC"},
		{"zh-hk", []string{"Hiragino Sans GB", "Heiti SC", "Heiti TC"}, "Heiti TC"},
		{"zh-tw", []string{"Noto Sans CJK SC", "Noto Sans HK"}, "Noto Sans HK"},
		{"zh-hk", []string{"Noto Sans CJK TC", "Noto Sans HK"}, "Noto Sans HK"},
		{"ja", []string{"WenQuanYi Zen Hei", "VL Gothic"}, "VL Gothic"},
		{"zh-cn", []string{"Noto Sans CJK JP", "Source Han Sans SC"}, "Source Han Sans SC"},
	} {
		var fams []lettersFamily
		for _, name := range tt.installed {
			fams = append(fams, lettersFamily{name, "们这国说时們這國說時あいカキ日本", false})
		}
		c := lettersCatalog(t, fams...)
		if got := c.hanFamily(tt.kind, 400); got != tt.want {
			t.Errorf("%s of %q: %q, want %q", tt.kind, tt.installed, got, tt.want)
		}
	}
}

// Simplified Chinese comes before Japanese also where its only font is not
// one of fallbackFamilies, and nothing is looked for without a language
// that needs it.
func TestHansFontNotListed(t *testing.T) {
	all := "们这国说时們這國說時あいカキ日本"
	c := lettersCatalog(t, lettersFamily{"Noto Sans CJK JP", all, false}, lettersFamily{"Source Han Sans SC", all, false})
	for lang, want := range map[string]string{"zh-CN": "Source Han Sans SC", "en": "Noto Sans CJK JP"} {
		speaking(t, lang)
		c.han, c.scripts = nil, nil
		fonts, err := c.load([]string{"DejaVu Sans"}, 400)
		if err != nil {
			t.Fatal(err)
		}
		if got := drawnWith(t, c, fonts, "zh-cn"); got != want {
			t.Errorf("%s: drawn with %q, want %q", lang, got, want)
		}
	}
}

func TestChosenLanguages(t *testing.T) {
	// As a Mac set to English lists them (macOS 27).
	all := strings.Fields("en-US en fr de zh-Hans zh-Hant ja es it nl ko pt-BR pt-PT da fi nb sv ru pl")
	if got := chosenLanguages(all); !slices.Equal(got, []string{"en-US"}) {
		t.Errorf("every language: %q", got)
	}
	if got := chosenLanguages(all[:7]); len(got) != 7 {
		t.Errorf("a list made by hand: %q", got)
	}
	if got := chosenLanguages(nil); len(got) != 0 {
		t.Errorf("no list: %q", got)
	}
}

// The regular weight of Hiragino Sans calls itself 300. Users of other
// languages get what they had.
func TestHanWeight(t *testing.T) {
	letters := lettersOf(t, "ja")
	c := lettersCatalog(t, lettersFamily{"Hiragino Sans", letters, false}, lettersFamily{"Hiragino Sans", letters, false})
	n := len(c.all)
	c.all[n-2].Style.Weight, c.all[n-1].Style.Weight = 400, 300
	w4, w3 := c.all[n-2].Path, c.all[n-1].Path
	for _, tt := range []struct {
		lang   string
		weight int
		want   string
	}{{"ja", 400, w3}, {"ja", 500, w4}, {"ja", 700, w4}, {"en", 400, w4}} {
		speaking(t, tt.lang)
		c.han, c.scripts = nil, nil
		fonts, err := c.load([]string{"DejaVu Sans"}, tt.weight)
		if err != nil {
			t.Fatal(err)
		}
		if f := NewFace(14, fonts...).pick("本"); f != c.opened[tt.want+"#0"] {
			t.Errorf("%s, weight %d: not drawn with %s", tt.lang, tt.weight, tt.want)
		}
	}
}
