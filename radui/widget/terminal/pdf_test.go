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
	g := newGridW(nil)
	h := harness(t, g, 500, 200, widget.Dark)
	g.c.write([]byte("Hello \x1b[1;4mterminal\x1b[m, e\u0301x\u0323 fi ─┼─\r\n\x1b[7moffice\x1b[m \x1b[8mhidden\x1b[m 100%"))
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
	if want := "Hello terminal, éx\u0323 fi ─┼─\noffice 100%"; strings.TrimSpace(s) != want {
		t.Errorf("text %q, want %q", s, want)
	}
}
