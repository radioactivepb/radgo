package pdf

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Regression tests for the 0.2.0 confirming review, pass 4 (#386, #387,
// #395, #396). budgetPDF numbers the objects from 1.

func f4Page(t *testing.T, b []byte) *Page {
	t.Helper()
	r, err := Open(bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// #386: page tree nodes that share one /Kids array each pushed all of it,
// and the copies piled up on the walk's stack (256 x len(Kids) items).
func TestPageTreeSharedKids(t *testing.T) {
	const nodes, m = 300, 5000
	objs := []string{"<</Type/Catalog/Pages 3 0 R>>"}
	var kids strings.Builder
	kids.WriteString("[")
	for i := 0; i < m; i++ {
		fmt.Fprintf(&kids, "%d 0 R ", 3+i%nodes)
	}
	kids.WriteString("]")
	objs = append(objs, kids.String()) // object 2
	for i := 0; i < nodes; i++ {
		objs = append(objs, "<</Type/Pages/Kids 2 0 R>>")
	}
	b := budgetPDF(objs...)
	r, err := Open(bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	r.NumPages()
	runtime.ReadMemStats(&m1)
	// Unbounded this allocated about 600 MiB.
	if mb := (m1.TotalAlloc - m0.TotalAlloc) >> 20; mb > 16 {
		t.Fatalf("NumPages of a %d-byte PDF allocated %d MiB", len(b), mb)
	}
}

// #386: nodes that each name a distinct alias of one shared /Kids array
// (N 0 obj 2 0 R endobj) expand it once: the walk is linear, not n x m.
func TestPageTreeSharedKidsAlias(t *testing.T) {
	tree := func(n int) []byte {
		objs := []string{"<</Type/Catalog/Pages 3 0 R>>"}
		var kids strings.Builder
		kids.WriteString("[")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&kids, "%d 0 R ", 3+i)
		}
		kids.WriteString("]")
		objs = append(objs, kids.String()) // object 2
		for i := 0; i < n; i++ {
			objs = append(objs, fmt.Sprintf("<</Type/Pages/Kids %d 0 R>>", 3+n+i))
		}
		for i := 0; i < n; i++ {
			objs = append(objs, "2 0 R")
		}
		return budgetPDF(objs...)
	}
	testutil.CheckGrowth(t, 400, 3200, 1.6, func(n int) func() {
		b := tree(n)
		return func() {
			r, err := Open(bytes.NewReader(b), int64(len(b)), nil)
			if err != nil {
				t.Fatal(err)
			}
			r.NumPages()
		}
	})
}

// #387: the text of one code is capped (maxCodeText runes), so n codes
// give at most n x maxCodeText characters, from a ToUnicode destination or
// a "uni" glyph name of any length.
func TestCodeTextBounded(t *testing.T) {
	const k, n = 5000, 5000
	for _, mode := range []string{"tounicode", "differences"} {
		content := "BT /F1 12 Tf <" + strings.Repeat("02", n) + "> Tj ET"
		cm := "1 begincodespacerange\n<00><ff>\nendcodespacerange\n1 beginbfchar\n<02> <" + strings.Repeat("0041", k) + ">\nendbfchar\n"
		font := "<</Type/Font/Subtype/Type1/BaseFont/Helvetica/FirstChar 2/Widths[500]/ToUnicode 6 0 R>>"
		if mode == "differences" {
			font = "<</Type/Font/Subtype/Type1/BaseFont/Helvetica/FirstChar 2/Widths[500]/Encoding<</Differences[2/uni" + strings.Repeat("0041", k) + "]>>>>"
		}
		p := f4Page(t, budgetPDF(
			"<</Type/Catalog/Pages 2 0 R>>",
			"<</Type/Pages/Kids[3 0 R]/Count 1>>",
			"<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Resources<</Font<</F1 5 0 R>>>>/Contents 4 0 R>>",
			fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(content), content),
			font,
			fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(cm), cm),
		))
		s, err := p.Text()
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(s, "A"); got > n*maxCodeText {
			t.Errorf("%s: %d codes gave %d letters, want at most %d", mode, n, got, n*maxCodeText)
		}
	}
	if got := capCodeText(strings.Repeat("é", 100)); got != strings.Repeat("é", maxCodeText) {
		t.Errorf("capCodeText cut to %q", got)
	}
	if got := glyphUnicode("uni00410042"); got != "AB" {
		t.Errorf(`glyphUnicode("uni00410042") = %q`, got)
	}
}

// #395: codespace ranges are scanned for each code, so a CMap keeps at
// most maxCodespaceRanges of them, without repeats.
func TestCMapCodespaceRangesCapped(t *testing.T) {
	c := parseCMap([]byte("begincodespacerange\n"+strings.Repeat("<01><01>\n", 1000)+
		"endcodespacerange\nbegincodespacerange\n"+strings.Repeat("<0000><ffff>\n<00><ff>\n", 1)+
		func() string {
			var b strings.Builder
			for i := range 1000 {
				fmt.Fprintf(&b, "<%04x><%04x>\n", i, i)
			}
			return b.String()
		}()+"endcodespacerange\n"), nil)
	if len(c.space) != maxCodespaceRanges {
		t.Fatalf("CMap kept %d codespace ranges, want %d", len(c.space), maxCodespaceRanges)
	}
	if string(c.space[0].lo) != "\x01" || string(c.space[1].hi) != "\xff\xff" || string(c.space[2].hi) != "\xff" {
		t.Errorf("first ranges %q, want <01><01>, <0000><ffff>, <00><ff>", c.space[:3])
	}
}

// #396: a direct font dictionary is loaded once per page, not on every
// Tf or on every gs whose ExtGState names it: 200 uses cost about what
// one does.
func TestDirectFontLoadedOnce(t *testing.T) {
	font := "<</Type/Font/Subtype/Type0/BaseFont/A/Encoding/Identity-H/DescendantFonts[<</Type/Font/Subtype/CIDFontType2/BaseFont/A/W[0 65535 500]>>]>>"
	for _, tc := range []struct{ name, op, res string }{
		{"Tf", "/F1 1 Tf ", "/Font<</F1 " + font + ">>"},
		{"gs", "/G1 gs ", "/ExtGState<</G1<</Font[" + font + " 1]>>>>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := func(n int) *Page {
				content := "BT " + strings.Repeat(tc.op, n) + "ET"
				return f4Page(t, budgetPDF(
					"<</Type/Catalog/Pages 2 0 R>>",
					"<</Type/Pages/Kids[3 0 R]/Count 1>>",
					"<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Resources<<"+tc.res+">>/Contents 4 0 R>>",
					fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(content), content),
				))
			}
			one, many := page(1), page(200)
			testutil.CheckRatio(t, 10, func() { one.Text() }, func() { many.Text() })
		})
	}
}
