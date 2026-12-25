package sanitize

import (
	"errors"
	"net/url"
	"testing"

	"git.radon.win/radon/radgo/radlib/web/html"
)

// FuzzSanitize checks that every output is a fixed point (it re-parses
// to the same tree and sanitizes to itself) and holds only allowed
// markup, under each preset.
func FuzzSanitize(f *testing.F) {
	for _, s := range sanitizeXSSVectors {
		f.Add(s)
	}
	f.Add(`<p><div>a</div><table><tr><td><b><p>x</b></table>`)
	f.Add(`<ul><li><a href="a b" style="color:red">x</a></ul><pre>` + "\n\n" + `y</pre>`)
	f.Add("<p>a</p><pre>\n\n\n\n\n\ncode</pre><pre>&#13;x</pre>")
	base, _ := url.Parse("https://base.example/dir/")
	ugc := UGC()
	ugc.BaseURL = base
	ugc.AllowDataImages = true
	policies := []*Policy{Basic(), UGC(), ugc, StrictText()}
	for _, p := range policies {
		p.MaxBytes = 1 << 16
	}
	f.Fuzz(func(t *testing.T, in string) {
		for _, p := range policies {
			out, err := p.Sanitize(in)
			if err != nil {
				if !errors.Is(err, ErrTooLarge) {
					t.Fatalf("unexpected error %v", err)
				}
				continue
			}
			sanitizeCheck(t, p, in, out)
		}
		_ = PlainText(html.ParseFragment(in, nil)...)
	})
}
