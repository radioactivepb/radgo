package ini

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// With Quotes and InlineComments, a line of quote characters must parse
// in linear time (#252): the delimiter is found once per line, not once
// per quote.
func TestQuoteLineLinear(t *testing.T) {
	o := Options{Quotes: true, InlineComments: true}
	small := 25_000
	if testutil.RaceEnabled {
		small = 5_000
	}
	testutil.CheckGrowth(t, small, 8*small, 1.6, func(n int) func() {
		data := bytes.Repeat([]byte("'"), n)
		return func() { Parse(data, o) }
	})
}

// A quote opens a value only right after the delimiter and blanks.
func TestQuoteAfterDelimiter(t *testing.T) {
	o := Options{Quotes: true, InlineComments: true}
	for _, c := range []struct{ in, want string }{
		{"k = 'a ; b' ; c", "a ; b"},
		{"k = \"a # b\"", "a # b"},
		{"k = x 'a ; b'", "x 'a"},
		{"'k ; = v", ""},
		{"k = 'a' 'b ; c'", "'a' 'b"},
	} {
		f, err := Parse([]byte(c.in), o)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if k := f.Sections[0].Keys; len(k) != 1 || k[0].Value != c.want {
			t.Errorf("%q: keys %+v, want value %q", c.in, k, c.want)
		}
	}
}
