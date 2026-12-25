package docx

import (
	"archive/zip"
	"bytes"
	"flag"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

// wordFiles builds a package shaped like Word's output (hand-written from
// ECMA-376 and files Word saves; no Word file is copied): the document,
// its relationships, settings and any extra parts.
func wordFiles(t testing.TB, body, rels, settings string, extra map[string]string) []byte {
	t.Helper()
	const ns = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape" xmlns:v="urn:schemas-microsoft-com:vml" mc:Ignorable="w14 wp14"`
	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document ` + ns + `><w:body>` + body + `</w:body></w:document>`,
		"word/_rels/document.xml.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rIdSet" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/settings" Target="settings.xml"/>` + rels + `</Relationships>`,
		"word/settings.xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:settings ` + ns + `>` + settings + `</w:settings>`,
	}
	for k, v := range extra {
		if strings.HasPrefix(v, "<w:hdr") || strings.HasPrefix(v, "<w:ftr") || strings.HasPrefix(v, "<w:comments") {
			tag := v[1:6]
			if strings.HasPrefix(v, "<w:comments") {
				tag = "w:comments"
			}
			v = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><` + tag + ` ` + ns + v[len(tag)+1:]
		}
		files[k] = v
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels"} {
		w, _ := z.Create(name)
		w.Write([]byte(files[name]))
		delete(files, name)
	}
	for name, body := range files {
		w, _ := z.Create(name)
		w.Write([]byte(body))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func hdrRel(id, kind, target string) string {
	return `<Relationship Id="` + id + `" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/` + kind + `" Target="` + target + `"/>`
}

func blocksText(blocks []Block) string {
	var b strings.Builder
	writeText(&b, blocks, nil)
	return strings.TrimRight(b.String(), "\n")
}

func readBytes(t testing.TB, data []byte) *Document {
	t.Helper()
	d, err := Read(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Word's inheritance: a section without its own header of a kind uses the
// previous section's; titlePg and evenAndOddHeaders switch the variants.
func TestReadSectionsWordShaped(t *testing.T) {
	body := `<w:p><w:r><w:t>One</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:headerReference w:type="default" r:id="rH1"/><w:headerReference w:type="first" r:id="rH2"/><w:footerReference w:type="default" r:id="rF1"/>` +
		`<w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1080" w:bottom="1440" w:left="1080" w:header="708" w:footer="709" w:gutter="360"/><w:titlePg/></w:sectPr></w:pPr><w:r><w:t>End of one</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>Two</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:headerReference w:type="even" r:id="rH3"/><w:pgSz w:w="16838" w:h="11906" w:orient="landscape"/><w:pgMar w:top="720" w:right="720" w:bottom="720" w:left="720" w:header="400" w:footer="400" w:gutter="0"/></w:sectPr></w:pPr></w:p>` +
		`<w:p><w:r><w:t>Three</w:t></w:r></w:p>` +
		`<w:sectPr><w:headerReference w:type="default" r:id="rH4"/><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" w:header="720" w:footer="720" w:gutter="0"/><w:titlePg/></w:sectPr>`
	rels := hdrRel("rH1", "header", "header1.xml") + hdrRel("rH2", "header", "header2.xml") + hdrRel("rH3", "header", "header3.xml") +
		hdrRel("rH4", "header", "header4.xml") + hdrRel("rF1", "footer", "footer1.xml")
	extra := map[string]string{
		"word/header1.xml": `<w:hdr><w:p><w:r><w:t>Default one</w:t></w:r></w:p></w:hdr>`,
		"word/header2.xml": `<w:hdr><w:p><w:r><w:t>First one</w:t></w:r></w:p></w:hdr>`,
		"word/header3.xml": `<w:hdr><w:p><w:r><w:t>Even two</w:t></w:r></w:p></w:hdr>`,
		"word/header4.xml": `<w:hdr><w:p><w:r><w:t>Default three</w:t></w:r></w:p></w:hdr>`,
		"word/footer1.xml": `<w:ftr><w:p><w:r><w:t xml:space="preserve">Page </w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> PAGE   \* MERGEFORMAT </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>2</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r><w:r><w:t xml:space="preserve"> of </w:t></w:r><w:fldSimple w:instr=" NUMPAGES "><w:r><w:t>9</w:t></w:r></w:fldSimple></w:p></w:ftr>`,
	}
	d := readBytes(t, wordFiles(t, body, rels, `<w:evenAndOddHeaders/>`, extra))
	var secs []*Section
	for _, b := range d.Blocks {
		if p, ok := b.(*Paragraph); ok && p.SectionEnd != nil {
			secs = append(secs, p.SectionEnd)
		}
	}
	secs = append(secs, d.Section)
	if len(secs) != 3 {
		t.Fatalf("%d sections", len(secs))
	}
	s1, s2, s3 := secs[0], secs[1], secs[2]
	if s1.Page.Size != (PageSize{595.3, 841.9}) || s1.Page.Landscape || s1.Page.Margins != (PageMargins{72, 54, 72, 54, 18}) || s1.Page.Header != 35.4 || s1.Page.Footer != 35.45 {
		t.Errorf("section 1 page: %+v", s1.Page)
	}
	if !s2.Page.Landscape || s2.Page.Size.Width <= s2.Page.Size.Height {
		t.Errorf("section 2 page: %+v", s2.Page)
	}
	if got := blocksText(s1.Header.Default); got != "Default one" {
		t.Errorf("s1 default %q", got)
	}
	if got := blocksText(s1.Header.First); got != "First one" {
		t.Errorf("s1 first %q", got)
	}
	if s1.Header.Even == nil || len(s1.Header.Even) != 0 {
		t.Errorf("s1 even: %v (want empty: even/odd on, none defined yet)", s1.Header.Even)
	}
	// Section 2 inherits the default header and footer, has no title page.
	if got := blocksText(s2.Header.Default); got != "Default one" || s2.Header.First != nil {
		t.Errorf("s2 default %q first %v", got, s2.Header.First)
	}
	if got := blocksText(s2.Header.Even); got != "Even two" {
		t.Errorf("s2 even %q", got)
	}
	if &s2.Header.Default[0] != &s1.Header.Default[0] {
		t.Error("inherited header not shared")
	}
	// Section 3: own default, inherited first (titlePg again) and even.
	if blocksText(s3.Header.Default) != "Default three" || blocksText(s3.Header.First) != "First one" || blocksText(s3.Header.Even) != "Even two" {
		t.Errorf("s3: %q %q %q", blocksText(s3.Header.Default), blocksText(s3.Header.First), blocksText(s3.Header.Even))
	}
	if d.PageSize != (PageSize{612, 792}) || d.Margins != 72 {
		t.Errorf("PageSize/Margins %v %v", d.PageSize, d.Margins)
	}
	// Footer fields.
	ft := s3.Footer.Default
	if len(ft) != 1 {
		t.Fatalf("footer: %d blocks", len(ft))
	}
	runs := ft[0].(*Paragraph).Runs
	want := []Run{{Text: "Page "}, {Text: "2", Field: `PAGE   \* MERGEFORMAT`}, {Text: " of "}, {Text: "9", Field: "NUMPAGES"}}
	if !reflect.DeepEqual(runs, want) {
		t.Errorf("footer runs %+v", runs)
	}
}

func TestReadFieldWithoutResult(t *testing.T) {
	body := `<w:p><w:r><w:t xml:space="preserve">Page </w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>PAGE</w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>` +
		`<w:fldSimple w:instr="SECTIONPAGES"/><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>REF x</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>ref text</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	d := readBytes(t, wordFiles(t, body, "", "", nil))
	runs := d.Blocks[0].(*Paragraph).Runs
	want := []Run{{Text: "Page "}, {Field: "PAGE"}, {Field: "SECTIONPAGES"}, {Text: "ref text"}}
	if !reflect.DeepEqual(runs, want) {
		t.Errorf("runs %+v", runs)
	}
	if d.Text() != "Page ref text\n" {
		t.Errorf("Text %q", d.Text())
	}
}

func headerDoc(t testing.TB) *Document {
	pageOf := func(prefix string) []Block {
		return []Block{&Paragraph{Align: "center", Runs: []Run{Text(prefix + "Page "), {Field: "PAGE", Text: "1"}, Text(" of "), {Field: "NUMPAGES", Text: "1"}}}}
	}
	first := &Section{
		Page:   PageSetup{Size: A4, Margins: PageMargins{Top: 72, Right: 54, Bottom: 72, Left: 54}, Header: 30, Footer: 30},
		Header: HeaderFooter{Default: []Block{Para(Text("Odd"))}, First: []Block{}, Even: []Block{Para(Text("Even"))}},
		Footer: HeaderFooter{Default: pageOf(""), First: pageOf("First "), Even: pageOf("Even ")},
	}
	last := &Section{
		Page:   PageSetup{Size: PageSize{841.9, 595.3}, Landscape: true, Margins: PageMargins{Top: 36, Right: 36, Bottom: 36, Left: 36, Gutter: 18}},
		Header: HeaderFooter{Default: []Block{Para(Text("Landscape header"), Picture(testPNG(t), "image/png", 24, 12, "logo"))}, Even: first.Header.Even},
		Footer: first.Footer,
	}
	d := &Document{Title: "Headers", Section: last}
	for i := 0; i < 3; i++ {
		d.Add(Para(Text("Portrait page text.")), Para(Run{PageBreak: true}))
	}
	d.Add(&Paragraph{Runs: []Run{Text("End of the portrait section.")}, SectionEnd: first})
	d.Add(Para(Text("Landscape section.")), Para(Link("link", "https://example.com/")))
	return d
}

func TestWriteSectionsRoundTrip(t *testing.T) {
	src := headerDoc(t)
	data := writeDoc(t, src)
	d := readBytes(t, data)
	checkHeaderDoc(t, d, true)
}

// checkHeaderDoc checks a read-back headerDoc. exact is false for a
// second writer's re-save, which may move numbers a little.
func checkHeaderDoc(t *testing.T, d *Document, exact bool) {
	t.Helper()
	var s1 *Section
	for _, b := range d.Blocks {
		if p, ok := b.(*Paragraph); ok && p.SectionEnd != nil {
			s1 = p.SectionEnd
		}
	}
	s2 := d.Section
	if s1 == nil || s2 == nil {
		t.Fatal("sections missing")
	}
	near := func(a, b float64) bool { return a-b < 0.6 && b-a < 0.6 }
	if !near(s1.Page.Size.Width, 595.3) || s1.Page.Landscape || !near(s1.Page.Margins.Left, 54) || !near(s1.Page.Margins.Top, 72) {
		t.Errorf("s1 page %+v", s1.Page)
	}
	if exact && (s1.Page.Header != 30 || s1.Page.Footer != 30) {
		t.Errorf("s1 header/footer distance %v %v", s1.Page.Header, s1.Page.Footer)
	}
	if !s2.Page.Landscape || !near(s2.Page.Size.Width, 841.9) || !near(s2.Page.Margins.Gutter, 18) {
		t.Errorf("s2 page %+v", s2.Page)
	}
	if blocksText(s1.Header.Default) != "Odd" || blocksText(s1.Header.Even) != "Even" || s1.Header.First == nil || blocksText(s1.Header.First) != "" {
		t.Errorf("s1 headers %q %q %v", blocksText(s1.Header.Default), blocksText(s1.Header.Even), s1.Header.First)
	}
	// LibreOffice updates NUMPAGES as it saves.
	if got := blocksText(s1.Footer.First); !strings.HasPrefix(got, "First Page 1 of ") {
		t.Errorf("s1 first footer %q", got)
	}
	if got := blocksText(s2.Header.Default); got != "Landscape header" {
		t.Errorf("s2 header %q", got)
	}
	img := false
	for _, r := range s2.Header.Default[0].(*Paragraph).Runs {
		img = img || r.Image != nil && len(r.Image.Data) > 0
	}
	if !img {
		t.Error("header image lost")
	}
	// s2's footer has a first-page variant, so its header has one too:
	// Header.First nil means the first page shows Default.
	if got := blocksText(s2.Header.First); got != "Landscape header" {
		t.Errorf("s2 first header %v", s2.Header.First)
	}
	fields := 0
	for _, r := range s2.Footer.Default[0].(*Paragraph).Runs {
		if r.Field == "PAGE" || r.Field == "NUMPAGES" {
			fields++
		}
	}
	if fields != 2 {
		t.Errorf("footer fields: %+v", s2.Footer.Default[0].(*Paragraph).Runs)
	}
	if !strings.Contains(d.Text(), "Landscape section.") || strings.Contains(d.Text(), "Odd") {
		t.Errorf("Text: %q", d.Text())
	}
}

// A document without Section writes exactly what 0.2 wrote.
func TestWriteNoSectionUnchanged(t *testing.T) {
	d := sampleDoc(t)
	data := writeDoc(t, d)
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range z.File {
		if strings.Contains(f.Name, "header") || strings.Contains(f.Name, "footer") {
			t.Errorf("unexpected part %s", f.Name)
		}
		if f.Name == "word/document.xml" {
			rc, _ := f.Open()
			var b bytes.Buffer
			b.ReadFrom(rc)
			rc.Close()
			if !strings.HasSuffix(b.String(), `<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" w:header="708" w:footer="708" w:gutter="0"/></w:sectPr></w:body></w:document>`) {
				t.Errorf("sectPr changed: %s", b.String()[max(0, b.Len()-300):])
			}
		}
	}
}

// LibreOffice reads our headers, footers and sections and writes them back
// in its own way; we read its re-save.
func TestSectionsLibreOffice(t *testing.T) {
	data := writeDoc(t, headerDoc(t))
	re := soffice.Convert(t, "headers.docx", data, "docx")
	checkHeaderDoc(t, readBytes(t, re), false)
	txt := string(soffice.Convert(t, "headers.docx", data, "txt:Text (encoded):UTF8"))
	if !strings.Contains(txt, "Landscape section.") {
		t.Errorf("LibreOffice text: %q", txt)
	}
}

// The LibreOffice re-save committed in testdata reads the same (made by
// LibreOffice from headerDoc's output; see testdata/README.md).
func TestSectionsLibreOfficeFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "interop", "lo-headers.docx"))
	if err != nil {
		t.Fatal(err)
	}
	checkHeaderDoc(t, readBytes(t, data), false)
}

var smokeDir = flag.String("smokedir", "", "write the smoke-test files to this directory")

// TestSmokeFiles writes the files of the 0.3 smoke list (smoke-items-9.md)
// with -smokedir=DIR.
func TestSmokeFiles(t *testing.T) {
	if *smokeDir == "" {
		t.Skip("-smokedir not set")
	}
	for name, d := range smokeDocs(t) {
		if err := os.WriteFile(filepath.Join(*smokeDir, name), writeDoc(t, d), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func smokeDocs(t testing.TB) map[string]*Document {
	sections := &Document{Title: "Sections", Section: &Section{Page: PageSetup{Size: PageSize{792, 612}, Landscape: true,
		Margins: PageMargins{Top: 36, Right: 36, Bottom: 36, Left: 36}}}}
	sections.Add(&Paragraph{Runs: []Run{Text("Portrait, Letter, margins 1 inch top and bottom, 0.75 inch left and right.")},
		SectionEnd: &Section{Page: PageSetup{Size: Letter, Margins: PageMargins{Top: 72, Right: 54, Bottom: 72, Left: 54}}}})
	sections.Add(Para(Text("Landscape, Letter, margins 0.5 inch on every side.")))
	h := headerDoc(t)
	h.Title = "Headers"
	return map[string]*Document{"headers.docx": h, "sections.docx": sections, "comments.docx": commentsDoc()}
}

// Hostile input: many header references in one section are capped, and a
// header part shared by many sections is read once.
func TestSectionsBounded(t *testing.T) {
	var sp strings.Builder
	sp.WriteString(`<w:sectPr>`)
	for i := 0; i < 1000; i++ {
		sp.WriteString(`<w:headerReference w:type="default" r:id="rH1"/>`)
	}
	sp.WriteString(`</w:sectPr>`)
	var body strings.Builder
	for i := 0; i < 2000; i++ {
		body.WriteString(`<w:p><w:pPr>` + sp.String()[:len(`<w:sectPr>`)] + `<w:headerReference w:type="default" r:id="rH1"/></w:sectPr></w:pPr></w:p>`)
	}
	body.WriteString(sp.String())
	d := readBytes(t, wordFiles(t, body.String(), hdrRel("rH1", "header", "header1.xml"), "",
		map[string]string{"word/header1.xml": `<w:hdr><w:p><w:r><w:t>H</w:t></w:r></w:p></w:hdr>`}))
	n := 0
	for _, b := range d.Blocks {
		if p := b.(*Paragraph); p.SectionEnd != nil {
			n++
			if &p.SectionEnd.Header.Default[0] != &d.Section.Header.Default[0] {
				t.Fatal("header part not shared")
			}
		}
	}
	if n != 2000 || blocksText(d.Section.Header.Default) != "H" {
		t.Fatalf("%d sections", n)
	}
}

// Markdown and Text do not change for documents with fields: the field
// runs Read now marks are joined back for output.
func TestFieldsKeepOutput(t *testing.T) {
	body := `<w:p><w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">Printed </w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:rPr><w:b/></w:rPr><w:instrText>DATE</w:instrText></w:r><w:r><w:rPr><w:b/></w:rPr><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:rPr><w:b/></w:rPr><w:t>today</w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	d := readBytes(t, wordFiles(t, body, "", "", nil))
	if got := d.Markdown(nil); got != "**Printed today**\n" {
		t.Errorf("Markdown %q", got)
	}
	if got := d.Text(); got != "Printed today\n" {
		t.Errorf("Text %q", got)
	}
}

// Write keeps the model's meaning where Word would inherit: a nil Default
// after a section with one shows nothing, a nil Even shows Default.
func TestWriteNilHeadersNotInherited(t *testing.T) {
	d := &Document{Section: &Section{Header: HeaderFooter{}}}
	d.Add(&Paragraph{Runs: []Run{Text("one")}, SectionEnd: &Section{Header: HeaderFooter{
		Default: []Block{Para(Text("Draft"))}, Even: []Block{Para(Text("Even"))}}}})
	d.Add(&Paragraph{Runs: []Run{Text("two")}, SectionEnd: &Section{Header: HeaderFooter{
		Default: []Block{Para(Text("Second"))}}}})
	back := readBytes(t, writeDoc(t, d))
	s2 := back.Blocks[1].(*Paragraph).SectionEnd
	if blocksText(s2.Header.Even) != "Second" {
		t.Errorf("s2 even %q", blocksText(s2.Header.Even))
	}
	if blocksText(back.Section.Header.Default) != "" || blocksText(back.Section.Header.Even) != "" {
		t.Errorf("last section inherited %q %q", blocksText(back.Section.Header.Default), blocksText(back.Section.Header.Even))
	}
}

// 0.2 code that changes PageSize or Margins of a document it read still
// changes the page.
func TestWritePageSizeWinsOverReadSection(t *testing.T) {
	d := readBytes(t, writeDoc(t, sampleDoc(t)))
	d.PageSize, d.Margins = A4, 36
	back := readBytes(t, writeDoc(t, d))
	if back.PageSize != A4 || back.Margins != 36 || back.Section.Page.Margins.Top != 36 {
		t.Errorf("page %v %v %+v", back.PageSize, back.Margins, back.Section.Page)
	}
}

// A field result split over several runs is one field run; a recognised
// fldSimple inside another field's instruction stays hidden.
func TestReadFieldSplitResult(t *testing.T) {
	body := `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> DATE \@ "d MMMM yyyy" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>22 December</w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve"> 2026</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>` +
		`<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>IF </w:instrText></w:r><w:fldSimple w:instr="PAGE"><w:r><w:t>1</w:t></w:r></w:fldSimple><w:r><w:instrText> = 1 "a" "b"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>a</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	d := readBytes(t, wordFiles(t, body, "", "", nil))
	runs := d.Blocks[0].(*Paragraph).Runs
	want := []Run{{Text: "22 December", Field: `DATE \@ "d MMMM yyyy"`}, {Text: " 2026", Bold: true, Field: `DATE \@ "d MMMM yyyy"`}, {Text: "a"}}
	if !reflect.DeepEqual(runs, want) {
		t.Errorf("runs %+v", runs)
	}
	if runs[0].FieldKeyword() != "DATE" {
		t.Errorf("keyword %q", runs[0].FieldKeyword())
	}
	if d.Text() != "22 December 2026a\n" {
		t.Errorf("Text %q", d.Text())
	}
	if md := d.Markdown(nil); md != "22 December **2026**a\n" {
		t.Errorf("Markdown %q", md)
	}
	// Written back, the two runs are one field.
	back := readBytes(t, writeDoc(t, d))
	if !reflect.DeepEqual(back.Blocks[0].(*Paragraph).Runs[:2], want[:2]) {
		t.Errorf("round trip %+v", back.Blocks[0].(*Paragraph).Runs)
	}
}

// The separator of a field past the nesting cap does not end the
// instruction of the innermost kept field.
func TestReadFieldNestingCapSeparate(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<w:p>`)
	for i := 0; i < 16; i++ {
		b.WriteString(`<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>IF </w:instrText></w:r>`)
	}
	b.WriteString(`<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>REF x</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>hidden</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`)
	b.WriteString(`<w:r><w:instrText>more hidden</w:instrText></w:r><w:r><w:t>also hidden</w:t></w:r></w:p>`)
	d := readBytes(t, wordFiles(t, b.String(), "", "", nil))
	if txt := d.Text(); txt != "\n" {
		t.Errorf("Text %q", txt)
	}
}

// More than 16 nested fields: the ends of the dropped begins do not close
// the open fields.
func TestReadFieldNestingCap(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>PAGE</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>`)
	for i := 0; i < 20; i++ {
		b.WriteString(`<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>REF x</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>`)
	}
	for i := 0; i < 20; i++ {
		b.WriteString(`<w:r><w:fldChar w:fldCharType="end"/></w:r>`)
	}
	b.WriteString(`<w:r><w:t>7</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`)
	d := readBytes(t, wordFiles(t, b.String(), "", "", nil))
	runs := d.Blocks[0].(*Paragraph).Runs
	if len(runs) != 1 || runs[0].Text != "7" || runs[0].Field != "PAGE" {
		t.Errorf("runs %+v", runs)
	}
}

// TestRepeatedPartRels checks that the first good part of a kind is used
// and no other is parsed after it.
func TestRepeatedPartRels(t *testing.T) {
	body := `<w:p><w:pPr><w:pStyle w:val="A"/><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>x</w:t></w:r></w:p>`
	const ns = ` xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`
	extra := map[string]string{}
	// A relationship to a part that is not there does not hide the others.
	rels := hdrRel("s0", "styles", "none.xml") + hdrRel("n0", "numbering", "none.xml") +
		hdrRel("f0", "footnotes", "none.xml") + hdrRel("e0", "endnotes", "none.xml")
	for i, n := range []string{"1", "2"} {
		style := []string{`<w:b/>`, `<w:i/>`}[i]
		format := []string{"decimal", "bullet"}[i]
		extra["word/s"+n+".xml"] = `<w:styles` + ns + `<w:style w:type="paragraph" w:styleId="A"><w:rPr>` + style + `</w:rPr></w:style></w:styles>`
		extra["word/n"+n+".xml"] = `<w:numbering` + ns + `<w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="` + format + `"/><w:lvlText w:val="%1."/></w:lvl></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num></w:numbering>`
		extra["word/f"+n+".xml"] = `<w:footnotes` + ns + `<w:footnote w:id="1"><w:p><w:r><w:t>foot` + n + `</w:t></w:r></w:p></w:footnote></w:footnotes>`
		extra["word/e"+n+".xml"] = `<w:endnotes` + ns + `<w:endnote w:id="1"><w:p><w:r><w:t>end` + n + `</w:t></w:r></w:p></w:endnote></w:endnotes>`
		rels += hdrRel("s"+n, "styles", "s"+n+".xml") + hdrRel("n"+n, "numbering", "n"+n+".xml") +
			hdrRel("f"+n, "footnotes", "f"+n+".xml") + hdrRel("e"+n, "endnotes", "e"+n+".xml")
	}
	d := readBytes(t, wordFiles(t, body, rels, "", extra))
	p := d.Blocks[0].(*Paragraph)
	if r := p.Runs[len(p.Runs)-1]; !r.Bold || r.Italic {
		t.Errorf("styles: run %+v, want bold only", r)
	}
	if p.List == nil || !p.List.Ordered {
		t.Errorf("numbering: %+v, want an ordered list", p.List)
	}
	text := func(notes map[int][]Block) string {
		if len(notes[1]) == 0 {
			return ""
		}
		return notes[1][0].(*Paragraph).Runs[0].Text
	}
	if f, e := text(d.Footnotes), text(d.Endnotes); f != "foot1" || e != "end1" {
		t.Errorf("notes %q %q, want foot1 end1", f, e)
	}
}

// Negative right, left and gutter margins have no form in the file; top
// and bottom do.
func TestWriteNegativeMargins(t *testing.T) {
	d := &Document{Blocks: []Block{Para(Text("x"))}}
	d.Section = &Section{Page: PageSetup{Margins: PageMargins{Top: -10, Right: -5, Bottom: -20, Left: -5, Gutter: -3}}}
	got := writePart(t, d, "word/document.xml")
	if want := `<w:pgMar w:top="-200" w:right="0" w:bottom="-400" w:left="0" w:header="708" w:footer="708" w:gutter="0"/>`; !strings.Contains(got, want) {
		t.Errorf("document.xml lacks %s:\n%s", want, got)
	}
}

// Headers, footers and comments are written without comment markers and
// note references, which Word does not have there; their text stays, and
// the body keeps its own.
func TestWriteNoMarksInHeaders(t *testing.T) {
	marked := func(s string) []Block {
		return []Block{Para(Run{CommentStart: 1}, Text(s), Run{CommentEnd: 1}, Run{Footnote: 1}, Run{Endnote: 1}, Text(" end")),
			&Table{Rows: []TableRow{{Cells: []TableCell{{Blocks: []Block{Para(Run{Footnote: 1}, Text("cell"))}}}}}}}
	}
	note := map[int][]Block{1: {Para(Text("note"))}}
	d := &Document{Blocks: marked("body"), Footnotes: note, Endnotes: note,
		Comments: map[int]*Comment{1: {Author: "A", Blocks: marked("remark")}}}
	d.Section = &Section{Header: HeaderFooter{Default: marked("top")}, Footer: HeaderFooter{First: marked("foot")}}
	marks := []string{"commentRangeStart", "commentRangeEnd", "commentReference", "footnoteReference", "endnoteReference"}
	for part, text := range map[string]string{"word/header1.xml": "top", "word/comments.xml": "remark", "word/footer2.xml": "foot"} {
		got := writePart(t, d, part)
		for _, m := range marks {
			if strings.Contains(got, "<w:"+m) {
				t.Errorf("%s has %s", part, m)
			}
		}
		for _, s := range []string{text, " end", "cell"} {
			if !strings.Contains(got, ">"+s+"</w:t>") {
				t.Errorf("%s lacks the text %q:\n%s", part, s, got)
			}
		}
	}
	body := writePart(t, d, "word/document.xml")
	for _, m := range marks {
		if !strings.Contains(body, "<w:"+m) {
			t.Errorf("the body lacks %s", m)
		}
	}
}

// TestStylesOrder checks that every pPr of the styles part has its
// children in the order the schema (CT_PPrBase) gives them.
func TestStylesOrder(t *testing.T) {
	order := []string{"pStyle", "keepNext", "keepLines", "pageBreakBefore", "widowControl", "numPr", "pBdr", "shd", "tabs", "spacing", "ind", "contextualSpacing", "jc", "outlineLvl"}
	root, err := parseTree(strings.NewReader(writePart(t, &Document{}, "word/styles.xml")), 1<<16)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, st := range root.child("styles").kids {
		last := -1
		if p := st.child("pPr"); p != nil {
			for _, k := range p.kids {
				i := slices.Index(order, k.name)
				if i <= last {
					t.Errorf("style %s: %s out of order", st.attr("styleId"), k.name)
				}
				last = i
				seen++
			}
		}
	}
	if seen < 20 {
		t.Errorf("only %d properties seen", seen)
	}
}

// writePart writes d and returns one part of the file.
func writePart(t testing.TB, d *Document, name string) string {
	t.Helper()
	var b bytes.Buffer
	if err := d.Write(&b); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	p, err := fs.ReadFile(z, name)
	if err != nil {
		t.Fatal(err)
	}
	return string(p)
}

// A file's margins and header distances of 0 are not the default ones.
func TestZeroPageMargins(t *testing.T) {
	const zero = `<w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="0" w:right="0" w:bottom="0" w:left="0" w:header="0" w:footer="0" w:gutter="0"/>`
	const table = `<w:tbl><w:tr><w:tc><w:p><w:r><w:t>x</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	body := `<w:p><w:pPr><w:sectPr>` + zero + `</w:sectPr></w:pPr></w:p>` + table + `<w:sectPr>` + zero + `</w:sectPr>`
	d := readBytes(t, wordFiles(t, body, "", "", nil))
	for range 2 {
		var b bytes.Buffer
		if err := d.Write(&b); err != nil {
			t.Fatal(err)
		}
		x := writePart(t, d, "word/document.xml")
		const want = `w:top="0" w:right="0" w:bottom="0" w:left="0" w:header="0" w:footer="0" w:gutter="0"`
		if n := strings.Count(x, want); n != 2 {
			t.Errorf("%d of 2 sections kept their zeros: %s", n, x)
		}
		// The table has the whole page.
		if !strings.Contains(x, `<w:gridCol w:w="12240"/>`) {
			t.Errorf("table not as wide as the page: %s", x)
		}
		d = readBytes(t, b.Bytes())
	}

	// Setting margins still works, and a page made by hand has the defaults.
	d.Margins = 36
	if x := writePart(t, d, "word/document.xml"); !strings.Contains(x, `w:top="720" w:right="720" w:bottom="720" w:left="720" w:header="0"`) {
		t.Errorf("Margins not applied: %s", x)
	}
	x := writePart(t, &Document{Section: &Section{}}, "word/document.xml")
	if !strings.Contains(x, `w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" w:header="708" w:footer="708"`) {
		t.Errorf("defaults: %s", x)
	}
}

// A wide page from the writer's default is marked landscape, and a size
// that is no number doesn't write one.
func TestSectionPageDefaultLandscape(t *testing.T) {
	d := &Document{PageSize: PageSize{Width: 792, Height: 612}, Section: &Section{}, Margins: math.NaN()}
	d.Add(Para(Text("x")))
	d.markRead() // as read: PageSize alone does not win over the section
	var b bytes.Buffer
	if err := d.Write(&b); err != nil {
		t.Fatal(err)
	}
	back, err := Read(bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !back.Section.Page.Landscape {
		t.Errorf("page %+v is not landscape", back.Section.Page)
	}
	if got := twips(math.NaN()); got != 0 {
		t.Errorf("twips(NaN) = %d", got)
	}
	if got := twips(math.Inf(1)); got != maxTwips {
		t.Errorf("twips(+Inf) = %d", got)
	}
}
