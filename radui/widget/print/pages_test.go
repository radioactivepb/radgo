package print

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
)

// pagesDoc is a PDF whose page i is i*100 points wide and says "page i".
func pagesDoc(t *testing.T, n int) []byte {
	t.Helper()
	var b bytes.Buffer
	w := pdf.NewWriter(&b, &pdf.WriterOptions{Info: pdf.Info{Title: "Numbers"}})
	font := w.StandardFont(pdf.Helvetica)
	for i := 1; i <= n; i++ {
		c := w.NewPage(pdf.Size{Width: float64(i) * 100, Height: 200})
		c.Text(font, 12, 10, 20, fmt.Sprintf("page %d", i))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pagesPick runs selectPages on a copy of doc and returns its count and
// the file's new bytes.
func pagesPick(t *testing.T, doc []byte, ranges []PageRange) (int, []byte, error) {
	t.Helper()
	name := filepath.Join(t.TempDir(), "doc.pdf")
	if err := os.WriteFile(name, doc, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n, err := selectPages(f, int64(len(doc)), ranges)
	out, rerr := os.ReadFile(name)
	if rerr != nil {
		t.Fatal(rerr)
	}
	return n, out, err
}

// pagesTexts opens doc and returns "text width" of each page.
func pagesTexts(t *testing.T, doc []byte) []string {
	t.Helper()
	r, err := pdf.Open(bytes.NewReader(doc), int64(len(doc)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.Repaired() {
		t.Error("the file had to be repaired")
	}
	var out []string
	for _, p := range r.Pages() {
		text, err := p.Text()
		if err != nil {
			t.Fatal(err)
		}
		w, _ := p.Size()
		out = append(out, fmt.Sprintf("%s %g", strings.TrimSpace(text), w))
	}
	return out
}

func TestSelectPages(t *testing.T) {
	doc := pagesDoc(t, 4)
	for _, c := range []struct {
		ranges []PageRange
		n      int
		want   []string // nil: the file is not written
	}{
		{[]PageRange{{2, 3}}, 2, []string{"page 2 200", "page 3 300"}},
		// Several ranges, out of order and overlapping: each page once,
		// in the document's order.
		{[]PageRange{{4, 9}, {1, 1}, {4, 4}}, 2, []string{"page 1 100", "page 4 400"}},
		{[]PageRange{{1, 4}}, 4, nil},
		{[]PageRange{{7, 8}}, 0, nil},
	} {
		n, out, err := pagesPick(t, doc, c.ranges)
		if err != nil || n != c.n {
			t.Fatalf("%v: %d pages, %v", c.ranges, n, err)
		}
		if c.want == nil {
			if !bytes.Equal(out, doc) {
				t.Errorf("%v: the file was changed", c.ranges)
			}
			continue
		}
		if !bytes.HasPrefix(out, doc) {
			t.Errorf("%v: not an incremental update", c.ranges)
		}
		if got := pagesTexts(t, out); !slices.Equal(got, c.want) {
			t.Errorf("%v: %q, want %q", c.ranges, got, c.want)
		}
		r, err := pdf.Open(bytes.NewReader(out), int64(len(out)), nil)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := r.Info()["Title"].(pdf.String)
		if title := pdf.TextString(s); title != "Numbers" {
			t.Errorf("%v: title %q", c.ranges, title)
		}
		r.Close()
	}
}

// pagesByHand writes the objects 1, 2, ... with a cross-reference table.
func pagesByHand(objects ...string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	var offsets []int
	for i, o := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d /Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

// Pages that leave their size and rotation to the page tree keep them
// when they move to the new one.
func TestSelectPagesInherited(t *testing.T) {
	doc := pagesByHand(
		"<</Type /Catalog /Pages 2 0 R>>",
		"<</Type /Pages /Kids [3 0 R 6 0 R] /Count 3 /MediaBox [0 0 100 200]>>",
		"<</Type /Pages /Parent 2 0 R /Kids [4 0 R 5 0 R] /Count 2 /Rotate 90>>",
		"<</Type /Page /Parent 3 0 R>>",
		"<</Type /Page /Parent 3 0 R /MediaBox [0 0 300 400]>>",
		"<</Type /Page /Parent 2 0 R>>",
	)
	n, out, err := pagesPick(t, doc, []PageRange{{1, 2}})
	if err != nil || n != 2 {
		t.Fatalf("%d pages, %v", n, err)
	}
	// Turned by 90 degrees, so the widths are the boxes' heights.
	if got := pagesTexts(t, out); !slices.Equal(got, []string{" 200", " 400"}) {
		t.Errorf("pages %q", got)
	}
}

// An encrypted document without a password to open it stays encrypted;
// a damaged one is refused and left as it was.
func TestSelectPagesEncryptedAndDamaged(t *testing.T) {
	doc, err := os.ReadFile("testdata/three-encrypted.pdf") // Ghostscript, RC4
	if err != nil {
		t.Fatal(err)
	}
	n, out, err := pagesPick(t, doc, []PageRange{{2, 2}})
	if err != nil || n != 1 {
		t.Fatalf("%d pages, %v", n, err)
	}
	if got := pagesTexts(t, out); len(got) != 1 || !strings.HasPrefix(got[0], "two ") {
		t.Errorf("pages %q", got)
	}

	damaged := append([]byte("junk\n"), pagesDoc(t, 2)...)
	for _, bad := range [][]byte{damaged, []byte("not a PDF at all")} {
		if _, out, err := pagesPick(t, bad, []PageRange{{2, 2}}); err == nil || !bytes.Equal(out, bad) {
			t.Errorf("damaged: err %v, changed %v", err, !bytes.Equal(out, bad))
		}
	}
}
