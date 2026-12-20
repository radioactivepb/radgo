package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// Issue #67: the interpreter's operator and nesting caps drop content for
// a limit, so Chars and Text report them (wrapping ErrTooLarge) with the
// text they read, as they do for forms skipped for size (#59).

const capsFont = "/Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >>"

func streamObj(dict, content string) string {
	return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(content), content)
}

func capsPage(t *testing.T, objs ...string) *Page {
	t.Helper()
	data := budgetPDF(objs...)
	r, err := Open(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOperatorCapReported(t *testing.T) {
	content := "BT /F1 12 Tf 72 700 Td (Hello) Tj ET " + strings.Repeat("q Q ", 100) + "BT /F1 12 Tf 72 600 Td (Lost) Tj ET"
	p := capsPage(t,
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << "+capsFont+" >> >>",
		streamObj("", content),
	)
	data, err := p.Contents()
	if err != nil {
		t.Fatal(err)
	}
	dev := &textDevice{base: p.displayMatrix(1)}
	in := newInterp(p.r, dev, Identity)
	in.maxOps = 50
	in.run(data, p.Resources)
	if !errors.Is(in.err, ErrTooLarge) {
		t.Errorf("operator cap: err = %v, want ErrTooLarge", in.err)
	}
	var b strings.Builder
	for _, c := range dev.chars {
		b.WriteString(c.Text)
	}
	if got := b.String(); got != "Hello" {
		t.Errorf("operator cap: text = %q, want %q", got, "Hello")
	}
	// Under the cap nothing is reported.
	in = newInterp(p.r, nullDevice{}, Identity)
	in.run(data, p.Resources)
	if in.err != nil {
		t.Errorf("default cap: err = %v, want nil", in.err)
	}
}

// formChain builds a page that draws Hello and then form 5, which draws
// form 6 and so on, n forms deep; the last draws Deep.
func formChain(n int) []string {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << " + capsFont + " /XObject << /X 5 0 R >> >> >>",
		streamObj("", "BT /F1 12 Tf 72 700 Td (Hello) Tj ET /X Do"),
	}
	for i := 0; i < n; i++ {
		num := 5 + i
		body := fmt.Sprintf("/X%d Do", num+1)
		res := fmt.Sprintf("/Resources << %s /XObject << /X%d %d 0 R >> >>", capsFont, num+1, num+1)
		if i == n-1 {
			body = "BT /F1 12 Tf 72 600 Td (Deep) Tj ET"
			res = "/Resources << " + capsFont + " >>"
		}
		objs = append(objs, streamObj("/Type /XObject /Subtype /Form /BBox [0 0 612 792] "+res, body))
	}
	return objs
}

func TestFormDepthCapReported(t *testing.T) {
	// The page's stream is depth 1, so 31 nested forms fit in maxRunDepth.
	text, err := capsPage(t, formChain(maxRunDepth-1)...).Text()
	if err != nil || !strings.Contains(text, "Hello") || !strings.Contains(text, "Deep") {
		t.Errorf("%d forms: Text = %q, %v; want Hello and Deep, no error", maxRunDepth-1, text, err)
	}
	text, err = capsPage(t, formChain(maxRunDepth)...).Text()
	if !errors.Is(err, ErrTooLarge) || !strings.Contains(text, "Hello") || strings.Contains(text, "Deep") {
		t.Errorf("%d forms: Text = %q, %v; want Hello without Deep, and ErrTooLarge", maxRunDepth, text, err)
	}
	if errors.Is(err, ErrDecodeBudget) {
		t.Errorf("depth cap reported as ErrDecodeBudget: %v", err)
	}
}

// A form that draws itself is a malformed file, not a limit: no error.
func TestSelfFormSilent(t *testing.T) {
	text, err := capsPage(t,
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << "+capsFont+" /XObject << /X 5 0 R >> >> >>",
		streamObj("", "BT /F1 12 Tf 72 700 Td (Hello) Tj ET /X Do"),
		streamObj("/Type /XObject /Subtype /Form /BBox [0 0 612 792] /Resources << /XObject << /X 5 0 R >> >>", "/X Do"),
	).Text()
	if err != nil || !strings.Contains(text, "Hello") {
		t.Errorf("Text = %q, %v; want Hello, no error", text, err)
	}
}

// type3Device runs Type 3 glyph procedures.
type type3Device struct{ nullDevice }

func (type3Device) type3() bool { return true }

// type3Page has a Type 3 font whose glyph a (object 6) draws form 7, and
// so on through n forms.
func type3Page(t *testing.T, n int, selfRef bool) *Page {
	res := "/Resources << /XObject << /X 7 0 R >> >>"
	if selfRef {
		res = ""
	}
	font := "/Font << /T3 << /Type /Font /Subtype /Type3 /FontBBox [0 0 1 1] /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs << /a 6 0 R >> /Encoding << /Differences [97 /a] >> /FirstChar 97 /LastChar 97 /Widths [1000] " + res + " >> >>"
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << " + font + " >> >>",
		streamObj("", "BT /T3 12 Tf (a) Tj ET"),
		"null",
	}
	if selfRef {
		objs = append(objs, streamObj("", "BT /T3 12 Tf (a) Tj ET"))
		return capsPage(t, objs...)
	}
	objs = append(objs, streamObj("", "/X Do"))
	for i := 0; i < n; i++ {
		num := 7 + i
		body, res := "/X Do", fmt.Sprintf("/Resources << /XObject << /X %d 0 R >> >>", num+1)
		if i == n-1 {
			body, res = "0 0 m 1 1 l S", ""
		}
		objs = append(objs, streamObj("/Type /XObject /Subtype /Form /BBox [0 0 612 792] "+res, body))
	}
	return capsPage(t, objs...)
}

func runType3(t *testing.T, p *Page) error {
	t.Helper()
	data, err := p.Contents()
	if err != nil {
		t.Fatal(err)
	}
	in := newInterp(p.r, type3Device{}, Identity)
	in.run(data, p.Resources)
	return in.err
}

func TestType3DepthCapReported(t *testing.T) {
	// The glyph procedure runs at depth 2; forms inside it reach the
	// general nesting cap, which is reported.
	if err := runType3(t, type3Page(t, 3, false)); err != nil {
		t.Errorf("shallow Type 3 glyph: err = %v, want nil", err)
	}
	if err := runType3(t, type3Page(t, maxRunDepth, false)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("deep forms in a Type 3 glyph: err = %v, want ErrTooLarge", err)
	}
}

// A glyph procedure nested in more than maxType3Depth levels of content
// is left out for a limit.
func TestType3GlyphDepthCapReported(t *testing.T) {
	font := "/T3 << /Type /Font /Subtype /Type3 /FontBBox [0 0 1 1] /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs << /a 5 0 R >> /Encoding << /Differences [97 /a] >> /FirstChar 97 /LastChar 97 /Widths [1000] >>"
	chain := func(n int) *Page {
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /XObject << /X 6 0 R >> >> >>",
			streamObj("", "/X Do"),
			streamObj("", "0 0 m 1 1 l S"),
		}
		for i := 0; i < n; i++ {
			num := 6 + i
			body, res := "/X Do", fmt.Sprintf("/Resources << /XObject << /X %d 0 R >> >>", num+1)
			if i == n-1 {
				body, res = "BT /T3 12 Tf (a) Tj ET", "/Resources << /Font << "+font+" >> >>"
			}
			objs = append(objs, streamObj("/Type /XObject /Subtype /Form /BBox [0 0 612 792] "+res, body))
		}
		return capsPage(t, objs...)
	}
	// The glyph is shown from depth n+1.
	if err := runType3(t, chain(maxType3Depth-1)); err != nil {
		t.Errorf("glyph at depth %d: err = %v, want nil", maxType3Depth, err)
	}
	if err := runType3(t, chain(maxType3Depth)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("glyph at depth %d: err = %v, want ErrTooLarge", maxType3Depth+1, err)
	}
}

// A glyph procedure that shows its own glyph is malformed, not a limit.
func TestType3SelfSilent(t *testing.T) {
	if err := runType3(t, type3Page(t, 0, true)); err != nil {
		t.Errorf("self-drawing glyph: err = %v, want nil", err)
	}
}

// The limit errors name the limits they report.
func TestLimitErrorText(t *testing.T) {
	for _, c := range []struct {
		err   limitError
		limit string
	}{
		{errContentOps, "50,000,000"},
		{errRunDepth, fmt.Sprint(maxRunDepth)},
		{errType3Depth, fmt.Sprint(maxType3Depth)},
	} {
		if !strings.Contains(c.err.Error(), c.limit) || !strings.HasPrefix(c.err.Error(), "pdf: ") {
			t.Errorf("%q does not name the limit %s", c.err.Error(), c.limit)
		}
	}
	if maxContentOps != 50_000_000 {
		t.Errorf("maxContentOps changed: update errContentOps")
	}
}
