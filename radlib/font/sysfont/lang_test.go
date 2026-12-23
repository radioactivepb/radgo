package sysfont

import (
	"cmp"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/font/fontconfig"
)

// makeFont returns a TrueType font named family with one empty glyph for
// each character of the ranges (pairs of first and last).
func makeFont(family string, ranges ...uint16) []byte {
	return makeNamedFont(family, nil, ranges...)
}

// nameRecord is one more name table record for makeNamedFont.
type nameRecord struct {
	id, lang uint16 // lang is a Windows language ID
	s        string
}

// makeNamedFont is makeFont with more name records.
func makeNamedFont(family string, extra []nameRecord, ranges ...uint16) []byte {
	be := binary.BigEndian
	u16 := func(v ...uint16) (b []byte) {
		for _, x := range v {
			b = be.AppendUint16(b, x)
		}
		return b
	}
	n := uint16(1)
	var ends, starts, deltas []uint16
	for i := 0; i < len(ranges); i += 2 {
		starts, ends = append(starts, ranges[i]), append(ends, ranges[i+1])
		deltas = append(deltas, n-ranges[i])
		n += ranges[i+1] - ranges[i] + 1
	}
	starts, ends, deltas = append(starts, 0xffff), append(ends, 0xffff), append(deltas, 1)
	segs := uint16(len(starts))
	cmap := u16(0, 1, 3, 1, 0, 12, 4, 16+8*segs, 0, segs*2, 0, 0, 0)
	cmap = slices.Concat(cmap, u16(ends...), u16(0), u16(starts...), u16(deltas...), make([]byte, 2*segs))

	var recs, text []byte
	names := []string{1: family, 2: "Regular", 4: family, 6: strings.ReplaceAll(family, " ", "")}
	count := uint16(0)
	var all []nameRecord
	for id, s := range names {
		if s != "" {
			all = append(all, nameRecord{uint16(id), 0x409, s})
		}
	}
	for _, r := range append(all, extra...) {
		b := u16(utf16.Encode([]rune(r.s))...)
		recs = append(recs, u16(3, 1, r.lang, r.id, uint16(len(b)), uint16(len(text)))...)
		text = append(text, b...)
		count++
	}
	os2 := make([]byte, 96)
	be.PutUint16(os2, 4)
	be.PutUint16(os2[4:], 400)
	be.PutUint16(os2[6:], 5)
	be.PutUint16(os2[62:], 0x40)
	head := slices.Concat(u16(1, 0, 1, 0, 0, 0, 0x5f0f, 0x3cf5, 0, 1000), make([]byte, 24), u16(0, 8, 2, 0, 0))
	tables := []struct {
		tag  string
		data []byte
	}{
		{"OS/2", os2}, {"cmap", cmap}, {"glyf", make([]byte, 4)}, {"head", head},
		{"hhea", slices.Concat(u16(1, 0, 800, 0xff38, 0, 500), make([]byte, 22), u16(1))},
		{"hmtx", slices.Concat(u16(500), make([]byte, 2*int(n)))}, {"loca", make([]byte, 2*int(n)+2)},
		{"maxp", slices.Concat(u16(1, 0, n), make([]byte, 26))},
		{"name", slices.Concat(u16(0, count, 6+12*count), recs, text)},
		{"post", slices.Concat(u16(3, 0), make([]byte, 28))},
	}
	k := len(tables)
	out := u16(1, 0, uint16(k), 128, 3, uint16(16*k-128))
	var body []byte
	for _, t := range tables {
		out = append(out, t.tag...)
		out = append(out, 0, 0, 0, 0) // checksum, which nobody checks
		out = be.AppendUint32(out, uint32(12+16*k+len(body)))
		out = be.AppendUint32(out, uint32(len(t.data)))
		body = append(body, t.data...)
		for len(body)%4 != 0 {
			body = append(body, 0)
		}
	}
	return append(out, body...)
}

// langConf prepends an Arabic family weakly to the generic families, as
// Fedora 45's 56-google-noto-sans-arabic-vf.conf does (#152), and binds
// one strongly.
const langConf = `<fontconfig>
<dir>%DIR%</dir>
<alias binding="same"><family>Metric</family><accept><family>Bound Arabic</family></accept></alias>
<match><test qual="all" name="family" compare="not_eq"><string>sans-serif</string></test>
  <test qual="all" name="family" compare="not_eq"><string>monospace</string></test>
  <edit name="family" mode="append_last"><string>sans-serif</string></edit></match>
<match><test name="family"><string>sans-serif</string></test>
  <edit name="family" mode="prepend"><string>Test Arabic</string></edit></match>
<match><test name="family"><string>monospace</string></test>
  <edit name="family" mode="prepend"><string>Test Arabic</string></edit></match>
<match><test name="lang"><string>ja</string></test><test name="family"><string>sans-serif</string></test>
  <edit name="family" mode="prepend"><string>Test Kana</string></edit></match>
<alias><family>sans-serif</family><prefer><family>Test Sans</family><family>Test Japanese</family></prefer></alias>
<alias><family>monospace</family><prefer><family>Test Mono</family></prefer></alias>
</fontconfig>`

// TestPreferredLang checks that the first installed family of Preferred
// supports the language where one the configuration names does, and that
// this is fc-match's choice.
func TestPreferredLang(t *testing.T) {
	dir := t.TempDir()
	latin := []uint16{' ', '~', 0xa0, 0x17f}
	arabic := []uint16{' ', ' ', 0x600, 0x6ff}
	for name, ranges := range map[string][]uint16{
		"Test Sans": latin, "Test Mono": latin, "Test Arabic": arabic, "Bound Arabic": arabic,
		"Test Kana":     {' ', '~', 0x3000, 0x30ff, 0x4e00, 0x9fff},
		"Test Japanese": {' ', '~', 0x3000, 0x30ff, 0x4e00, 0x9fff},
	} {
		if err := os.WriteFile(filepath.Join(dir, name+".ttf"), makeFont(name, ranges...), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fonts := Scan(dir)
	if len(fonts) != 6 {
		t.Fatalf("%d fonts, want 6", len(fonts))
	}
	conf := strings.ReplaceAll(langConf, "%DIR%", dir)
	cfg, err := fontconfig.Parse("/etc/fonts/fonts.conf", []byte(conf))
	if err != nil {
		t.Fatal(err)
	}
	useSettings(t, cfg, &fontconfig.Desktop{}, "en-us")
	installedFonts = func() *Index { return NewIndex(fonts, nil) }

	fcMatch := ""
	file := filepath.Join(t.TempDir(), "fonts.conf")
	if usesFontconfig(runtime.GOOS) {
		fcMatch, _ = exec.LookPath("fc-match")
		cache := "<cachedir>" + t.TempDir() + "</cachedir></fontconfig>"
		if err := os.WriteFile(file, []byte(strings.Replace(conf, "</fontconfig>", cache, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ family, lang, want, fc string }{ // fc: fc-match's choice if another
		{"sans-serif", "en", "Test Sans", ""},
		{"sans-serif", "de-AT", "Test Sans", ""},
		{"monospace", "en", "Test Mono", ""},
		{"sans-serif", "ar", "Test Arabic", ""},
		{"monospace", "ar", "Test Arabic", ""},
		{"sans-serif", "ja", "Test Kana", ""},
		{"Unknown", "en", "Test Sans", ""},
		{"sans-serif", "ja-JP", "Test Kana", ""}, // a rule for "ja"
		{"sans-serif", "de_DE_UTF-8", "Test Sans", ""},
		// A family asked for, and one bound to it as strongly, whatever
		// its languages.
		{"Test Arabic", "en", "Test Arabic", ""},
		{"Metric", "en", "Bound Arabic", ""},
		// No font has the language: one with Latin letters.
		{"sans-serif", "th", "Test Sans", "Test Arabic"},
		{"monospace", "xx", "Test Mono", "Test Arabic"},
	} {
		p := preferred("linux", tc.family, tc.lang)
		if f, _ := Match(fonts, p, 400, false); f.Family != tc.want {
			t.Errorf("%s in %s: %q, want %q; Preferred gives %q", tc.family, tc.lang, f.Family, tc.want, p)
		}
		if fcMatch == "" {
			continue
		}
		lang := configLang(fontconfig.NormalizeLang(tc.lang))
		cmd := exec.Command(fcMatch, "--format", "%{family[0]}", strings.ReplaceAll(tc.family, "-", `\-`)+":lang="+lang)
		cmd.Env = append(os.Environ(), "FC_LANG="+lang, "FONTCONFIG_FILE="+file)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if want := cmp.Or(tc.fc, tc.want); string(out) != want {
			t.Errorf("%s in %s: fc-match gives %q, want %q", tc.family, tc.lang, out, want)
		}
	}
	// The locale's language counts where none is given.
	if f, _ := Match(fonts, preferred("linux", "monospace", ""), 400, false); f.Family != "Test Mono" {
		t.Errorf("monospace in the locale's language: %q", f.Family)
	}
	// The desktop's font stays first, and its list has the same ranks.
	useSettings(t, cfg, &fontconfig.Desktop{Monospace: fontconfig.DesktopFont{Family: "Bound Arabic"}}, "en-us")
	installedFonts = func() *Index { return NewIndex(fonts, nil) }
	if p := preferred("linux", "monospace", ""); !slices.Equal(p[:2], []string{"Bound Arabic", "Test Mono"}) {
		t.Errorf("with a desktop font: %q", p)
	}
}

// A desktop font that is not installed is drawn in the substitute that
// fontconfig ranks first, also when that is one of the generic sans-serif
// fonts too, as Adwaita Sans is on Fedora 45 (#162).
func TestPreferredMissingUIFont(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"Test Adwaita", "Test Cantarell", "Test Sans"} {
		if err := os.WriteFile(filepath.Join(dir, name+".ttf"), makeFont(name, ' ', '~'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fonts := Scan(dir)
	conf := `<fontconfig>
<dir>` + dir + `</dir>
<cachedir>` + t.TempDir() + `</cachedir>
<alias binding="same"><family>system-ui</family><prefer><family>Test Cantarell</family></prefer></alias>
<alias><family>Test Segoe</family><default><family>system-ui</family></default></alias>
<match><test qual="all" name="family" compare="not_eq"><string>sans-serif</string></test>
  <test qual="all" name="family" compare="not_eq"><string>monospace</string></test>
  <edit name="family" mode="append_last"><string>sans-serif</string></edit></match>
<alias><family>sans-serif</family><prefer><family>Test Sans</family><family>Test Adwaita</family></prefer></alias>
<alias><family>system-ui</family><prefer><family>Test Adwaita</family><family>Test Cantarell</family></prefer></alias>
</fontconfig>`
	cfg, err := fontconfig.Parse("/etc/fonts/fonts.conf", []byte(conf))
	if err != nil {
		t.Fatal(err)
	}
	fcMatch := ""
	file := filepath.Join(t.TempDir(), "fonts.conf")
	if usesFontconfig(runtime.GOOS) {
		fcMatch, _ = exec.LookPath("fc-match")
		if err := os.WriteFile(file, []byte(conf), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ chosen, want string }{
		{"Test Segoe", "Test Adwaita"},
		{"Unknown", "Test Sans"},
		{"Test Cantarell", "Test Cantarell"}, // installed
		{"system-ui", "Test Cantarell"},
	} {
		useSettings(t, cfg, &fontconfig.Desktop{UI: fontconfig.DesktopFont{Family: tc.chosen}}, "en-us")
		installedFonts = func() *Index { return NewIndex(fonts, nil) }
		p := preferred("linux", "system-ui", "")
		if f, _ := Match(fonts, p, 400, false); f.Family != tc.want {
			t.Errorf("%s: %q, want %q; Preferred gives %q", tc.chosen, f.Family, tc.want, p)
		}
		if fcMatch == "" {
			continue
		}
		cmd := exec.Command(fcMatch, "--format", "%{family[0]}", strings.ReplaceAll(tc.chosen, "-", `\-`)+":lang=en")
		cmd.Env = append(os.Environ(), "FC_LANG=en", "FONTCONFIG_FILE="+file)
		if out, err := cmd.Output(); err != nil || string(out) != tc.want {
			t.Errorf("%s: fc-match gives %q, want %q; %v", tc.chosen, out, tc.want, err)
		}
	}
	// A missing monospace font does not lead to a proportional one.
	useSettings(t, cfg, &fontconfig.Desktop{Monospace: fontconfig.DesktopFont{Family: "Unknown"}}, "en-us")
	installedFonts = func() *Index { return NewIndex(fonts, nil) }
	if p := preferred("linux", "monospace", ""); slices.Contains(p, "Test Sans") {
		t.Errorf("monospace: %q", p)
	}
}

// fontconfig takes English where the locale is C or not set (#152).
func TestLocaleLang(t *testing.T) {
	for _, tc := range []struct{ all, lang, want string }{
		{"", "", "en"}, {"", "C", "en"}, {"", "C.UTF-8", "en"}, {"POSIX", "de_DE.UTF-8", "en"},
		{"", "de_DE.UTF-8", "de-de"}, {"ja_JP", "C", "ja-jp"}, {"", "c", "en"}, {"", "/usr/x", "en"},
		{"UTF-8", "de_DE", "de-de"}, {"", "UTF-8", "en"},
	} {
		t.Setenv("FC_LANG", "")
		t.Setenv("LC_CTYPE", "")
		t.Setenv("LC_ALL", tc.all)
		t.Setenv("LANG", tc.lang)
		if got := localeLang(); got != tc.want {
			t.Errorf("LC_ALL=%q LANG=%q: %q, want %q", tc.all, tc.lang, got, tc.want)
		}
	}
}

// TestConfigLang compares the languages of locales with fontconfig's own.
func TestConfigLang(t *testing.T) {
	bin := ""
	if usesFontconfig(runtime.GOOS) {
		bin, _ = exec.LookPath("fc-pattern")
	}
	for in, want := range map[string]string{
		"ja_JP": "ja", "ar_EG": "ar", "en_US": "en", "sr_RS@latin": "sr", "nb_NO": "nb", "fil_PH": "fil", "pa_IN": "pa",
		"pa_PK": "pa-pk", "zh_CN": "zh-cn", "zh_HK": "zh-hk", "zh_MO": "zh-mo", "zh_SG": "zh-sg", "zh_TW": "zh-tw",
		"az_AZ": "az-az", "az_IR": "az-ir", "ber_DZ": "ber-dz", "ber_MA": "ber-ma", "ku_AM": "ku-am", "ku_IQ": "ku-iq",
		"ku_IR": "ku-ir", "ku_TR": "ku-tr", "mn_CN": "mn-cn", "mn_MN": "mn-mn", "pap_AN": "pap-an", "pap_AW": "pap-aw",
		"ps_AF": "ps-af", "ps_PK": "ps-pk", "ti_ER": "ti-er", "ti_ET": "ti-et", "und_zsye": "und-zsye",
	} {
		if got := configLang(fontconfig.NormalizeLang(in)); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
		if bin == "" || testing.Short() {
			continue
		}
		cmd := exec.Command(bin, "-c", "--format", "%{lang}", "Foo")
		cmd.Env = append(os.Environ(), "FC_LANG="+in, "FONTCONFIG_FILE=/dev/null")
		if out, err := cmd.Output(); err != nil || !strings.EqualFold(string(out), want) {
			t.Errorf("%s: fontconfig gives %q, %v; want %q", in, out, err, want)
		}
	}
	// BCP 47 tags with a script, which no locale has.
	for in, want := range map[string]string{
		"zh-hant": "zh-tw", "zh-hans": "zh-cn", "zh-hant-hk": "zh-hk", "zh-hans-hk": "zh-cn", "sr-latn-rs": "sr", "a": "", "": "",
	} {
		if got := configLang(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestLangLetters(t *testing.T) {
	for lang, script := range map[string]string{
		"en": "Latn", "xx": "Latn", "dv": "Thaa", "ff-adlm": "Latn", "cmn-tw": "Hant", "en-us": "Latn", "sr": "Cyrl", "sr-latn": "Latn", "ja": "Jpan", "ko-kr": "Kore",
		"zh-cn": "Hans", "zh": "Hans", "zh-tw": "Hant", "zh-hk": "Hant", "fa": "Arab", "pa-pk": "Arab", "he": "Hebr",
	} {
		if got := langLetters(lang); got == "" || got != scriptLetters[script] {
			t.Errorf("langLetters(%q) = %q, want the letters of %s", lang, got, script)
		}
	}
	for _, lang := range []string{"", "und", "und-zsye", "?!"} {
		if got := langLetters(lang); got != "" {
			t.Errorf("langLetters(%q) = %q, want none", lang, got)
		}
	}
}

func BenchmarkPreferred(b *testing.B) {
	Preferred("sans-serif", "en")
	b.ResetTimer()
	for range b.N {
		Preferred("sans-serif", "en")
	}
}
