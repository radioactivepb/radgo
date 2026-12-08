package pdf

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"testing"
)

// budgetPDF builds a one-page file from object bodies (object 1 is the
// catalog, 2 the page tree, 3 the page).
func budgetPDF(objs ...string) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	var offs []int
	for i, o := range objs {
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
	return out.Bytes()
}

func flateStream(dict string, raw []byte) string {
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(raw)
	w.Close()
	return fmt.Sprintf("<< %s /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", dict, z.Len(), z.String())
}

// A page may invoke one form any number of times, and each invocation
// decodes the form's stream again. The page's total is bounded, so a small
// file cannot have gigabytes decoded.
func TestFormDecodeBudget(t *testing.T) {
	const limit = 1 << 20
	form := bytes.Repeat([]byte(" "), 300<<10)
	data := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /XObject << /F 5 0 R >> >> >>",
		flateStream("", bytes.Repeat([]byte("/F Do\n"), 5000)),
		flateStream("/Type /XObject /Subtype /Form /BBox [0 0 10 10]", form),
	)
	r, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxStreamSize: limit})
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	content, err := p.Contents()
	if err != nil {
		t.Fatal(err)
	}
	in := newInterp(r, nullDevice{}, Identity)
	in.run(content, p.Resources)
	// The form is decoded until the total passes the limit: four times,
	// not five thousand.
	if in.decoded <= limit || in.decoded > limit+int64(len(form))+4096 {
		t.Errorf("decoded %d bytes of forms with a limit of %d", in.decoded, limit)
	}
	if _, err := p.Text(); err != nil {
		t.Errorf("Text: %v", err)
	}
}

// A Contents array may name the same stream many times.
func TestContentsTotalBudget(t *testing.T) {
	const limit = 1 << 20
	var kids bytes.Buffer
	for i := 0; i < 2000; i++ {
		kids.WriteString("4 0 R ")
	}
	data := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents ["+kids.String()+"] >>",
		flateStream("", bytes.Repeat([]byte(" "), 300<<10)),
	)
	r, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxStreamSize: limit})
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	content, err := p.Contents()
	if err != nil {
		t.Fatalf("Contents: %v", err)
	}
	if len(content) > limit || len(content) < 300<<10 {
		t.Errorf("Contents joined %d bytes with a limit of %d", len(content), limit)
	}
	// One stream over the limit by itself is still an error.
	r2, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxStreamSize: 1000})
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := r2.Page(0)
	if _, err := p2.Contents(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("oversized stream: err = %v, want ErrTooLarge", err)
	}
}
