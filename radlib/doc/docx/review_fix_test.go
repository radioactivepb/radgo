package docx

import (
	"bytes"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// Whole-feature review cases: section break types, a page field inside
// a hyperlink field, negative margins, SectionEnd outside the body, and
// header parts named in another case.
func TestSectionBreakType(t *testing.T) {
	body := `<w:p><w:pPr><w:sectPr><w:type w:val="continuous"/><w:pgSz w:w="12240" w:h="15840"/></w:sectPr></w:pPr><w:r><w:t>one</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>two</w:t></w:r></w:p><w:sectPr><w:type w:val="oddPage"/><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="-1440" w:right="1080" w:bottom="-720" w:left="1080"/></w:sectPr>`
	d := readBytes(t, wordFiles(t, body, "", "", nil))
	p := d.Blocks[0].(*Paragraph)
	if p.SectionEnd == nil || p.SectionEnd.Break != "continuous" || d.Section.Break != "oddPage" {
		t.Fatalf("breaks %+v %+v", p.SectionEnd, d.Section)
	}
	if m := d.Section.Page.Margins; m.Top != -72 || m.Bottom != -36 || m.Left != 54 {
		t.Errorf("margins %+v", m)
	}
	data := writeDoc(t, d)
	x := partText(t, data, "word/document.xml")
	for _, want := range []string{`<w:type w:val="continuous"/><w:pgSz`, `<w:type w:val="oddPage"/><w:pgSz`, `w:top="-1440"`, `w:bottom="-720"`} {
		if !strings.Contains(x, want) {
			t.Errorf("document.xml has no %s", want)
		}
	}
	back := readBytes(t, data)
	if back.Section.Break != "oddPage" || back.Blocks[0].(*Paragraph).SectionEnd.Break != "continuous" {
		t.Error("breaks lost in a round trip")
	}
	// Unknown types are not written.
	d.Section.Break = "sideways"
	if strings.Contains(partText(t, writeDoc(t, d), "word/document.xml"), "sideways") {
		t.Error("unknown break type written")
	}
}

func TestFieldInHyperlinkField(t *testing.T) {
	body := `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> HYPERLINK "http://x/" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>` +
		`<w:r><w:t xml:space="preserve">Page </w:t></w:r><w:fldSimple w:instr=" PAGE "><w:r><w:t>3</w:t></w:r></w:fldSimple><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	d := readBytes(t, wordFiles(t, body, "", "", nil))
	if md := d.Markdown(nil); !strings.Contains(md, "[Page 3](http://x/)") {
		t.Errorf("markdown %q", md)
	}
}

func TestSectionEndOutsideBody(t *testing.T) {
	s := &Section{}
	p := &Paragraph{SectionEnd: s, Runs: []Run{{Text: "h"}}}
	s.Header.Default = []Block{p}
	cell := &Paragraph{SectionEnd: &Section{Break: "continuous"}, Runs: []Run{{Text: "in a cell"}}}
	d := &Document{Section: s, Blocks: []Block{p, &Table{Rows: []TableRow{{Cells: []TableCell{{Blocks: []Block{cell}}}}}}}}
	data := writeDoc(t, d) // must not recurse forever
	x := partText(t, data, "word/document.xml")
	if strings.Count(x, "<w:sectPr>") != 2 || strings.Contains(x, "continuous") {
		t.Errorf("sectPr written outside the body:\n%s", x)
	}
	if strings.Contains(partText(t, data, "word/header1.xml"), "sectPr") {
		t.Error("sectPr in a header")
	}
}

func TestHeaderPartCase(t *testing.T) {
	body := `<w:p><w:pPr><w:sectPr><w:headerReference w:type="default" r:id="rIdH2"/></w:sectPr></w:pPr></w:p><w:sectPr><w:headerReference w:type="default" r:id="rIdH1"/></w:sectPr>`
	rels := `<Relationship Id="rIdH1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/>` +
		`<Relationship Id="rIdH2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="HEADER1.XML"/>`
	d := readBytes(t, wordFiles(t, body, rels, "", map[string]string{"word/header1.xml": `<w:hdr><w:p><w:r><w:t>H</w:t></w:r></w:p></w:hdr>`}))
	a, b := d.Blocks[0].(*Paragraph).SectionEnd.Header.Default, d.Section.Header.Default
	if len(a) != 1 || len(b) != 1 || &a[0] != &b[0] {
		t.Errorf("header part read twice or not at all: %v %v", a, b)
	}
}

// Header and footer parts share one node budget.
func TestTreeBudget(t *testing.T) {
	data := wordFiles(t, "", "", "", map[string]string{"word/header1.xml": `<w:hdr><w:p/><w:p/><w:p/></w:hdr>`})
	rd := &reader{}
	var err error
	if rd.pkg, err = openPkgForTest(data); err != nil {
		t.Fatal(err)
	}
	budget := 10
	if _, err := rd.treeBudget("word/header1.xml", &budget); err != nil || budget != 10-5 {
		t.Errorf("budget %d, %v", budget, err)
	}
	budget = 3
	if _, err := rd.treeBudget("word/header1.xml", &budget); err == nil {
		t.Error("part past the budget read")
	}
	budget = 0
	if _, err := rd.treeBudget("word/header1.xml", &budget); err == nil {
		t.Error("read with no budget")
	}
}

func partText(t testing.TB, data []byte, name string) string {
	t.Helper()
	pkg, err := openPkgForTest(data)
	if err != nil {
		t.Fatal(err)
	}
	b, err := pkg.Read(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func openPkgForTest(data []byte) (*opc.Reader, error) {
	return opc.NewReader(bytes.NewReader(data), int64(len(data)), 0)
}
