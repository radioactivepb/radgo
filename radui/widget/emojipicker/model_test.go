package emojipicker

import (
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/emoji"
)

func all(*emoji.Emoji) bool { return true }

func TestStringsFilled(t *testing.T) {
	s := Strings{Search: "Suchen"}.filled("en")
	if s.Search != "Suchen" || s.Recent != "Recently used" || s.Flags != "Flags" {
		t.Fatalf("%+v", s)
	}
	v := reflect.ValueOf(s)
	for i := range v.NumField() {
		if v.Field(i).String() == "" {
			t.Errorf("field %s left empty", v.Type().Field(i).Name)
		}
	}
	// Every pickable group has its own label.
	seen := map[string]bool{}
	for _, g := range pickGroups() {
		l := s.group(g.Name())
		if l == g.Name() && l != "Activities" && l != "Objects" && l != "Symbols" && l != "Flags" {
			t.Errorf("group %q has no label", g.Name())
		}
		if seen[l] {
			t.Errorf("label %q used twice", l)
		}
		seen[l] = true
	}
	if s.group("New Group") != "New Group" {
		t.Error("an unknown group keeps its name")
	}
}

func TestGroupLabelsByLocale(t *testing.T) {
	s := Strings{Food: "Essen"}.filled("de-CH")
	if s.Food != "Essen" || s.Flags != "Flaggen" || s.Travel != "Reisen und Orte" || s.Recent != "Recently used" {
		t.Errorf("de-CH: %+v", s)
	}
	en := Strings{}.filled("en")
	for _, loc := range []string{"", "en-GB", "xx", "not a tag!"} {
		if got := (Strings{}).filled(loc); got != en {
			t.Errorf("%q: %+v", loc, got)
		}
	}
}

func TestOptionsDefaults(t *testing.T) {
	var o *Options
	if o.maxRecent() != DefaultMaxRecent || o.annotations() != emoji.English() {
		t.Fatal("nil Options")
	}
	for _, c := range []struct{ in, want int }{{0, DefaultMaxRecent}, {-1, 0}, {5, 5}} {
		if got := (&Options{MaxRecent: c.in}).maxRecent(); got != c.want {
			t.Errorf("MaxRecent %d: %d, want %d", c.in, got, c.want)
		}
	}
}

func TestBuildSections(t *testing.T) {
	str := Strings{}.filled("en")
	secs := buildSections(&str, newFilter(all), nil)
	if len(secs) != 9 {
		t.Fatalf("%d sections, want the 9 groups", len(secs))
	}
	if secs[0].title != "Smileys & emotion" || secs[8].title != "Flags" {
		t.Fatalf("titles %q ... %q", secs[0].title, secs[8].title)
	}
	total := 0
	for _, s := range secs {
		if s.recent || s.group == nil || len(s.items) == 0 {
			t.Fatalf("section %q", s.title)
		}
		for _, e := range s.items {
			if e.Base() != e || e.Group() != s.group {
				t.Fatalf("%q in %q: not a base emoji of the group", e, s.title)
			}
		}
		total += len(s.items)
	}
	if total < 1800 || total > 2200 {
		t.Fatalf("%d base emoji", total)
	}

	// Hiding a group leaves its section out; recents come first and
	// keep their exact variant.
	noFlags := newFilter(func(e *emoji.Emoji) bool { return e.Group().Name() != "Flags" })
	var rl recentList
	rl.max = 5
	rl.set([]string{"\U0001F44D\U0001F3FD", "\U0001F1FA\U0001F1F8", "\U0001F600"})
	secs = buildSections(&str, noFlags, rl.items)
	if len(secs) != 9 || !secs[0].recent || secs[0].title != "Recently used" {
		t.Fatalf("%d sections, first %q", len(secs), secs[0].title)
	}
	if got := strs(secs[0].items); !reflect.DeepEqual(got, []string{"\U0001F44D\U0001F3FD", "\U0001F600"}) {
		t.Fatalf("recent %q (the flag is hidden)", got)
	}
	for _, s := range secs {
		if s.title == "Flags" {
			t.Fatal("Flags shown")
		}
	}
	if secs := buildSections(&str, newFilter(func(*emoji.Emoji) bool { return false }), rl.items); len(secs) != 0 {
		t.Fatalf("%d sections with nothing shown", len(secs))
	}
}

func strs(es []*emoji.Emoji) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.String()
	}
	return out
}

func TestSearch(t *testing.T) {
	a := emoji.English()
	got := search(a, "cat", newFilter(all))
	if len(got) == 0 || !strings.Contains(a.Name(got[0]), "cat") {
		t.Fatalf("cat: %q", strs(got))
	}
	hide := got[0]
	got2 := search(a, "cat", newFilter(func(e *emoji.Emoji) bool { return e != hide }))
	if len(got2) != len(got)-1 || got2[0] == hide {
		t.Fatalf("filter not applied: %q", strs(got2))
	}
	if r := search(a, "zzqqxx", newFilter(all)); len(r) != 0 {
		t.Fatalf("nonsense found %q", strs(r))
	}
	if r := search(a, "   ", newFilter(all)); len(r) != 0 {
		t.Fatal("blank query found something")
	}
}

func TestToned(t *testing.T) {
	f := newFilter(all)
	thumbs := emoji.Lookup("\U0001F44D")
	if got := toned(thumbs, emoji.Medium, f).String(); got != "\U0001F44D\U0001F3FD" {
		t.Fatalf("thumbs medium: %q", got)
	}
	if toned(thumbs, 0, f) != thumbs {
		t.Fatal("no tone")
	}
	grin := emoji.Lookup("\U0001F600")
	if toned(grin, emoji.Dark, f) != grin {
		t.Fatal("an emoji without variants changed")
	}
	// Two-person emoji: one tone gives the all-same variant.
	hands := emoji.Lookup("\U0001F91D") // handshake
	if got := toned(hands, emoji.Dark, f).String(); got != "\U0001F91D\U0001F3FF" {
		t.Fatalf("handshake dark: %q", got)
	}
	holding := emoji.Lookup("\U0001F9D1\u200D\U0001F91D\u200D\U0001F9D1")
	if got := toned(holding, emoji.Light, f).Tones(); !reflect.DeepEqual(got, []emoji.Tone{emoji.Light, emoji.Light}) {
		t.Fatalf("people holding hands light: tones %v", got)
	}
	// A variant the filter hides falls back to the base.
	noTones := newFilter(func(e *emoji.Emoji) bool { return len(e.Tones()) == 0 })
	if toned(thumbs, emoji.Medium, noTones) != thumbs {
		t.Fatal("hidden variant used")
	}
	if validTone(6) != 0 || validTone(emoji.Dark) != emoji.Dark {
		t.Fatal("validTone")
	}
}

func TestToneNamesAndSwatches(t *testing.T) {
	a, str := emoji.English(), Strings{}.filled("en")
	if toneName(a, &str, 0) != "Default" || toneName(a, &str, 9) != "Default" {
		t.Fatal("no tone")
	}
	if n := toneName(a, &str, emoji.Medium); n != "medium skin tone" {
		t.Fatalf("medium: %q", n)
	}
	for _, tn := range tones {
		s := toneSwatch(tn)
		if s == nil || (tn != 0 && !reflect.DeepEqual(s.Tones(), []emoji.Tone{tn})) {
			t.Fatalf("swatch %d: %v", tn, s)
		}
	}
}

func TestVariants(t *testing.T) {
	f := newFilter(all)
	v := variants(emoji.Lookup("\U0001F44D\U0001F3FF"), f)
	if len(v) != 6 || v[0].String() != "\U0001F44D" {
		t.Fatalf("thumbs: %q", strs(v))
	}
	if n := len(variants(emoji.Lookup("\U0001F91D"), f)); n != 26 {
		t.Fatalf("handshake: %d choices, want 26 (base + 25)", n)
	}
	if variants(emoji.Lookup("\U0001F600"), f) != nil || variants(nil, f) != nil {
		t.Fatal("no variants")
	}
	if variants(emoji.Lookup("\U0001F44D"), newFilter(func(e *emoji.Emoji) bool { return len(e.Tones()) == 0 })) != nil {
		t.Fatal("all variants hidden")
	}
}

func TestRecentList(t *testing.T) {
	r := recentList{max: 3}
	r.set([]string{
		"\U0001F600",   // fully qualified
		"\u263A",       // unqualified smiling face: stored qualified
		"not an emoji", //
		"\U0001F600",   // repeat
	})
	if got := r.strings(); !reflect.DeepEqual(got, []string{"\U0001F600", "\u263A\uFE0F"}) {
		t.Fatalf("set: %q", got)
	}
	// Only the first max entries are read.
	r.set([]string{"x", "y", "z", "\U0001F600"})
	if len(r.items) != 0 {
		t.Fatalf("read past max: %q", r.strings())
	}
	// Components, empty and very long strings are dropped.
	r.set([]string{"\U0001F3FB", "", strings.Repeat("\U0001F600", 100)})
	if len(r.items) != 0 {
		t.Fatalf("bad entries kept: %q", r.strings())
	}

	thumbsMed := emoji.Lookup("\U0001F44D\U0001F3FD")
	grin, cat := emoji.Lookup("\U0001F600"), emoji.Lookup("\U0001F431")
	dog := emoji.Lookup("\U0001F436")
	for _, e := range []*emoji.Emoji{grin, cat, thumbsMed} {
		if !r.add(e) {
			t.Fatalf("add %q", e)
		}
	}
	if r.add(thumbsMed) {
		t.Fatal("adding the front one changed the list")
	}
	r.add(cat)
	r.add(dog)
	if got, want := r.strings(), []string{dog.String(), cat.String(), thumbsMed.String()}; !reflect.DeepEqual(got, want) {
		t.Fatalf("list %q, want %q", got, want)
	}
	if r.add(nil) || r.add(emoji.Lookup("\U0001F3FB")) {
		t.Fatal("nil or component added")
	}
	// strings is a copy.
	s := r.strings()
	s[0] = "x"
	if r.strings()[0] == "x" {
		t.Fatal("strings shares the list")
	}
	// Off.
	off := recentList{}
	off.set([]string{"\U0001F600"})
	if off.add(grin) || len(off.items) != 0 {
		t.Fatal("an off list took emoji")
	}
}

func TestMaxEmojiBytes(t *testing.T) {
	for _, e := range emoji.All() {
		if len(e.String()) > maxEmojiBytes {
			t.Fatalf("%q is %d bytes", e, len(e.String()))
		}
	}
}

func FuzzRecentSet(f *testing.F) {
	f.Add("\U0001F600", "\u263A", "x")
	f.Add("\U0001F44D\U0001F3FD", "\U0001F3FB", "\U0001F1FA\U0001F1F8")
	f.Fuzz(func(t *testing.T, a, b, c string) {
		r := recentList{max: 2}
		r.set([]string{a, b, c})
		if len(r.items) > 2 {
			t.Fatalf("%d items", len(r.items))
		}
		seen := map[*emoji.Emoji]bool{}
		for _, e := range r.items {
			if e == nil || seen[e] || isComponent(e) || emoji.Lookup(e.String()) != e {
				t.Fatalf("bad item %v", e)
			}
			seen[e] = true
		}
	})
}
