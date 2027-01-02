package opc

import (
	"bytes"
	"io"
	"os"
	"path"
	"strings"
	"testing"
)

// samplePackage builds the package of TestRoundTrip.
func samplePackage(t testing.TB) []byte {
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
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// cleanName reports whether name is in the form Clean returns.
func cleanName(name string) bool {
	return !strings.HasPrefix(name, "/") && !strings.Contains(name, "\\") &&
		(name == "" || path.Clean("/"+name) == "/"+name)
}

// FuzzReader opens arbitrary ZIP files (seeded with a small xlsx; large
// seeds spend the run minimizing) as packages and reads every part,
// content type and relationship. Nothing may panic, no part read may
// exceed the size limit, and every internal target must be a clean part
// name inside the package (no leading slash, no ".." segment).
func FuzzReader(f *testing.F) {
	f.Add(samplePackage(f))
	for _, name := range []string{"../../xlsx/testdata/Booleans.xlsx"} {
		if b, err := os.ReadFile(name); err == nil {
			f.Add(b)
		}
	}
	const max = 1 << 16
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := NewReader(bytes.NewReader(b), int64(len(b)), max)
		if err != nil {
			return
		}
		r.MainPart("/officeDocument")
		sources := append([]string{""}, r.Parts()...)
		if len(sources) > 64 {
			sources = sources[:64]
		}
		for _, p := range sources {
			if !cleanName(p) {
				t.Fatalf("part name %q is not clean", p)
			}
			r.ContentType(p)
			if p != "" {
				if data, err := r.Read(p); len(data) > max || err == nil && !r.Has(p) {
					t.Fatalf("part %q: %d bytes, err %v", p, len(data), err)
				}
			}
			rels, err := r.Rels(p)
			if err != nil {
				continue
			}
			for _, rel := range rels {
				if !rel.External && (!cleanName(rel.Target) || rel.Target == ".." || strings.HasPrefix(rel.Target, "../")) {
					t.Fatalf("rel target %q from %q is not a clean part name", rel.Target, p)
				}
			}
		}
	})
}

// FuzzWriterRoundTrip writes a part and a relationship to it and reads
// them back: the part's bytes, content type and the relationship's
// target must survive.
func FuzzWriterRoundTrip(f *testing.F) {
	f.Add("word/document.xml", "word/media/image1.png", "image/png", []byte("PNG"))
	f.Add("xl/worksheets/sheet1.xml", "xl/media/a.png", "image/png", []byte{})
	f.Add("a.xml", "b/c.xml", "application/xml", []byte("<a/>"))
	f.Add("", "docProps/core.xml", "application/vnd.openxmlformats-package.core-properties+xml", []byte("x"))
	f.Add("a/b/c.xml", "a/b", "", []byte("x"))
	f.Fuzz(func(t *testing.T, source, target, ct string, data []byte) {
		target = Clean(target)
		source = Clean(source)
		// Part names are the writer's own (format packages pick them), so
		// only names XML can carry and ZIP can hold are tried.
		for _, s := range []string{source, target, ct} {
			if Escape(s) != escapeASCII(s) {
				return
			}
		}
		if len(source) > maxPartName || len(target) > maxPartName || // longer names are left out of Rels
			len(ct) > maxContentType || // and a longer type is ignored
			target == "" || strings.HasSuffix(target, "/") || strings.EqualFold(target, "[Content_Types].xml") ||
			strings.Contains(strings.ToLower(target), "_rels/") || strings.EqualFold(source, target) {
			return
		}
		var buf bytes.Buffer
		w := NewWriter(&buf)
		pw, err := w.Create(target, ct)
		if err != nil {
			t.Fatal(err)
		}
		pw.Write(data)
		w.AddRel(source, RelImage, target, false)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		r, err := NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()), 0)
		if err != nil {
			t.Fatal(err)
		}
		got, err := r.Read(target)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("part %q: %q, %v", target, got, err)
		}
		if ct != "" {
			if g := r.ContentType(target); g != ct {
				t.Fatalf("content type of %q: %q, want %q", target, g, ct)
			}
		}
		rels, err := r.Rels(source)
		if err != nil || len(rels) != 1 || rels[0].Target != target {
			t.Fatalf("rels of %q: %+v, %v; want target %q", source, rels, err, target)
		}
	})
}

// escapeASCII is Escape for strings that need only the five XML
// entities: anything else (control characters, invalid UTF-8) differs.
func escapeASCII(s string) string {
	return strings.NewReplacer("<", "&lt;", ">", "&gt;", "&", "&amp;", `"`, "&quot;", "'", "&apos;").Replace(s)
}
