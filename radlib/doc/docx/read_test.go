package docx

import (
	"archive/zip"
	"bytes"
	"math"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite testdata/*.md goldens")

// TestGolden reads the files in testdata and compares their Markdown
// with the goldens, which were checked against pandoc's output.
func TestGolden(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.docx")
	if len(files) == 0 {
		t.Fatal("no test files")
	}
	for _, f := range files {
		d, err := ReadFile(f, nil)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		got := d.Markdown(func(*Image) string { return "image" })
		golden := strings.TrimSuffix(f, ".docx") + ".md"
		if *update {
			os.WriteFile(golden, []byte(got), 0o644)
			continue
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s: Markdown differs from %s:\n%s", f, golden, got)
		}
	}
}

func TestReadNotes(t *testing.T) {
	d, err := ReadFile("testdata/footnotes.docx", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Text(); got != "Eto ochen prostoy[1] text so snoskoy\n[1] snoska\n" {
		t.Errorf("Text: %q", got)
	}
}

func TestReadErrors(t *testing.T) {
	for _, data := range [][]byte{nil, []byte("not a zip"), mustZip(t, map[string]string{"a.txt": "x"})} {
		if _, err := Read(bytes.NewReader(data), int64(len(data)), nil); err == nil {
			t.Errorf("Read(%q) succeeded", data[:min(len(data), 10)])
		}
	}
}

func TestReadNoImages(t *testing.T) {
	data := writeDoc(t, sampleDoc(t))
	d, err := Read(bytes.NewReader(data), int64(len(data)), &Options{NoImages: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range d.Blocks {
		if p, ok := b.(*Paragraph); ok {
			for _, r := range p.Runs {
				if r.Image != nil && len(r.Image.Data) > 0 {
					t.Error("image data read with NoImages")
				}
			}
		}
	}
}

func FuzzRead(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.docx")
	for _, name := range files {
		if data, err := os.ReadFile(name); err == nil && len(data) < 20000 {
			f.Add(data)
		}
	}
	f.Add(writeDoc(f, sampleDoc(f)))
	f.Add(writeDoc(f, FromMarkdown([]byte(mdSample), nil)))
	f.Add(writeDoc(f, headerDoc(f)))
	f.Add(writeDoc(f, commentsDoc()))
	f.Add(wordCommentsDoc(f))
	f.Add(wordTextBoxDoc(f, 3))
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := Read(bytes.NewReader(data), int64(len(data)), &Options{MaxPartSize: 1 << 20})
		if err != nil {
			return
		}
		d.Text()
		d.Markdown(nil)
		var b bytes.Buffer
		if err := d.Write(&b); err != nil {
			t.Fatalf("Write: %v", err)
		}
		if _, err := Read(bytes.NewReader(b.Bytes()), int64(b.Len()), nil); err != nil {
			t.Fatalf("reading written document: %v", err)
		}
	})
}

func FuzzFromMarkdown(f *testing.F) {
	f.Add([]byte(mdSample))
	f.Add([]byte("1. a\n   - b\n\n> - c\n> ```\n> d\n\n| x |\n|---|\n| [y](#z) |\n"))
	f.Fuzz(func(t *testing.T, src []byte) {
		d := FromMarkdown(src, nil)
		d.Markdown(nil)
		var b bytes.Buffer
		if err := d.Write(&b); err != nil {
			t.Fatalf("Write: %v", err)
		}
		if _, err := Read(bytes.NewReader(b.Bytes()), int64(b.Len()), nil); err != nil {
			t.Fatalf("reading written document: %v", err)
		}
	})
}

func mustZip(t testing.TB, files map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// bigParagraph returns a DOCX file with one paragraph of n runs, every
// other one bold when alternate is set.
func bigParagraph(t testing.TB, n int, alternate bool) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p>`)
	for i := 0; i < n; i++ {
		if alternate && i%2 == 0 {
			b.WriteString(`<w:r><w:rPr><w:b/></w:rPr><w:t>ab </w:t></w:r>`)
		} else {
			b.WriteString(`<w:r><w:t>ab </w:t></w:r>`)
		}
	}
	b.WriteString(`</w:p></w:body></w:document>`)
	return mustZip(t, map[string]string{
		"[Content_Types].xml": `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="r1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   b.String(),
	})
}

// TestManyRuns guards against work quadratic in the runs of a paragraph
// (500,000 runs once took 33 s): reading and converting must scale
// about linearly.
func TestManyRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	cost := func(n int, alt bool) time.Duration {
		data := bigParagraph(t, n, alt)
		start := time.Now()
		d, err := Read(bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(d.Text()); got != 3*n+1 {
			t.Fatalf("text length %d, want %d", got, 3*n+1)
		}
		d.Markdown(nil)
		var out bytes.Buffer
		d.Write(&out)
		return time.Since(start)
	}
	for _, alt := range []bool{false, true} {
		// Linear work gives a ratio near 8; quadratic, near 64. A machine
		// that is busy for a moment can spoil one measurement, not three.
		var small, big time.Duration
		r := math.Inf(1)
		for try := 0; try < 3 && r > 24; try++ {
			small, big = cost(25000, alt), cost(200000, alt)
			r = float64(big) / float64(small)
		}
		if r > 24 {
			t.Errorf("alternate=%v: 8x the runs took %.0fx the time (%v vs %v)", alt, r, big, small)
		}
	}
}
