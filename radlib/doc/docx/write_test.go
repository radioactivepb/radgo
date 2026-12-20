package docx

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func testPNG(t testing.TB) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 48, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 48; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 5), uint8(y * 10), 128, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func sampleDoc(t testing.TB) *Document {
	d := &Document{Title: "Report", Author: "Tester", Created: time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)}
	d.Add(
		Heading(1, "Introduction"),
		Para(Text("Plain, "), Bold("bold"), Text(", "), Italic("italic"), Text(" and "), Code("code()"), Text(".")),
		Para(Link("a link", "https://example.com/?a=1&b=2"), Text(" & "), Link("back up", "#introduction")),
		ListItem(0, false, Text("bullet one")),
		ListItem(1, false, Text("nested bullet")),
		ListItem(0, false, Text("bullet two")),
		ListItem(0, true, Text("first")),
		ListItem(0, true, Text("second")),
		Heading(2, "Data"),
		SimpleTable([][]string{{"Name", "Qty"}, {"Apples", "3"}, {"Pears <ripe>", "5"}}, true),
		Para(Picture(testPNG(t), "image/png", 0, 0, "gradient")),
		Para(Text("Note here"), Run{Footnote: 1}, Text(" and end"), Run{Endnote: 1}),
		&Paragraph{Style: "SourceCode", Runs: []Run{Code("for i := range 3 {}")}},
		Para(Run{Text: "H", Subscript: true}, Run{Text: "2", Superscript: true}, Run{Text: "struck", Strike: true}, Run{Text: "red", Color: "FF0000"}, Run{Text: "under", Underline: true}),
	)
	d.Footnotes = map[int][]Block{1: {Para(Text("The footnote text."))}}
	d.Endnotes = map[int][]Block{1: {Para(Text("The endnote text."))}}
	return d
}

func writeDoc(t testing.TB, d *Document) []byte {
	var b bytes.Buffer
	if err := d.Write(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestWriteRoundTrip(t *testing.T) {
	data := writeDoc(t, sampleDoc(t))
	d, err := Read(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Report" || d.Author != "Tester" || !d.Created.Equal(time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("properties: %q %q %v", d.Title, d.Author, d.Created)
	}
	var paras []*Paragraph
	var tables []*Table
	for _, b := range d.Blocks {
		switch b := b.(type) {
		case *Paragraph:
			paras = append(paras, b)
		case *Table:
			tables = append(tables, b)
		}
	}
	if paras[0].Heading != 1 || paras[0].PlainText() != "Introduction" {
		t.Errorf("heading: %+v", paras[0])
	}
	var got []Run
	for _, r := range paras[1].Runs {
		got = append(got, Run{Text: r.Text, Bold: r.Bold, Italic: r.Italic, Code: r.Code})
	}
	want := []Run{Text("Plain, "), Bold("bold"), Text(", "), Italic("italic"), Text(" and "), Code("code()"), Text(".")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("runs:\n got %+v\nwant %+v", got, want)
	}
	if r := paras[2].Runs[0]; r.Link != "https://example.com/?a=1&b=2" || r.Text != "a link" {
		t.Errorf("link: %+v", r)
	}
	if r := paras[2].Runs[2]; r.Link != "#introduction" {
		t.Errorf("internal link: %+v", r)
	}
	lists := []struct {
		level   int
		ordered bool
	}{{0, false}, {1, false}, {0, false}, {0, true}, {0, true}}
	for i, w := range lists {
		p := paras[3+i]
		if p.List == nil || p.List.Level != w.level || p.List.Ordered != w.ordered {
			t.Errorf("list item %d: %+v", i, p.List)
		}
	}
	if paras[6].List.ID == paras[3].List.ID {
		t.Error("bullet and numbered list share an ID")
	}
	if len(tables) != 1 || len(tables[0].Rows) != 3 || !tables[0].Rows[0].Header {
		t.Fatalf("table: %+v", tables)
	}
	if c := tables[0].Rows[2].Cells[0].Blocks[0].(*Paragraph).PlainText(); c != "Pears <ripe>" {
		t.Errorf("cell: %q", c)
	}
	img := paras[9].Runs[0].Image
	if img == nil || img.ContentType != "image/png" || img.AltText != "gradient" || img.Width != 36 || img.Height != 18 {
		t.Fatalf("image: %+v", img)
	}
	if !bytes.Equal(img.Data, testPNG(t)) {
		t.Error("image data differs")
	}
	if paras[10].Runs[1].Footnote != 1 || paras[10].Runs[3].Endnote != 1 {
		t.Errorf("note refs: %+v", paras[10].Runs)
	}
	text := d.Text()
	for _, s := range []string{"Note here[1] and end[2]", "[1] The footnote text.", "[2] The endnote text.", "for i := range 3 {}"} {
		if !strings.Contains(text, s) {
			t.Errorf("Text() lacks %q:\n%s", s, text)
		}
	}
	rs := paras[12].Runs
	if !rs[0].Subscript || !rs[1].Superscript || !rs[2].Strike || rs[3].Color != "FF0000" || !rs[4].Underline {
		t.Errorf("formatting: %+v", rs)
	}
	if t.Failed() {
		os.WriteFile(filepath.Join(t.TempDir(), "x.docx"), data, 0o644)
	}
}

func TestWriteEmpty(t *testing.T) {
	data := writeDoc(t, &Document{})
	d, err := Read(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Blocks) != 0 {
		t.Errorf("blocks: %+v", d.Blocks)
	}
}

// TestWriteOut writes the sample document for checks with other tools:
// DOCX_OUT=/tmp/x.docx go test -run WriteOut ./doc/docx
func TestWriteOut(t *testing.T) {
	out := os.Getenv("DOCX_OUT")
	if out == "" {
		t.Skip("DOCX_OUT not set")
	}
	if err := os.WriteFile(out, writeDoc(t, sampleDoc(t)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWriteMergedCells(t *testing.T) {
	cell := func(s string) TableCell { return TableCell{Blocks: []Block{Para(Text(s))}} }
	tbl := &Table{Rows: []TableRow{
		{Cells: []TableCell{{Blocks: []Block{Para(Text("wide"))}, Span: 2}, cell("c")}},
		{Cells: []TableCell{cell("tall"), cell("b"), cell("c2")}},
		{Cells: []TableCell{{Merged: true}, cell("b3"), cell("c3")}},
	}}
	d := &Document{}
	d.Add(tbl, Para(Text("after")), &Paragraph{Runs: []Run{{PageBreak: true}, Text("next page")}})
	d.PageSize, d.Margins = A4, 36
	data := writeDoc(t, d)
	r, err := Read(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := r.Blocks[0].(*Table)
	if got.Rows[0].Cells[0].Span != 2 || len(got.Rows[0].Cells) != 2 {
		t.Errorf("span: %+v", got.Rows[0])
	}
	if !got.Rows[2].Cells[0].Merged || got.Rows[1].Cells[0].Merged {
		t.Errorf("vertical merge: %+v", got.Rows)
	}
	if p := r.Blocks[2].(*Paragraph); !p.Runs[0].PageBreak || p.Runs[1].Text != "next page" {
		t.Errorf("page break: %+v", p.Runs)
	}
	if r.PageSize.Width < 595 || r.PageSize.Width > 596 || r.Margins != 36 {
		t.Errorf("page: %+v %v", r.PageSize, r.Margins)
	}
}
