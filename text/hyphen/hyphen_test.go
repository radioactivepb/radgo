package hyphen

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// TestGolden checks the engine against libhyphen's output (testdata/*.golden,
// made with testdata/horacle.c) for small dictionaries written for these
// tests: non-standard breaks, compound levels, an 8-bit encoding and
// UTF-8 edge cases.
func TestGolden(t *testing.T) {
	for _, name := range []string{"nonstd", "compound", "latin1", "utf8edge"} {
		t.Run(name, func(t *testing.T) {
			d, err := Open("testdata/" + name + ".dic")
			if err != nil {
				t.Fatal(err)
			}
			words, _ := os.ReadFile("testdata/" + name + ".words")
			golden, _ := os.ReadFile("testdata/" + name + ".golden")
			want := strings.Split(strings.TrimSuffix(string(golden), "\n"), "\n")
			for i, w := range strings.Split(strings.TrimSuffix(string(words), "\n"), "\n") {
				if got := d.raw([]byte(w)); got != want[i] {
					t.Errorf("%q:\n got  %q\n want %q", w, got, want[i])
				}
			}
		})
	}
}

func TestHyphenate(t *testing.T) {
	d, err := Open("testdata/nonstd.dic")
	if err != nil {
		t.Fatal(err)
	}
	for word, want := range map[string]string{
		"Schiffahrt": "Schiff-fah-rt",
		"Zucker":     "Zuk-ker",
		"asszony":    "asz-szo-ny",
		"abc":        "abc",
		"":           "",
	} {
		if got := d.Hyphenated(word, "-"); got != want {
			t.Errorf("%q: got %q want %q", word, got, want)
		}
	}
	br := d.Hyphenate("Zucker")
	if len(br) != 1 || br[0] != (Break{Offset: 3, Start: 2, End: 4, Before: "k", After: "k"}) || br[0].Standard() {
		t.Errorf("Zucker: %+v", br)
	}

	l1, err := Open("testdata/latin1.dic")
	if err != nil {
		t.Fatal(err)
	}
	if l1.Encoding() != "ISO8859-1" {
		t.Error(l1.Encoding())
	}
	if got := l1.Hyphenated("Détester", "-"); got != "Dé-t-es-t-er" {
		t.Errorf("latin1: %q", got)
	}
	if got := l1.Hyphenate("Straße€"); got != nil {
		t.Errorf("unencodable word: %v", got)
	}
	if got := d.Hyphenate("\xff\xfe"); got != nil {
		t.Errorf("invalid UTF-8: %v", got)
	}
}

func TestTeX(t *testing.T) {
	const src = `% hyphenmins:
%     typesetting:
%         left: 1
%         right: 2
\patterns{
.hy3p he2n hena4 hen5at hy3ph 1na n2at 1tio 2io o2n
}
\hyphenation{ta-ble as-so-ciate}`
	d, err := ParseTeX([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if l, r := d.Min(); l != 1 || r != 2 {
		t.Errorf("Min %d %d", l, r)
	}
	if got := d.Hyphenated("hyphenation", "-"); got != "hy-phen-ation" {
		t.Errorf("got %q", got)
	}
	if got := d.Hyphenated("Table", "\u00ad"); got != "Ta\u00adble" {
		t.Errorf("exception: %q", got)
	}
	if got := d.WithMin(3, 3).Hyphenated("associate", "-"); got != "asso-ciate" {
		t.Errorf("WithMin: %q", got)
	}
	if got := d.Points("hyphenation"); !slices.Equal(got, []int{2, 6}) {
		t.Errorf("Points %v", got)
	}
	if _, err := ParseTeX([]byte("no patterns here")); err != ErrBadDictionary {
		t.Errorf("err %v", err)
	}
	empty, err := ParseTeX([]byte(`\patterns{}`))
	if err != nil || empty.Hyphenate("anything") != nil {
		t.Errorf("empty patterns: %v", err)
	}
}

func TestParseErrors(t *testing.T) {
	for _, s := range []string{"", "UTF-8\n", "UTF-8\n% only a comment\n"} {
		if _, err := Parse([]byte(s)); err != ErrBadDictionary {
			t.Errorf("%q: %v", s, err)
		}
	}
	d, err := Parse([]byte("UTF-8\n1a1\n" + strings.Repeat("b", 150) + "1\n"))
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Warnings()
}

func TestFindIn(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"hyph_de_DE.dic", "hyph_en.dic", "hyph_pt_BR.dic"} {
		os.WriteFile(dir+"/"+n, []byte("UTF-8\n1a1\n"), 0o644)
	}
	for lang, want := range map[string]string{
		"de_DE": "hyph_de_DE.dic", "de-DE": "hyph_de_DE.dic", "de_AT": "hyph_de_DE.dic",
		"en_GB": "hyph_en.dic", "pt": "hyph_pt_BR.dic", "fr": "",
	} {
		p, err := FindIn(lang, dir)
		if want == "" {
			if err != ErrNotFound {
				t.Errorf("%s: %v", lang, err)
			}
			continue
		}
		if err != nil || !strings.HasSuffix(filepath.ToSlash(p), "/"+want) {
			t.Errorf("%s: %q %v", lang, p, err)
		}
	}
	t.Setenv("HYPHPATH", dir)
	if l := Languages(); !slices.Contains(l, "de_DE") {
		t.Errorf("Languages %v", l)
	}
	if _, err := OpenLang("en"); err != nil {
		t.Error(err)
	}
}

func FuzzParse(f *testing.F) {
	for _, n := range []string{"nonstd", "compound", "latin1", "utf8edge"} {
		b, _ := os.ReadFile("testdata/" + n + ".dic")
		f.Add(b, "schiffahrt")
	}
	f.Add([]byte("UTF-8\nNEXTLEVEL\nNEXTLEVEL\n1-1/=,1,9\n"), "a-b")
	f.Fuzz(func(t *testing.T, data []byte, word string) {
		d, err := Parse(data)
		if err != nil {
			return
		}
		last := -1
		for _, b := range d.Hyphenate(word) {
			if b.Offset <= last || b.Offset <= 0 || b.Offset >= len(word) ||
				b.Start < 0 || b.Start > b.End || b.End > len(word) {
				t.Fatalf("bad break %+v in %q (%d bytes)", b, word, len(word))
			}
			last = b.Offset
		}
		_ = d.Hyphenated(word, "-")
	})
}

func FuzzParseTeX(f *testing.F) {
	f.Add("a1b .c2d 3e", "x-y", "abcde")
	f.Fuzz(func(t *testing.T, pats, exc, word string) {
		d, err := ParsePatterns(pats, exc, 1, 1)
		if err != nil {
			return
		}
		for _, b := range d.Hyphenate(word) {
			if b.Offset <= 0 || b.Offset >= len(word) {
				t.Fatalf("bad break %+v in %q", b, word)
			}
		}
	})
}

// TestLongWords guards against work that grows faster than the word:
// 100 000 characters of each shape must take well under a second.
func TestLongWords(t *testing.T) {
	d, err := ParseTeX([]byte(`\patterns{.hy3p he2n hena4 hen5at 1na n2at 1tio 2io o2n a1b}`))
	if err != nil {
		t.Fatal(err)
	}
	nonstd, err := Open("testdata/nonstd.dic")
	if err != nil {
		t.Fatal(err)
	}
	for _, unit := range []string{"-", "a-", "ab", "hyphenation-", "’", "a–", "ffa", "zucker-"} {
		w := strings.Repeat(unit, 100000/len(unit))
		for _, dict := range []*Dict{d, nonstd} {
			start := time.Now()
			dict.Hyphenate(w)
			if el := time.Since(start); el > testutil.Scale(time.Second) {
				t.Errorf("%q x %d: %v", unit, len(w)/len(unit), el)
			}
		}
	}
}
