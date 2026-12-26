package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
)

func TestEncryption(t *testing.T) {
	files, _ := filepath.Glob("testdata/enc/*.pdf")
	if len(files) < 12 {
		t.Fatalf("only %d files", len(files))
	}
	for _, f := range files {
		empty := strings.Contains(f, "_empty") || strings.Contains(f, "objstm")
		pws := []string{"user", "owner pw"}
		if empty {
			pws = []string{"", "owner pw"}
		}
		if strings.Contains(f, "objstm") {
			pws = []string{"", "o"}
		}
		for i, pw := range pws {
			r, err := OpenFile(f, &Options{Password: pw})
			if err != nil {
				t.Errorf("%s with %q: %v", f, pw, err)
				continue
			}
			if r.OwnerAuthenticated() != (i == 1) {
				t.Errorf("%s with %q: owner = %v", f, pw, r.OwnerAuthenticated())
			}
			p, err := r.Page(0)
			if err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			c, err := p.Contents()
			if err != nil || !bytes.Contains(c, []byte("Hello encrypted world")) {
				t.Errorf("%s with %q: contents %q, %v", f, pw, c, err)
			}
			if !strings.Contains(f, "objstm") {
				if got := TextString(r.Info()["Title"]); got != "Secret title" {
					t.Errorf("%s: title %q", f, got)
				}
			}
			r.Close()
		}
		if !empty {
			if _, err := OpenFile(f, &Options{Password: "wrong"}); !errors.Is(err, ErrPassword) {
				t.Errorf("%s with a wrong password: %v", f, err)
			}
		}
	}
}

// Object 0 is always the head of the free list. An xref entry marking it
// in use must not load whatever object sits at its offset: that object
// would come back under another object's Ref (issue #82).
func TestObjectZeroRefused(t *testing.T) {
	doc := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 0 0 R >>",
		"<< /Length 3 >>\nstream\nq Q\nendstream",
	)
	off := bytes.Index(doc, []byte("4 0 obj"))
	doc = bytes.Replace(doc, []byte("0000000000 65535 f \n"), fmt.Appendf(nil, "%010d 00000 n \n", off), 1)
	r, err := Open(bytes.NewReader(doc), int64(len(doc)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Repaired() {
		t.Fatal("file was repaired; the test needs its xref table")
	}
	if o := r.Object(Ref{}); o != nil {
		t.Errorf("Object(0) = %#v, want nil", o)
	}
	if nums := r.Objects(); len(nums) == 0 || nums[0] == 0 {
		t.Errorf("Objects = %v, want no object 0", nums)
	}
	if o := r.Resolve(Ref{}); o != nil {
		t.Errorf("Resolve(0 0 R) = %#v, want nil", o)
	}
	p, err := r.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := p.Contents(); len(b) != 0 || err != nil {
		t.Errorf("Contents = %q, %v; want none from 0 0 R", b, err)
	}
	if s, ok := r.Object(Ref{Num: 4}).(*Stream); !ok || s.Ref != (Ref{Num: 4}) {
		t.Errorf("Object(4) = %#v, want the stream as 4 0 R", r.Object(Ref{Num: 4}))
	}
}

func TestLexer(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"123", "123"},
		{"-.5", "-0.5"},
		{"--5", "-5"},
		{"+17", "17"},
		{"4.", "4"},
		{"/A#20B", "/A#20B"},
		{"(a(b)c\\)\\101)", "(a\\(b\\)c\\)A)"},
		{"<48 65 6c 6C 6>", "(Hell`)"},
		{"[1 2 0 R 3]", "[1 2 0 R 3]"},
		{"<</A 1/B[true false null]/C<</D/E>>>>", "<</A 1/B [true false null]/C <</D /E>>>>"},
		{"<</A>>", "<</A null>>"},
		{"(line\\\nbreak)", "(linebreak)"},
		{"(\\0053)", "<0533>"},
	} {
		o, err := newMemLexer([]byte(c.in)).object(0)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		got := Format(o)
		got = strings.ReplaceAll(got, " ", "")
		if want := strings.ReplaceAll(c.want, " ", ""); got != want {
			t.Errorf("%q = %s, want %s", c.in, got, want)
		}
	}
	if _, err := newMemLexer([]byte(strings.Repeat("[", 1000))).object(0); err == nil {
		t.Error("deep nesting accepted")
	}
}

func TestFilters(t *testing.T) {
	for _, c := range []struct {
		name Name
		in   string
		want string
	}{
		{"ASCIIHexDecode", "48 65 6C6C 6f>", "Hello"},
		{"ASCIIHexDecode", "414>", "A@"},
		{"ASCII85Decode", "<~87cURD]i,\"Ebo80~>", "Hello World!"},
		{"ASCII85Decode", "z~>", "\x00\x00\x00\x00"},
		{"ASCII85Decode", "87cURD]i,\"Ebo8~>", "Hello World"},
		{"RunLengthDecode", "\x02abc\xfdx\x80", "abcxxxx"},
		// LZW example from the PDF specification (7.4.4.2).
		{"LZWDecode", "\x80\x0b\x60\x50\x22\x0c\x0c\x85\x01", "-----A---B"},
	} {
		got, err := applyFilter(c.name, nil, []byte(c.in), 1<<20, nil)
		if err != nil || string(got) != c.want {
			t.Errorf("%s(%q) = %q, %v; want %q", c.name, c.in, got, err, c.want)
		}
	}
}

// Filters this package cannot decode give a *UnsupportedFilterError
// naming the filter.
func TestUnsupportedFilterError(t *testing.T) {
	for _, filter := range []string{"/BogusDecode", "[/DCTDecode /FlateDecode]"} {
		data := budgetPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 10 10] >>",
			"<< /Length 4 /Filter "+filter+" >>\nstream\nabcd\nendstream",
		)
		r, err := Open(bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := r.Object(Ref{Num: 4}).(*Stream)
		if s == nil {
			t.Fatalf("%s: no stream", filter)
		}
		_, err = r.ReadStream(s)
		var fe *UnsupportedFilterError
		if !errors.As(err, &fe) || fe.Filter == "" {
			t.Errorf("%s: ReadStream error = %v (%T), want *UnsupportedFilterError", filter, err, err)
		}
	}
}

func TestPNGPredictor(t *testing.T) {
	// Two rows of 3 bytes: Sub then Up.
	in := []byte{1, 1, 1, 1, 2, 1, 1, 1}
	got, err := predict(in, Dict{"Predictor": int64(12), "Columns": int64(3)}, math.MaxInt64)
	if err != nil || fmt.Sprint(got) != "[1 2 3 2 3 4]" {
		t.Errorf("got %v, %v", got, err)
	}
}

// A filter stage that decodes and then fails (here a FlateDecode stream
// with bad predictor parameters) is charged what it decoded, not 0
// (issue #80).
func TestFailedFilterCharged(t *testing.T) {
	const size = 64 << 10
	doc := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		flateStream("/DecodeParms << /Predictor 12 /Colors 99 >>", bytes.Repeat([]byte(" "), size)),
	)
	r, err := Open(bytes.NewReader(doc), int64(len(doc)), &Options{MaxDecodeTotal: 1 << 30})
	if err != nil {
		t.Fatal(err)
	}
	s, ok := r.Object(Ref{Num: 4}).(*Stream)
	if !ok {
		t.Fatal("object 4 is not a stream")
	}
	if _, err := r.ReadStream(s); err == nil {
		t.Fatal("ReadStream: no error for bad predictor parameters")
	}
	r.budgetMu.Lock()
	d := r.decoded
	r.budgetMu.Unlock()
	if d < size {
		t.Errorf("charged %d, want at least the %d bytes inflated", d, size)
	}
}

// TestRepair breaks the cross-reference offsets of a small file and
// checks the scan finds the objects anyway.
func TestRepair(t *testing.T) {
	doc := minimalPDF("BT (Hi) Tj ET")
	broken := bytes.Replace(doc, []byte("startxref\n"), []byte("startxref\n9"), 1)
	for _, b := range [][]byte{doc, broken, doc[:len(doc)-30]} {
		r, err := Open(bytes.NewReader(b), int64(len(b)), nil)
		if err != nil {
			t.Fatal(err)
		}
		p, err := r.Page(0)
		if err != nil {
			t.Fatal(err)
		}
		c, _ := p.Contents()
		if !bytes.Contains(c, []byte("(Hi) Tj")) {
			t.Errorf("contents %q (repaired %v)", c, r.Repaired())
		}
	}
}

// minimalPDF builds a one-page file with a correct xref table.
func minimalPDF(content string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	var offs []int
	obj := func(s string) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offs), s)
	}
	obj("<</Type/Catalog/Pages 2 0 R>>")
	obj("<</Type/Pages/Kids[3 0 R]/Count 1/MediaBox[0 0 200 100]>>")
	obj("<</Type/Page/Parent 2 0 R/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>>>")
	obj(fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(content), content))
	obj("<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>")
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, x)
	return b.Bytes()
}
