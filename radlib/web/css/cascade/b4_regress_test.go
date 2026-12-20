package cascade

import (
	"fmt"
	"git.radon.win/radon/radlib-go/v2/web/css/media"
	"runtime"
	"testing"

	"git.radon.win/radon/radlib-go/v2/web/css"
	"git.radon.win/radon/radlib-go/v2/web/css/selector"
	"git.radon.win/radon/radlib-go/v2/web/html"
)

// The var() memo (substituteWith) keys on the address of each custom
// property value (fmt %p in substKey.sig) without keeping that value
// alive. Once a Style is collected, a new value can reuse the address
// and is handed the old substitution.
func TestB4SubstMemoStaleAddress(t *testing.T) {
	c := New(nil)
	c.Add(NewSheet("p{--y:var(--x); width:var(--y)}", Author))
	doc := html.ParseString("<p>x")
	el := selector.HTML(doc.Find(func(n *html.Node) bool { return n.IsHTML("p") }))
	for i := 1; i <= 2000; i++ {
		s := c.Style(el, Options{Inline: css.ParseDeclarations(fmt.Sprintf("--x:%dpx", i))})
		want := fmt.Sprintf("%dpx", i)
		if got := css.Serialize(s.Value("width")); got != want {
			t.Fatalf("restyle %d: width = %q, want %q", i, got, want)
		}
		runtime.GC()
	}
}

// HTML and CSS keywords compare ASCII case-insensitively, but
// strings.EqualFold and strings.ToLower also fold U+017F (long s) to
// "s" and U+212A (Kelvin sign) to "k".
func TestB4UnicodeCaseFold(t *testing.T) {
	doc := html.ParseString(`<style type="text/cſſ">p{color:red}</style><link rel="ſtylesheet" href="a.css"><p>x`)
	loads := 0
	ss := DocumentSheets(doc, "", func(u string) (*Sheet, error) { loads++; return NewSheet("", Author), nil })
	if len(ss) != 0 || loads != 0 {
		t.Errorf(`type="text/cſſ" and rel="ſtylesheet": %d sheets, %d loads; want 0, 0`, len(ss), loads)
	}
	if l := media.Parse("(prefers-color-scheme: darK)"); l.Match(&media.Env{ColorScheme: "dark"}) {
		t.Errorf(`"(prefers-color-scheme: darK)" parses as %q and matches a dark env`, l.String())
	}
}
