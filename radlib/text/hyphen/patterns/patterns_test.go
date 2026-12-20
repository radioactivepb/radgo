package patterns

import (
	"testing"
	"time"
)

func TestOpenAll(t *testing.T) {
	langs := Languages()
	if len(langs) != 77 {
		t.Errorf("%d languages", len(langs))
	}
	for _, l := range langs {
		start := time.Now()
		d, err := Open(l)
		if err != nil {
			t.Errorf("%s: %v", l, err)
			continue
		}
		if el := time.Since(start); testing.Verbose() {
			t.Logf("%s: %v", l, el)
		}
		_ = d.Hyphenate("test")
	}
}

func TestMatch(t *testing.T) {
	for tag, want := range map[string]string{
		"en": "en-us", "en-US": "en-us", "en_GB": "en-gb", "en-AU": "en-gb",
		"de": "de-1996", "de-AT": "de-1996", "de-CH": "de-1996", "de-CH-1901": "de-ch-1901",
		"pt-BR": "pt", "no": "nb", "nb-NO": "nb", "sr-Latn-RS": "sh-latn",
		"el": "el-monoton", "zh-Latn": "zh-latn-pinyin", "la-x-classic": "la-x-classic",
		"xx": "", "": "", "cs": "",
	} {
		if got := file(tag); got != want {
			t.Errorf("%q: got %q want %q", tag, got, want)
		}
	}
}

func TestWords(t *testing.T) {
	for _, c := range []struct{ lang, word, want string }{
		{"en-US", "hyphenation", "hy-phen-ation"},
		{"en-US", "associate", "as-so-ciate"}, // exception
		{"en-GB", "hyphenation", "hy-phen-a-tion"},
		{"de", "Silbentrennung", "Sil-ben-tren-nung"},
		{"fr", "dictionnaire", "dic-tion-naire"},
		{"nb", "hyphenation", ""},
	} {
		d, err := Open(c.lang)
		if err != nil {
			t.Fatal(err)
		}
		got := d.Hyphenated(c.word, "-")
		if c.want != "" && got != c.want {
			t.Errorf("%s %s: got %s want %s", c.lang, c.word, got, c.want)
		}
		if c.want == "" {
			t.Logf("%s %s: %s", c.lang, c.word, got)
		}
	}
}
