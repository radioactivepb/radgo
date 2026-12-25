package odf

import (
	"archive/zip"
	"bytes"
	"io"
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/docx"
)

func zipPart(t *testing.T, data []byte, name string) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := fs.ReadFile(z, name)
	if err != nil {
		t.Fatal(err)
	}
	return string(p)
}

// wordPage returns a document as docx.Read gives it from a file whose
// section has the given w:pgMar attributes.
func wordPage(t *testing.T, d *docx.Document, pgMar string) *docx.Document {
	t.Helper()
	var in, out bytes.Buffer
	if err := d.Write(&in); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(in.Bytes()), int64(in.Len()))
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(&out)
	for _, f := range z.File {
		p, err := fs.ReadFile(z, f.Name)
		if err != nil {
			t.Fatal(err)
		}
		if f.Name == "word/document.xml" {
			p = regexp.MustCompile(`<w:pgMar [^>]*/>`).ReplaceAll(p, []byte(`<w:pgMar `+pgMar+`/>`))
		}
		o, err := w.Create(f.Name)
		if err == nil {
			_, err = io.Copy(o, bytes.NewReader(p))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	back, err := docx.Read(bytes.NewReader(out.Bytes()), int64(out.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	return back
}

// The zero margins and distances docx.Read saw are not the defaults.
func TestWriteTextZeroPageMargins(t *testing.T) {
	head := []docx.Block{docx.Para(docx.Text("head"))}
	d := &docx.Document{Section: &docx.Section{
		Header: docx.HeaderFooter{Default: head},
		Footer: docx.HeaderFooter{Default: head},
	}}
	d.Add(docx.Para(docx.Text("body")))

	zero := wordPage(t, d, `w:top="0" w:right="0" w:bottom="0" w:left="0" w:header="0" w:footer="0" w:gutter="0"`)
	st := zipPart(t, writeODT(t, zero), "styles.xml")
	const margins = `fo:margin-top="0pt" fo:margin-right="0pt" fo:margin-bottom="0pt" fo:margin-left="0pt"`
	if !strings.Contains(st, margins) {
		t.Errorf("zero margins not kept: %s", st)
	}

	// Distances of 0 with margins: the header starts at the page's edge.
	zero = wordPage(t, d, `w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" w:header="0" w:footer="0" w:gutter="0"`)
	st = zipPart(t, writeODT(t, zero), "styles.xml")
	for _, want := range []string{
		`fo:margin-top="0pt" fo:margin-right="72pt" fo:margin-bottom="0pt" fo:margin-left="72pt"`,
		`fo:min-height="72pt" fo:margin-bottom="0pt"`,
		`fo:min-height="72pt" fo:margin-top="0pt"`,
	} {
		if !strings.Contains(st, want) {
			t.Errorf("zero distances: no %s in %s", want, st)
		}
	}

	// A page made by hand has the defaults.
	st = zipPart(t, writeODT(t, d), "styles.xml")
	if !strings.Contains(st, `fo:margin-top="35.4pt" fo:margin-right="72pt" fo:margin-bottom="35.4pt" fo:margin-left="72pt"`) {
		t.Errorf("defaults: %s", st)
	}
}

// An edit of Section.Page after ReadText is written.
func TestSectionPageEditedAfterReadText(t *testing.T) {
	d := &docx.Document{Section: &docx.Section{Header: docx.HeaderFooter{Default: []docx.Block{docx.Para(docx.Text("head"))}}}}
	d.Add(docx.Para(docx.Text("body")))
	file := writeODT(t, d)

	read := readODT(t, file)
	if read.Section == nil {
		t.Fatal("no section")
	}
	read.Section.Page.Size = docx.PageSize{Width: 792, Height: 612}
	read.Section.Page.Landscape = true
	read.Section.Page.Margins.Left = 36
	back := readODT(t, writeODT(t, read))
	if p := back.Section.Page; p.Size != read.Section.Page.Size || p.Margins.Left != 36 || p.Margins.Right != 72 {
		t.Errorf("odt: page %+v", p)
	}
	var b bytes.Buffer
	if err := read.Write(&b); err != nil {
		t.Fatal(err)
	}
	w, err := docx.Read(bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := w.Section.Page; p.Size != read.Section.Page.Size || p.Margins.Left != 36 || p.Margins.Right != 72 {
		t.Errorf("docx: page %+v", p)
	}

	// Changed PageSize and Margins still win.
	read = readODT(t, file)
	read.PageSize, read.Margins = docx.A4, 36
	back = readODT(t, writeODT(t, read))
	if p := back.Section.Page; p.Margins.Left != 36 || p.Margins.Right != 36 || p.Size.Width < 595 || p.Size.Width > 596 {
		t.Errorf("page %+v", p)
	}
}

// TestReadTextKeepsZeroPage: margins and distances an ODT file gives as
// 0, or that differ from side to side, survive ODT to DOCX, with headers
// and without.
func TestReadTextKeepsZeroPage(t *testing.T) {
	head := []docx.Block{docx.Para(docx.Text("head"))}
	for _, pgMar := range []string{
		`w:top="0" w:right="0" w:bottom="0" w:left="0"`,
		`w:top="720" w:right="0" w:bottom="0" w:left="0"`,
		`w:top="720" w:right="360" w:bottom="1080" w:left="1440"`,
	} {
		for _, header := range []bool{false, true} {
			d := &docx.Document{Section: &docx.Section{}}
			if header {
				d.Section.Header.Default = head
			}
			d.Add(docx.Para(docx.Text("body")))
			dist := `w:header="0" w:footer="0" w:gutter="0"`
			back := readODT(t, writeODT(t, wordPage(t, d, pgMar+" "+dist)))
			var out bytes.Buffer
			if err := back.Write(&out); err != nil {
				t.Fatal(err)
			}
			doc := zipPart(t, out.Bytes(), "word/document.xml")
			// Without a header, ODF has no header distance to keep.
			if !strings.Contains(doc, pgMar) {
				t.Errorf("%s, header %v: %s", pgMar, header, regexp.MustCompile(`<w:pgMar [^>]*/>`).FindString(doc))
			}
			if header && !strings.Contains(doc, `w:header="0"`) {
				t.Errorf("%s: header distance %s", pgMar, regexp.MustCompile(`<w:pgMar [^>]*/>`).FindString(doc))
			}
		}
	}
}
