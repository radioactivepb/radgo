package pdfcanvas

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/doc/pdf"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
)

// richContents draws spans with DrawRich on a PDF page and returns the
// page's uncompressed content stream.
func richContents(t *testing.T, spans []text.Span) string {
	t.Helper()
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, &pdf.WriterOptions{NoCompress: true})
	c := NewDocument(w).NewCanvas(w.NewPage(pdf.A4), nil)
	l := text.LayoutRich(spans, text.Options{})
	text.NewRenderer().DrawRich(c, l, 20, 20, gfx.RGB(0, 0, 0))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rd, err := pdf.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := rd.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := pg.Contents()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var (
	tsRe   = regexp.MustCompile(`(-?[0-9.]+) Ts\b`)
	moveRe = regexp.MustCompile(`(?m)^(-?[0-9.]+) (-?[0-9.]+) m$`)
)

// A superscript span writes a positive text rise and then resets it, a
// subscript a negative one, and an underline is raised with the text.
func TestDrawRichPositionTextRise(t *testing.T) {
	fonts, err := text.SystemFonts(400)
	if err != nil || len(fonts) == 0 {
		needFont(t, "no system fonts (err %v)", err)
	}
	body := text.NewFace(20, fonts...)
	st := func(p text.Position, ul bool) text.Style {
		return text.Style{Face: body, Position: p, Underline: ul}
	}
	rises := func(c string) []float64 {
		var v []float64
		for _, m := range tsRe.FindAllStringSubmatch(c, -1) {
			f, err := strconv.ParseFloat(m[1], 64)
			if err != nil {
				t.Fatal(err)
			}
			v = append(v, f)
		}
		return v
	}

	sup := richContents(t, []text.Span{
		{Text: "E=mc", Style: st(text.Baseline, false)},
		{Text: "2", Style: st(text.Superscript, true)},
	})
	r := rises(sup)
	if len(r) < 2 || r[0] <= 0 || r[len(r)-1] != 0 {
		t.Errorf("superscript: Ts values %v, want a positive rise then 0", r)
	}
	if !strings.Contains(sup, " Ts") || !strings.Contains(sup, "0 Ts") {
		t.Errorf("superscript content lacks the rise and its reset:\n%s", sup)
	}

	sub := richContents(t, []text.Span{
		{Text: "H", Style: st(text.Baseline, false)},
		{Text: "2", Style: st(text.Subscript, false)},
		{Text: "O", Style: st(text.Baseline, false)},
	})
	r = rises(sub)
	if len(r) < 2 || r[0] >= 0 || r[len(r)-1] != 0 {
		t.Errorf("subscript: Ts values %v, want a negative rise then 0", r)
	}

	// The underline of a superscript sits higher on the page than the
	// underline of the same digit left on the baseline. The canvas
	// flips the page to y down, so higher means a smaller y.
	base := richContents(t, []text.Span{
		{Text: "E=mc", Style: st(text.Baseline, false)},
		{Text: "2", Style: st(text.Baseline, true)},
	})
	rectY := func(c string) float64 {
		m := moveRe.FindStringSubmatch(c)
		if m == nil {
			t.Fatalf("no underline path in content:\n%s", c)
		}
		y, _ := strconv.ParseFloat(m[2], 64)
		return y
	}
	if ys, yb := rectY(sup), rectY(base); ys >= yb {
		t.Errorf("superscript underline y %v not above baseline underline y %v", ys, yb)
	}
}
