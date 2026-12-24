package docx

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

const commentsPart = `<w:comments>` +
	`<w:comment w:id="7" w:author="Ann Reviewer" w:date="2026-12-01T10:00:00Z" w:initials="AR"><w:p><w:pPr><w:pStyle w:val="CommentText"/></w:pPr><w:r><w:rPr><w:rStyle w:val="CommentReference"/></w:rPr><w:annotationRef/></w:r><w:r><w:t>Check this.</w:t></w:r></w:p></w:comment>` +
	`<w:comment w:id="3" w:author="Bo" w:date="2026-12-02T11:30:00Z" w:initials="B"><w:p><w:r><w:annotationRef/></w:r><w:r><w:t>Across the table.</w:t></w:r></w:p></w:comment>` +
	`<w:comment w:id="9" w:author="Cy"><w:p><w:r><w:annotationRef/></w:r><w:r><w:t>A point.</w:t></w:r></w:p></w:comment>` +
	`<w:comment w:id="11" w:author="Unused"><w:p><w:r><w:t>Never anchored.</w:t></w:r></w:p></w:comment>` +
	`</w:comments>`

// A Word-shaped document with comments: a range inside a paragraph, one
// across a table that starts between paragraphs, and a point comment.
func wordCommentsDoc(t testing.TB) []byte {
	body := `<w:p><w:r><w:t xml:space="preserve">Before </w:t></w:r><w:commentRangeStart w:id="7"/><w:r><w:t>checked words</w:t></w:r><w:commentRangeEnd w:id="7"/><w:r><w:rPr><w:rStyle w:val="CommentReference"/></w:rPr><w:commentReference w:id="7"/></w:r><w:r><w:t xml:space="preserve"> after.</w:t></w:r></w:p>` +
		`<w:commentRangeStart w:id="3"/>` +
		`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
		`<w:p><w:r><w:t>Table done</w:t></w:r><w:commentRangeEnd w:id="3"/><w:r><w:commentReference w:id="3"/></w:r><w:r><w:t xml:space="preserve">, point</w:t></w:r><w:r><w:commentReference w:id="9"/></w:r><w:r><w:t>.</w:t></w:r></w:p>`
	rels := `<Relationship Id="rC" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/comments" Target="comments.xml"/>`
	return wordFiles(t, body, rels, "", map[string]string{"word/comments.xml": commentsPart})
}

func TestReadCommentsWordShaped(t *testing.T) {
	d := readBytes(t, wordCommentsDoc(t))
	p0 := d.Blocks[0].(*Paragraph).Runs
	want0 := []Run{{Text: "Before "}, {CommentStart: 1}, {Text: "checked words"}, {CommentEnd: 1}, {Text: " after."}}
	if !reflect.DeepEqual(p0, want0) {
		t.Errorf("paragraph 1: %+v", p0)
	}
	// The range that starts between paragraphs starts in the next one.
	cell := d.Blocks[1].(*Table).Rows[0].Cells[0].Blocks[0].(*Paragraph).Runs
	if cell[0].CommentStart != 2 || cell[1].Text != "cell" {
		t.Errorf("cell: %+v", cell)
	}
	p2 := d.Blocks[2].(*Paragraph).Runs
	want2 := []Run{{Text: "Table done"}, {CommentEnd: 2}, {Text: ", point"}, {CommentStart: 3}, {CommentEnd: 3}, {Text: "."}}
	if !reflect.DeepEqual(p2, want2) {
		t.Errorf("paragraph 3: %+v", p2)
	}
	if len(d.Comments) != 4 {
		t.Fatalf("%d comments", len(d.Comments))
	}
	c := d.Comments[1]
	if c.Author != "Ann Reviewer" || c.Initials != "AR" || !c.Date.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) || blocksText(c.Blocks) != "Check this." {
		t.Errorf("comment 1: %+v %q", c, blocksText(c.Blocks))
	}
	if d.Comments[2].Author != "Bo" || d.Comments[3].Author != "Cy" || d.Comments[4].Author != "Unused" {
		t.Errorf("order: %q %q %q", d.Comments[2].Author, d.Comments[3].Author, d.Comments[4].Author)
	}
	// Output is unchanged by comments.
	if got := d.Text(); got != "Before checked words after.\ncell\nTable done, point.\n" {
		t.Errorf("Text %q", got)
	}
	if got := d.Markdown(nil); got != "Before checked words after.\n\n| cell |\n| --- |\n\nTable done, point.\n" {
		t.Errorf("Markdown %q", got)
	}
}

func commentsDoc() *Document {
	d := &Document{Title: "Comments"}
	d.Add(
		Para(Text("First ["), Run{CommentStart: 1}, Text("reviewed words"), Run{CommentEnd: 1}, Text("] done.")),
		Para(Run{CommentStart: 2}, Text("[A whole paragraph"), Bold(" in bold"), Text("]")),
		Para(Text("[continued into the next]"), Run{CommentEnd: 2}),
		Para(Text("A point comment here"), Run{CommentStart: 3, CommentEnd: 3}, Text(".")),
	)
	d.Comments = map[int]*Comment{
		1: {Author: "Tester", Initials: "T", Date: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC), Blocks: []Block{Para(Text("First comment."))}},
		2: {Author: "Tester", Initials: "T", Date: time.Date(2026, 12, 21, 9, 5, 0, 0, time.UTC), Blocks: []Block{Para(Text("Second, ")), Para(Bold("two paragraphs."))}},
		3: {Author: "Tester", Initials: "T", Date: time.Date(2026, 12, 21, 9, 10, 0, 0, time.UTC), Blocks: []Block{Para(Text("Third comment."))}},
	}
	return d
}

func checkCommentsDoc(t *testing.T, d *Document) {
	t.Helper()
	if len(d.Comments) != 3 {
		t.Fatalf("%d comments", len(d.Comments))
	}
	covered := map[int]string{}
	open := map[int]bool{}
	for _, b := range d.Blocks {
		for _, r := range b.(*Paragraph).Runs {
			if r.CommentStart != 0 {
				open[r.CommentStart] = true
			}
			for id := range open {
				covered[id] += r.Text
			}
			if r.CommentEnd != 0 {
				delete(open, r.CommentEnd)
			}
		}
	}
	if covered[1] != "reviewed words" || covered[2] != "[A whole paragraph in bold][continued into the next]" || covered[3] != "" {
		t.Errorf("covered %q", covered)
	}
	for id, want := range map[int]string{1: "First comment.", 2: "Second, \ntwo paragraphs.", 3: "Third comment."} {
		c := d.Comments[id]
		if c == nil || c.Author != "Tester" || blocksText(c.Blocks) != want {
			t.Errorf("comment %d: %+v", id, c)
		}
	}
	if d.Comments[2].Date.Minute() != 5 {
		t.Errorf("date %v", d.Comments[2].Date)
	}
}

func TestWriteCommentsRoundTrip(t *testing.T) {
	d := readBytes(t, writeDoc(t, commentsDoc()))
	checkCommentsDoc(t, d)
	if d.Comments[1].Initials != "T" {
		t.Errorf("initials %q", d.Comments[1].Initials)
	}
}

func TestCommentsLibreOffice(t *testing.T) {
	re := soffice.Convert(t, "comments.docx", writeDoc(t, commentsDoc()), "docx")
	checkCommentsDoc(t, readBytes(t, re))
}

// Text boxes: DrawingML with a VML fallback in AlternateContent (read
// once), a VML-only box, a nested box, and a box in a header.
func wordTextBoxDoc(t testing.TB, depth int) []byte {
	box := func(inner string) string {
		return `<w:r><mc:AlternateContent><mc:Choice Requires="wps"><w:drawing><wp:anchor><wp:extent cx="100" cy="100"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:wsp><wps:txbx><w:txbxContent>` + inner +
			`</w:txbxContent></wps:txbx></wps:wsp></a:graphicData></a:graphic></wp:anchor></w:drawing></mc:Choice><mc:Fallback><w:pict><v:shape><v:textbox><w:txbxContent>` + inner +
			`</w:txbxContent></v:textbox></v:shape></w:pict></mc:Fallback></mc:AlternateContent></w:r>`
	}
	vml := func(inner string) string {
		return `<w:r><w:pict><v:shape><v:textbox><w:txbxContent>` + inner + `</w:txbxContent></v:textbox></v:shape></w:pict></w:r>`
	}
	nested := `<w:p><w:r><w:t>deepest</w:t></w:r></w:p>`
	for i := 0; i < depth; i++ {
		if i < 2 {
			nested = `<w:p><w:r><w:t>level</w:t></w:r>` + box(nested) + `</w:p>`
		} else {
			nested = `<w:p><w:r><w:t>level</w:t></w:r>` + vml(nested) + `</w:p>`
		}
	}
	body := `<w:p><w:r><w:t>Anchor</w:t></w:r>` + box(`<w:p><w:r><w:t>Box text</w:t></w:r></w:p><w:p><w:r><w:t>second line</w:t></w:r></w:p>`) + `<w:r><w:t xml:space="preserve"> end.</w:t></w:r></w:p>` +
		`<w:p><w:r><w:pict><v:shape><v:textbox><w:txbxContent><w:p><w:r><w:t>VML only</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r></w:p>` +
		nested
	return wordFiles(t, body, "", "", nil)
}

func TestReadTextBoxes(t *testing.T) {
	d := readBytes(t, wordTextBoxDoc(t, 2))
	runs := d.Blocks[0].(*Paragraph).Runs
	if len(runs) != 3 || runs[1].TextBox == nil || blocksText(runs[1].TextBox.Blocks) != "Box text\nsecond line" {
		t.Fatalf("runs %+v", runs)
	}
	// Default output leaves text boxes out, as before.
	if got := d.Text(); got != "Anchor end.\n\nlevel\n" {
		t.Errorf("Text %q", got)
	}
	if got := d.Markdown(nil); got != "Anchor end.\n\nlevel\n" {
		t.Errorf("Markdown %q", got)
	}
	want := "Anchor end.\nBox text\nsecond line\n\nVML only\nlevel\nlevel\ndeepest\n"
	if got := d.TextWith(TextOptions{TextBoxes: true}); got != want {
		t.Errorf("TextWith %q", got)
	}
	if got := d.MarkdownWith(nil, TextOptions{TextBoxes: true}); got != "Anchor end.\n\nBox text\n\nsecond line\n\nVML only\n\nlevel\n\nlevel\n\ndeepest\n" {
		t.Errorf("MarkdownWith %q", got)
	}
	// Written back, the boxes stay boxes and keep their text.
	back := readBytes(t, writeDoc(t, d))
	if got := back.Text(); got != "Anchor end.\n\nlevel\n" {
		t.Errorf("round trip Text %q", got)
	}
	if got := back.TextWith(TextOptions{TextBoxes: true}); got != want {
		t.Errorf("round trip %q", got)
	}
}

func TestTextBoxDepthCap(t *testing.T) {
	d := readBytes(t, wordTextBoxDoc(t, 20))
	if got := strings.Count(d.TextWith(TextOptions{TextBoxes: true}), "level"); got != maxTextBoxDepth+1 {
		t.Errorf("%d levels", got)
	}
	// A text box that contains itself is written once per level, not
	// forever.
	p := Para(Text("loop"))
	p.Runs = append(p.Runs, Run{TextBox: &TextBox{Blocks: []Block{p}}})
	data := writeDoc(t, &Document{Blocks: []Block{p}})
	if got := strings.Count(readBytes(t, data).TextWith(TextOptions{TextBoxes: true}), "loop"); got != maxTextBoxDepth+1 {
		t.Errorf("%d loops", got)
	}
}

func TestTextBoxInTableMarkdown(t *testing.T) {
	tb := &Table{Rows: []TableRow{{Cells: []TableCell{{Blocks: []Block{Para(Text("a"), Run{TextBox: &TextBox{Blocks: []Block{Para(Text("boxed"))}}})}}}}}}
	d := &Document{Blocks: []Block{tb}}
	if got := d.MarkdownWith(nil, TextOptions{TextBoxes: true}); got != "| a<br>boxed |\n| --- |\n" {
		t.Errorf("%q", got)
	}
	if got := d.Markdown(nil); got != "| a |\n| --- |\n" {
		t.Errorf("%q", got)
	}
}

// Review findings on the first version.

// A picture in a text box is the anchor's image, as before text boxes
// were read; the box's content leaves it out, so it is written and shown
// once.
func TestTextBoxPictureOnce(t *testing.T) {
	inner := `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="12700" cy="12700"/><wp:docPr id="1" name="Logo"/><a:graphic><a:graphicData><pic:pic xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:blipFill><a:blip r:embed="rImg"/></pic:blipFill></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
	body := `<w:p><w:r><w:t>Anchor</w:t></w:r><w:r><w:drawing><wp:anchor><wp:extent cx="100" cy="100"/><a:graphic><a:graphicData><wps:wsp><wps:txbx><w:txbxContent>` + inner + `</w:txbxContent></wps:txbx></wps:wsp></a:graphicData></a:graphic></wp:anchor></w:drawing></w:r></w:p>`
	rels := `<Relationship Id="rImg" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/logo.png"/>`
	data := wordFiles(t, body, rels, "", map[string]string{"word/media/logo.png": string(testPNG(t))})
	d := readBytes(t, data)
	if md := d.MarkdownWith(func(*Image) string { return "x" }, TextOptions{TextBoxes: true}); strings.Count(md, "![") != 1 {
		t.Errorf("MarkdownWith: %q", md)
	}
	if md := d.Markdown(func(*Image) string { return "x" }); strings.Count(md, "![") != 1 {
		t.Errorf("Markdown: %q", md)
	}
	back := readBytes(t, writeDoc(t, d))
	n := 0
	for _, b := range back.Blocks {
		for _, r := range b.(*Paragraph).Runs {
			if r.Image != nil {
				n++
			}
		}
	}
	if n != 1 {
		t.Errorf("%d pictures after a round trip", n)
	}
}

// Markers of comments the document does not have are not written.
func TestWriteDanglingCommentMarkers(t *testing.T) {
	d := commentsDoc()
	d.Comments = nil
	back := readBytes(t, writeDoc(t, d))
	for _, b := range back.Blocks {
		for _, r := range b.(*Paragraph).Runs {
			if r.CommentStart != 0 || r.CommentEnd != 0 {
				t.Fatalf("marker written: %+v", r)
			}
		}
	}
}

// A comment inside a field's result keeps the field whole on Write.
func TestCommentInsideField(t *testing.T) {
	body := `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>DATE</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>12</w:t></w:r><w:commentRangeStart w:id="1"/><w:r><w:t>34</w:t></w:r><w:commentRangeEnd w:id="1"/><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	rels := `<Relationship Id="rC" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/comments" Target="comments.xml"/>`
	d := readBytes(t, wordFiles(t, body, rels, "", map[string]string{"word/comments.xml": `<w:comments><w:comment w:id="1" w:author="A"><w:p><w:r><w:t>c</w:t></w:r></w:p></w:comment></w:comments>`}))
	back := readBytes(t, writeDoc(t, d))
	var fields, text []string
	for _, r := range back.Blocks[0].(*Paragraph).Runs {
		if r.Text != "" {
			fields = append(fields, r.Field)
			text = append(text, r.Text)
		}
	}
	if strings.Join(text, "") != "1234" || len(fields) != 2 || fields[0] != "DATE" || fields[1] != "DATE" {
		t.Errorf("runs %q %q", text, fields)
	}
	if back.Text() != "1234\n" {
		t.Errorf("Text %q", back.Text())
	}
}

// Markers left after the last paragraph of a part stay in that part.
func TestPendingMarkersStayInPart(t *testing.T) {
	body := `<w:p><w:r><w:t>body</w:t></w:r></w:p><w:commentRangeStart w:id="1"/><w:tbl><w:tr><w:tc><w:p><w:r><w:t>cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:commentRangeEnd w:id="1"/>` +
		`<w:sectPr><w:headerReference w:type="default" r:id="rH"/></w:sectPr>`
	rels := hdrRel("rH", "header", "header1.xml") + `<Relationship Id="rF" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footnotes" Target="footnotes.xml"/>`
	d := readBytes(t, wordFiles(t, body, rels, "", map[string]string{
		"word/header1.xml":   `<w:hdr><w:p><w:r><w:t>H</w:t></w:r></w:p><w:commentRangeStart w:id="2"/></w:hdr>`,
		"word/footnotes.xml": `<w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:footnote w:id="1"><w:p><w:r><w:t>note</w:t></w:r></w:p></w:footnote></w:footnotes>`,
	}))
	// The range end after the closing table goes to the end of its last
	// cell, after the start in the same cell.
	cell := d.Blocks[1].(*Table).Rows[0].Cells[0].Blocks[0].(*Paragraph).Runs
	if len(cell) != 3 || cell[0].CommentStart != 1 || cell[2].CommentEnd != 1 {
		t.Errorf("cell: %+v", cell)
	}
	hdr := d.Section.Header.Default[0].(*Paragraph).Runs
	if hdr[len(hdr)-1].CommentStart != 2 {
		t.Errorf("header: %+v", hdr)
	}
	for _, r := range d.Footnotes[1][0].(*Paragraph).Runs {
		if r.CommentStart != 0 || r.CommentEnd != 0 {
			t.Errorf("marker leaked into a footnote: %+v", r)
		}
	}
}

func TestCommentIDsCapped(t *testing.T) {
	rd := &reader{}
	for i := 0; i < maxComments; i++ {
		if rd.commentID(strconv.Itoa(i)) == 0 {
			t.Fatal("cap too early")
		}
	}
	if rd.commentID("x") != 0 || rd.commentID("5") != 6 {
		t.Error("cap not applied")
	}
}

// A picture the caller puts both beside a text box and inside it is
// written twice.
func TestWriteSharedImageInTextBox(t *testing.T) {
	logo := &Image{Data: testPNG(t), ContentType: "image/png", Width: 10, Height: 10}
	p := Para(Run{Image: logo}, Run{TextBox: &TextBox{Blocks: []Block{Para(Run{Image: logo})}}})
	back := readBytes(t, writeDoc(t, &Document{Blocks: []Block{p}}))
	n := 0
	for _, b := range back.Blocks {
		for _, r := range b.(*Paragraph).Runs {
			if r.Image != nil {
				n++
			}
		}
	}
	if n != 2 {
		t.Errorf("%d pictures", n)
	}
}
