package cascade

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radlib-go/v2/web/css/selector"
	"git.radon.win/radon/radlib-go/v2/web/html"
)

// fanLoader serves sheets that each @import two new URLs, so the chain
// check alone allows 2+4+...+2^16 imports from one sheet.
func fanLoader(calls *int) Loader {
	return func(u string) (*Sheet, error) {
		*calls++
		return NewSheet(fmt.Sprintf(`@import "%s/a"; @import "%s/b"; x-a { color: red }`, u, u), Author), nil
	}
}

func styleOnce(c *Cascade) {
	doc := html.ParseString("<x-a></x-a>")
	c.Style(selector.HTML(doc.FirstChild.LastChild.FirstChild), Options{})
}

// TestMaxImports: the @imports of one added sheet are limited in total
// (api-review/radlib.md: N distinct imports per sheet gave N^16 Loader
// calls). Zero MaxImports means DefaultMaxImports, negative no limit.
func TestMaxImports(t *testing.T) {
	if DefaultMaxImports != 1000 {
		t.Fatalf("DefaultMaxImports = %d", DefaultMaxImports)
	}
	for _, tc := range []struct{ max, want int }{{0, 1000}, {10, 10}, {-1, 1<<16 - 1}} {
		calls := 0
		c := New(nil)
		c.Loader = fanLoader(&calls)
		c.MaxImports = tc.max
		main := NewSheet(`@import "x";`, Author)
		main.URL = "https://x.test/"
		c.Add(main)
		styleOnce(c)
		if calls != tc.want {
			t.Errorf("MaxImports %d: %d Loader calls, want %d", tc.max, calls, tc.want)
		}
	}
}
