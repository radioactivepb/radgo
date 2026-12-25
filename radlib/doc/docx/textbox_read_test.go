package docx

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

// boxBody is a paragraph holding one text box as Word and LibreOffice
// write it: DrawingML, and a VML copy of it as the fallback.
func boxBody(drawing, shape string) string {
	const text = `<w:txbxContent><w:p><w:r><w:t>boxed</w:t></w:r></w:p></w:txbxContent>`
	alt := ""
	if drawing != "" {
		alt += `<mc:Choice Requires="wps"><w:drawing>` + strings.ReplaceAll(drawing, "TEXT", text) + `</w:drawing></mc:Choice>`
	}
	alt += `<mc:Fallback><w:pict>` + strings.ReplaceAll(shape, "TEXT", `<v:textbox>`+text+`</v:textbox>`) + `</w:pict></mc:Fallback>`
	return `<w:p><w:r><mc:AlternateContent>` + alt + `</mc:AlternateContent></w:r></w:p>`
}

func wps(spPr, extra string) string {
	return `<a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:wsp><wps:spPr>` + spPr +
		`</wps:spPr>` + extra + `<wps:txbx>TEXT</wps:txbx></wps:wsp></a:graphicData></a:graphic>`
}

func anchor(behind, wrap, graphic string) string {
	return `<wp:anchor behindDoc="` + behind + `"><wp:positionH relativeFrom="page"><wp:posOffset>914400</wp:posOffset></wp:positionH>` +
		`<wp:positionV relativeFrom="page"><wp:posOffset>127000</wp:posOffset></wp:positionV><wp:extent cx="1828800" cy="914400"/>` + wrap + graphic + `</wp:anchor>`
}

func oneBox(t *testing.T, body string) *TextBox {
	t.Helper()
	boxes := boxesOf(readBytes(t, wordFiles(t, body, "", "", nil)).Blocks)
	if len(boxes) != 1 || blocksText(boxes[0].Blocks) != "boxed" {
		t.Fatalf("boxes %+v", boxes)
	}
	return boxes[0]
}

const (
	srgbRed  = `<a:solidFill><a:srgbClr val="FF0000"/></a:solidFill>`
	srgbLine = `<a:ln><a:solidFill><a:srgbClr val="3465A4"/></a:solidFill></a:ln>`
)

// The DrawingML drawing gives a box's look and place, not the poorer VML
// copy of it.
func TestReadBoxFromDrawing(t *testing.T) {
	// LibreOffice: a named fill colour, the line colour in v:stroke, no
	// wrapping and, for a box in the line, an absolute position.
	const vml = `<v:shape fillcolor="red" style="position:absolute;margin-left:1pt;margin-top:2pt;width:3pt;height:4pt;mso-position-vertical:top">TEXT<v:stroke color="#3465a4"/><w10:wrap type="square"/></v:shape>`

	box := oneBox(t, boxBody(anchor("1", "<wp:wrapNone/>", wps(srgbRed+srgbLine, "")), vml))
	want := FloatPosition{X: 72, Y: 10, HFrom: "page", VFrom: "page", Wrap: "none", Behind: true}
	if box.Fill != "FF0000" || box.Outline != "3465A4" || box.Width != 144 || box.Height != 72 || box.Float == nil || *box.Float != want {
		t.Errorf("floating: %+v %+v", box, box.Float)
	}

	box = oneBox(t, boxBody(`<wp:inline><wp:extent cx="1828800" cy="457200"/>`+wps(srgbRed+`<a:ln><a:noFill/></a:ln>`, "")+`</wp:inline>`, vml))
	if box.Float != nil || box.Fill != "FF0000" || !box.NoOutline || box.Outline != "" || box.Height != 36 {
		t.Errorf("in the line: %+v %+v", box, box.Float)
	}

	// No fill and no line are not taken from the fallback.
	box = oneBox(t, boxBody(anchor("0", "<wp:wrapTopAndBottom/>", wps(`<a:noFill/><a:ln><a:noFill/></a:ln>`, "")), vml))
	if box.Fill != "" || !box.NoOutline || box.Float.Wrap != "topAndBottom" || box.Float.Behind {
		t.Errorf("no fill: %+v %+v", box, box.Float)
	}

	// Colours the drawing leaves to the theme come from the fallback.
	const theme = `<v:rect fillcolor="#4472c4 [3204]" strokecolor="#2f528f [1604]" style="width:3pt;height:4pt">TEXT</v:rect>`
	for _, spPr := range []string{
		`<a:solidFill><a:schemeClr val="accent1"/></a:solidFill><a:ln><a:solidFill><a:schemeClr val="accent1"/></a:solidFill></a:ln>`,
		``, // all from wps:style
	} {
		style := `<wps:style><a:lnRef idx="2"><a:schemeClr val="accent1"/></a:lnRef><a:fillRef idx="1"><a:schemeClr val="accent1"/></a:fillRef></wps:style>`
		box = oneBox(t, boxBody(anchor("0", "<wp:wrapSquare/>", wps(spPr, style)), theme))
		if box.Fill != "4472C4" || box.Outline != "2F528F" || box.Width != 144 {
			t.Errorf("theme %q: %+v", spPr, box)
		}
	}

	// A position inside AlternateContent (percentages of the page).
	pct := `<wp:anchor><mc:AlternateContent><mc:Choice Requires="wp14"><wp:positionH relativeFrom="page"><wp14:pctPosHOffset xmlns:wp14="x">5000</wp14:pctPosHOffset></wp:positionH></mc:Choice>` +
		`<mc:Fallback><wp:positionH relativeFrom="margin"><wp:posOffset>127000</wp:posOffset></wp:positionH></mc:Fallback></mc:AlternateContent><wp:extent cx="1828800" cy="914400"/><wp:wrapNone/>` + wps(srgbRed, "") + `</wp:anchor>`
	if box = oneBox(t, boxBody(pct, vml)); box.Float.HFrom != "margin" || box.Float.X != 10 {
		t.Errorf("percent position: %+v", box.Float)
	}
}

// A box written only as VML.
func TestReadBoxVML(t *testing.T) {
	for _, c := range []struct {
		shape         string
		fill, outline string // outline "none": NoOutline
		wrap          Wrap
		behind        bool
	}{
		{`<v:shape fillcolor="red" style="position:absolute;width:3pt;height:4pt">TEXT<w10:wrap type="none"/></v:shape>`, "FF0000", "", "none", false},
		{`<v:shape fillcolor="yellow" style="position:absolute;z-index:-5;width:3pt;height:4pt">TEXT</v:shape>`, "FFFF00", "", "none", true},
		{`<v:shape fillcolor="#f60" style="position:absolute;width:3pt;height:4pt">TEXT<w10:wrap type="square"/></v:shape>`, "FF6600", "", "", false},
		{`<v:shape style="position:absolute;width:3pt;height:4pt">TEXT<v:stroke color="#3465a4"/><w10:wrap type="tight"/></v:shape>`, "FFFFFF", "3465A4", "", false},
		{`<v:shape style="position:absolute;width:3pt;height:4pt">TEXT<v:fill color="lime"/><v:stroke on="f"/><w10:wrap type="topAndBottom"/></v:shape>`, "00FF00", "none", "topAndBottom", false},
		{`<v:shape fillcolor="navy" style="position:absolute;width:3pt;height:4pt">TEXT<v:fill on="f"/></v:shape>`, "", "", "none", false},
		{`<v:shape filled="f" stroked="f" style="position:absolute;width:3pt;height:4pt">TEXT</v:shape>`, "", "none", "none", false},
	} {
		box := oneBox(t, boxBody("", c.shape))
		outline := box.Outline
		if box.NoOutline {
			outline += "none"
		}
		if box.Fill != c.fill || outline != c.outline || box.Float == nil || box.Float.Wrap != c.wrap || box.Float.Behind != c.behind {
			t.Errorf("%s: %+v %+v", c.shape, box, box.Float)
		}
	}
}

// A box keeps its file's text margins, so its size and place stay and its
// text is not cut off.
func TestReadBoxInsets(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.01 }
	zero := `<wps:bodyPr lIns="0" rIns="0" tIns="0" bIns="0"/>`
	drawing := `<wp:inline><wp:extent cx="1828800" cy="175260"/><a:graphic><a:graphicData><wps:wsp><wps:txbx>TEXT</wps:txbx>` + zero + `</wps:wsp></a:graphicData></a:graphic></wp:inline>`
	vml := `<w:p><w:r><w:pict><v:shape style="width:144pt;height:13.8pt"><v:textbox inset="0,0,,0"><w:txbxContent><w:p><w:r><w:t>boxed</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r></w:p>`
	for _, c := range []struct{ body, want string }{
		{boxBody(drawing, `<v:shape style="width:1pt;height:1pt">TEXT</v:shape>`), `lIns="0" tIns="0" rIns="0" bIns="0"`},
		{vml, `lIns="0" tIns="0" rIns="91440" bIns="0"`},
	} {
		box := oneBox(t, c.body)
		if box.Width != 144 || !near(box.Height, 13.8) {
			t.Errorf("%v x %v", box.Width, box.Height)
		}
		data := writeDoc(t, &Document{Blocks: []Block{Para(Run{TextBox: box})}})
		if doc := partOf(t, data, "word/document.xml"); !strings.Contains(doc, c.want) || !strings.Contains(doc, `cx="1828800" cy="175260"`) {
			t.Errorf("want %s: %s", c.want, doc)
		}
		back := boxesOf(readBytes(t, data).Blocks)
		if len(back) != 1 || !reflect.DeepEqual(back[0].insets, box.insets) || back[0].Width != 144 {
			t.Errorf("round trip: %+v", back)
		}
	}
	// The width inside the box follows its margins: 144 - 2*36 = 72pt.
	drawing = strings.Replace(drawing, zero, `<wps:bodyPr lIns="457200" rIns="457200"/>`, 1)
	box := oneBox(t, boxBody(drawing, `<v:shape style="width:1pt;height:1pt">TEXT</v:shape>`))
	box.Blocks = []Block{SimpleTable([][]string{{"a"}}, false)}
	doc := partOf(t, writeDoc(t, &Document{Blocks: []Block{Para(Run{TextBox: box})}}), "word/document.xml")
	if !strings.Contains(doc, `<w:gridCol w:w="1440"/>`) {
		t.Errorf("table in the box: %s", doc)
	}
}

// Strict OOXML names the drawing namespace otherwise.
func TestReadBoxStrict(t *testing.T) {
	body := boxBody(anchor("0", "<wp:wrapNone/>", wps(srgbRed, "")), `<v:shape>TEXT</v:shape>`)
	body = strings.ReplaceAll(body, "<wp:anchor ", `<wp:anchor xmlns:wp="http://purl.oclc.org/ooxml/drawingml/wordprocessingDrawing" `)
	if box := oneBox(t, body); box.Float == nil || box.Float.X != 72 || box.Float.Y != 10 {
		t.Errorf("%+v", box.Float)
	}
}

// pictureOf returns the one picture of the paragraphs of blocks, not
// looking into text boxes.
func pictureOf(t *testing.T, blocks []Block) *Image {
	t.Helper()
	var out []*Image
	for _, b := range blocks {
		if p, ok := b.(*Paragraph); ok {
			for _, r := range p.Runs {
				if r.Image != nil {
					out = append(out, r.Image)
				}
			}
		}
	}
	if len(out) != 1 {
		t.Fatalf("%d pictures", len(out))
	}
	return out[0]
}

// A picture in a text box stays there, with its size and alternative
// text.
func TestPictureInBox(t *testing.T) {
	d := &Document{}
	d.Add(Para(Text("Anchor"), Run{TextBox: &TextBox{Width: 300, Height: 200, Blocks: []Block{
		Para(Picture(testPNG(t), "image/png", 30, 15, "company logo")),
	}}}))
	for range 2 {
		d = readBytes(t, writeDoc(t, d))
		boxes := boxesOf(d.Blocks)
		if len(boxes) != 1 || boxes[0].Width != 300 || boxes[0].Height != 200 {
			t.Fatalf("boxes %+v", boxes)
		}
		if img := pictureOf(t, boxes[0].Blocks); img.Width != 30 || img.Height != 15 || img.AltText != "company logo" {
			t.Fatalf("picture %vx%v %q", img.Width, img.Height, img.AltText)
		}
		for _, r := range d.Blocks[0].(*Paragraph).Runs {
			if r.Image != nil {
				t.Fatalf("picture outside the box: %+v", r.Image)
			}
		}
		// Markdown without TextBoxes shows it where it did before.
		x := func(*Image) string { return "x" }
		if md := d.Markdown(x); md != "Anchor![company logo](x)\n" {
			t.Errorf("Markdown %q", md)
		}
		if md := d.MarkdownWith(x, &TextOptions{TextBoxes: true}); md != "Anchor\n\n![company logo](x)\n" {
			t.Errorf("MarkdownWith %q", md)
		}
	}
}

// Header pictures and tables keep the page's width when the section that
// writes the header has columns.
func TestColumnsHeaderWidth(t *testing.T) {
	hdr := []Block{Para(Picture(testPNG(t), "image/png", 432, 72, "banner")), SimpleTable([][]string{{"a", "b"}}, false)}
	three := &Section{Columns: Columns{Count: 3}, Header: HeaderFooter{Default: hdr}}
	d := &Document{}
	d.Add(&Paragraph{Runs: []Run{Text("columns")}, SectionEnd: three}, Para(Text("plain")))
	d.Section = &Section{Header: HeaderFooter{Default: hdr}}
	data := writeDoc(t, d)
	if s := partOf(t, data, "word/header1.xml"); !strings.Contains(s, `<w:gridCol w:w="4680"/><w:gridCol w:w="4680"/>`) {
		t.Errorf("header table: %s", s)
	}
	back := readBytes(t, data)
	if img := pictureOf(t, back.Section.Header.Default); img.Width != 432 || img.Height != 72 {
		t.Errorf("header picture %vx%v", img.Width, img.Height)
	}
}

// A header is sized to the page of its own section, not to the last
// section's; one that sections share fits the narrowest of them.
func TestHeaderWidthLandscape(t *testing.T) {
	hdr := []Block{Para(Picture(testPNG(t), "image/png", 640, 72, "banner"))}
	land := &Section{Page: PageSetup{Size: PageSize{Width: 792, Height: 612}, Landscape: true}, Header: HeaderFooter{Default: hdr}}
	d := &Document{}
	d.Add(&Paragraph{Runs: []Run{Text("wide")}, SectionEnd: land}, Para(Text("tall")))
	d.Section = &Section{Page: PageSetup{Size: Letter}, Header: HeaderFooter{Default: hdr}}
	back := readBytes(t, writeDoc(t, d))
	if img := pictureOf(t, back.Section.Header.Default); img.Width != 468 || math.Abs(img.Height-72*468.0/640) > 0.01 {
		t.Errorf("shared header picture %vx%v", img.Width, img.Height)
	}

	d.Section.Header.Default = []Block{Para(Text("tall"))}
	back = readBytes(t, writeDoc(t, d))
	if img := pictureOf(t, back.Blocks[0].(*Paragraph).SectionEnd.Header.Default); img.Width != 640 || img.Height != 72 {
		t.Errorf("header picture %vx%v", img.Width, img.Height)
	}
}

// With unequal columns a picture that fits the widest one is not shrunk.
func TestColumnsUnequalWidth(t *testing.T) {
	d := &Document{Section: &Section{Columns: Columns{Widths: []Column{{Width: 324, Space: 36}, {Width: 108}}}}}
	d.Add(Para(Picture(testPNG(t), "image/png", 300, 100, "wide")), Para(Picture(testPNG(t), "image/png", 400, 100, "wider")))
	// A table has no width of its own and keeps to the narrowest column, as
	// does a picture in one.
	table := SimpleTable([][]string{{"a", "b"}}, false)
	table.Rows[0].Cells[0].Blocks = []Block{Para(Picture(testPNG(t), "image/png", 300, 100, "cell"))}
	d.Add(table, Para(Run{TextBox: &TextBox{Blocks: []Block{Para(Text("boxed"))}}}))
	data := writeDoc(t, d)
	doc := partOf(t, data, "word/document.xml")
	// 108pt: 2160 twips, 1371600 EMU.
	for _, want := range []string{`<w:gridCol w:w="1080"/><w:gridCol w:w="1080"/>`, `<wp:extent cx="1371600" cy="457200"/><wp:docPr`} {
		if !strings.Contains(doc, want) {
			t.Errorf("no %s", want)
		}
	}
	// The picture in the cell and the box.
	if n := strings.Count(doc, `<wp:extent cx="1371600"`); n != 2 {
		t.Errorf("%d drawings 108pt wide", n)
	}
	back := readBytes(t, data)
	if img := pictureOf(t, back.Blocks[:1]); img.Width != 300 || img.Height != 100 {
		t.Errorf("fitting picture %vx%v", img.Width, img.Height)
	}
	if img := pictureOf(t, back.Blocks[1:]); img.Width != 324 {
		t.Errorf("too wide picture %vx%v", img.Width, img.Height)
	}
}

// LibreOffice's own DOCX of a box with a picture and of red, yellow and
// in-line boxes reads as it was written.
func TestBoxLookLibreOffice(t *testing.T) {
	d := &Document{}
	d.Add(
		Para(Text("Red"), Run{TextBox: &TextBox{Width: 144, Height: 72, Fill: "FF0000", Outline: "3465A4",
			Float: &FloatPosition{X: 216, Y: 144, HFrom: "page", VFrom: "page", Wrap: "none"}, Blocks: []Block{Para(Text("red box"))}}}),
		Para(Text("Inline "), Run{TextBox: &TextBox{Width: 144, Height: 36, Fill: "FFFF00",
			Blocks: []Block{Para(Text("inline box"))}}}, Text(" after.")),
	)
	back := readBytes(t, soffice.Convert(t, "look.docx", writeDoc(t, d), "docx"))
	var boxes []*TextBox
	boxes = append(boxes, boxesOf(back.Blocks)...)
	if len(boxes) != 2 {
		t.Fatalf("%d boxes", len(boxes))
	}
	red, inline := boxes[0], boxes[1]
	if !strings.EqualFold(red.Fill, "FF0000") || !strings.EqualFold(red.Outline, "3465A4") || red.Float == nil || red.Float.Wrap != "none" {
		t.Errorf("red: %+v %+v", red, red.Float)
	}
	if !strings.EqualFold(inline.Fill, "FFFF00") || inline.Float != nil {
		t.Errorf("inline: %+v %+v", inline, inline.Float)
	}
}

// A box in a group has its own shape's fill, not the first shape's.
func TestReadBoxInGroup(t *testing.T) {
	text := `<wps:txbx><w:txbxContent><w:p><w:r><w:t>boxed</w:t></w:r></w:p></w:txbxContent></wps:txbx>`
	box := oneBox(t, `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="1828800" cy="457200"/><a:graphic><a:graphicData><wpg:wgp>`+
		`<wps:wsp><wps:spPr>`+srgbRed+`</wps:spPr></wps:wsp>`+
		`<wps:wsp><wps:spPr><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill></wps:spPr>`+text+`</wps:wsp>`+
		`</wpg:wgp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`)
	if box.Fill != "00FF00" {
		t.Errorf("fill %q", box.Fill)
	}
}

// Word's left and top margin areas start at the page's edge.
func TestReadBoxFromMarginArea(t *testing.T) {
	d := anchor("0", "<wp:wrapNone/>", wps(srgbRed, ""))
	d = strings.Replace(d, `positionH relativeFrom="page"`, `positionH relativeFrom="leftMargin"`, 1)
	d = strings.Replace(d, `positionV relativeFrom="page"`, `positionV relativeFrom="topMargin"`, 1)
	box := oneBox(t, boxBody(d, `<v:shape>TEXT</v:shape>`))
	if want := (FloatPosition{X: 72, Y: 10, HFrom: "page", VFrom: "page", Wrap: "none"}); box.Float == nil || *box.Float != want {
		t.Errorf("%+v", box.Float)
	}
}

// A position can name an alignment of the other axis; it is no value of
// HAlign or VAlign, and is left out.
func TestReadBoxAlignAxis(t *testing.T) {
	align := func(h, v string) string {
		return `<wp:anchor><wp:positionH relativeFrom="page"><wp:align>` + h + `</wp:align></wp:positionH>` +
			`<wp:positionV relativeFrom="page"><wp:align>` + v + `</wp:align></wp:positionV><wp:extent cx="1828800" cy="914400"/><wp:wrapNone/>` + wps(srgbRed, "") + `</wp:anchor>`
	}
	vml := func(h, v string) string {
		return `<v:shape style="position:absolute;width:3pt;height:4pt;mso-position-horizontal:` + h + `;mso-position-vertical:` + v + `">TEXT</v:shape>`
	}
	for _, c := range []struct {
		h, v  string
		wantH HAlign
		wantV VAlign
	}{
		{"top", "left", HAlignNone, VAlignNone},
		{"bottom", "right", HAlignNone, VAlignNone},
		{"center", "center", HAlignCenter, VAlignMiddle},
		{"right", "bottom", HAlignRight, VAlignBottom},
	} {
		for name, body := range map[string]string{
			"drawing": boxBody(align(c.h, c.v), vml("left", "top")),
			"VML":     boxBody("", vml(c.h, c.v)),
		} {
			if f := oneBox(t, body).Float; f == nil || f.HAlign != c.wantH || f.VAlign != c.wantV {
				t.Errorf("%s %s/%s: %+v", name, c.h, c.v, f)
			}
		}
	}
}
