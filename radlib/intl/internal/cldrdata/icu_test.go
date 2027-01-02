package cldrdata

import (
	"bytes"
	"compress/gzip"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/intl/locale"
)

// TestICULocalesIssue107 checks the V8 locale sets built from data/icu.txt
// against what Node 22.23.5 (ICU 78.3) resolves: ListFormat leaves out
// 208 of ICU's 904 locales, NumberFormat 8.
func TestICULocalesIssue107(t *testing.T) {
	for _, c := range []struct {
		svc  Service
		in   []string
		out  []string
		size int
	}{
		{AnyService, []string{"agq", "lag", "za", "bo", "ff", "ff-Adlm", "sr-Latn-ME", "sr-ME"}, []string{"jbo", "la", "co", "ht", "gn", "az-Arab", "nb-SJ", "und", "root"}, 0},
		// ff has no listPattern itself; ff-Adlm has, and makes ff available
		// with its script removed. en-GB has none and validates through en.
		{ListPatterns, []string{"en", "en-GB", "ff", "ii", "csw", "az-Cyrl", "nb", "no"}, []string{"agq", "agq-CM", "bo", "ckb", "haw", "ff-Latn", "jbo"}, 0},
		{NumberElements, []string{"agq", "ii", "csw", "haw", "en-GB"}, []string{"lag", "lkt", "mgo", "za", "lag-TZ", "jbo"}, 0},
	} {
		set := icuLocales(c.svc)
		for _, l := range c.in {
			if !set[l] {
				t.Errorf("service %d: %s not available", c.svc, l)
			}
		}
		for _, l := range c.out {
			if set[l] {
				t.Errorf("service %d: %s available", c.svc, l)
			}
		}
	}
	var own []string // ICU's own list, without the script-removed additions
	for _, line := range strings.Split(icuTxt, "\n") {
		if line != "" && line[0] != '#' {
			l, _, _ := strings.Cut(line, "\t")
			own = append(own, l)
		}
	}
	if len(own) != 904 {
		t.Errorf("icu.txt has %d locales, want 904", len(own))
	}
	for svc, want := range map[Service]int{ListPatterns: 208, NumberElements: 8} {
		set := icuLocales(svc)
		n := 0
		for _, l := range own {
			if !avail(set, l) {
				n++
			}
		}
		if n != want {
			t.Errorf("service %d: %d ICU locales fall back, want %d", svc, n, want)
		}
	}
}

// avail reports whether Lookup finds l or a prefix of it in set, as
// ResolveLocale's lookup does.
func avail(set map[string]bool, l string) bool {
	return locale.Lookup([]string{l}, func(s string) bool { return set[s] }) != ""
}

// TestNewServiceIssue107: a store made with NewService resolves only
// locales available to its service; Resolve on und never maximizes, and
// ResolveAny takes any locale in the store that ICU ships.
func TestNewServiceIssue107(t *testing.T) {
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	zw.Write([]byte("und\tk\troot\nen\tk\ten\nagq\t\t\nlag\tk\tlag\njbo\tk\tjbo\naz\tk\taz\naz-Arab\t\t\nfr\tk\tfr\n"))
	zw.Close()
	gz := b.Bytes()
	s := NewService(&gz, NumberElements)
	for tag, want := range map[string]string{
		"agq": "agq", "lag": "und", "lag-TZ": "und", "jbo": "und", "art-lojban": "und",
		"az-Arab": "az", "fr-QQ": "fr", "und": "und", "und-FR": "und", "en-GB": "en",
	} {
		tg, err := locale.Parse(tag)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Resolve(tg); got != want {
			t.Errorf("Resolve(%s) = %s, want %s", tag, got, want)
		}
	}
	for tag, want := range map[string]string{"lag": "lag", "lag-TZ": "lag", "jbo": "und", "art-lojban": "und", "az-Arab": "az", "agq": "agq", "und-FR": "und"} {
		tg, _ := locale.Parse(tag)
		if got := s.ResolveAny(tg); got != want {
			t.Errorf("ResolveAny(%s) = %s, want %s", tag, got, want)
		}
	}
}
