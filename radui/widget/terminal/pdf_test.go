package terminal

import (
	"bytes"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx/pdfcanvas"
	"git.radon.win/radon/radgo/radui/widget"
)

// TestPDFText checks that the text of a terminal drawn into a PDF can be
// read back from it (#434).
func TestPDFText(t *testing.T) {
	if s, want := pdfText(t, nil, "Hello \x1b[1;4mterminal\x1b[m, e\u0301x\u0323 fi ─┼─\r\n\x1b[7moffice\x1b[m \x1b[8mhidden\x1b[m 100%"), "Hello terminal, éx\u0323 fi ─┼─\noffice 100%"; s != want {
		t.Errorf("text %q, want %q", s, want)
	}
	// A block of sized text covers several rows, but its text is there once.
	if s, want := pdfText(t, &Options{TextSizing: true}, "\x1b]66;s=3;Big\x1b\\\r\n\n\n\x1b]66;s=2:w=6;in one block\x1b\\\r\n\nend"), "Big\n\nin one block\nend"; s != want {
		t.Errorf("text %q, want %q", s, want)
	}
	// Twice as wide, and joined letters without what joins them. (A narrow
	// letter in its cell reads as if a blank were beside it.)
	opt := &Options{Bidi: true, Fonts: arabicFonts(t)}
	s, want := strings.ReplaceAll(pdfText(t, opt, "\x1b#6wide─\r\nسلام"), " ", ""), "wide─\nسلام"
	if s != want {
		t.Errorf("text %q, want %q", s, want)
	}
}

// pdfText draws a terminal that shows out into a PDF and returns the PDF's
// text.
func pdfText(t *testing.T, opt *Options, out string) string {
	t.Helper()
	g := newGridW(opt)
	h := harness(t, g, 500, 200, widget.Dark)
	g.c.write([]byte(out))
	h.Frame()
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	h.Root().Paint(pdfcanvas.NewDocument(w).NewCanvas(w.NewPage(pdf.A4), nil))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := pdf.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Text()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(s)
}
