package odf

import (
	"bytes"
	"encoding/xml"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/docx"
	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

// keep writes data to $ODF_KEEP, to look at it by hand.
func keep(t testing.TB, name string, data []byte) {
	if dir := os.Getenv("ODF_KEEP"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func headedDocument(t testing.TB) *docx.Document {
	at := time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	d := &docx.Document{Title: "Headed", PageSize: docx.A4}
	d.Add(
		&docx.Paragraph{Heading: 1, Runs: []docx.Run{{Text: "Title"}}},
		&docx.Paragraph{Runs: []docx.Run{{Text: "Before "}, {CommentStart: 1}, {Text: "commented "}, {Text: "words", Bold: true}, {CommentEnd: 1}, {Text: " after, and a point"}, {CommentStart: 2}, {CommentEnd: 2}, {Text: "."}}},
		&docx.Paragraph{Runs: []docx.Run{{CommentStart: 3}, {Text: "From here"}}},
		&docx.Paragraph{Runs: []docx.Run{{Text: "to here"}, {CommentEnd: 3}, {Text: ".", Footnote: 0}, {Footnote: 1}}},
		&docx.Paragraph{Runs: []docx.Run{{Text: "Page two.", Italic: true}}},
	)
	d.Footnotes = map[int][]docx.Block{1: {para("A note.")}}
	d.Blocks[4].(*docx.Paragraph).Runs = append([]docx.Run{{PageBreak: true}}, d.Blocks[4].(*docx.Paragraph).Runs...)
	d.Comments = map[int]*docx.Comment{
		1: {Author: "Ann <A>", Initials: "AA", Date: at, Blocks: []docx.Block{
			&docx.Paragraph{Heading: 2, Runs: []docx.Run{{Text: "About these"}}},
			&docx.Paragraph{Runs: []docx.Run{{Text: "Are they right?", Bold: true}}},
		}},
		2: {Author: "Bo", Blocks: []docx.Block{para("A point.")}},
		3: {Author: "Cy", Blocks: []docx.Block{
			&docx.Paragraph{List: &docx.List{}, Runs: []docx.Run{{Text: "in a list"}}},
			docx.SimpleTable([][]string{{"cell one", "cell two"}}, false),
		}},
	}
	d.Section = &docx.Section{
		Page: docx.PageSetup{Size: docx.A4, Margins: docx.PageMargins{Top: 90, Right: 60, Bottom: 80, Left: 60}, Header: 30, Footer: 25},
		Header: docx.HeaderFooter{
			Default: []docx.Block{&docx.Paragraph{Align: "right", Runs: []docx.Run{{Text: "Running head", Italic: true}, {Image: &docx.Image{Data: testPNG(t), ContentType: "image/png", Width: 12, Height: 12}}}}},
			First:   []docx.Block{para("First page head")},
		},
		Footer: docx.HeaderFooter{
			Default: []docx.Block{
				&docx.Paragraph{Align: "center", Runs: []docx.Run{{Text: "Page "}, {Text: "1", Field: "PAGE"}, {Text: " of "}, {Text: "2", Field: "NUMPAGES"}}},
				docx.SimpleTable([][]string{{"footer cell"}}, false),
			},
			First: []docx.Block{},
			Even:  []docx.Block{&docx.Paragraph{List: &docx.List{}, Runs: []docx.Run{{Text: "even footer"}}}},
		},
	}
	return d
}

func blocksOf(d []docx.Block) string {
	return strings.TrimRight((&docx.Document{Blocks: d}).Text(), "\n")
}

// covered returns the text each comment covers.
func covered(d *docx.Document) map[string]string {
	out := map[string]string{}
	open := map[int]bool{}
	for _, b := range d.Blocks {
		p, ok := b.(*docx.Paragraph)
		if !ok {
			continue
		}
		for _, r := range p.Runs {
			if r.CommentStart != 0 {
				open[r.CommentStart] = true
				out[d.Comments[r.CommentStart].Author] += ""
			}
			for id := range open {
				out[d.Comments[id].Author] += r.Text
			}
			if r.CommentEnd != 0 {
				delete(open, r.CommentEnd)
			}
		}
	}
	return out
}

func checkHeaded(t *testing.T, got *docx.Document) {
	t.Helper()
	if len(got.Comments) != 3 {
		t.Fatalf("%d comments", len(got.Comments))
	}
	c := covered(got)
	if c["Ann <A>"] != "commented words" || c["Bo"] != "" || c["Cy"] != "From hereto here" {
		t.Errorf("covered %q", c)
	}
	byAuthor := map[string]*docx.Comment{}
	for _, c := range got.Comments {
		byAuthor[c.Author] = c
	}
	ann := byAuthor["Ann <A>"]
	if ann == nil || ann.Initials != "AA" || !ann.Date.Equal(time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)) || blocksOf(ann.Blocks) != "About these\nAre they right?" {
		t.Errorf("comment %+v %q", ann, blocksOf(ann.Blocks))
	}
	if cy := byAuthor["Cy"]; cy == nil || blocksOf(cy.Blocks) != "in a list\ncell one\ncell two" {
		t.Errorf("comment %+v", cy)
	}
	if s := got.Text(); strings.Contains(s, "right?") || strings.Contains(s, "Running head") {
		t.Errorf("text %q", s)
	}
	s := got.Section
	if s == nil {
		t.Fatal("no section")
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1 }
	m := s.Page.Margins
	if !near(m.Top, 90) || !near(m.Bottom, 80) || !near(m.Left, 60) || !near(s.Page.Header, 30) || !near(s.Page.Footer, 25) || !near(s.Page.Size.Width, docx.A4.Width) {
		t.Errorf("page %+v", s.Page)
	}
	for _, c := range []struct {
		name string
		got  []docx.Block
		want string
	}{
		{"header", s.Header.Default, "Running head"},
		{"first header", s.Header.First, "First page head"},
		{"footer", s.Footer.Default, "Page 1 of 2\nfooter cell"},
		{"even footer", s.Footer.Even, "even footer"},
		{"first footer", s.Footer.First, ""},
	} {
		if g := blocksOf(c.got); g != c.want {
			t.Errorf("%s %q, want %q", c.name, g, c.want)
		}
	}
	if s.Footer.First == nil || s.Header.Even != nil {
		t.Errorf("first footer %v, even header %v", s.Footer.First, s.Header.Even)
	}
	var fields []string
	for _, r := range s.Footer.Default[0].(*docx.Paragraph).Runs {
		if r.Field != "" {
			fields = append(fields, r.Field)
		}
	}
	if strings.Join(fields, " ") != "PAGE NUMPAGES" {
		t.Errorf("fields %v", fields)
	}
}

func wellFormed(t testing.TB, data []byte) {
	t.Helper()
	for d := xml.NewDecoder(bytes.NewReader(data)); ; {
		if _, err := d.Token(); err == io.EOF {
			return
		} else if err != nil {
			t.Fatal(err)
		}
	}
}

func TestWriteHeadersAndComments(t *testing.T) {
	d := headedDocument(t)
	data := writeODT(t, d)
	keep(t, "headed.odt", data)
	got := readODT(t, data)
	checkHeaded(t, got)
	styles := partOf(t, data, "styles.xml")
	wellFormed(t, []byte(styles))
	for _, w := range []string{`<style:header>`, `<style:header-first>`, `<style:footer>`, `<style:footer-left>`, `<style:footer-first>`,
		`<style:header-style>`, `text:style-name="MP1"`, `<text:page-number text:select-page="current">1</text:page-number>`} {
		if !strings.Contains(styles, w) {
			t.Errorf("styles.xml has no %s", w)
		}
	}
	c := content(t, data)
	wellFormed(t, []byte(c))
	if strings.Contains(c, "Running head") || !strings.Contains(c, `<office:annotation office:name="__Annotation__1"><dc:creator>Ann &lt;A&gt;</dc:creator>`) || !strings.Contains(c, `<office:annotation-end office:name="__Annotation__1"/>`) {
		t.Errorf("content %s", c)
	}
	// And again, from what was read.
	checkHeaded(t, readODT(t, writeODT(t, got)))
	// To Word and back.
	var b bytes.Buffer
	if err := got.Write(&b); err != nil {
		t.Fatal(err)
	}
	w, err := docx.Read(bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
	if err != nil || len(w.Comments) != 3 || blocksOf(w.Section.Header.Default) != "Running head" {
		t.Errorf("as Word: %v %v", w, err)
	}
}

// Comment markers that do not pair up, and comments in headers, make a
// file that reads back.
func TestWriteCommentEdges(t *testing.T) {
	d := &docx.Document{
		Comments: map[int]*docx.Comment{1: {Author: "no end"}, 2: {Author: "no start"}, 3: {Author: "twice"}, 4: nil},
		Blocks: []docx.Block{&docx.Paragraph{Runs: []docx.Run{
			{CommentStart: 1}, {Text: "a"}, {CommentEnd: 2}, {CommentStart: 3}, {CommentStart: 3}, {CommentEnd: 3}, {CommentEnd: 3},
			{CommentStart: 4, CommentEnd: 4}, {CommentStart: 99, CommentEnd: 99}, {Text: "3", Field: "PAGE"}, {CommentStart: 2, Field: "PAGE"}, {Text: "4", Field: "PAGE"},
		}}},
		Section: &docx.Section{Header: docx.HeaderFooter{Default: []docx.Block{&docx.Paragraph{Runs: []docx.Run{{CommentStart: 1}, {Text: "h"}, {Footnote: 1}, {CommentEnd: 1}}}}}},
	}
	d.Footnotes = map[int][]docx.Block{1: {para("n")}}
	data := writeODT(t, d)
	c, st := content(t, data), partOf(t, data, "styles.xml")
	wellFormed(t, []byte(c))
	wellFormed(t, []byte(st))
	if n := strings.Count(c, "<office:annotation "); n+strings.Count(c, "<office:annotation>") != 3 {
		t.Errorf("annotations: %s", c)
	}
	if strings.Count(c, "<office:annotation-end ") != 1 || strings.Contains(st, "annotation") || strings.Contains(st, "<text:note ") {
		t.Errorf("content %s\nstyles %s", c, st)
	}
	if got := readODT(t, data); len(got.Comments) != 3 {
		t.Errorf("%d comments", len(got.Comments))
	}
}

func TestWriteFlat(t *testing.T) {
	d := headedDocument(t)
	var b bytes.Buffer
	if err := WriteFlatText(&b, d); err != nil {
		t.Fatal(err)
	}
	keep(t, "headed.fodt", b.Bytes())
	wellFormed(t, b.Bytes())
	got := readODT(t, b.Bytes())
	checkHeaded(t, got)
	if img := got.Section.Header.Default[0].(*docx.Paragraph).Runs; len(img) == 0 || img[len(img)-1].Image == nil || !bytes.Equal(img[len(img)-1].Image.Data, testPNG(t)) {
		t.Errorf("no picture in the flat header: %+v", img)
	}

	var s bytes.Buffer
	if err := testSheet().WriteFlat(&s); err != nil {
		t.Fatal(err)
	}
	keep(t, "budget.fods", s.Bytes())
	wellFormed(t, s.Bytes())
	zipped := readODS(t, writeODS(t, testSheet()))
	if flat := readODS(t, s.Bytes()); !reflect.DeepEqual(flat, zipped) {
		t.Errorf("flat %+v", flat)
	}
	if err := (&Spreadsheet{Sheets: []*Sheet{{}}}).WriteFlat(io.Discard); err == nil {
		t.Error("sheet without a name written")
	}
	if err := WriteFlatText(io.Discard, nil); err == nil {
		t.Error("nil document written")
	}
}

// The new files follow the ODF 1.3 schema (see TestOpenDocumentSchema).
func TestOpenDocumentSchemaMore(t *testing.T) {
	jing, schema := os.Getenv("JING"), os.Getenv("ODF_SCHEMA")
	if jing == "" || schema == "" {
		t.Skip("JING and ODF_SCHEMA not set")
	}
	dir := t.TempDir()
	var files []string
	add := func(name string, data []byte) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, p)
	}
	data := writeODT(t, headedDocument(t))
	for _, part := range []string{"content.xml", "styles.xml", "meta.xml"} {
		add(part, []byte(partOf(t, data, part)))
	}
	var text, sheet bytes.Buffer
	if err := WriteFlatText(&text, headedDocument(t)); err != nil {
		t.Fatal(err)
	}
	if err := testSheet().WriteFlat(&sheet); err != nil {
		t.Fatal(err)
	}
	add("flat.fodt", text.Bytes())
	add("flat.fods", sheet.Bytes())
	add("styled-content.xml", []byte(partOf(t, writeODS(t, styledSheet()), "content.xml")))
	if out, err := exec.Command(jing, append([]string{schema}, files...)...).CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

// LibreOffice keeps our headers, footers and comments.
func TestHeadersAndCommentsLibreOffice(t *testing.T) {
	data := writeODT(t, headedDocument(t))
	re := soffice.Convert(t, "headed.odt", data, "odt")
	keep(t, "headed-lo.odt", re)
	got := readODT(t, re)
	// LibreOffice saves the page number it has where there are no pages.
	foot := got.Section.Footer.Default[0].(*docx.Paragraph)
	for i := range foot.Runs {
		if foot.Runs[i].Field == "PAGE" {
			foot.Runs[i].Text = "1"
		}
	}
	checkHeaded(t, got)
	var flat bytes.Buffer
	if err := WriteFlatText(&flat, headedDocument(t)); err != nil {
		t.Fatal(err)
	}
	txt := string(soffice.Convert(t, "headed.fodt", flat.Bytes(), "txt:Text (encoded):UTF8"))
	if !strings.Contains(txt, "commented words") {
		t.Errorf("flat text %q", txt)
	}
	var sheet bytes.Buffer
	if err := testSheet().WriteFlat(&sheet); err != nil {
		t.Fatal(err)
	}
	if csv := string(soffice.Convert(t, "budget.fods", sheet.Bytes(), `csv:Text - txt - csv (StarCalc):44,34,76,1`)); !strings.Contains(csv, `"Rent","$1,200.50",2024-03-01`) {
		t.Errorf("flat sheet %q", csv)
	}
}
