package pdf

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Regression tests for the 0.2.0 confirming review, pass 5 (#404 to #408).

// f5PDF is a one-page PDF with font F1 (object 5), property list P
// (object 6) and the given content; extra objects follow from 6.
func f5PDF(content string, extra ...string) []byte {
	objs := []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Resources<</Font<</F1 5 0 R>>/Properties<</P 6 0 R>>>>/Contents 4 0 R>>",
		fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(content), content),
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
	}
	return budgetPDF(append(objs, extra...)...)
}

func f5Texts(t *testing.T, b []byte) string {
	t.Helper()
	cs, err := f4Page(t, b).Chars()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range cs {
		out = append(out, c.Text)
	}
	return strings.Join(out, "|")
}

func allocMiB(f func()) uint64 {
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	f()
	runtime.ReadMemStats(&m1)
	return (m1.TotalAlloc - m0.TotalAlloc) >> 20
}

// #404: one /ActualText span gives at most maxActualText bytes, read from
// a bounded prefix of the string, however often a named property list is
// used. Unbounded, 2,000 spans of a 100 KB string gave 200 MB of text.
func TestActualTextBounded(t *testing.T) {
	const k, n = 100_000, 500
	content := "BT /F1 12 Tf " + strings.Repeat("/S /P BDC (x) Tj EMC 0 -20 Td ", n) + "ET"
	b := f5PDF(content, "<</ActualText("+strings.Repeat("A", k)+")>>")
	p := f4Page(t, b)
	var s string
	mb := allocMiB(func() { s, _ = p.Text() })
	if len(s) > n*(maxActualText+1) || mb > 64 {
		t.Errorf("a %d-byte PDF gave %d bytes of text and allocated %d MiB", len(b), len(s), mb)
	}
	// The cut keeps whole runes and whole UTF-16 surrogate pairs.
	for _, raw := range []string{
		"\xfe\xff" + strings.Repeat("\xd8\x3d\xde\x00", maxActualText), // U+1F600, BE
		"\xff\xfe" + strings.Repeat("\x3d\xd8\x00\xde", maxActualText), // LE
		"\xfe\xff\x00A" + strings.Repeat("\xd8\x3d\xde\x00", maxActualText),
		"\xef\xbb\xbf" + strings.Repeat("é", maxActualText),
	} {
		got := actualTextString(String(raw))
		if len(got) == 0 || len(got) > maxActualText || !utf8.ValidString(got) || strings.ContainsRune(got, utf8.RuneError) {
			t.Errorf("actualTextString(%q...): %d bytes, valid %v", raw[:8], len(got), utf8.ValidString(got))
		}
	}
	if got := actualTextString("\xfe\xff\x00H\x00i"); got != "Hi" {
		t.Errorf("actualTextString = %q, want Hi", got)
	}
}

// #405: show finds the innermost span with /ActualText in constant time,
// and the marked-content stack is bounded; spans opened past the bound
// still pair with their EMC.
func TestMarkedContentStackLinear(t *testing.T) {
	testutil.CheckGrowth(t, 4000, 32000, 1.6, func(n int) func() {
		p := f4Page(t, f5PDF(strings.Repeat("BMC ", n)+"BT /F1 12 Tf "+strings.Repeat("()Tj ", n)+"ET", "<<>>"))
		return func() { p.Chars() }
	})
	nested := "BT /F1 12 Tf /S<</ActualText(A)>>BDC /S<</ActualText(B)>>BDC (x)Tj EMC (y)Tj (z)Tj EMC (w)Tj ET"
	if got, want := f5Texts(t, f5PDF(nested, "<<>>")), "B|A|w"; got != want {
		t.Errorf("nested spans: %q, want %q", got, want)
	}
	deep := "BT /F1 12 Tf /S /P BDC " + strings.Repeat("/S BMC ", 2*maxMarkedDepth) + "/S<</ActualText(B)>>BDC (x)Tj EMC " +
		strings.Repeat("EMC ", 2*maxMarkedDepth) + "(y)Tj EMC (z)Tj ET"
	if got, want := f5Texts(t, f5PDF(deep, "<</ActualText(A)>>")), "A|z"; got != want {
		t.Errorf("deep spans: %q, want %q", got, want)
	}
}

// #407: language escapes are stripped in one pass.
func TestLangEscapesLinear(t *testing.T) {
	for in, want := range map[string]string{
		"\xfe\xff\x00A\x00\x1b\x00e\x00n\x00\x1b\x00B":  "AB",
		"\xfe\xff\x00\x1b\x00e\x00\x1b\x00A\x00\x1b":    "A",
		"\xfe\xff\x00A\x00\x1b\x00\x1b\x00\x1b\x00\x1b": "A",
		"\xfe\xff\x00A": "A",
	} {
		if got := TextString(String(in)); got != want {
			t.Errorf("TextString(%q) = %q, want %q", in, got, want)
		}
	}
	testutil.CheckGrowth(t, 20000, 160000, 1.6, func(n int) func() {
		s := String("\xfe\xff\x00A" + strings.Repeat("\x00\x1b\x00\x1b", n) + "\x00A")
		return func() {
			if TextString(s) != "AA" {
				t.Fatal("wrong text")
			}
		}
	})
}

// #406: joining a hyphenated line drops the hyphen in place instead of
// copying the block.
func TestHyphenJoinLinear(t *testing.T) {
	text := func(n int) []Char {
		cs, _ := f4Page(t, f5PDF("BT /F1 12 Tf 14 TL "+strings.Repeat("(aa-)' ", n)+"(bb)' ET", "<<>>")).Chars()
		return cs
	}
	if got, want := LayoutText(text(3)), "aaaaaabb"; !strings.Contains(got, want) {
		t.Errorf("LayoutText = %q, want %q", got, want)
	}
	testutil.CheckGrowth(t, 2000, 16000, 1.6, func(n int) func() {
		cs := text(n)
		return func() { LayoutText(cs) }
	})
}

// #408: an ExtGState is parsed once per pass and a dash array is capped;
// a DeviceN space starts with at most maxDeviceN components. Unbounded,
// 3,000 gs operators on a 200,000-entry /D took 16 s and 24 GiB.
func TestPerOperatorResourceWork(t *testing.T) {
	const k, n = 100_000, 2000
	for _, mode := range []string{"gs", "cs"} {
		content := strings.Repeat("/G gs ", n)
		res := "/ExtGState<</G<</D[[" + strings.Repeat("1 ", k) + "]0]>>>>"
		if mode == "cs" {
			content = strings.Repeat("/C cs ", n)
			res = "/ColorSpace<</C[/DeviceN[" + strings.Repeat("0 ", k) + "]/DeviceGray 0]>>"
		}
		b := budgetPDF(
			"<</Type/Catalog/Pages 2 0 R>>",
			"<</Type/Pages/Kids[3 0 R]/Count 1>>",
			"<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Resources<<"+res+">>/Contents 4 0 R>>",
			fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(content), content),
		)
		p := f4Page(t, b)
		p.Text() // parse the resources
		if mb := allocMiB(func() { p.Text() }); mb > 16 {
			t.Errorf("%s: %d operators allocated %d MiB", mode, n, mb)
		}
	}
	in := &interp{r: &Reader{}}
	in.extGState(Dict{"D": Array{Array(make([]Object, 1000)), int64(0)}}, nil) // no numbers: no dash
	dash := make(Array, 1000)
	for i := range dash {
		dash[i] = int64(1)
	}
	in.extGState(Dict{"D": Array{dash, int64(0)}, "LW": int64(2)}, nil)
	if len(in.gs.dash) != maxDash || in.gs.lineWidth != 2 {
		t.Errorf("dash has %d entries, want %d; line width %v", len(in.gs.dash), maxDash, in.gs.lineWidth)
	}
	if c := initialColor(&Reader{}, Array{Name("DeviceN"), dash, Name("DeviceGray")}); len(c) != maxDeviceN {
		t.Errorf("DeviceN initial color has %d components, want %d", len(c), maxDeviceN)
	}
}
