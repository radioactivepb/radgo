package selector

import (
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
	"git.radon.win/radon/radlib-go/v2/web/html"
)

// "li:has(~ li ~ li)" rescanned the siblings before the anchor for every
// candidate: cubic in the number of siblings (55 s for 4,000 items).
func TestHasSiblingChainLinear(t *testing.T) {
	doc := html.ParseString("<ul>" + strings.Repeat("<li>x</li>", 30000))
	for _, sel := range []string{"li:has(~ li ~ li)", "li:has(~ li)", "li:has(+ li ~ li)"} {
		t0 := time.Now()
		got, err := QueryAll(doc, sel)
		if err != nil {
			t.Fatal(err)
		}
		if d := time.Since(t0); d > testutil.Scale(3*time.Second) {
			t.Errorf("%s took %v", sel, d)
		}
		want := 30000 - 1
		if sel == "li:has(~ li ~ li)" || sel == "li:has(+ li ~ li)" {
			want = 30000 - 2
		}
		if len(got) != want {
			t.Errorf("%s matched %d, want %d", sel, len(got), want)
		}
	}
}

func TestHostileSelectorParse(t *testing.T) {
	for name, s := range map[string]string{
		"nested :is":  strings.Repeat(":is(", 100000) + "a" + strings.Repeat(")", 100000),
		"nested :has": strings.Repeat(":has(", 100000) + "a" + strings.Repeat(")", 100000),
		"long":        strings.Repeat("a ", 100000) + "a",
		"list":        strings.Repeat("a,", 100000) + "a",
	} {
		t0 := time.Now()
		Parse(s, nil)
		if d := time.Since(t0); d > testutil.Scale(3*time.Second) {
			t.Errorf("%s took %v", name, d)
		}
	}
}
