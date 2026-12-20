package epub

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"
)

func testPNG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 60, 90))
	for i := range img.Pix {
		img.Pix[i] = uint8(i)
	}
	img.Set(0, 0, color.Black)
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func sampleBook(t testing.TB) []byte {
	var buf bytes.Buffer
	w := NewWriter(&buf, &Metadata{
		Title: "A Small Book", Authors: []string{"Ann Author", "Bo Writer"}, Language: "en",
		Identifier: "urn:uuid:12345678-1234-4234-8234-123456789abc", Publisher: "Radon & Co",
		Description: "Short <test> book", Subjects: []string{"Testing"}, Date: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
		Modified: time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC),
	})
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(w.SetCover(testPNG(), "image/png"))
	must(w.AddFile("images/fig 1.png", "", testPNG()))
	must(w.AddChapter("One & Only", `<h1>One &amp; Only</h1><p>First <em>chapter</em> text.</p><p><img src="images/fig%201.png" alt="A figure"/></p>`))
	must(w.AddSubchapter(1, "Part A", `<h2>Part A</h2><p>Nested section.</p><table><tr><td>a</td><td>b</td></tr></table>`))
	must(w.AddMarkdown([]byte("# Two\n\nSome *markdown* with `code` and a [link](https://example.com).\n\n```\npre  formatted\n```\n")))
	if err := w.AddChapter("Bad", "<p>unclosed"); err == nil {
		t.Error("malformed body accepted")
	}
	if err := w.AddChapter("Bad", "<p>&nbsp;</p>"); err == nil {
		t.Error("HTML entity accepted")
	}
	must(w.Close())
	return buf.Bytes()
}

func TestWriteRead(t *testing.T) {
	data := sampleBook(t)
	if os.Getenv("EPUB_OUT") != "" {
		os.WriteFile(os.Getenv("EPUB_OUT"), data, 0o644)
	}
	b, err := Open(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.Title != "A Small Book" || strings.Join(b.Authors, ";") != "Ann Author;Bo Writer" || b.Language != "en" ||
		b.Identifier != "urn:uuid:12345678-1234-4234-8234-123456789abc" || b.Publisher != "Radon & Co" ||
		b.Description != "Short <test> book" || b.Date != "2026-12-08" || b.Modified != "2026-12-08T13:00:00Z" || b.Version != "3.0" {
		t.Errorf("metadata: %+v", b)
	}
	if b.Cover == nil || b.Cover.MediaType != "image/png" {
		t.Fatalf("cover: %+v", b.Cover)
	}
	if c, _ := b.Cover.Read(); !bytes.Equal(c, testPNG()) {
		t.Error("cover data differs")
	}
	if len(b.Spine) != 4 {
		t.Fatalf("spine: %d", len(b.Spine))
	}
	if len(b.TOC) != 2 || b.TOC[0].Title != "One & Only" || len(b.TOC[0].Children) != 1 || b.TOC[0].Children[0].Title != "Part A" || b.TOC[1].Title != "Two" {
		t.Errorf("toc: %+v", b.TOC)
	}
	if it := b.Item("EPUB/images/fig 1.png"); it == nil || it.MediaType != "image/png" {
		t.Errorf("image item: %+v", it)
	}
	text, err := b.Text()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"One & Only\nFirst chapter text.\n[A figure]", "Part A\nNested section.\na\tb", "Some markdown with code and a link.", "pre  formatted"} {
		if !strings.Contains(text, s) {
			t.Errorf("text lacks %q:\n%s", s, text)
		}
	}
}

func TestReadEPUB2(t *testing.T) {
	b, err := OpenFile("testdata/pandoc-epub2.epub", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.Version != "2.0" || b.Title != "Test Book" || len(b.TOC) == 0 {
		t.Errorf("%+v", b)
	}
	text, _ := b.Text()
	if !strings.Contains(text, "Hello world.") || !strings.Contains(text, "More text.") {
		t.Errorf("text: %q", text)
	}
}

func TestReadErrors(t *testing.T) {
	for _, d := range [][]byte{nil, []byte("PK\x03\x04garbage")} {
		if _, err := Open(bytes.NewReader(d), int64(len(d)), nil); err == nil {
			t.Error("garbage accepted")
		}
	}
}

func FuzzOpen(f *testing.F) {
	f.Add(sampleBook(f))
	if d, err := os.ReadFile("testdata/pandoc-epub2.epub"); err == nil {
		f.Add(d)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		b, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxItemSize: 1 << 20})
		if err != nil {
			return
		}
		b.Text()
		for _, it := range b.Items {
			it.Read()
		}
	})
}
