package cascade

import (
	"fmt"
	"runtime"
	"testing"

	"git.radon.win/radon/radlib-go/web/css"
	"git.radon.win/radon/radlib-go/web/css/selector"
	"git.radon.win/radon/radlib-go/web/html"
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
