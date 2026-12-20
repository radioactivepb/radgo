package docx

import (
	"bytes"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Regression tests for the 0.2.0 confirming review, pass 5 (#409).

// #409: parseTree copied an element's text again each time its text
// resumed after a child element (quadratic). Text is now kept per open
// element and set once at the end tag.
func TestTextWithChildElementsLinear(t *testing.T) {
	root, err := parseTree(strings.NewReader(`<w:t xmlns:w="x">ab<w:x/>cd<!--c-->e<![CDATA[f]]><w:t>in</w:t>g</w:t>`), 100)
	if err != nil {
		t.Fatal(err)
	}
	outer := root.kids[0]
	if outer.text != "abcdefg" || outer.kids[1].text != "in" {
		t.Fatalf("text = %q, inner %q; want abcdefg, in", outer.text, outer.kids[1].text)
	}
	testutil.CheckGrowth(t, 4096, 32768, 1.6, func(n int) func() {
		src := `<w:t xmlns:w="x">` + strings.Repeat(`a<w:x/>`, n) + `</w:t>`
		return func() {
			root, err := parseTree(strings.NewReader(src), 1<<22)
			if err != nil || len(root.kids[0].text) != n {
				t.Fatalf("parseTree: %v", err)
			}
		}
	})
	b := f4Docx(`<w:p><w:r><w:t>` + strings.Repeat(`a<w:x/>`, 1000) + `</w:t></w:r></w:p>`)
	d, err := Read(bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(d.Text(), "a"); got != 1000 {
		t.Errorf("Text has %d a's, want 1000", got)
	}
}
