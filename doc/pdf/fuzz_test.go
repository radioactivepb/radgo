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
