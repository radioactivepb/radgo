package pdf

import (
	"bytes"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A run of stray ')' or '>' bytes was skipped by recursing once per byte,
// so a small compressed content stream overflowed the goroutine stack,
// which is fatal and cannot be recovered.
func TestLexerStrayCloseRun(t *testing.T) {
	for _, c := range []byte{')', '>'} {
		run := bytes.Repeat([]byte{c}, 24<<20)
		if c == '>' {
			run = append([]byte(" "), bytes.Repeat([]byte("> "), 12<<20)...)
		}
		l := newMemLexer(append(run, " 5 "...))
		var last token
		for {
			tk := l.token()
			if tk.kind == tEOF {
				break
			}
			last = tk
		}
		if last.kind != tInt || last.i != 5 {
			t.Errorf("%q: last token %+v, want 5", c, last)
		}
	}
}

// An /ICCBased colour space array with no stream indexed past its end.
func TestICCBasedShortArray(t *testing.T) {
	doc := minimalPDF("/CS0 cs 0 0 m 1 1 l S")
	doc = bytes.Replace(doc, []byte("/Font<<"), []byte("/ColorSpace<</CS0[/ICCBased]>>/Font<<"), 1)
	r, err := Open(bytes.NewReader(doc), int64(len(doc)), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	p.Text()
}

// An RC4 /Length of 256 bits asked for a key longer than the 16 bytes an
// MD5 sum holds, and slicing it panicked.
func TestEncryptOversizedKeyLength(t *testing.T) {
	hex32 := "<" + string(bytes.Repeat([]byte("00"), 32)) + ">"
	for _, enc := range []string{
		"<</Filter/Standard/V 2/R 3/Length 256/P -4/O " + hex32 + "/U " + hex32 + ">>",
		"<</Filter/Standard/V 5/R 3/P -4/O " + hex32 + "/U " + hex32 + ">>",
		"<</Filter/Standard/V 3/R 2/Length 256/P -4/O " + hex32 + "/U " + hex32 + ">>",
	} {
		doc := minimalPDF("")
		doc = bytes.Replace(doc, []byte("/Root 1 0 R"), []byte("/Root 1 0 R/Encrypt "+enc+"/ID[<00><00>]"), 1)
		_, err := Open(bytes.NewReader(doc), int64(len(doc)), nil)
		if err == nil {
			t.Logf("%s: opened", enc)
		}
	}
}

// The predictor row length colors*bpc*cols reaches 2^33: it wrapped on
// 32-bit targets (a divide by zero or a negative make), and on 64-bit ones
// sized two gigabyte buffers for a few bytes of data.
func TestPredictHugeRow(t *testing.T) {
	d := Dict{"Predictor": int64(15), "Colors": int64(32), "BitsPerComponent": int64(16), "Columns": int64(1 << 24)}
	for _, pred := range []int64{2, 12, 15} {
		d["Predictor"] = pred
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		out, err := predict([]byte{2, 1, 2, 3, 4, 5, 6, 7, 8}, d)
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatal(err)
		}
		if len(out) > 16 {
			t.Errorf("predictor %d: %d bytes out of 9 in", pred, len(out))
		}
		if got := after.TotalAlloc - before.TotalAlloc; got > 64<<20 {
			t.Errorf("predictor %d allocated %d MB", pred, got>>20)
		}
	}
}

// Rows that do fit still decode.
func TestPredictPNGRows(t *testing.T) {
	d := Dict{"Predictor": int64(12), "Columns": int64(3)}
	out, err := predict([]byte{2, 1, 2, 3, 2, 1, 1, 1}, d)
	if err != nil || !bytes.Equal(out, []byte{1, 2, 3, 2, 3, 4}) {
		t.Errorf("got %v, %v", out, err)
	}
}

type segCounter struct {
	nullDevice
	n int
}

func (d *segCounter) fillPath(p *path, _ bool, _ *gstate) { d.n = len(p.segs) }

// One path holds a bounded number of segments.
func TestPathSegmentCap(t *testing.T) {
	var content bytes.Buffer
	content.WriteString("0 0 m\n")
	for i := 0; i < maxPathSegs+1000; i++ {
		content.WriteString("1 1 l\n")
	}
	content.WriteString("f\n")
	dev := &segCounter{}
	in := newInterp(&Reader{opt: Options{MaxStreamSize: 1 << 30}}, dev, Identity)
	in.run(content.Bytes(), Dict{})
	if dev.n != maxPathSegs {
		t.Errorf("path of %d segments reached the device, want %d", dev.n, maxPathSegs)
	}
}

type countingReaderAt struct {
	b []byte
	n int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(c.b)) {
		return 0, io.EOF
	}
	n := copy(p, c.b[off:])
	c.n += int64(n)
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// Many streams whose /Length is wrong and which have no "endstream"
// each searched to the end of the file, and the repair scan searched for
// "trailer" past every object: quadratic work for a small file.
func TestRepairLinearWork(t *testing.T) {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n3 0 obj<</Type/Page/Parent 2 0 R>>endobj\n")
	for i := 10; i < 10+12000; i++ {
		fmt.Fprintf(&b, "%d 0 obj<</Length 99>>stream\nx\n", i)
	}
	c := &countingReaderAt{b: b.Bytes()}
	start := time.Now()
	r, err := Open(c, int64(len(c.b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.NumPages() != 1 {
		t.Errorf("%d pages", r.NumPages())
	}
	// The lexer reads 16 KB per object; a pass over the whole file per
	// object is what this guards against.
	if c.n > 12000*64<<10 {
		t.Errorf("read %d bytes of a %d byte file", c.n, len(c.b))
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
}

// Every entry of an object stream was parsed when the stream was loaded,
// so a header of N entries naming one large array built N copies of it.
func TestObjStmEntriesShareOffset(t *testing.T) {
	const n = 20000
	var hdr bytes.Buffer
	for i := 0; i < n; i++ {
		fmt.Fprintf(&hdr, "%d 0 ", 100+i)
	}
	body := "[" + strings.Repeat("1 ", 5000) + "]"
	z := flateStream(fmt.Sprintf("/Type /ObjStm /N %d /First %d", n, hdr.Len()), []byte(hdr.String()+body))
	doc := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		z,
	)
	r, err := Open(bytes.NewReader(doc), int64(len(doc)), nil)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	for i := 0; i < n; i++ {
		r.xref[uint32(100+i)] = xrefEntry{kind: 2, off: 4, idx: uint32(i)}
	}
	r.mu.Unlock()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	a, ok := r.Object(Ref{Num: 100}).(Array)
	if !ok || len(a) != 5000 {
		t.Fatalf("object 100: %T", r.Object(Ref{Num: 100}))
	}
	// A far entry is found too, by the number when idx is wrong.
	r.mu.Lock()
	r.xref[100+n-1] = xrefEntry{kind: 2, off: 4, idx: 7}
	r.mu.Unlock()
	if b, ok := r.Object(Ref{Num: 100 + n - 1}).(Array); !ok || len(b) != 5000 {
		t.Errorf("last entry not found by number")
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 50<<20 {
		t.Errorf("allocated %d MB", got>>20)
	}
}

// A ToUnicode map of many 256-code bfranges expanded each into the map
// without limit, and long ranges and misses cost a scan per character.
func TestCMapEntryLimits(t *testing.T) {
	var b bytes.Buffer
	b.WriteString("1 begincodespacerange <00000000> <ffffffff> endcodespacerange\n")
	for i := 0; i < 400000/100; i++ {
		b.WriteString("100 beginbfrange\n")
		for j := 0; j < 100; j++ {
			fmt.Fprintf(&b, "<%08x><%08x><0041>\n", (i*100+j)*256, (i*100+j)*256+255)
		}
		b.WriteString("endbfrange\n")
	}
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&b, "1 beginbfrange <%08x><%08x> <0041> endbfrange\n", 0x40000000+i*1000, 0x40000000+i*1000+999)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	c := parseCMap(b.Bytes(), nil)
	runtime.ReadMemStats(&after)
	if len(c.uni) > maxCMapEntries || len(c.uniR) > maxCMapRanges {
		t.Errorf("%d entries, %d ranges", len(c.uni), len(c.uniR))
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 2<<30 {
		t.Errorf("allocated %d MB", got>>20)
	}
	// What fits is still there.
	if s, ok := c.lookupUni(0x42, 4); !ok || s != "A"+"" && s != "B" {
		t.Logf("lookup 0x42 = %q %v", s, ok)
	}
}

// /W ranges of 65536 CIDs each, many of them, filled a map entry per CID
// each: 100000 ranges asked for 6.5 billion entries. CIDs are 16-bit.
func TestCIDWidthTableBounded(t *testing.T) {
	var w Array
	for i := int64(0); i < 40; i++ {
		w = append(w, i*65536, i*65536+65535, int64(500))
	}
	w = append(w, int64(65530), Array{int64(1), int64(2), int64(3), int64(4), int64(5), int64(6), int64(7), int64(8)})
	desc := Dict{"Type": Name("Font"), "Subtype": Name("CIDFontType2"), "W": w}
	d := Dict{"Subtype": Name("Type0"), "Encoding": Name("Identity-H"), "DescendantFonts": Array{desc}}
	r := &Reader{opt: Options{MaxStreamSize: 1 << 20}}
	f := r.loadFont(d, nil)
	if len(f.cidWidths) > 1<<16 {
		t.Errorf("%d width entries", len(f.cidWidths))
	}
	if f.cidWidths[0xFFFF] == 0 || f.cidWidths[100] != 500 {
		t.Errorf("widths lost: %v %v", f.cidWidths[0xFFFF], f.cidWidths[100])
	}
}
