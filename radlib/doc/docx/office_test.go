package docx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

// partOf returns a part of a written file, "" when it is not there, and
// checks that it is well-formed XML.
func partOf(t testing.TB, data []byte, name string) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range z.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		for d := xml.NewDecoder(bytes.NewReader(b)); ; {
			if _, err := d.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		return string(b)
	}
	return ""
}

// inOrder checks that the parts follow each other in s.
func inOrder(t testing.TB, s string, parts ...string) {
	t.Helper()
	at := 0
	for _, p := range parts {
		i := strings.Index(s[at:], p)
		if i < 0 {
			t.Fatalf("no %q after offset %d in %s", p, at, s)
		}
		at += i + len(p)
	}
}

// keep writes data to $DOCX_KEEP, to look at it by hand.
func keep(t testing.TB, name string, data []byte) {
	if dir := os.Getenv("DOCX_KEEP"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func threadDoc() *Document {
	at := func(m int) time.Time { return time.Date(2026, 12, 21, 9, m, 0, 0, time.UTC) }
	d := &Document{Title: "Threads"}
	d.Add(
		Para(Text("Start "), Run{CommentStart: 1}, Text("discussed"), Run{CommentEnd: 1}, Text(" end.")),
		Para(Run{CommentStart: 4}, Text("Settled point."), Run{CommentEnd: 4}),
	)
	d.Comments = map[int]*Comment{
		1: {Author: "Ann", Date: at(0), Blocks: []Block{Para(Text("Question?"))}},
		2: {Author: "Bo", Date: at(1), Parent: 1, Blocks: []Block{Para(Text("Answer."))}},
		// A reply to a reply goes under the first comment.
		3: {Author: "Cy", Date: at(2), Parent: 2, Blocks: []Block{Para(Text("And "), Bold("more.")), Para(Text("Second paragraph."))}},
		4: {Author: "Ann", Date: at(3), Done: true, Blocks: []Block{Para(Text("Fixed."))}},
	}
	return d
}

func checkThreadDoc(t *testing.T, d *Document) {
	t.Helper()
	if len(d.Comments) != 4 {
		t.Fatalf("%d comments", len(d.Comments))
	}
	byText := map[string]int{}
	for id, c := range d.Comments {
		byText[blocksText(c.Blocks)] = id
	}
	q, a, m, f := byText["Question?"], byText["Answer."], byText["And more.\nSecond paragraph."], byText["Fixed."]
	if q == 0 || a == 0 || m == 0 || f == 0 {
		t.Fatalf("comments %v", byText)
	}
	for id, want := range map[int]struct {
		parent int
		done   bool
	}{q: {0, false}, a: {q, false}, m: {q, false}, f: {0, true}} {
		if c := d.Comments[id]; c.Parent != want.parent || c.Done != want.done {
			t.Errorf("comment %q: parent %d done %v, want %+v", blocksText(c.Blocks), c.Parent, c.Done, want)
		}
	}
}

func TestCommentReplies(t *testing.T) {
	data := writeDoc(t, threadDoc())
	keep(t, "threads.docx", data)
	checkThreadDoc(t, readBytes(t, data))

	doc := partOf(t, data, "word/document.xml")
	// The replies have no markers of their own: they cover the first
	// comment's text.
	inOrder(t, doc, `<w:commentRangeStart w:id="1"/><w:commentRangeStart w:id="2"/><w:commentRangeStart w:id="3"/>`, "discussed",
		`<w:commentRangeEnd w:id="1"/><w:r><w:commentReference w:id="1"/></w:r><w:commentRangeEnd w:id="2"/>`,
		`<w:commentReference w:id="2"/></w:r><w:commentRangeEnd w:id="3"/><w:r><w:commentReference w:id="3"/></w:r>`)
	ex := partOf(t, data, "word/commentsExtended.xml")
	inOrder(t, ex, `w15:paraId="10000001" w15:done="0"`, `w15:paraId="10000002" w15:paraIdParent="10000001"`,
		`w15:paraId="10000003" w15:paraIdParent="10000001"`, `w15:paraId="10000004" w15:done="1"`)
	com := partOf(t, data, "word/comments.xml")
	inOrder(t, com, `mc:Ignorable="w14"`, `<w:p w14:paraId="10000001">`, "Question?", "And ", `<w:p w14:paraId="10000003">`, "Second paragraph.")
	if !strings.Contains(partOf(t, data, "[Content_Types].xml"), "commentsExtended+xml") {
		t.Error("no content type")
	}

	// A second round trip is the same.
	d := readBytes(t, data)
	checkThreadDoc(t, readBytes(t, writeDoc(t, d)))
}

// Without replies or resolved comments the parts are as before.
func TestCommentsUnthreaded(t *testing.T) {
	data := writeDoc(t, commentsDoc())
	if partOf(t, data, "word/commentsExtended.xml") != "" {
		t.Error("commentsExtended written")
	}
	if com := partOf(t, data, "word/comments.xml"); strings.Contains(com, "paraId") {
		t.Error("paraId written")
	}
}

func TestCommentParentCycle(t *testing.T) {
	d := &Document{}
	d.Add(Para(Run{CommentStart: 1}, Text("x"), Run{CommentEnd: 1}))
	d.Comments = map[int]*Comment{
		1: {Parent: 2}, 2: {Parent: 1}, 3: {Parent: 3, Done: true}, 4: {Parent: 99},
		// A table at the end still gives the comment a last paragraph.
		5: {Done: true, Blocks: []Block{SimpleTable([][]string{{"cell"}}, false)}},
	}
	back := readBytes(t, writeDoc(t, d))
	for id, c := range back.Comments {
		if c.Parent != 0 {
			t.Errorf("comment %d has parent %d", id, c.Parent)
		}
	}
	done := 0
	for _, c := range back.Comments {
		if c.Done {
			done++
		}
	}
	if done != 2 {
		t.Errorf("%d done", done)
	}
}

// A comment marked many times anchors its replies once.
func TestCommentRepliesOnce(t *testing.T) {
	d := &Document{Comments: map[int]*Comment{1: {}, 2: {Parent: 1}}}
	for range 3 {
		d.Add(Para(Run{CommentStart: 1}, Text("x"), Run{CommentEnd: 1}))
	}
	doc := partOf(t, writeDoc(t, d), "word/document.xml")
	if a, b := strings.Count(doc, `<w:commentRangeStart w:id="2"/>`), strings.Count(doc, `<w:commentReference w:id="2"/>`); a != 1 || b != 1 {
		t.Errorf("reply marked %d, %d times", a, b)
	}
}

func TestCommentRepliesLibreOffice(t *testing.T) {
	data := writeDoc(t, threadDoc())
	re := soffice.Convert(t, "threads.docx", data, "docx")
	keep(t, "threads-lo.docx", re)
	d := readBytes(t, re)
	if len(d.Comments) != 4 {
		t.Fatalf("%d comments", len(d.Comments))
	}
	done, replies := 0, 0
	for _, c := range d.Comments {
		if c.Done {
			done++
		}
		if c.Parent != 0 && d.Comments[c.Parent] != nil && blocksText(d.Comments[c.Parent].Blocks) == "Question?" {
			replies++
		}
	}
	if done != 1 || replies != 2 {
		t.Errorf("after LibreOffice: %d resolved, %d replies", done, replies)
	}
}

func layoutDoc() *Document {
	two := &Section{
		Columns: Columns{Count: 2, Space: 24, Line: true},
		Borders: PageBorders{
			Top:      Border{Style: "double", Width: 1.5, Color: "C00000", Space: 24},
			Left:     Border{Style: "single", Width: 0.5, Space: 24},
			Bottom:   Border{Style: "double", Width: 1.5, Color: "C00000", Space: 24},
			Right:    Border{Style: "dashed", Width: 3, Space: 24},
			FromPage: true,
		},
	}
	d := &Document{}
	d.Add(&Paragraph{Runs: []Run{Text("Two columns. " + strings.Repeat("Left and right of the line. ", 60))}, SectionEnd: two})
	d.Section = &Section{
		Break:   "continuous",
		Columns: Columns{Widths: []Column{{Width: 120, Space: 18}, {Width: 330}}},
		Borders: PageBorders{Bottom: Border{Style: "wave", Width: 0.75}, Pages: "notFirst"},
	}
	d.Add(SimpleTable([][]string{{"narrow", "table"}}, false), Para(Text("Unequal columns.")))
	return d
}

func TestColumnsAndBorders(t *testing.T) {
	d := layoutDoc()
	data := writeDoc(t, d)
	keep(t, "layout.docx", data)
	doc := partOf(t, data, "word/document.xml")
	inOrder(t, doc, "<w:pgSz", "<w:pgMar",
		`<w:pgBorders w:offsetFrom="page"><w:top w:val="double" w:sz="12" w:space="24" w:color="C00000"/><w:left w:val="single" w:sz="4" w:space="24" w:color="auto"/><w:bottom `,
		`<w:right w:val="dashed" w:sz="24"`, "</w:pgBorders>", `<w:cols w:num="2" w:space="480" w:sep="1"/>`, "</w:sectPr>",
		// The table is as wide as the narrowest column.
		`<w:gridCol w:w="1200"/><w:gridCol w:w="1200"/>`,
		`<w:type w:val="continuous"/>`, `<w:pgBorders w:display="notFirstPage">`,
		`<w:cols w:num="2" w:equalWidth="0"><w:col w:w="2400" w:space="360"/><w:col w:w="6600"/></w:cols>`)

	back := readBytes(t, data)
	first := back.Blocks[0].(*Paragraph).SectionEnd
	want := d.Blocks[0].(*Paragraph).SectionEnd
	if !reflect.DeepEqual(first.Columns, want.Columns) || first.Borders != want.Borders {
		t.Errorf("first section: %+v %+v", first.Columns, first.Borders)
	}
	if !reflect.DeepEqual(back.Section.Columns, d.Section.Columns) {
		t.Errorf("columns: %+v", back.Section.Columns)
	}
	wantB := PageBorders{Bottom: Border{Style: "wave", Width: 0.75}, Pages: "notFirst"}
	if back.Section.Borders != wantB {
		t.Errorf("borders: %+v", back.Section.Borders)
	}
}

func TestColumnsAndBordersBounded(t *testing.T) {
	nan := math.NaN()
	d := &Document{Section: &Section{
		Columns: Columns{Count: 1 << 30, Space: nan},
		Borders: PageBorders{
			Top:    Border{Style: `single"/><bad`, Width: 3},
			Bottom: Border{Style: "single", Width: 1e30, Space: 1e30, Color: `"><x/>`},
			Left:   Border{Style: "single", Width: nan, Space: -4},
		},
	}}
	d.Add(SimpleTable([][]string{{"a"}}, false))
	doc := partOf(t, writeDoc(t, d), "word/document.xml")
	for _, bad := range []string{"<bad", "<x/>", "NaN", "<w:top w:val=\"single\" w:sz=\"24\"", `w:gridCol w:w="-`} {
		if strings.Contains(doc, bad) {
			t.Errorf("%q in %s", bad, doc)
		}
	}
	for _, want := range []string{`w:num="45"`, `w:sz="96" w:space="31" w:color="auto"`, `<w:left w:val="single" w:sz="2" w:space="0"`} {
		if !strings.Contains(doc, want) {
			t.Errorf("no %q in %s", want, doc)
		}
	}
}

func TestColumnsLibreOffice(t *testing.T) {
	re := soffice.Convert(t, "layout.docx", writeDoc(t, layoutDoc()), "docx")
	d := readBytes(t, re)
	var first *Section
	for _, b := range d.Blocks {
		if p, ok := b.(*Paragraph); ok && p.SectionEnd != nil {
			first = p.SectionEnd
			break
		}
	}
	if first == nil || first.Columns.Count != 2 || !first.Columns.Line {
		t.Fatalf("columns after LibreOffice: %+v", first)
	}
	// LibreOffice 24.2 draws the page borders but does not write them when
	// it saves DOCX again, so they cannot be checked here.
}

func boxDoc(t testing.TB) *Document {
	d := &Document{}
	d.Add(
		Para(Text("Inline box: "), Run{TextBox: &TextBox{Width: 144, Fill: "FFF2CC", Blocks: []Block{Para(Text("Inside the inline box."))}}}, Text(" after.")),
		Para(Text("A floating box is anchored here. "+strings.Repeat("Words go around it. ", 40)), Run{TextBox: &TextBox{
			Width: 150, Height: 90, Outline: "4472C4",
			Float: &FloatPosition{X: 300, Y: 40},
			Blocks: []Block{
				Heading(2, "Box heading"),
				ListItem(0, false, Text("first item")),
				SimpleTable([][]string{{"c1", "c2"}}, false),
			},
		}}),
		Para(Run{TextBox: &TextBox{Width: 200, NoOutline: true, Float: &FloatPosition{HFrom: "page", VFrom: "page", HAlign: "center", Y: 700, Wrap: "none"},
			Blocks: []Block{Para(Link("A link in a box", "https://example.com/"), Run{Image: &Image{Data: testPNG(t), ContentType: "image/png", Width: 20, Height: 20}})}}}),
	)
	d.Section = &Section{Header: HeaderFooter{Default: []Block{Para(Text("Head "), Run{TextBox: &TextBox{Width: 100, Float: &FloatPosition{X: 380}, Blocks: []Block{Para(Text("Header box"))}}})}}}
	return d
}

func boxesOf(blocks []Block) []*TextBox {
	var out []*TextBox
	for _, b := range blocks {
		if p, ok := b.(*Paragraph); ok {
			for _, r := range p.Runs {
				if r.TextBox != nil {
					out = append(out, r.TextBox)
				}
			}
		}
	}
	return out
}

func TestWriteTextBoxes(t *testing.T) {
	d := boxDoc(t)
	data := writeDoc(t, d)
	keep(t, "boxes.docx", data)
	doc := partOf(t, data, "word/document.xml")
	inOrder(t, doc, `<mc:AlternateContent><mc:Choice Requires="wps"><w:drawing><wp:inline`, "<wp:extent", "<wp:docPr", "<a:graphic>",
		"<wps:wsp><wps:cNvSpPr", "<wps:spPr>", "<wps:txbx><w:txbxContent>", "Inside the inline box.", "</w:txbxContent></wps:txbx><wps:bodyPr",
		"<wp:anchor", "<wp:simplePos", "<wp:positionH", "<wp:positionV", "<wp:extent", "<wp:wrapSquare", "<wp:docPr", "</wp:anchor>", "<wp:anchor", "<a:spAutoFit/>")

	back := readBytes(t, data)
	got := boxesOf(back.Blocks)
	want := boxesOf(d.Blocks)
	if len(got) != 3 {
		t.Fatalf("%d boxes", len(got))
	}
	for i, w := range want {
		g := got[i]
		h := w.Height
		if w.Float == nil && h == 0 {
			h = g.Height // estimated
			if h < 20 || h > 100 {
				t.Errorf("box %d: estimated height %v", i, h)
			}
		}
		if g.Width != w.Width || g.Height != h || g.Fill != w.Fill || g.Outline != w.Outline || g.NoOutline != w.NoOutline || !reflect.DeepEqual(g.Float, w.Float) {
			t.Errorf("box %d: %+v %+v, want %+v %+v", i, g, g.Float, w, w.Float)
		}
	}
	if s := blocksText(got[1].Blocks); !strings.Contains(s, "Box heading") || !strings.Contains(s, "first item") || !strings.Contains(s, "c1") {
		t.Errorf("box text %q", s)
	}
	if h := boxesOf(back.Section.Header.Default); len(h) != 1 || blocksText(h[0].Blocks) != "Header box" || h[0].Float == nil || h[0].Float.X != 380 {
		t.Errorf("header boxes %+v", h)
	}
	if strings.Contains(back.Text(), "Inside the inline") || !strings.Contains(back.TextWith(&TextOptions{TextBoxes: true}), "Inside the inline") {
		t.Errorf("text %q", back.Text())
	}
}

func TestTextBoxesNotInNotes(t *testing.T) {
	box := Run{TextBox: &TextBox{Blocks: []Block{Para(Text("boxed words"), Run{CommentStart: 1, CommentEnd: 1}, Run{Footnote: 1})}}}
	d := &Document{
		Footnotes: map[int][]Block{1: {Para(Text("note"), box)}},
		Comments:  map[int]*Comment{1: {Blocks: []Block{Para(Text("comment"), box)}}},
	}
	d.Add(Para(Text("body"), Run{Footnote: 1}, box))
	data := writeDoc(t, d)
	for _, part := range []string{"word/footnotes.xml", "word/comments.xml"} {
		s := partOf(t, data, part)
		if strings.Contains(s, "txbxContent") || !strings.Contains(s, "boxed words") {
			t.Errorf("%s: %s", part, s)
		}
	}
	doc := partOf(t, data, "word/document.xml")
	in := doc[strings.Index(doc, "<w:txbxContent>"):strings.Index(doc, "</w:txbxContent>")]
	if strings.Contains(in, "comment") || strings.Contains(in, "footnoteReference") {
		t.Errorf("marks in a text box: %s", in)
	}
}

func TestTextBoxBounded(t *testing.T) {
	nan := math.NaN()
	d := &Document{}
	d.Add(Para(Run{TextBox: &TextBox{Width: 1e300, Height: nan, Fill: `"><x/>`, Outline: `"><y/>`,
		Float: &FloatPosition{X: nan, Y: -1e300, HFrom: `"><z/>`, VFrom: "nowhere", HAlign: "<a>", Wrap: "<w>"}}}))
	doc := partOf(t, writeDoc(t, d), "word/document.xml")
	for _, bad := range []string{"<x/>", "<y/>", "<z/>", "<a>", "<w>", "NaN", "nowhere"} {
		if strings.Contains(doc, bad) {
			t.Errorf("%q in %s", bad, doc)
		}
	}
}

func TestTextBoxesLibreOffice(t *testing.T) {
	data := writeDoc(t, boxDoc(t))
	txt := string(soffice.Convert(t, "boxes.docx", data, "txt:Text (encoded):UTF8"))
	re := soffice.Convert(t, "boxes.docx", data, "docx")
	keep(t, "boxes-lo.docx", re)
	got := readBytes(t, re).TextWith(&TextOptions{TextBoxes: true})
	for _, want := range []string{"Inside the inline box.", "Box heading", "first item", "A link in a box"} {
		if !strings.Contains(got, want) {
			t.Errorf("after LibreOffice %q lacks %q (txt %q)", got, want, txt)
		}
	}
}

// Replies that answer each other in a circle are read as comments of their
// own, so that following Parent ends.
func TestReadCommentCycle(t *testing.T) {
	comment := func(id, para string) string {
		return `<w:comment w:id="` + id + `"><w:p w14:paraId="` + para + `"/></w:comment>`
	}
	ex := func(para, parent string) string {
		return `<w15:commentEx w15:paraId="` + para + `" w15:paraIdParent="` + parent + `" w15:done="1"/>`
	}
	d := readBytes(t, wordFiles(t, `<w:p/>`,
		`<Relationship Id="c1" Type="`+relBase+`comments" Target="comments.xml"/><Relationship Id="c2" Type="`+relCommentsEx+`" Target="commentsExtended.xml"/>`, "",
		map[string]string{
			"word/comments.xml": `<w:comments ` + nsDecl + ` xmlns:w14="` + nsW14 + `">` +
				comment("1", "0A") + comment("2", "0B") + comment("3", "0C") + comment("4", "0D") + comment("5", "0E") + `</w:comments>`,
			// 1 and 2 answer each other, 3 answers 2; 5 answers 4.
			"word/commentsExtended.xml": `<w15:commentsEx xmlns:w15="` + nsW15 + `">` +
				ex("0A", "0B") + ex("0B", "0A") + ex("0C", "0B") + ex("0D", "") + ex("0E", "0D") + `</w15:commentsEx>`,
		}))
	if len(d.Comments) != 5 {
		t.Fatalf("%d comments", len(d.Comments))
	}
	for id, want := range map[int]int{1: 0, 2: 0, 3: 0, 4: 0, 5: 4} {
		if c := d.Comments[id]; c.Parent != want || !c.Done {
			t.Errorf("comment %d: parent %d, done %v", id, c.Parent, c.Done)
		}
	}
}

// The gap between equal columns: Word's default, none, or a given one.
func TestColumnSpace(t *testing.T) {
	for _, c := range []struct{ write, read Columns }{
		{Columns{Count: 2}, Columns{Count: 2, Space: 36}},
		{Columns{Count: 2, Space: 12}, Columns{Count: 2, Space: 12}},
		{Columns{Count: 2, NoSpace: true}, Columns{Count: 2, NoSpace: true}},
		{Columns{Count: 2, Space: 12, NoSpace: true}, Columns{Count: 2, NoSpace: true}},
	} {
		d := &Document{Section: &Section{Columns: c.write}}
		d.Add(Para(Text("x")))
		var b bytes.Buffer
		if err := d.Write(&b); err != nil {
			t.Fatal(err)
		}
		back, err := Read(bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
		if err != nil {
			t.Fatal(err)
		}
		if back.Section == nil || !reflect.DeepEqual(back.Section.Columns, c.read) {
			t.Errorf("%+v read back as %+v, want %+v", c.write, back.Section, c.read)
		}
	}
}
