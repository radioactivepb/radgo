package emoji

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
)

func emojiSearchStrings(a *Annotations, q string, max int) []string {
	var out []string
	for _, e := range a.Search(q, max) {
		out = append(out, e.String())
	}
	return out
}

func TestEmojiEnglish(t *testing.T) {
	en := English()
	if en.Locale() != "en" || en.Parent() != nil {
		t.Fatalf("English() locale %q parent %v", en.Locale(), en.Parent())
	}
	up := Lookup("👍")
	if got := en.Name(up.WithTone(Medium)); got != "thumbs up: medium skin tone" {
		t.Errorf("Name = %q", got)
	}
	if kw := en.Keywords(up); !slices.Contains(kw, "+1") || !slices.Equal(kw, en.Keywords(up.WithTone(Dark))) {
		t.Errorf("Keywords = %v", kw)
	}
	// Every emoji has a name (CLDR's or emoji-test.txt's), most have keywords.
	noKw := 0
	for _, e := range All() {
		if en.Name(e) == "" {
			t.Errorf("%s: no name", e)
		}
		if e.Base() == e && en.Keywords(e) == nil {
			noKw++
		}
	}
	if noKw > 100 {
		t.Errorf("%d base emoji without keywords", noKw)
	}
}

func TestEmojiSearch(t *testing.T) {
	en := English()
	for _, c := range []struct {
		q     string
		first []string
	}{
		{"cat face", []string{"🐱"}},
		{"CAT", []string{"🐈"}},
		{"thumbs up", []string{"👍"}},
		{"thumbsup", []string{"👍"}},
		{":+1", []string{"👍"}},
		{"red heart", []string{"❤️"}},
		{"flag germany", []string{"🇩🇪"}},
		{"  rock  ", []string{"🪨"}},
	} {
		got := emojiSearchStrings(en, c.q, len(c.first))
		if !slices.Equal(got, c.first) {
			t.Errorf("Search(%q) = %v, want %v first", c.q, got, c.first)
		}
	}
	for _, q := range []string{"", "   ", "::", "zzzzqqq", "cat zzzzqqq"} {
		if got := en.Search(q, 0); got != nil {
			t.Errorf("Search(%q) = %v", q, got)
		}
	}
	all := en.Search("face", 0)
	if len(all) < 50 || len(en.Search("face", 5)) != 5 {
		t.Errorf("Search(face): %d results", len(all))
	}
	for _, e := range en.Search("e", 0) {
		if e.Base() != e || e.Group().Name() == "Component" {
			t.Errorf("Search returned %s", e.Name())
		}
	}
	// Over-long queries are cut, not refused.
	long := strings.Repeat("cat ", 1000)
	if got := en.Search(long, 1); len(got) != 1 {
		t.Errorf("long query: %v", got)
	}
	if got := en.Search(strings.Repeat("é", MaxQueryBytes), 1); got != nil {
		t.Errorf("é query: %v", got)
	}
}

func TestEmojiReadAnnotations(t *testing.T) {
	parent, err := ReadAnnotations(strings.NewReader("@locale xx\n😀\tparent grin\tgrin\tsmile\n👍\tup\tyes\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	in := "@locale xx-YY\r\n# comment\n\n😀\tchild grin\n👍\t\tok\tok\tfine\n👍🏽\tup medium\tignored\n" +
		"\U0001FAFF\U0001FAFF\tfrom the future\n😺\n"
	_, err = ReadAnnotations(strings.NewReader(in), &ReadOptions{Parent: parent})
	if !errors.Is(err, ErrFormat) {
		t.Fatalf("line without tab: %v", err)
	}
	in = strings.TrimSuffix(in, "😺\n")
	a, err := ReadAnnotations(strings.NewReader(in), &ReadOptions{Parent: parent})
	if err != nil {
		t.Fatal(err)
	}
	grin, up := Lookup("😀"), Lookup("👍")
	if a.Locale() != "xx-YY" || a.Parent() != parent {
		t.Errorf("locale %q", a.Locale())
	}
	if a.Name(grin) != "child grin" || !slices.Equal(a.Keywords(grin), []string{"grin", "smile"}) {
		t.Errorf("grin: %q %v", a.Name(grin), a.Keywords(grin))
	}
	if a.Name(up) != "up" || !slices.Equal(a.Keywords(up), []string{"ok", "fine"}) {
		t.Errorf("up: %q %v", a.Name(up), a.Keywords(up))
	}
	if v := up.WithTone(Medium); a.Name(v) != "up medium" || !slices.Equal(a.Keywords(v), a.Keywords(up)) {
		t.Errorf("variant: %q %v", a.Name(v), a.Keywords(v))
	}
	if cat := Lookup("😺"); a.Name(cat) != cat.Name() || a.Keywords(cat) != nil {
		t.Errorf("fallback: %q %v", a.Name(cat), a.Keywords(cat))
	}
	if got := emojiSearchStrings(a, "fine", 1); !slices.Equal(got, []string{"👍"}) {
		t.Errorf("Search(fine) = %v", got)
	}
	// Unqualified forms are accepted as keys.
	if b, err := ReadAnnotations(strings.NewReader("@locale xx\n☺\tsmiling\n"), nil); err != nil || b.Name(Lookup("☺️")) != "smiling" {
		t.Errorf("unqualified key: %v", err)
	}

	for _, c := range []struct {
		in   string
		opts *ReadOptions
		want error
	}{
		{"", nil, ErrFormat},
		{"😀\tx\n", nil, ErrFormat},
		{"@locale \n", nil, ErrFormat},
		{"@locale a b\n", nil, ErrFormat},
		{"@locale xx\n😀\t\xff\n", nil, ErrFormat},
		{"@locale xx\n" + strings.Repeat("😀\tx\n", 10), &ReadOptions{MaxEntries: 5}, ErrTooLarge},
		{"@locale xx\n" + strings.Repeat("😀\tx\n", 10), &ReadOptions{MaxBytes: 20}, ErrTooLarge},
		{"@locale xx\n😀\t" + strings.Repeat("x", 70<<10) + "\n", nil, ErrTooLarge},
		{"@locale xx\n" + strings.Repeat("😀\tx\n", DefaultMaxAnnotationEntries), nil, ErrTooLarge},
	} {
		if _, err := ReadAnnotations(strings.NewReader(c.in), c.opts); !errors.Is(err, c.want) {
			t.Errorf("ReadAnnotations(%.30q): %v, want %v", c.in, err, c.want)
		}
	}
	// The byte limit counts the bytes read: a file of exactly MaxBytes
	// with no final newline fits.
	const exact = "@locale xx\n😀\tx" // 17 bytes
	if _, err := ReadAnnotations(strings.NewReader(exact), &ReadOptions{MaxBytes: int64(len(exact))}); err != nil {
		t.Errorf("exactly MaxBytes: %v", err)
	}
	if _, err := ReadAnnotations(strings.NewReader(exact), &ReadOptions{MaxBytes: int64(len(exact)) - 1}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxBytes-1: %v", err)
	}
	if _, err := ReadAnnotations(strings.NewReader("@locale xx\n"+strings.Repeat("😀\tx\n", 10)), &ReadOptions{MaxEntries: -1, MaxBytes: -1}); err != nil {
		t.Errorf("unlimited: %v", err)
	}
}

func FuzzEmojiReadAnnotations(f *testing.F) {
	f.Add([]byte("@locale xx\n😀\tgrin\tsmile\n👍🏽\tup\n"))
	f.Add([]byte("@locale en\n\n# c\n☺\t\tk\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		a, err := ReadAnnotations(bytes.NewReader(b), &ReadOptions{Parent: English(), MaxBytes: 1 << 16, MaxEntries: 256})
		if err != nil {
			if a != nil {
				t.Fatal("result with error")
			}
			return
		}
		for _, e := range a.Search(string(b[:min(len(b), 20)]), 3) {
			_ = a.Name(e) + strings.Join(a.Keywords(e), "")
		}
	})
}

func TestEmojiFold(t *testing.T) {
	for _, c := range [][2]string{
		{"ΣΊΣΥΦΟΣ", "σίσυφοσ"},
		{"σίσυφος", "σίσυφοσ"},
		{"\u212Aelvin", "kelvin"}, // Kelvin sign
		{"ſun", "sun"},            // long s
		{"ÉCOLE", "école"},
		{"ß", "ß"}, // simple folding only
	} {
		if got := fold(c[0]); got != c[1] {
			t.Errorf("fold(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}
