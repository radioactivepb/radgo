package annotations

import (
	"errors"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/emoji"
)

func TestAnnotationsLoadEveryLocale(t *testing.T) {
	locs := Locales()
	if len(locs) < 150 || !slices.Contains(locs, "en") || !slices.Contains(locs, "de") {
		t.Fatalf("Locales() = %d: %v", len(locs), locs)
	}
	up := emoji.Lookup("👍")
	withKw := 0 // some CLDR locales have names for only part of the set
	for _, loc := range locs {
		a, err := Load(loc)
		if err != nil {
			t.Errorf("Load(%s): %v", loc, err)
			continue
		}
		if a.Locale() != loc {
			t.Errorf("Load(%s).Locale() = %s", loc, a.Locale())
		}
		if a.Name(up) == "" {
			t.Errorf("%s: no name for 👍", loc)
		}
		if kw := a.Keywords(up); kw == nil {
			t.Errorf("%s: no keywords for 👍", loc)
		} else if loc == "en" || !slices.Equal(kw, emoji.English().Keywords(up)) {
			withKw++
		}
		// Every chain ends at the built-in English.
		p := a
		for p.Parent() != nil {
			p = p.Parent()
		}
		if p != emoji.English() {
			t.Errorf("%s: chain ends at %s", loc, p.Locale())
		}
	}
	if withKw < 120 {
		t.Errorf("only %d locales have keywords for 👍", withKw)
	}
	if b, _ := Load("de"); b != mustAnnotationsLoad(t, "de") {
		t.Error("Load is not cached")
	}
}

func mustAnnotationsLoad(t *testing.T, tag string) *emoji.Annotations {
	t.Helper()
	a, err := Load(tag)
	if err != nil {
		t.Fatalf("Load(%s): %v", tag, err)
	}
	return a
}

func TestAnnotationsResolve(t *testing.T) {
	for tag, want := range map[string]string{
		"de": "de", "de-AT": "de", "de-CH": "de-CH", "DE_ch": "de-CH", "de-CH-1996": "de-CH",
		"zh": "zh", "zh-CN": "zh", "zh-TW": "zh-Hant", "zh-HK": "zh-Hant-HK", "zh-Hant-MO": "zh-Hant-HK", "zh-MO": "zh-Hant-HK",
		"sr": "sr", "sr-ME": "sr-Latn", "sr-Latn-BA": "sr-Latn-BA", "en-US": "en", "en-GB": "en-GB",
		"en-NZ": "en-001", "pt-BR": "pt", "pt-AO": "pt-PT", "nb": "no", "iw": "he", "es-AR": "es-419", "hi-Latn": "hi-Latn", "ca-ES-valencia": "ca", "fr-CA": "fr-CA", "fr-BE": "fr",
	} {
		got := mustAnnotationsLoad(t, tag).Locale()
		if got != want {
			t.Errorf("Load(%s) = %s, want %s", tag, got, want)
		}
	}
	for _, tag := range []string{"xx", "und", "zxx"} {
		if _, err := Load(tag); !errors.Is(err, ErrNoLocale) {
			t.Errorf("Load(%s): %v", tag, err)
		}
	}
	if _, err := Load("not a tag!"); err == nil {
		t.Error("bad tag accepted")
	}
	// A locale's group names are found the same way.
	for _, tag := range []string{"de-AT", "zh-TW", "zh-HK", "sr-ME", "nb", "iw", "es-AR", "pt-AO"} {
		g := emoji.Groups()[3]
		a, okA := g.NameIn(tag)
		b, okB := g.NameIn(mustAnnotationsLoad(t, tag).Locale())
		if a != b || !okA || !okB {
			t.Errorf("group name in %s: %q %v and %q %v", tag, a, okA, b, okB)
		}
	}
	deCH := mustAnnotationsLoad(t, "de-CH")
	if deCH.Parent() != mustAnnotationsLoad(t, "de") {
		t.Error("de-CH parent")
	}
	if got := deCH.Name(emoji.Lookup("👍")); got != "Daumen hoch" {
		t.Errorf("de-CH name %q", got)
	}
}

func TestAnnotationsSearch(t *testing.T) {
	de := mustAnnotationsLoad(t, "de")
	if got := de.Search("katze", 1); len(got) != 1 || got[0].String() != "🐈" {
		t.Errorf("Search(katze) = %v", got)
	}
	ja := mustAnnotationsLoad(t, "ja")
	if got := ja.Search("猫", 0); len(got) < 5 {
		t.Errorf("Search(猫) = %v", got)
	}
}
