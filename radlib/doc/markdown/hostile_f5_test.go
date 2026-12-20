package markdown

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Regression tests for the 0.2.0 confirming review, pass 5 (#415, #416,
// #417). Each was quadratic or worse with GFM defaults or Smart.

func f5Linear(t *testing.T, opt *Options, f func(n int) string) {
	t.Helper()
	testutil.CheckGrowth(t, 2000, 16000, 1.6, func(n int) func() {
		src := []byte(f(n))
		return func() { Parse(src, opt) }
	})
}

// #415: openers_bottom holds positions, as in cmark, so a bound taken
// from a delimiter that a later match removes still stops the search.
func TestStrikethroughDelimsLinear(t *testing.T) {
	opt := &Options{Strikethrough: true}
	if got, want := string(ToHTML([]byte("~*_a~*_a ~~x~~"), opt)), "<p><del>*_a</del>*_a <del>x</del></p>\n"; got != want {
		t.Errorf("ToHTML = %q, want %q", got, want)
	}
	t.Run("star-then-tilde", func(t *testing.T) {
		f5Linear(t, opt, func(n int) string { return strings.Repeat("*a ", n) + strings.Repeat("~~*", n) })
	})
	t.Run("tilde-star-underscore", func(t *testing.T) {
		f5Linear(t, opt, func(n int) string { return strings.Repeat("~*_a", n) })
	})
}

// #416: the "www." candidates in one domain-like run share one scan.
// A candidate after an underscore is judged on its own segments.
func TestAutolinkWWWLinear(t *testing.T) {
	opt := &Options{Autolinks: true}
	for src, want := range map[string]string{
		"www._www.x":    `<p>www._<a href="http://www.x">www.x</a></p>` + "\n",
		"www.a_b.www.c": `<p><a href="http://www.a_b.www.c">www.a_b.www.c</a></p>` + "\n",
		"www.a.b_c.d":   "<p>www.a.b_c.d</p>\n",
		"www.a.b)))":    `<p><a href="http://www.a.b">www.a.b</a>)))</p>` + "\n",
		"(www.a.b))":    `<p>(<a href="http://www.a.b">www.a.b</a>))</p>` + "\n",
	} {
		if got := string(ToHTML([]byte(src), opt)); got != want {
			t.Errorf("ToHTML(%q) = %q, want %q", src, got, want)
		}
	}
	f5Linear(t, opt, func(n int) string { return strings.Repeat("www._", n) })
	// linkEnd counted the parentheses again for every trailing ')'.
	f5Linear(t, opt, func(n int) string { return "www.a.b" + strings.Repeat(")", 4*n) })
}

// #417: an opener search follows the closer's own character, so closing
// quotes do not walk back over unmatched '*' openers.
func TestSmartQuotesOtherDelimsLinear(t *testing.T) {
	opt := &Options{Smart: true}
	if got, want := string(ToHTML([]byte("*a 'b *a 'b c' c'"), opt)), "<p>*a ‘b *a ‘b c’ c’</p>\n"; got != want {
		t.Errorf("ToHTML = %q, want %q", got, want)
	}
	f5Linear(t, opt, func(n int) string { return strings.Repeat("*a 'b ", n) + strings.Repeat("c' ", n) })
}
