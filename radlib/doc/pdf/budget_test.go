package pdf

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"strings"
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
	if !errors.Is(in.err, ErrTooLarge) {
		t.Errorf("interp err = %v, want ErrTooLarge for the forms left out", in.err)
	}
	// Issue #59: Chars and Text report the skipped forms, as Contents
	// reports skipped content streams, and keep what they read.
	if _, err := p.Chars(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Chars: err = %v, want ErrTooLarge", err)
	}
	if _, err := p.Text(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Text: err = %v, want ErrTooLarge", err)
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
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Contents: err = %v, want ErrTooLarge for the streams left out", err)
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

// Issue #16: content streams that each fit but together pass the limit
// give the streams read and an error, not a silently truncated page.
func TestContentsOverflowReported(t *testing.T) {
	const limit = 1 << 20
	first := bytes.Repeat([]byte("BT (a) Tj ET\n"), (600<<10)/13)
	second := bytes.Repeat([]byte("BT (b) Tj ET\n"), (600<<10)/13)
	data := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents [4 0 R 5 0 R] >>",
		flateStream("", first),
		flateStream("", second),
	)
	open := func(max int64) *Page {
		r, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxStreamSize: max})
		if err != nil {
			t.Fatal(err)
		}
		p, err := r.Page(0)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	content, err := open(limit).Contents()
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Contents: err = %v, want ErrTooLarge", err)
	}
	if !bytes.HasPrefix(content, first) || len(content) != len(first)+1 {
		t.Errorf("Contents: got %d bytes, want the first stream (%d bytes)", len(content), len(first)+1)
	}
	if _, err := open(limit).Chars(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Chars: err = %v, want ErrTooLarge", err)
	}
	if _, err := open(limit).Text(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Text: err = %v, want ErrTooLarge", err)
	}
	if _, err := open(limit).Reader().Text(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Reader.Text: err = %v, want ErrTooLarge", err)
	}

	// With room for both, the page is complete and there is no error.
	content, err = open(4 << 20).Contents()
	if err != nil || len(content) != len(first)+len(second)+2 {
		t.Errorf("Contents with room: %d bytes, err = %v", len(content), err)
	}
}

// manyPagesPDF builds a file of n pages that all share one content stream
// of size bytes.
func manyPagesPDF(n, size int) []byte {
	var kids bytes.Buffer
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	for i := 0; i < n; i++ {
		fmt.Fprintf(&kids, "%d 0 R ", i+4)
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), n)
	objs = append(objs, flateStream("", bytes.Repeat([]byte(" "), size)))
	for i := 0; i < n; i++ {
		objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 3 0 R >>")
	}
	return budgetPDF(objs...)
}

// The per-page bound does not stop a bomb spread over many pages: the
// document's total is bounded too.
func TestDocumentDecodeBudget(t *testing.T) {
	data := manyPagesPDF(50, 300<<10)
	open := func(total int64) *Reader {
		r, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxDecodeTotal: total})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	// Count the pages whose contents decode.
	decodes := func(r *Reader) (ok int, lastErr error) {
		for i := 0; i < r.NumPages(); i++ {
			p, err := r.Page(i)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Contents(); err != nil {
				lastErr = err
			} else {
				ok++
			}
		}
		return ok, lastErr
	}

	ok, err := decodes(open(2 << 20))
	if ok < 5 || ok > 8 || !errors.Is(err, ErrDecodeBudget) || !errors.Is(err, ErrTooLarge) {
		t.Errorf("2 MB budget: %d pages decoded, last error %v; want 5-8 and ErrDecodeBudget", ok, err)
	}
	for _, total := range []int64{0, -1} { // default, unlimited
		if ok, err := decodes(open(total)); ok != 50 {
			t.Errorf("MaxDecodeTotal %d: %d pages decoded (%v), want 50", total, ok, err)
		}
	}
	// Text keeps going past pages that fail.
	if _, err := open(2 << 20).Text(); err != nil && !errors.Is(err, ErrDecodeBudget) {
		t.Errorf("Text: %v", err)
	}
}

// Reading pages and streams again does not use the budget up: a page is
// charged the most one read of it decodes, not every read.
func TestDecodeBudgetRereads(t *testing.T) {
	data := manyPagesPDF(5, 300<<10)
	const total = 2 << 20 // one pass decodes about 1.5 MB
	r, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxDecodeTotal: total})
	if err != nil {
		t.Fatal(err)
	}
	content, _ := r.Object(Ref{Num: 3}).(*Stream)
	if content == nil {
		t.Fatal("no content stream")
	}
	for round := 0; round < 40; round++ {
		for i := 0; i < r.NumPages(); i++ {
			p, _ := r.Page(i)
			if _, err := p.Contents(); err != nil {
				t.Fatalf("round %d page %d Contents: %v", round, i, err)
			}
			if _, err := p.Text(); err != nil {
				t.Fatalf("round %d page %d Text: %v", round, i, err)
			}
		}
		if _, err := r.Text(); err != nil {
			t.Fatalf("round %d Text: %v", round, err)
		}
		if _, err := r.ReadStream(content); err != nil {
			t.Fatalf("round %d ReadStream: %v", round, err)
		}
	}
}

// A stream that fails with ErrTooLarge decoded MaxStreamSize bytes to
// find out, and is charged that: a bomb on every page still runs out of
// budget.
func TestDecodeBudgetCountsOversized(t *testing.T) {
	const n = 40
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	var kids bytes.Buffer
	for i := 0; i < n; i++ {
		fmt.Fprintf(&kids, "%d 0 R ", 3+2*i)
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R >>", 4+2*i),
			// distinct streams, so nothing is shared between pages
			flateStream(fmt.Sprintf("/N %d", i), bytes.Repeat([]byte(" "), 2<<20)))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), n)
	data := budgetPDF(objs...)
	r, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxStreamSize: 1 << 20, MaxDecodeTotal: 10 << 20})
	if err != nil {
		t.Fatal(err)
	}
	budget := 0
	for i := 0; i < n; i++ {
		p, _ := r.Page(i)
		_, err := p.Contents()
		if !errors.Is(err, ErrTooLarge) {
			t.Fatalf("page %d: %v, want ErrTooLarge", i, err)
		}
		if errors.Is(err, ErrDecodeBudget) {
			budget++
		}
	}
	if budget < n-12 {
		t.Errorf("%d of %d oversized pages hit ErrDecodeBudget; the rest decoded 1 MB each uncharged", budget, n)
	}
}

// Inline images have no object number, so every ReadStream of one is
// charged: a content stream of many small compressed inline images still
// runs out of budget instead of decoding MaxStreamSize each.
func TestDecodeBudgetInlineImages(t *testing.T) {
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(make([]byte, 2<<20))
	w.Close()
	var content bytes.Buffer
	for i := 0; i < 50; i++ {
		fmt.Fprintf(&content, "BI /W 1024 /H 2048 /BPC 8 /CS /G /F /Fl ID\n%s\nEI\n", z.String())
	}
	data := budgetPDF("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>")
	r, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxDecodeTotal: 10 << 20, MaxStreamSize: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	decoded, refused := 0, 0
	for _, op := range ParseContent(content.Bytes()) {
		if op.Name != "BI" {
			continue
		}
		_, err := r.ReadStream(op.Args[0].(*Stream))
		switch {
		case err == nil:
			decoded++
		case errors.Is(err, ErrDecodeBudget):
			refused++
		default:
			t.Fatal(err)
		}
	}
	if decoded+refused != 50 || decoded > 5 {
		t.Errorf("%d inline images of 2 MB decoded and %d refused with a 10 MB total", decoded, refused)
	}
}

// An object-stream entry whose offset is near 2^63 wrapped when added to
// /First. The lexer clamped the seek to 0 and each such entry was charged
// about 2^63, which overflowed the total: pairs of them left it lower by
// about twice /First, so a crafted file could undo MaxDecodeTotal. The
// entries must resolve to null, with no overflow of the total, and leave a
// well-formed entry of the same stream working.
// Test from the v0.5.0 security audit (finding S1), extended.
func TestObjStmOffsetOverflow(t *testing.T) {
	hdr := "100 9223372036854775807 101 9223372036854775806 102 0 " + strings.Repeat(" ", 200<<10)
	z := flateStream(fmt.Sprintf("/Type /ObjStm /N 3 /First %d", len(hdr)), []byte(hdr+"[1 2 3]"))
	doc := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		z,
	)
	r, err := Open(bytes.NewReader(doc), int64(len(doc)), &Options{MaxDecodeTotal: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.xref[100] = xrefEntry{kind: 2, off: 4, idx: 0}
	r.xref[101] = xrefEntry{kind: 2, off: 4, idx: 1}
	r.xref[102] = xrefEntry{kind: 2, off: 4, idx: 2}
	r.mu.Unlock()
	for _, num := range []uint32{100, 101} {
		if o := r.Object(Ref{Num: num}); o != nil {
			t.Errorf("object %d at an out-of-range offset = %#v, want null", num, o)
		}
	}
	r.budgetMu.Lock()
	d := r.decoded
	r.budgetMu.Unlock()
	if d < int64(len(hdr)) {
		t.Fatalf("decode budget refunded: charged %d for a %d-byte stream", d, len(hdr)+7)
	}
	if a, ok := r.Object(Ref{Num: 102}).(Array); !ok || len(a) != 3 {
		t.Errorf("object 102 = %#v, want [1 2 3]", r.Object(Ref{Num: 102}))
	}
}

// An object-stream index of 2^31 or more became negative when converted
// to int on 32-bit platforms, passed the bounds check and panicked.
func TestObjStmIndexHigh(t *testing.T) {
	r := &Reader{objstms: map[uint32]*objStream{1: {nums: []uint32{5}}}}
	for _, idx := range []uint32{1 << 31, 1<<32 - 1} {
		_, err := r.fromObjStream(1, 7, idx)
		if !errors.Is(err, ErrMalformed) {
			t.Errorf("index %d: err = %v, want ErrMalformed", idx, err)
		}
	}
}

// Reader.Text goes on past a page whose content is incomplete: the other
// pages' text is returned with a joined error that still matches
// ErrTooLarge, and the message names the page without repeating "pdf:".
func TestReaderTextContinuesPastIncompletePage(t *testing.T) {
	big := flateStream("", bytes.Repeat([]byte(" "), 2<<20))
	page := func(n int) string {
		return fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >> >>", n)
	}
	data := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>",
		page(6), page(7), page(8),
		big,
		flateStream("", []byte("BT /F1 12 Tf 72 700 Td (second) Tj ET")),
		flateStream("", []byte("BT /F1 12 Tf 72 700 Td (third) Tj ET")),
	)
	r, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxStreamSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	text, err := r.Text()
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if !strings.Contains(text, "second") || !strings.Contains(text, "third") {
		t.Errorf("text = %q, want pages 2 and 3", text)
	}
	if n := strings.Count(text, "\f"); n != 3 {
		t.Errorf("%d form feeds, want 3", n)
	}
	if msg := err.Error(); !strings.Contains(msg, "page 0 content incomplete") || strings.Count(msg, "pdf:") != 1 {
		t.Errorf("message = %q, want the page named and \"pdf:\" once", msg)
	}
}

func TestTextOfPagesStopsAtDecodeBudget(t *testing.T) {
	pages := make([]*Page, 10)
	for i := range pages {
		pages[i] = &Page{Index: i}
	}
	visited := 0
	text := func(p *Page) (string, error) {
		visited++
		if p.Index >= 3 {
			return "", &pageContentError{Index: p.Index, Err: ErrDecodeBudget}
		}
		return "ok", nil
	}
	out, err := textOfPages(pages, text)
	if visited != 4 {
		t.Errorf("visited %d pages, want 4", visited)
	}
	if !errors.Is(err, ErrDecodeBudget) {
		t.Errorf("err = %v, want ErrDecodeBudget", err)
	}
	if out != "ok\fok\fok\f\f" {
		t.Errorf("out = %q", out)
	}
	if n := strings.Count(err.Error(), "\n") + 1; n != 1 {
		t.Errorf("%d errors, want 1: %v", n, err)
	}
}

func TestReaderTextStopsWhenBudgetSpent(t *testing.T) {
	const n = 40
	kids := make([]string, n)
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	var pageObjs, streams []string
	for i := 0; i < n; i++ {
		kids[i] = fmt.Sprintf("%d 0 R", 3+i)
		pageObjs = append(pageObjs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R >>", 3+n+i))
		streams = append(streams, flateStream("", bytes.Repeat([]byte(" "), 4096)))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n)
	objs = append(objs, pageObjs...)
	objs = append(objs, streams...)
	data := budgetPDF(objs...)
	r, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxDecodeTotal: 10000})
	if err != nil {
		t.Fatal(err)
	}
	text, err := r.Text()
	if !errors.Is(err, ErrDecodeBudget) {
		t.Fatalf("err = %v, want ErrDecodeBudget", err)
	}
	if got := strings.Count(text, "\f"); got >= n || got < 3 {
		t.Errorf("%d pages read, want early stop before %d", got, n)
	}
	if got := len(strings.Split(err.Error(), "\n")); got != 1 {
		t.Errorf("%d errors, want 1", got)
	}
}

func TestTextOfPagesTooLargeContinuesAndFormats(t *testing.T) {
	pages := []*Page{{Index: 0}, {Index: 1}, {Index: 2}}
	text := func(p *Page) (string, error) {
		if p.Index == 2 {
			return "fine", nil
		}
		return "part", &pageContentError{Index: p.Index, Err: ErrTooLarge}
	}
	out, err := textOfPages(pages, text)
	if out != "part\fpart\ffine\f" {
		t.Errorf("out = %q", out)
	}
	want := "pdf: page 0 content incomplete: " + strings.TrimPrefix(ErrTooLarge.Error(), "pdf: ") +
		"\npdf: page 1 content incomplete: " + strings.TrimPrefix(ErrTooLarge.Error(), "pdf: ")
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if !errors.Is(err, ErrTooLarge) || errors.Is(err, ErrDecodeBudget) {
		t.Errorf("wrong error kinds: %v", err)
	}
}

func TestTextOfPagesCapsErrors(t *testing.T) {
	pages := make([]*Page, 30)
	for i := range pages {
		pages[i] = &Page{Index: i}
	}
	text := func(p *Page) (string, error) {
		return "", &pageContentError{Index: p.Index, Err: ErrTooLarge}
	}
	_, err := textOfPages(pages, text)
	lines := strings.Split(err.Error(), "\n")
	if len(lines) != 17 {
		t.Fatalf("%d lines, want 17", len(lines))
	}
	if lines[15] == "" || !strings.Contains(lines[15], "page 15 ") {
		t.Errorf("line 16 = %q", lines[15])
	}
	if lines[16] != "pdf: 14 more pages incomplete" {
		t.Errorf("last line = %q", lines[16])
	}
	if !errors.Is(err, ErrTooLarge) {
		t.Error("lost ErrTooLarge")
	}
}

// Issue #59: a form left out because the document's decode budget is
// spent makes Chars and Text return what they read with an error wrapping
// ErrDecodeBudget, and Reader.Text stops there as it does for content.
func TestFormDocumentBudgetReported(t *testing.T) {
	content := "BT /F1 12 Tf 72 700 Td (Hello) Tj ET /F Do"
	data := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 6 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> /XObject << /F 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		flateStream("/Type /XObject /Subtype /Form /BBox [0 0 10 10]", bytes.Repeat([]byte(" "), 300<<10)),
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >> >>",
	)
	open := func() *Reader {
		r, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxDecodeTotal: 64 << 10})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	p, err := open().Page(0)
	if err != nil {
		t.Fatal(err)
	}
	text, err := p.Text()
	if !errors.Is(err, ErrDecodeBudget) || !strings.Contains(text, "Hello") {
		t.Errorf("Text = %q, %v; want the text read and ErrDecodeBudget", text, err)
	}
	all, err := open().Text()
	if !errors.Is(err, ErrDecodeBudget) || all != text+"\f" {
		t.Errorf("Reader.Text = %q, %v; want page 0's text, then a stop with ErrDecodeBudget", all, err)
	}
}

// joinPageErr keeps the content error and adds the skipped stream's.
func TestJoinPageErr(t *testing.T) {
	if err := joinPageErr(3, nil, nil); err != nil {
		t.Errorf("nil, nil: %v", err)
	}
	err := joinPageErr(3, nil, ErrTooLarge)
	var pe *pageContentError
	if !errors.As(err, &pe) || pe.Index != 3 || !errors.Is(err, ErrTooLarge) {
		t.Errorf("nil, ErrTooLarge: %v", err)
	}
	bad := errors.New("pdf: bad filter")
	err = joinPageErr(3, &pageContentError{Index: 3, Err: bad}, ErrDecodeBudget)
	if !errors.Is(err, bad) || !errors.Is(err, ErrDecodeBudget) || strings.Count(err.Error(), "page 3") != 1 {
		t.Errorf("bad, ErrDecodeBudget: %v", err)
	}
	err = joinPageErr(3, &pageContentError{Index: 3, Err: ErrTooLarge}, ErrTooLarge)
	if err.Error() != "pdf: page 3 content incomplete: decoded stream too large" {
		t.Errorf("ErrTooLarge twice: %v", err)
	}
}

// budgetObjStmPDF builds a two-page file whose second page (object 4)
// lives in object stream 5, and whose object 6 is a stream that decodes
// to big bytes, for spending the budget.
func budgetObjStmPDF(t *testing.T, big int, opt *Options) *Reader {
	t.Helper()
	member := "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>"
	hdr := "4 0 "
	doc := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"null",
		flateStream(fmt.Sprintf("/Type /ObjStm /N 1 /First %d", len(hdr)), []byte(hdr+member)),
		flateStream("", bytes.Repeat([]byte(" "), big)),
	)
	r, err := Open(bytes.NewReader(doc), int64(len(doc)), opt)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.xref[4] = xrefEntry{kind: 2, off: 5, idx: 0}
	r.mu.Unlock()
	return r
}

// Once MaxDecodeTotal is spent, an object that needs a decode is refused.
// Resolve and Object still give nil, but ResolveErr and ObjectErr say why,
// and the page tree reports the page it could not load (issue #76).
func TestResolveReportsDecodeBudget(t *testing.T) {
	r := budgetObjStmPDF(t, 4096, &Options{MaxDecodeTotal: 1000})
	s, _ := r.Object(Ref{Num: 6}).(*Stream)
	if _, err := r.ReadStream(s); !errors.Is(err, ErrDecodeBudget) {
		t.Fatalf("ReadStream: err = %v, want ErrDecodeBudget", err)
	}
	if o := r.Object(Ref{Num: 4}); o != nil {
		t.Fatalf("Object = %#v, want nil once the budget is spent", o)
	}
	if o, err := r.ObjectErr(Ref{Num: 4}); o != nil || !errors.Is(err, ErrDecodeBudget) {
		t.Errorf("ObjectErr = %#v, %v; want nil, ErrDecodeBudget", o, err)
	}
	if o, err := r.ResolveErr(Ref{Num: 4}); o != nil || !errors.Is(err, ErrDecodeBudget) {
		t.Errorf("ResolveErr = %#v, %v; want nil, ErrDecodeBudget", o, err)
	}
	if o, err := r.ResolveErr(Ref{Num: 3}); o == nil || err != nil {
		t.Errorf("ResolveErr(3) = %#v, %v; want the page, nil", o, err)
	}
	if o, err := r.ObjectErr(Ref{Num: 99}); o != nil || err != nil {
		t.Errorf("ObjectErr(missing) = %#v, %v; want nil, nil", o, err)
	}
	if n := r.NumPages(); n != 1 {
		t.Errorf("NumPages = %d, want 1 (page 2 refused)", n)
	}
	if _, err := r.Page(1); !errors.Is(err, ErrDecodeBudget) {
		t.Errorf("Page(1): err = %v, want ErrDecodeBudget", err)
	}
	if _, err := r.Text(); !errors.Is(err, ErrDecodeBudget) {
		t.Errorf("Text: err = %v, want ErrDecodeBudget", err)
	}
}

// With budget left the same file gives both pages and no error.
func TestResolveObjStmWithinBudget(t *testing.T) {
	r := budgetObjStmPDF(t, 10, nil)
	if o, err := r.ObjectErr(Ref{Num: 4}); err != nil || o == nil {
		t.Fatalf("ObjectErr = %#v, %v", o, err)
	}
	if n := r.NumPages(); n != 2 {
		t.Errorf("NumPages = %d, want 2", n)
	}
	if _, err := r.Text(); err != nil {
		t.Errorf("Text: %v", err)
	}
}

// Parsing a member of an object stream is charged to MaxDecodeTotal; the
// charge must not carry the total past the limit unreported (issue #76).
func TestObjStmParseChargeCapped(t *testing.T) {
	member := "[" + strings.Repeat("0 ", 3000) + "]"
	hdr := "7 0 "
	doc := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		flateStream(fmt.Sprintf("/Type /ObjStm /N 1 /First %d", len(hdr)), []byte(hdr+member)),
	)
	limit := int64(len(hdr)+len(member)) + 100 // the decode fits, decode plus parse does not
	r, err := Open(bytes.NewReader(doc), int64(len(doc)), &Options{MaxDecodeTotal: limit})
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.xref[7] = xrefEntry{kind: 2, off: 4, idx: 0}
	r.mu.Unlock()
	o, err := r.ObjectErr(Ref{Num: 7})
	r.budgetMu.Lock()
	d := r.decoded
	r.budgetMu.Unlock()
	if d > limit {
		t.Errorf("decoded %d, past the limit %d", d, limit)
	}
	if a, ok := o.(Array); !ok || len(a) != 3000 || err != nil {
		t.Errorf("ObjectErr = %T len %d, %v; want the array: its stream was paid for", o, len(a), err)
	}
}

// A Contents array refused by MaxDecodeTotal makes Contents report the
// budget, not an empty page (issue #76).
func TestContentsReportsRefusedArray(t *testing.T) {
	hdr := "4 0 "
	doc := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R >>",
		"null",
		flateStream(fmt.Sprintf("/Type /ObjStm /N 1 /First %d", len(hdr)), []byte(hdr+"[6 0 R]")),
		flateStream("", bytes.Repeat([]byte(" "), 4096)),
	)
	r, err := Open(bytes.NewReader(doc), int64(len(doc)), &Options{MaxDecodeTotal: 1000})
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.xref[4] = xrefEntry{kind: 2, off: 5, idx: 0}
	r.mu.Unlock()
	p, err := r.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := r.Object(Ref{Num: 6}).(*Stream)
	if _, err := r.ReadStream(s); !errors.Is(err, ErrDecodeBudget) {
		t.Fatalf("ReadStream: err = %v, want ErrDecodeBudget", err)
	}
	if _, err := p.Contents(); !errors.Is(err, ErrDecodeBudget) {
		t.Errorf("Contents: err = %v, want ErrDecodeBudget", err)
	}
}
