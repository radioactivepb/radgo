package opc

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	w.AddRel("", RelOfficeDocument, "word/document.xml", false)
	f, err := w.Create("word/document.xml", "application/vnd.test.main+xml")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(f, "<doc/>")
	img, _ := w.Create("word/media/image1.png", "image/png")
	img.Write([]byte("PNG"))
	w.AddRel("word/document.xml", RelImage, "word/media/image1.png", false)
	w.AddRel("word/document.xml", RelHyperlink, "https://example.com/?a=1&b=2", true)
	if _, err := w.Create("WORD/document.xml", "x"); err == nil {
		t.Error("duplicate part (case-insensitive) accepted")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	r, err := NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()), 0)
	if err != nil {
		t.Fatal(err)
	}
	main, err := r.MainPart("/officeDocument")
	if err != nil || main != "word/document.xml" {
		t.Fatalf("main part %q %v", main, err)
	}
	if ct := r.ContentType("/word/document.xml"); ct != "application/vnd.test.main+xml" {
		t.Errorf("content type %q", ct)
	}
	if ct := r.ContentType("word/media/image1.png"); ct != "image/png" {
		t.Errorf("png content type %q", ct)
	}
	rels, err := r.Rels("word/document.xml")
	if err != nil || len(rels) != 2 {
		t.Fatalf("rels %v %v", rels, err)
	}
	if rels[0].Target != "word/media/image1.png" || !rels[0].HasType("/image") || rels[0].External {
		t.Errorf("image rel %+v", rels[0])
	}
	if rels[1].Target != "https://example.com/?a=1&b=2" || !rels[1].External {
		t.Errorf("link rel %+v", rels[1])
	}
	raw, _ := r.Read("word/_rels/document.xml.rels")
	if !strings.Contains(string(raw), `Target="media/image1.png"`) {
		t.Errorf("relative target not written relative: %s", raw)
	}
	if b, _ := r.Read("Word/Document.XML"); string(b) != "<doc/>" {
		t.Error("case-insensitive part lookup")
	}
}

func TestRelTarget(t *testing.T) {
	for _, c := range []struct{ src, target, want string }{
		{"xl/workbook.xml", "xl/worksheets/sheet1.xml", "worksheets/sheet1.xml"},
		{"xl/worksheets/sheet1.xml", "xl/media/a.png", "../media/a.png"},
		{"", "docProps/core.xml", "docProps/core.xml"},
		{"a.xml", "b/c.xml", "b/c.xml"},
	} {
		if got := relTarget(c.src, c.target); got != c.want {
			t.Errorf("relTarget(%q, %q) = %q, want %q", c.src, c.target, got, c.want)
		}
	}
}

func TestPartLimit(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	f, _ := w.Create("big.xml", "")
	f.Write(bytes.Repeat([]byte("a"), 10000))
	w.Close()
	r, _ := NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()), 100)
	if _, err := r.Read("big.xml"); err != ErrTooLarge {
		t.Errorf("limit: %v", err)
	}
}

func TestEscape(t *testing.T) {
	if got := Escape("a<b>&\"'\x01\n￾"); got != "a&lt;b&gt;&amp;&quot;&apos;&#10;" {
		t.Errorf("Escape = %q", got)
	}
}
