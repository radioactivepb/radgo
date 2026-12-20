package cldrdata

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
	"git.radon.win/radon/radlib-go/v2/intl/locale"
)

func testStore(t *testing.T, lines string) *Store {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	zw.Write([]byte(lines))
	zw.Close()
	return New(b.Bytes())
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
