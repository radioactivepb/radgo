package cldrdata

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/intl/locale"
)

func testStore(t *testing.T, lines string) *Store {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	zw.Write([]byte(lines))
	zw.Close()
	gz := b.Bytes()
	return New(&gz)
}

func TestStore(t *testing.T) {
	s := testStore(t, "und\tk\troot\nen\tk\ten\nen\tn\t"+None+"\nen-US\tesc\ta\\tb\\nc\\\\\nen-US-posix\tk\tposix\n")
	for _, tc := range []struct{ loc, key, want string }{
		{"en-US", "k", "en"}, {"en-US-posix", "k", "posix"}, {"fr", "k", "root"},
		{"en-US", "esc", "a\tb\nc\\"},
	} {
		if v, ok := s.Get(tc.loc, tc.key); !ok || v != tc.want {
			t.Errorf("Get(%q, %q) = %q, %v; want %q", tc.loc, tc.key, v, ok, tc.want)
		}
	}
	if v, ok := s.Get("en-US", "n"); ok {
		t.Errorf("Get(en-US, n) = %q, want none (∅∅∅ stops inheritance)", v)
	}
	if !s.Has("en-US") || s.Has("en-GB") {
		t.Error("Has wrong")
	}
	for tag, want := range map[string]string{
		"en-US": "en-US", "EN-us-POSIX": "en-US-posix", "en-US-posix-zzzzz": "en-US-posix",
		"en-GB": "en", "de": "und",
	} {
		tg, err := locale.Parse(tag)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Resolve(tg); got != want {
			t.Errorf("Resolve(%q) = %q, want %q", tag, got, want)
		}
	}
}

// TestResolveManyVariants checks that Resolve stays linear in the tag
// length. Lookup tried and hashed every truncation of a base name with
// thousands of variants, which no store locale can match.
func TestResolveManyVariants(t *testing.T) {
	// Enough locales that the map hashes its keys, as the real stores do.
	lines := "und\tk\troot\nen\tk\ten\nen-US\tk\tus\n"
	for i := 0; i < 500; i++ {
		lines += fmt.Sprintf("x%03d\tk\tv\n", i)
	}
	s := testStore(t, lines)
	mk := func(n int) locale.Tag {
		b := []byte("en-US")
		for i := 0; i < n; i++ {
			b = fmt.Appendf(b, "-v%06d", i)
		}
		tag, err := locale.Parse(string(b))
		if err != nil {
			t.Fatal(err)
		}
		return tag.Canonical()
	}
	if got := s.Resolve(mk(256000)); got != "en-US" {
		t.Errorf("Resolve = %q, want en-US", got)
	}
	// Trying and hashing every truncation of the base name was quadratic
	// in its length (d62ba4b); check the growth, not the time.
	testutil.CheckGrowth(t, 32000, 256000, 1.6, func(n int) func() {
		tag := mk(n)
		return func() { s.Resolve(tag) }
	})
}

// TestFallbackIssue102: a tag Resolve maps only to root becomes
// DefaultLocale with no keywords; any other tag is kept as it is.
func TestFallbackIssue102(t *testing.T) {
	s := testStore(t, "und\tk\troot\nen\tk\ten\nen-US\tk\tus\nfr\tk\tfr\n")
	for _, tc := range []struct {
		tag, want string
		ok        bool
	}{
		{"zz-QQ", "en-US", false}, {"und", "en-US", false}, {"und-QQ", "en-US", false},
		{"zz-u-nu-arab", "en-US", false}, {"fr-QQ", "fr-QQ", true}, {"fr-u-nu-arab", "fr-u-nu-arab", true},
	} {
		in, err := locale.Parse(tc.tag)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := s.Fallback(in)
		if got.String() != tc.want || ok != tc.ok {
			t.Errorf("Fallback(%s) = %s, %v; want %s, %v", tc.tag, got, ok, tc.want, tc.ok)
		}
	}
}

// TestPack: a packed file has the lines of the plain one, for a Store and
// for other programs, and a Store reads only the members it needs.
func TestPack(t *testing.T) {
	var lines strings.Builder
	var langs []string
	for i := range 60 {
		lang := fmt.Sprintf("q%c%c", 'a'+i/26, 'a'+i%26)
		langs = append(langs, lang, lang+"-DE", lang+"-Latn-DE")
		for k := range 200 {
			fmt.Fprintf(&lines, "%s\tkey.%d\tvalue %d of %s\\t\n", lang, k, k*i, lang)
		}
		fmt.Fprintf(&lines, "%s-DE\t\t\n%s-Latn-DE\tkey.1\t%s\n", lang, lang, None)
	}
	lines.WriteString("und\tkey.1\troot\nund\tkey.root\troot")
	langs = append(langs, "und")
	gz, err := Pack(lines.String())
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(zr); err != nil || string(b) != lines.String() {
		t.Errorf("gzip reads %d bytes, %v; want %d", len(b), err, lines.Len())
	}
	members, _, ok := index(gz)
	if !ok || len(members) < 5 {
		t.Fatalf("%d members, %v", len(members), ok)
	}
	plain, packed := testStore(t, lines.String()), New(&gz)
	plain.load()
	if v, ok := packed.Get("qaa-DE", "key.root"); !ok || v != "root" {
		t.Errorf("Get(qaa-DE, key.root) = %q, %v", v, ok)
	}
	read := 0
	for _, m := range packed.m {
		if m.in.text != nil && m.m != nil {
			read++
		}
	}
	if read != 3 { // qaa-DE, qaa and und
		t.Errorf("Get read %d locales, want 3", read)
	}
	got := packed.Locales()
	slices.Sort(got)
	slices.Sort(langs)
	if !slices.Equal(got, langs) || packed.longest != plain.longest {
		t.Errorf("Locales() has %d, the longest of %d bytes; want %d, %d", len(got), packed.longest, len(langs), plain.longest)
	}
	for _, l := range append(langs, "de", "qaa-FR") {
		if p, q := plain.Prefix(l, "key."), packed.Prefix(l, "key."); !maps.Equal(p, q) || len(p) == 0 {
			t.Errorf("Prefix(%s): %d and %d values", l, len(p), len(q))
		}
		if p, q := plain.Local(l, ""), packed.Local(l, ""); !maps.Equal(p, q) {
			t.Errorf("Local(%s): %q and %q", l, p, q)
		}
		if plain.Has(l) != packed.Has(l) {
			t.Errorf("Has(%s) differs", l)
		}
	}
	// A small file needs no index.
	if gz, err = Pack("und\tk\tv\n"); err != nil {
		t.Fatal(err)
	}
	if v, _ := New(&gz).Get("en", "k"); v != "v" {
		t.Errorf("Get from a small file = %q", v)
	}
}

// TestConcurrent is for the race detector.
func TestConcurrent(t *testing.T) {
	var lines strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&lines, "l%04d\tk\tvalue %d, some more text for a longer line\n", i, i)
	}
	gz, err := Pack(lines.String())
	if err != nil {
		t.Fatal(err)
	}
	s := New(&gz)
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := g; i < 3000; i += 3 {
				if v, _ := s.Get(fmt.Sprintf("l%04d", i), "k"); !strings.HasPrefix(v, fmt.Sprintf("value %d,", i)) {
					t.Errorf("l%04d has %q", i, v)
				}
			}
		}()
	}
	wg.Wait()
}
