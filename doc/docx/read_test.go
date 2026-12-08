package docx

import (
	"archive/zip"
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
