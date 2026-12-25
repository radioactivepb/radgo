package epub

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// Regression tests for the 0.7 bug hunt: small books that cost seconds or
// gigabytes to read.

// ampEPUB builds a book whose spine holds the chapters given; opf is added
// to the metadata and nav is the body of the navigation document.
func ampEPUB(t *testing.T, opf, nav string, chapters ...string) []byte {
	t.Helper()
	parts := map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="c.opf"/></rootfiles></container>`,
		"nav.xhtml":              `<html><body><nav type="toc">` + nav + `</nav></body></html>`,
	}
	manifest := `<item id="n" href="nav.xhtml" properties="nav" media-type="application/xhtml+xml"/>`
	spine := ""
	for i, c := range chapters {
		id := string(rune('a' + i))
		manifest += `<item id="` + id + `" href="` + id + `.xhtml" media-type="application/xhtml+xml"/>`
		spine += `<itemref idref="` + id + `"/>`
		parts[id+".xhtml"] = `<html><body>` + c + `</body></html>`
	}
	parts["c.opf"] = `<package><metadata>` + opf + `</metadata><manifest>` + manifest + `</manifest><spine>` + spine + `</spine></package>`
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for name, data := range parts {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func ampOpen(b []byte, opt *Options) (*Book, error) {
	return Open(bytes.NewReader(b), int64(len(b)), opt)
}

// allocated runs f and returns the megabytes it allocated.
func allocated(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return (b.TotalAlloc - a.TotalAlloc) >> 20
}

// A tag with millions of attributes is built whole by the XML parser.
func TestAttributesInOneTag(t *testing.T) {
	tag := `<p` + strings.Repeat(` a=""`, 3<<20) + `>x</p>`
	for name, b := range map[string][]byte{
		"table of contents": ampEPUB(t, "", tag),
		"package document":  ampEPUB(t, tag, ""),
	} {
		if mb := allocated(func() {
			if _, err := ampOpen(b, nil); !errors.Is(err, ErrTooLarge) {
				t.Errorf("%s: %v", name, err)
			}
		}); mb > 300 {
			t.Errorf("%s: allocated %d MB", name, mb)
		}
	}
	b := ampEPUB(t, "", "", `<p>before</p>`+tag)
	book, err := ampOpen(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if mb := allocated(func() {
		if s, err := book.Text(); !errors.Is(err, ErrTooLarge) || s != "before\n\n" {
			t.Errorf("chapter: %q, %v", s, err)
		}
	}); mb > 300 {
		t.Errorf("chapter: allocated %d MB", mb)
	}
}

// Millions of elements, or attributes spread over many tags, cost
// gigabytes: a book has as many as its size accounts for.
func TestNodesBoundedByFileSize(t *testing.T) {
	many := strings.Repeat(`<a/>`, 3<<19)
	attrs := strings.Repeat(`<a`+strings.Repeat(` b`, 1000)+`/>`, 5000)
	for name, b := range map[string][]byte{
		"table of contents": ampEPUB(t, "", many),
		"package document":  ampEPUB(t, many, ""),
	} {
		if _, err := ampOpen(b, nil); !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrFormat) {
			t.Errorf("%s of a %d byte file: %v", name, len(b), err)
		}
		if name != "package document" {
			continue
		}
		if _, err := ampOpen(b, &Options{MaxItemSize: -1}); err != nil {
			t.Errorf("%s, no limit: %v", name, err)
		}
	}
	// How small such a file gets depends on the version of compress/flate, so
	// attributes are checked for the smallest file.
	if err := (&Book{nodes: opc.NodeBudget(0)}).check([]byte(attrs)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("attributes: %v", err)
	}
	// The chapters of Text share the count.
	half := `<p>x</p>` + strings.Repeat(`<a/>`, 400000)
	book, err := ampOpen(ampEPUB(t, "", "", half, half), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range book.Spine {
		if _, err := it.Text(); err != nil {
			t.Fatal(err)
		}
	}
	if s, err := book.Text(); !errors.Is(err, ErrTooLarge) || !strings.HasPrefix(s, "x\n\n") {
		t.Errorf("800,000 elements: %q, %v", s, err)
	}
}

// The items Text reads have one limit on what they decompress to far past
// their compressed sizes.
func TestTextTotal(t *testing.T) {
	c := `<p>x` + strings.Repeat(" ", 900<<10) + `</p>`
	b := ampEPUB(t, "", "", c, c, c)
	book, err := ampOpen(b, &Options{MaxItemSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // each call counts anew
		if s, err := book.Text(); !errors.Is(err, ErrTooLarge) || s != "x\n\n" {
			t.Errorf("2.7 MiB from nothing with a limit of 1 MiB: %q, %v", s, err)
		}
	}
	for _, it := range book.Spine {
		if _, err := it.Text(); err != nil {
			t.Error(err)
		}
	}
	if book, err = ampOpen(b, nil); err != nil {
		t.Fatal(err)
	}
	if s, err := book.Text(); err != nil || s != "x\n\nx\n\nx\n\n" {
		t.Errorf("%q, %v", s, err)
	}
}

// Entries that share their data make a small file into one of any size.
func TestOverlappingEntries(t *testing.T) {
	b := ampEPUB(t, "", "", "<p>x</p>", "<p>x</p>")
	// Point the last directory record at the first entry's data.
	last := bytes.LastIndex(b, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(b[last+42:], 0)
	if _, err := ampOpen(b, nil); !errors.Is(err, ErrFormat) || !strings.Contains(err.Error(), "overlap") {
		t.Errorf("two entries over one: %v", err)
	}
}

// Text that a limit cuts off is an error, not just gone.
func TestTextTokenLimit(t *testing.T) {
	defer func(old int) { maxTokens = old }(maxTokens)
	maxTokens = 100
	b := ampEPUB(t, "", "", "<p>first</p>"+strings.Repeat("<p>x</p>", 50))
	book, err := ampOpen(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := book.Text(); !errors.Is(err, ErrTooLarge) || !strings.HasPrefix(s, "first\nx\n") {
		t.Errorf("%q, %v", s, err)
	}
	if book, err = ampOpen(b, &Options{MaxItemSize: -1}); err != nil {
		t.Fatal(err)
	}
	if s, err := book.Text(); err != nil || strings.Count(s, "x\n") != 50 {
		t.Errorf("no limit: %q, %v", s, err)
	}
}
