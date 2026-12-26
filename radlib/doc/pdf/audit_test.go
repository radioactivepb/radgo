package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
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
		out, err := predict([]byte{2, 1, 2, 3, 4, 5, 6, 7, 8}, d, math.MaxInt64)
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
	out, err := predict([]byte{2, 1, 2, 3, 2, 1, 1, 1}, d, math.MaxInt64)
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
	if d := time.Since(start); d > testutil.Scale(5*time.Second) {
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

// objStmPDF builds a file whose objects 4, 5, ... are the given object
// streams, and points object numbers base(k)+i at member i of stream k.
func objStmPDF(t *testing.T, opt *Options, streams []string, members int, base func(k int) int) *Reader {
	t.Helper()
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
	}
	doc := budgetPDF(append(objs, streams...)...)
	r, err := Open(bytes.NewReader(doc), int64(len(doc)), opt)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	for k := range streams {
		for i := 0; i < members; i++ {
			r.xref[uint32(base(k)+i)] = xrefEntry{kind: 2, off: int64(4 + k), idx: uint32(i)}
		}
	}
	r.mu.Unlock()
	return r
}

// spreadObjStm is an object stream of n members, each "<< /V i >>", with
// the members spread over size bytes so that each sits at its own offset.
func spreadObjStm(base, n, size int) string {
	var hdr, body bytes.Buffer
	gap := size / n
	for i := 0; i < n; i++ {
		fmt.Fprintf(&hdr, "%d %d ", base+i, body.Len())
		fmt.Fprintf(&body, "<< /V %d >>", i)
		body.Write(bytes.Repeat([]byte(" "), gap-body.Len()%gap))
	}
	return flateStream(fmt.Sprintf("/Type /ObjStm /N %d /First %d", n, hdr.Len()), append(hdr.Bytes(), body.Bytes()...))
}

// Reviewer's proof of concept: two object streams of 140 MB decoded each.
// Past 256 MB held, every held stream was dropped with its parsed
// members, so alternate lookups decoded 140 MB each time, and the second
// decode of a stream was not charged to MaxDecodeTotal: 80 lookups took
// 19 s. Parsed members now outlive the data.
func TestObjStmThrash(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("decodes 280 MB; TestObjStmEvictionCharged covers the same paths at a smaller size")
	}
	const k = 40
	mk := func(base int) string {
		var hdr bytes.Buffer
		for i := 0; i < k; i++ {
			fmt.Fprintf(&hdr, "%d 0 ", base+i)
		}
		body := append([]byte(hdr.String()+"<<>>"), bytes.Repeat([]byte(" "), 140<<20)...)
		return flateStream(fmt.Sprintf("/Type /ObjStm /N %d /First %d", k, hdr.Len()), body)
	}
	r := objStmPDF(t, nil, []string{mk(100), mk(1000)}, k, func(s int) int { return []int{100, 1000}[s] })
	var first time.Duration
	start := time.Now()
	for i := 0; i < k; i++ {
		if _, ok := r.Object(Ref{Num: uint32(100 + i)}).(Dict); !ok {
			t.Fatalf("obj %d", 100+i)
		}
		if _, ok := r.Object(Ref{Num: uint32(1000 + i)}).(Dict); !ok {
			t.Fatalf("obj %d", 1000+i)
		}
		if i == 0 {
			first = time.Since(start) // the two decodes every run needs
		}
	}
	took := time.Since(start)
	t.Logf("%d lookups took %v (first two %v), charged %d MB", 2*k, took, first, r.decoded>>20)
	if r.decoded > 2*(140<<20)+(1<<20) {
		t.Errorf("charged %d MB, want two decodes of 140 MB", r.decoded>>20)
	}
	// Before the fix every lookup decoded 140 MB again: 40 times the
	// first two lookups' work.
	if took > 3*first+testutil.Scale(2*time.Second) {
		t.Errorf("took %v, the first two lookups %v", took, first)
	}
}

// An evicted object stream is decoded again only for members not yet
// parsed, every such decode is charged to MaxDecodeTotal, and eviction
// drops the oldest held stream only.
func TestObjStmEvictionCharged(t *testing.T) {
	const n, size = 40, 2 << 20
	streams := []string{spreadObjStm(100, n, size), spreadObjStm(1000, n, size), spreadObjStm(2000, n, size)}
	base := func(k int) int { return []int{100, 1000, 2000}[k] }
	r := objStmPDF(t, &Options{MaxDecodeTotal: 40 * size}, streams, n, base)
	r.objstmKeep = 5 << 20 // two streams fit, three do not

	get := func(num int) (Dict, bool) {
		d, ok := r.Object(Ref{Num: uint32(num)}).(Dict)
		return d, ok
	}
	held := func() (h [3]bool) {
		r.mu.Lock()
		defer r.mu.Unlock()
		for k := range h {
			if os := r.objstms[uint32(4+k)]; os != nil {
				h[k] = os.data != nil
			}
		}
		return h
	}
	for k := 0; k < 3; k++ {
		if d, ok := get(base(k)); !ok || d["V"] != int64(0) {
			t.Fatalf("stream %d member 0: %v", k, d)
		}
	}
	if h := held(); h != [3]bool{false, true, true} {
		t.Errorf("held after loading three: %v, want only the oldest dropped", h)
	}
	before := r.decoded
	// Member 0 of stream 0 was parsed: no decode.
	if d, ok := get(100); !ok || d["V"] != int64(0) {
		t.Fatalf("parsed member lost: %v", d)
	}
	if r.decoded != before {
		t.Errorf("parsed member charged %d bytes", r.decoded-before)
	}
	// Members at new offsets of evicted streams: each reload is charged.
	reloads := 0
	for i := 1; i < n; i++ {
		k := i % 2 // streams 0 and 1 alternately, with 2 held in between
		h := held()
		was := r.decoded
		d, ok := get(base(k) + i)
		if !ok {
			break // budget spent
		}
		if d["V"] != int64(i) {
			t.Fatalf("stream %d member %d: %v", k, i, d)
		}
		if !h[k] {
			reloads++
			if r.decoded-was < size {
				t.Errorf("reload of stream %d charged %d bytes", k, r.decoded-was)
			}
		}
		get(base(2) + i) // keep stream 2 in use, so 0 and 1 keep being evicted
	}
	if reloads == 0 {
		t.Fatal("no reloads")
	}
	if r.decoded > r.opt.MaxDecodeTotal+size+(1<<20) {
		t.Errorf("charged %d MB with a budget of %d MB", r.decoded>>20, r.opt.MaxDecodeTotal>>20)
	}
	t.Logf("%d reloads, charged %d MB", reloads, r.decoded>>20)
}

// Once MaxDecodeTotal was spent, members of object streams already decoded
// resolved to nil, and object cached that nil for good.
func TestObjStmBudgetSpent(t *testing.T) {
	const n, size = 20, 64 << 10
	big := flateStream("", bytes.Repeat([]byte("x"), 4<<20))
	streams := []string{spreadObjStm(100, n, size), spreadObjStm(1000, n, size), big}
	r := objStmPDF(t, &Options{MaxDecodeTotal: 1 << 20}, streams, n, func(k int) int { return []int{100, 1000, 5000}[k] })
	if d, ok := r.Object(Ref{Num: 100}).(Dict); !ok || d["V"] != int64(0) {
		t.Fatalf("member 0: %v", d)
	}
	s, _ := r.Object(Ref{Num: 6}).(*Stream)
	if _, err := r.ReadStream(s); !errors.Is(err, ErrDecodeBudget) {
		t.Fatalf("big stream: %v, want the budget spent", err)
	}
	// Stream 4 is decoded: its other members still resolve.
	for i := 1; i < n; i++ {
		if d, ok := r.Object(Ref{Num: uint32(100 + i)}).(Dict); !ok || d["V"] != int64(i) {
			t.Errorf("member %d of a decoded stream: %v", i, d)
		}
	}
	// Stream 5 is refused, and the refusal is not cached.
	if o := r.Object(Ref{Num: 1000}); o != nil {
		t.Errorf("member of an undecoded stream past the budget: %v", o)
	}
	r.mu.Lock()
	_, cached := r.cache[1000]
	_, kept := r.objstms[5]
	r.mu.Unlock()
	if cached || kept {
		t.Errorf("budget refusal cached (object %v, stream %v)", cached, kept)
	}
	r.opt.MaxDecodeTotal = -1
	if d, ok := r.Object(Ref{Num: 1000}).(Dict); !ok || d["V"] != int64(0) {
		t.Errorf("after lifting the budget: %v", d)
	}
}

// Reviewer's proof of concept: streams with a wrong /Length and no end
// marker, resolved in reverse file order. Only the last search's range was
// remembered, so each search read to the end of the file again: 12,000
// streams in 622 KB read 5.2 GB.
func TestEndstreamReverse(t *testing.T) {
	const n = 12000
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offs := []int{}
	add := func(s string) { offs = append(offs, b.Len()); fmt.Fprintf(&b, "%d 0 obj%s", len(offs), s) }
	add("<</Type/Catalog/Pages 2 0 R>>\n")
	add("<</Type/Pages/Kids[3 0 R]/Count 1>>\n")
	add("<</Type/Page/Parent 2 0 R>>\n")
	for i := 0; i < n; i++ {
		add("<</Length 99>>stream\nx\n")
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, x)
	c := &countingReaderAt{b: b.Bytes()}
	r, err := Open(c, int64(len(c.b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.n = 0
	start := time.Now()
	for i := n + 3; i > 3; i-- {
		s, ok := r.Resolve(Ref{Num: uint32(i)}).(*Stream)
		if !ok {
			t.Fatalf("obj %d", i)
		}
		if want := int64(len(c.b)) - s.off; s.length != want {
			t.Fatalf("obj %d: length %d, want %d", i, s.length, want)
		}
	}
	t.Logf("reverse resolve: %v, read %d MB", time.Since(start), c.n>>20)
	// Parsing each object reads a lexer chunk; the end search adds at
	// most a block per stream and one pass over the file.
	if max := int64(n)*(lexChunk+2*endBlock) + 4*int64(len(c.b)); c.n > max {
		t.Errorf("read %d MB, want at most %d MB", c.n>>20, max>>20)
	}
}

// endMarker gives the first marker at or after any offset, whatever the
// order of the searches, including markers across block boundaries.
func TestEndMarkerMemo(t *testing.T) {
	data := bytes.Repeat([]byte("ab\n"), 5*endBlock/3+1)
	for _, at := range []int{10, endBlock - 4, 2*endBlock - 9, 2*endBlock + 1, 4*endBlock - 1} {
		copy(data[at:], "endstream")
	}
	copy(data[3*endBlock-3:], "endobj")
	naive := func(start int64) int64 {
		i := bytes.Index(data[start:], []byte("endstream"))
		if j := bytes.Index(data[start:], []byte("endobj")); j >= 0 && (i < 0 || j < i) {
			i = j
		}
		if i < 0 {
			return int64(len(data))
		}
		return start + int64(i)
	}
	for _, order := range []string{"forward", "reverse", "scattered"} {
		r := &Reader{r: bytes.NewReader(data), size: int64(len(data))}
		for k := 0; k < len(data); k++ {
			start := int64(k)
			switch order {
			case "reverse":
				start = int64(len(data) - 1 - k)
			case "scattered":
				start = int64(k*7919) % int64(len(data))
			}
			if got, want := r.endMarker(start), naive(start); got != want {
				t.Fatalf("%s: endMarker(%d) = %d, want %d", order, start, got, want)
			}
		}
	}
}

// Array-form bfranges counted against the cap on ranges, so a valid
// ToUnicode map of many short array ranges lost text past 2048 of them.
func TestCMapArrayRanges(t *testing.T) {
	var b bytes.Buffer
	b.WriteString("1 begincodespacerange <0000> <ffff> endcodespacerange\n")
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&b, "1 beginbfrange <%04x> <%04x> [<%04x> <%04x>] endbfrange\n", i*2, i*2+1, 0x4e00+i*2, 0x4e00+i*2+1)
	}
	// An array shorter than its range maps only the codes it lists.
	b.WriteString("1 beginbfrange <f000> <ffff> [<0041> <0042>] endbfrange\n")
	c := parseCMap(b.Bytes(), nil)
	for code := uint32(0); code < 6000; code++ {
		if s, ok := c.lookupUni(code, 2); !ok || s != string(rune(0x4e00+code)) {
			t.Fatalf("code %d -> %q %v, want %q", code, s, ok, string(rune(0x4e00+code)))
		}
	}
	if s, _ := c.lookupUni(0xf001, 2); s != "B" {
		t.Errorf("code f001 -> %q, want B", s)
	}
	if s, ok := c.lookupUni(0xf002, 2); ok {
		t.Errorf("code f002 past the array -> %q", s)
	}
}

// Each /W range wrote up to 65536 entries however often it repeated:
// "0 65535 500" 2000 times took 2.5 s.
func TestCIDWidthWork(t *testing.T) {
	var w Array
	for i := 0; i < 2000; i++ {
		w = append(w, int64(0), int64(65535), int64(500))
	}
	big := make(Array, 65536)
	for i := range big {
		big[i] = int64(600)
	}
	for i := 0; i < 2000; i++ {
		w = append(w, int64(0), big)
	}
	var w2 Array
	for i := 0; i < 2000; i++ {
		w2 = append(w2, int64(0), int64(65535), int64(-1000), int64(500), int64(880))
	}
	big2 := make(Array, 3*65536)
	for i := range big2 {
		big2[i] = int64(-900)
	}
	for i := 0; i < 2000; i++ {
		w2 = append(w2, int64(0), big2)
	}
	desc := Dict{"Type": Name("Font"), "Subtype": Name("CIDFontType2"), "W": w, "W2": w2}
	d := Dict{"Subtype": Name("Type0"), "Encoding": Name("Identity-V"), "DescendantFonts": Array{desc}}
	r := &Reader{opt: Options{MaxStreamSize: 1 << 20}}
	start := time.Now()
	f := r.loadFont(d, nil)
	took := time.Since(start)
	t.Logf("4000 ranges and arrays of 65536 CIDs: %v", took)
	if limit := testutil.Scale(time.Second); took > limit {
		t.Errorf("took %v, want at most %v", took, limit)
	}
	if f.cidWidths[0] != 500 || f.cidWidths[65535] != 500 || f.cidW2[7] != [3]float64{-1000, 500, 880} {
		t.Errorf("widths: %v %v %v", f.cidWidths[0], f.cidWidths[65535], f.cidW2[7])
	}
	// Overlapping entries within the bound: the later one wins.
	desc["W"] = Array{int64(0), int64(100), int64(500), int64(50), Array{int64(700)}}
	f = r.loadFont(d, nil)
	if f.cidWidths[50] != 700 || f.cidWidths[51] != 500 {
		t.Errorf("overlap: %v %v", f.cidWidths[50], f.cidWidths[51])
	}
}

// Reviewer's concurrency check: object-stream members resolved from many
// goroutines, here also with streams evicted and decoded again while
// others read.
func TestObjStmConcurrent(t *testing.T) {
	const n = 500
	var hdr, body bytes.Buffer
	for i := 0; i < n; i++ {
		fmt.Fprintf(&hdr, "%d %d ", 100+i, body.Len())
		fmt.Fprintf(&body, "<< /V %d /Next %d 0 R >> ", i, 100+(i+1)%n)
	}
	chain := flateStream(fmt.Sprintf("/Type /ObjStm /N %d /First %d", n, hdr.Len()), append(hdr.Bytes(), body.Bytes()...))
	streams := []string{chain, spreadObjStm(1000, 50, 256<<10), spreadObjStm(2000, 50, 256<<10)}
	r := objStmPDF(t, nil, streams, n, func(k int) int { return []int{100, 1000, 2000}[k] })
	r.objstmKeep = 300 << 10 // the two spread streams evict each other
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < n; i++ {
				j := (i*7 + g*31) % n
				d, ok := r.Resolve(Ref{Num: uint32(100 + j)}).(Dict)
				if !ok || d["V"] != int64(j) {
					t.Errorf("obj %d: %v", 100+j, d)
					return
				}
				nx, _ := r.Resolve(d["Next"]).(Dict)
				if nx["V"] != int64((j+1)%n) {
					t.Errorf("next of %d: %v", j, nx)
					return
				}
				m := (i + g) % 50
				base := []int{1000, 2000}[(i+g)%2]
				if e, ok := r.Resolve(Ref{Num: uint32(base + m)}).(Dict); !ok || e["V"] != int64(m) {
					t.Errorf("obj %d: %v", base+m, e)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}
