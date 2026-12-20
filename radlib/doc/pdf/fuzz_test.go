package pdf

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func FuzzOpen(f *testing.F) {
	f.Add(minimalPDF("BT /F1 12 Tf (Hi) Tj ET"))
	for _, dir := range []string{"testdata/enc", "testdata/text"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.pdf"))
		for _, name := range files {
			if b, err := os.ReadFile(name); err == nil && len(b) < 64<<10 {
				f.Add(b)
			}
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := Open(bytes.NewReader(b), int64(len(b)), &Options{MaxStreamSize: 8 << 20})
		if err != nil {
			return
		}
		for i, p := range r.Pages() {
			if i >= 4 {
				break
			}
			p.Text()
		}
	})
}

func FuzzContent(f *testing.F) {
	f.Add([]byte("BT /F1 12 Tf (Hi) Tj ET q 1 0 0 1 0 0 cm 0 0 m 10 10 l S Q BI /W 1 /H 1 /BPC 8 /CS /G ID \x00 EI"))
	f.Fuzz(func(t *testing.T, b []byte) {
		doc := minimalPDF(string(b))
		r, err := Open(bytes.NewReader(doc), int64(len(doc)), nil)
		if err != nil {
			return
		}
		if p, err := r.Page(0); err == nil {
			p.Text()
		}
	})
}

func FuzzCMap(f *testing.F) {
	f.Add([]byte("1 begincodespacerange <00> <FF> endcodespacerange 2 beginbfrange <20> <7e> <0020> <80> <81> [<00410042> <0043>] endbfrange 1 begincidrange <0000> <ffff> 0 endcidrange"))
	f.Fuzz(func(t *testing.T, b []byte) {
		c := parseCMap(b, nil)
		s := b
		for len(s) > 0 {
			code, n := c.next(s)
			if n <= 0 || n > len(s) {
				t.Fatalf("next returned %d for %d bytes", n, len(s))
			}
			c.lookupUni(code, n)
			c.lookupCID(code, n)
			s = s[n:]
		}
	})
}

// FuzzFilter decodes arbitrary data with every filter and predictor
// setting, with a small output cap.
func FuzzFilter(f *testing.F) {
	f.Add([]byte("\x78\x9c\x4b\x4c\x4a\x06\x00\x02\x4d\x01\x27"), byte(0), byte(15), byte(3), byte(8), byte(1))
	f.Add([]byte("87cURD]i,\"Ebo80~>"), byte(1), byte(2), byte(3), byte(16), byte(32))
	f.Add([]byte("\x80\x0b\x60\x50\x22\x0c\x0c\x85\x01"), byte(2), byte(12), byte(4), byte(4), byte(100))
	names := []Name{"FlateDecode", "LZWDecode", "ASCIIHexDecode", "ASCII85Decode", "RunLengthDecode", "CCITTFaxDecode"}
	f.Fuzz(func(t *testing.T, data []byte, which, pred, colors, bpc, cols byte) {
		d := Dict{
			"Predictor":        int64(pred),
			"Colors":           int64(colors),
			"BitsPerComponent": int64(bpc),
			"Columns":          int64(cols) * 100003,
			"EarlyChange":      int64(which & 1),
		}
		out, err := applyFilter(names[int(which)%len(names)], d, data, 1<<20)
		if err == nil && int64(len(out)) > 1<<20+4096 {
			t.Fatalf("%d bytes past the 1 MB limit", len(out))
		}
	})
}

// FuzzObject parses arbitrary bytes as objects and content streams and
// formats what comes back.
func FuzzObject(f *testing.F) {
	f.Add([]byte("<</A [1 2 0 R (x\\)y) <4142> /N#41me] /B <</C null>>>> 3 0 R true"))
	f.Add([]byte("BI /W 2 /H 2 /BPC 8 /CS /G ID abcd EI q Q"))
	f.Fuzz(func(t *testing.T, b []byte) {
		l := newMemLexer(b)
		for i := 0; i < 1000; i++ {
			o, err := l.object(0)
			if err != nil && o == nil {
				break
			}
			Format(o)
		}
		for _, op := range ParseContent(b) {
			for _, a := range op.Args {
				Format(a)
			}
		}
	})
}
