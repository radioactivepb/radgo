package odf

import (
	"archive/zip"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/docx"
	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

var smokeDir = flag.String("smokedir", "", "write the smoke-test files to this directory (TestSmokeFiles)")

func testSheet() *Spreadsheet {
	return &Spreadsheet{Sheets: []*Sheet{
		{Name: "Budget", Rows: [][]Cell{
			{{Type: "string", Text: "Item"}, {Type: "string", Text: "Cost"}, {Type: "string", Text: "When"}, {Type: "string", Text: "Merged header"}, {Covered: true}},
			{{Type: "string", Text: "Rent"}, {Type: "currency", Value: "1200.5", Currency: "USD"}, {Type: "date", Value: "2024-03-01"}, {Type: "percentage", Value: "0.25"}, {Type: "boolean", Value: "true"}},
			nil,
			{{Type: "string", Text: "  two  spaces\tand tab"}, {Type: "currency", Value: "-3", Currency: "EUR", Text: "-€3.00"}, {Type: "date", Value: "2024-03-01T12:30:00"}, {Type: "time", Value: "PT12H30M00S"}, {Type: "float", Value: "2.5"}},
			{{}, {}, {Type: "float", Value: "3.5", Formula: "of:=SUM([.E2:.E4])"}, {Type: "string", Value: "stored", Text: "shown"}, {Type: "string", Text: "line one\nline two"}},
			{{Type: "string", Text: "Tall", SpanRows: 2, SpanCols: 2}, {Covered: true}, {Type: "currency", Value: "7", Currency: "XYZ"}},
			{{Covered: true}, {Covered: true}, {Type: "currency", Value: "8"}},
			{}, {},
		}},
		{Name: "Hidden <&>", Hidden: true, Rows: [][]Cell{{{Type: "float", Value: "1"}}}},
		{Name: "Empty"},
	}}
}

// wantSheet is testSheet as ReadSpreadsheet gives it back: texts made
// from values, string values filled, trailing empties dropped.
func wantSheet() *Spreadsheet {
	s := testSheet()
	r := s.Sheets[0].Rows
	for _, row := range r {
		for i := range row {
			c := &row[i]
			if c.Type == "string" && c.Value == "" {
				c.Value = c.Text
			}
		}
	}
	r[1][1].Text = "$1,200.50"
	r[1][2].Text = "2024-03-01"
	r[1][3].Text = "25.00%"
	r[1][4].Text = "TRUE"
	r[3][2].Text = "2024-03-01 12:30:00"
	r[3][3].Text = "12:30:00"
	r[3][4].Text = "2.5"
	r[4][2].Text = "3.5"
	r[5][2].Text = "XYZ 7.00"
	r[6][2].Text = "8.00"
	s.Sheets[1].Rows[0][0].Text = "1"
	s.Sheets[0].Rows = r[:7]
	s.Sheets[0].Rows[2] = nil
	return s
}

func writeODS(t testing.TB, s *Spreadsheet) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := s.Write(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func readODS(t testing.TB, data []byte) *Spreadsheet {
	t.Helper()
	s, err := ReadSpreadsheet(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWriteSpreadsheetRoundTrip(t *testing.T) {
	data := writeODS(t, testSheet())
	got, want := readODS(t, data), wantSheet()
	if len(got.Sheets) != len(want.Sheets) {
		t.Fatalf("%d sheets", len(got.Sheets))
	}
	for i := range want.Sheets {
		g, w := got.Sheets[i], want.Sheets[i]
		if g.Name != w.Name || g.Hidden != w.Hidden {
			t.Errorf("sheet %d: %q %v", i, g.Name, g.Hidden)
		}
		if len(g.Rows) != len(w.Rows) {
			t.Errorf("sheet %d: %d rows, want %d", i, len(g.Rows), len(w.Rows))
			continue
		}
		for r := range w.Rows {
			if !reflect.DeepEqual(g.Rows[r], w.Rows[r]) {
				t.Errorf("sheet %d row %d:\n got %+v\nwant %+v", i, r, g.Rows[r], w.Rows[r])
			}
		}
	}
	// The package: mimetype stored first, then a manifest naming the
	// parts.
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if f := z.File[0]; f.Name != "mimetype" || f.Method != zip.Store {
		t.Errorf("first entry %s method %d", f.Name, f.Method)
	}
	names := map[string]bool{}
	for _, f := range z.File {
		names[f.Name] = true
	}
	for _, n := range []string{"content.xml", "styles.xml", "meta.xml", "META-INF/manifest.xml"} {
		if !names[n] {
			t.Errorf("no %s", n)
		}
	}
	// No sheets: one empty sheet.
	empty := readODS(t, writeODS(t, &Spreadsheet{}))
	if len(empty.Sheets) != 1 || empty.Sheets[0].Name != "Sheet1" || len(empty.Sheets[0].Rows) != 0 {
		t.Errorf("empty spreadsheet: %+v", empty.Sheets)
	}
}

// Reading a LibreOffice file and writing it gives the same cells back.
func TestWriteSpreadsheetFromFile(t *testing.T) {
	in, err := ReadSpreadsheetFile(filepath.Join("testdata", "formats.ods"), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := readODS(t, writeODS(t, in))
	// A number shown as nothing (format ";;;") gets its value as text:
	// Write makes text for cells without any.
	for _, sh := range in.Sheets {
		for _, r := range sh.Rows {
			for i := range r {
				if r[i].Text == "" && r[i].Type == "float" {
					r[i].Text = r[i].Value
				}
			}
		}
	}
	if !reflect.DeepEqual(got, in) {
		for i := range in.Sheets {
			for r := range in.Sheets[i].Rows {
				if r < len(got.Sheets[i].Rows) && !reflect.DeepEqual(got.Sheets[i].Rows[r], in.Sheets[i].Rows[r]) {
					t.Errorf("sheet %d row %d:\n got %+v\nwant %+v", i, r, got.Sheets[i].Rows[r], in.Sheets[i].Rows[r])
				}
			}
		}
		t.Error("formats.ods changed in a round trip")
	}
}

func TestWriteSpreadsheetErrors(t *testing.T) {
	one := [][]Cell{{{Type: "float", Value: "1"}}}
	for i, s := range []*Spreadsheet{
		{Sheets: []*Sheet{nil}},
		{Sheets: []*Sheet{{Name: ""}}},
		{Sheets: []*Sheet{{Name: "a/b"}}},
		{Sheets: []*Sheet{{Name: "'a"}}},
		{Sheets: []*Sheet{{Name: "A"}, {Name: "a"}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Type: "float", Value: "x"}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Type: "float", Value: "NaN"}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Type: "float", Value: "0x1p-2"}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Type: "float", Value: "1_000"}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Type: "float", Value: "+-1"}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Type: "float", Value: "1e"}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Type: "date"}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Type: "time", Value: " "}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Type: "boolean", Value: "yes"}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Type: "money", Value: "1"}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Value: "1"}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Type: "float", Value: "1", Currency: "USD"}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Type: "currency", Value: "1", Currency: "usd"}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{{{Type: "string", Text: "x", SpanCols: -1}}}}}},
		{Sheets: []*Sheet{{Name: "A", Rows: make([][]Cell, maxSheetRows+1)}}},
		{Sheets: []*Sheet{{Name: "A", Rows: [][]Cell{make([]Cell, maxSheetCols+1)}}}},
	} {
		if err := s.Write(io.Discard); err == nil {
			t.Errorf("%d: no error", i)
		}
	}
	// Past MaxCells.
	row := make([]Cell, 1<<12)
	rows := make([][]Cell, MaxCells/len(row)+1)
	for i := range rows {
		rows[i] = row
	}
	if err := (&Spreadsheet{Sheets: []*Sheet{{Name: "A", Rows: rows}}}).Write(io.Discard); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxCells: %v", err)
	}
	if err := (&Spreadsheet{Sheets: []*Sheet{{Name: "A", Rows: one}}}).Write(io.Discard); err != nil {
		t.Error(err)
	}
}

// LibreOffice loads our spreadsheet: its CSV export shows the cells, and
// its re-save reads back the same.
func TestWriteSpreadsheetLibreOffice(t *testing.T) {
	data := writeODS(t, testSheet())
	csv := string(soffice.Convert(t, "budget.ods", data, `csv:Text - txt - csv (StarCalc):44,34,76,1`))
	for _, want := range []string{`"Item","Cost","When","Merged header"`, `"Rent","$1,200.50",2024-03-01,25.00%,TRUE`,
		"\"  two  spaces\tand tab\",-€3.00,2024-03-01 12:30:00,12:30:00,2.5", ",,3.5,", "\"line one\nline two\"", `"Tall",,XYZ 7.00`, ",,8.00"} {
		if !strings.Contains(csv, want) {
			t.Errorf("CSV has no %q:\n%s", want, csv)
		}
	}
	re := readODS(t, soffice.Convert(t, "budget.ods", data, "ods"))
	want := wantSheet()
	if len(re.Sheets) != 3 || !re.Sheets[1].Hidden || re.Sheets[1].Name != "Hidden <&>" {
		t.Fatalf("sheets after LibreOffice: %+v", re.Sheets)
	}
	g := re.Sheets[0].Rows
	for _, rc := range [][2]int{{1, 1}, {1, 2}, {1, 3}, {3, 2}, {3, 3}, {4, 2}, {5, 0}} {
		gc, wc := g[rc[0]][rc[1]], want.Sheets[0].Rows[rc[0]][rc[1]]
		if gc.Type != wc.Type || gc.Value != wc.Value || gc.SpanRows != wc.SpanRows || gc.SpanCols != wc.SpanCols {
			t.Errorf("cell %v after LibreOffice: %+v, want %+v", rc, gc, wc)
		}
	}
	if f := g[4][2].Formula; !strings.Contains(f, "SUM") {
		t.Errorf("formula %q", f)
	}
}

func testPNG(t testing.TB) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 48, 24))
	for y := range 24 {
		for x := range 48 {
			img.Set(x, y, color.NRGBA{uint8(x * 5), 80, uint8(y * 10), 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func para(text string) *docx.Paragraph { return &docx.Paragraph{Runs: []docx.Run{{Text: text}}} }

func testDocument(t testing.TB) *docx.Document {
	pic := testPNG(t)
	cell := func(s string) docx.TableCell { return docx.TableCell{Blocks: []docx.Block{para(s)}} }
	return &docx.Document{
		Title: "Report", Author: "Tester", Subject: "Smoke",
		Created:  time.Date(2024, 3, 1, 9, 0, 0, 0, time.UTC),
		Modified: time.Date(2024, 3, 2, 10, 0, 0, 0, time.UTC),
		PageSize: docx.PageSize{Width: 595, Height: 842}, Margins: 54,
		Footnotes: map[int][]docx.Block{7: {para("A footnote.")}},
		Endnotes:  map[int][]docx.Block{3: {para("An endnote.")}},
		Blocks: []docx.Block{
			&docx.Paragraph{Heading: 1, Runs: []docx.Run{{Text: "Quarterly "}, {Text: "report", Italic: true}}},
			&docx.Paragraph{Runs: []docx.Run{
				{Text: "Plain, "}, {Text: "bold", Bold: true}, {Text: ", "}, {Text: "underlined", Underline: true}, {Text: ", "},
				{Text: "struck", Strike: true}, {Text: " x"}, {Text: "2", Superscript: true}, {Text: " H"}, {Text: "2", Subscript: true},
				{Text: "O "}, {Text: "red", Color: "C00000"}, {Text: " "}, {Text: "code()", Code: true}, {Text: " and a "},
				{Text: "link", Link: "https://example.com/?a=1&b=2"}, {Text: "."}, {Footnote: 7}, {Text: " End"}, {Endnote: 3},
			}},
			&docx.Paragraph{Align: "center", Runs: []docx.Run{{Text: "  centred  with\tspaces\nand a break"}}},
			&docx.Paragraph{Style: "Quote", Runs: []docx.Run{{Text: "A quote."}}},
			&docx.Paragraph{List: &docx.List{Ordered: true, ID: 1}, Runs: []docx.Run{{Text: "First"}}},
			&docx.Paragraph{List: &docx.List{Ordered: true, ID: 1}, Runs: []docx.Run{{Text: "Second"}}},
			&docx.Paragraph{List: &docx.List{Level: 1, ID: 1}, Runs: []docx.Run{{Text: "Bullet under second"}}},
			&docx.Paragraph{List: &docx.List{Ordered: true, ID: 1}, Runs: []docx.Run{{Text: "Third"}}},
			para("Between lists."),
			&docx.Paragraph{List: &docx.List{Ordered: true, ID: 1}, Runs: []docx.Run{{Text: "Fourth, continued"}}},
			&docx.Paragraph{List: &docx.List{Ordered: true, ID: 2, Start: 5}, Runs: []docx.Run{{Text: "Five"}}},
			&docx.Paragraph{List: &docx.List{ID: 3}, Runs: []docx.Run{{Text: "Bullet"}}},
			&docx.Paragraph{Heading: 2, Runs: []docx.Run{{Text: "Table"}}},
			&docx.Table{Rows: []docx.TableRow{
				{Header: true, Cells: []docx.TableCell{cell("Name"), cell("Qty"), cell("Note")}},
				{Cells: []docx.TableCell{{Span: 2, Blocks: []docx.Block{para("Two columns")}}, cell("Tall")}},
				{Cells: []docx.TableCell{cell("a"), cell("1"), {Merged: true}}},
				{Cells: []docx.TableCell{cell("b"), {Blocks: []docx.Block{&docx.Table{Rows: []docx.TableRow{{Cells: []docx.TableCell{cell("in"), cell("ner")}}}}}}, cell("c")}},
			}},
			&docx.Paragraph{Runs: []docx.Run{{Text: "A picture: "}, {Image: &docx.Image{Data: pic, ContentType: "image/png", AltText: "Gradient", Name: "Pic"}}}},
			&docx.Paragraph{Runs: []docx.Run{{Image: &docx.Image{Data: pic, Width: 72, Height: 36}}, {Text: "Before break"}, {PageBreak: true}, {Text: "After break"}}},
		},
	}
}

func readODT(t testing.TB, data []byte) *docx.Document {
	t.Helper()
	d, err := ReadText(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func writeODT(t testing.TB, d *docx.Document) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := WriteText(&b, d); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// normalize makes documents comparable across a write and read: list IDs
// numbered by first use, Standard and heading styles as "", images by
// their size only.
func normalize(d *docx.Document) {
	ids := map[int]int{}
	var walk func(bs []docx.Block)
	walk = func(bs []docx.Block) {
		for _, b := range bs {
			switch x := b.(type) {
			case *docx.Paragraph:
				if x.Style == "Standard" || strings.HasPrefix(x.Style, "Heading ") {
					x.Style = ""
				}
				x.StyleName = ""
				if x.List != nil {
					if _, ok := ids[x.List.ID]; !ok {
						ids[x.List.ID] = len(ids) + 1
					}
					x.List.ID = ids[x.List.ID]
				}
				for i := range x.Runs {
					if img := x.Runs[i].Image; img != nil {
						x.Runs[i].Image = &docx.Image{Width: img.Width, Height: img.Height, AltText: img.AltText, Name: img.Name, ContentType: img.ContentType}
					}
				}
			case *docx.Table:
				x.Style = ""
				for _, r := range x.Rows {
					for _, c := range r.Cells {
						walk(c.Blocks)
					}
				}
			}
		}
	}
	walk(d.Blocks)
	for _, n := range d.Footnotes {
		walk(n)
	}
	for _, n := range d.Endnotes {
		walk(n)
	}
}

func TestWriteTextRoundTrip(t *testing.T) {
	in := testDocument(t)
	data := writeODT(t, in)
	got := readODT(t, data)
	normalize(got)
	want := testDocument(t)
	// What ReadText gives back: notes numbered from 1, Start on every
	// item of the list it starts, the image sized from its pixels, the
	// page break as a new paragraph.
	want.Footnotes = map[int][]docx.Block{1: {para("A footnote.")}}
	want.Endnotes = map[int][]docx.Block{1: {para("An endnote.")}}
	p := want.Blocks[1].(*docx.Paragraph)
	p.Runs[17].Footnote, p.Runs[19].Endnote = 1, 1
	want.Blocks[10].(*docx.Paragraph).List.ID = 2
	want.Blocks[11].(*docx.Paragraph).List.ID = 3
	img := want.Blocks[14].(*docx.Paragraph).Runs[1].Image
	img.Width, img.Height, img.Data = 36, 18, nil
	last := want.Blocks[15].(*docx.Paragraph)
	last.Runs[0].Image = &docx.Image{Width: 72, Height: 36, ContentType: "image/png", Name: "Image2"}
	last.Runs = last.Runs[:2]
	want.Blocks = append(want.Blocks, para("After break"))
	normalize(want)
	if !reflect.DeepEqual(got.Blocks, want.Blocks) {
		for i := range max(len(got.Blocks), len(want.Blocks)) {
			var g, w docx.Block
			if i < len(got.Blocks) {
				g = got.Blocks[i]
			}
			if i < len(want.Blocks) {
				w = want.Blocks[i]
			}
			if !reflect.DeepEqual(g, w) {
				t.Errorf("block %d:\n got %s\nwant %s", i, dump(g), dump(w))
			}
		}
	}
	if !reflect.DeepEqual(got.Footnotes, want.Footnotes) || !reflect.DeepEqual(got.Endnotes, want.Endnotes) {
		t.Errorf("notes %s %s", dump(got.Footnotes[1]), dump(got.Endnotes[1]))
	}
	if got.Title != "Report" || got.Author != "Tester" || got.Subject != "Smoke" || !got.Created.Equal(in.Created) || !got.Modified.Equal(in.Modified) {
		t.Errorf("properties %q %q %q %v %v", got.Title, got.Author, got.Subject, got.Created, got.Modified)
	}
	if got.PageSize != in.PageSize || got.Margins != 54 {
		t.Errorf("page %v %v", got.PageSize, got.Margins)
	}
	// The two pictures share one part.
	z, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	pics := 0
	for _, f := range z.File {
		if strings.HasPrefix(f.Name, "Pictures/") {
			pics++
		}
	}
	if pics != 1 {
		t.Errorf("%d picture parts", pics)
	}
}

// content returns a package's content.xml.
func content(t testing.TB, data []byte) string {
	t.Helper()
	return partOf(t, data, "content.xml")
}

// partOf returns a part of a package.
func partOf(t testing.TB, data []byte, name string) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range z.File {
		if f.Name == name {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			return string(b)
		}
	}
	t.Fatal("no " + name)
	return ""
}

func dump(v any) string {
	switch x := v.(type) {
	case *docx.Paragraph:
		var s strings.Builder
		fmt.Fprintf(&s, "P{Style:%q H:%d Align:%q List:%+v Runs:", x.Style, x.Heading, x.Align, x.List)
		for _, r := range x.Runs {
			img := r.Image
			r.Image = nil
			fmt.Fprintf(&s, " %+v", r)
			if img != nil {
				fmt.Fprintf(&s, "[img %+v]", *img)
			}
		}
		return s.String() + "}"
	case *docx.Table:
		var s strings.Builder
		s.WriteString("T{")
		for _, r := range x.Rows {
			fmt.Fprintf(&s, " [h=%v", r.Header)
			for _, c := range r.Cells {
				fmt.Fprintf(&s, " (span %d merged %v", c.Span, c.Merged)
				for _, b := range c.Blocks {
					s.WriteString(" " + dump(b))
				}
				s.WriteString(")")
			}
			s.WriteString("]")
		}
		return s.String() + "}"
	case []docx.Block:
		var s []string
		for _, b := range x {
			s = append(s, dump(b))
		}
		return strings.Join(s, " ")
	}
	return fmt.Sprintf("%+v", v)
}

// Reading LibreOffice's sample and writing it gives the same document
// back: every field ReadText fills survives WriteText.
func TestWriteTextFromFile(t *testing.T) {
	for _, name := range []string{"sample.odt", "sample.fodt"} {
		in, err := ReadTextFile(filepath.Join("testdata", name), nil)
		if err != nil {
			t.Fatal(err)
		}
		got := readODT(t, writeODT(t, in))
		normalize(in)
		normalize(got)
		if !reflect.DeepEqual(got.Blocks, in.Blocks) {
			for i := range min(len(got.Blocks), len(in.Blocks)) {
				if !reflect.DeepEqual(got.Blocks[i], in.Blocks[i]) {
					t.Errorf("%s block %d:\n got %s\nwant %s", name, i, dump(got.Blocks[i]), dump(in.Blocks[i]))
				}
			}
			t.Errorf("%s: %d blocks, want %d", name, len(got.Blocks), len(in.Blocks))
		}
		if !reflect.DeepEqual(got.Footnotes, in.Footnotes) || !reflect.DeepEqual(got.Endnotes, in.Endnotes) {
			t.Errorf("%s: notes differ", name)
		}
		if got.Text() != in.Text() || got.Markdown(nil) != in.Markdown(nil) {
			t.Errorf("%s: text differs:\n%s\n----\n%s", name, got.Markdown(nil), in.Markdown(nil))
		}
	}
}

// A docx document with what ODF leaves out still writes.
func TestWriteTextSkipped(t *testing.T) {
	d := &docx.Document{
		Section:  &docx.Section{Page: docx.PageSetup{Size: docx.PageSize{Width: 842, Height: 595}, Landscape: true, Margins: docx.PageMargins{Top: 10, Right: 20, Bottom: 30, Left: 40}}},
		Comments: map[int]*docx.Comment{1: {Author: "A", Blocks: []docx.Block{para("comment")}}},
		Blocks: []docx.Block{
			nil, (*docx.Paragraph)(nil), (*docx.Table)(nil),
			&docx.Paragraph{Runs: []docx.Run{{CommentStart: 1}, {Text: "text"}, {CommentEnd: 1}, {Text: " PAGE ", Field: "PAGE"}, {Text: "3", Field: "PAGE"},
				{TextBox: &docx.TextBox{Blocks: []docx.Block{para("in a box")}}}, {Footnote: 99}, {Image: &docx.Image{Data: []byte("not an image")}}, {Image: &docx.Image{}}}},
			&docx.Table{},
		},
	}
	data := writeODT(t, d)
	got := readODT(t, data)
	if got.PageSize != (docx.PageSize{Width: 842, Height: 595}) || got.Margins != 40 {
		t.Errorf("page %v %v", got.PageSize, got.Margins)
	}
	text := got.Text()
	for _, w := range []string{"text PAGE 3", "in a box"} {
		if !strings.Contains(text, w) {
			t.Errorf("text has no %q:\n%s", w, text)
		}
	}
	if !strings.Contains(content(t, data), `<text:page-number text:select-page="current"> PAGE 3</text:page-number>`) {
		t.Error("no page-number field")
	}
	if err := WriteText(io.Discard, nil); err == nil {
		t.Error("nil document written")
	}
}

// Deep nesting is cut, not followed.
func TestWriteTextDepth(t *testing.T) {
	var blocks []docx.Block = []docx.Block{para("bottom")}
	for range 200 {
		blocks = []docx.Block{&docx.Table{Rows: []docx.TableRow{{Cells: []docx.TableCell{{Blocks: blocks}}}}}}
	}
	data := writeODT(t, &docx.Document{Blocks: blocks})
	if strings.Contains(content(t, data), "bottom") {
		t.Error("nesting past the limit written")
	}
	readODT(t, data)
}

// LibreOffice loads our text document: its plain-text export has the
// text, and its re-save reads back to the same text.
func TestWriteTextLibreOffice(t *testing.T) {
	d := testDocument(t)
	data := writeODT(t, d)
	txt := string(soffice.Convert(t, "report.odt", data, "txt:Text (encoded):UTF8"))
	for _, w := range []string{"Quarterly report", "Plain, bold, underlined", "code() and a link.", "A quote.", "First", "Bullet under second", "Two columns", "After break"} {
		if !strings.Contains(txt, w) {
			t.Errorf("LibreOffice text has no %q:\n%s", w, txt)
		}
	}
	re := readODT(t, soffice.Convert(t, "report.odt", data, "odt"))
	got, want := readODT(t, data), re
	normalize(got)
	normalize(want)
	if got.Text() != want.Text() {
		t.Errorf("LibreOffice re-save text differs:\n%s\n----\n%s", want.Text(), got.Text())
	}
	if math.Abs(want.PageSize.Width-d.PageSize.Width) > 0.5 || math.Abs(want.PageSize.Height-d.PageSize.Height) > 0.5 {
		t.Errorf("page after LibreOffice %v", want.PageSize)
	}
	// And it converts our file to Word.
	if dx := soffice.Convert(t, "report.odt", data, "docx"); len(dx) == 0 {
		t.Error("no docx from LibreOffice")
	}
}

// TestOpenDocumentSchema validates the written files with jing when
// JING (a jing command) and ODF_SCHEMA (the ODF 1.3 RELAX NG schema
// file) are set.
func TestOpenDocumentSchema(t *testing.T) {
	jing, schema := os.Getenv("JING"), os.Getenv("ODF_SCHEMA")
	if jing == "" || schema == "" {
		t.Skip("JING and ODF_SCHEMA not set")
	}
	for name, data := range map[string][]byte{"report.odt": writeODT(t, testDocument(t)), "table.ods": writeODS(t, testSheet())} {
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		var files []string
		for _, f := range z.File {
			if !strings.HasSuffix(f.Name, ".xml") || strings.HasPrefix(f.Name, "META-INF") {
				continue
			}
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			p := filepath.Join(dir, f.Name)
			os.WriteFile(p, b, 0o644)
			files = append(files, p)
		}
		out, err := exec.Command(jing, append([]string{schema}, files...)...).CombinedOutput()
		if err != nil {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
}

// TestSmokeFiles writes report.odt, table.ods and report.docx (the
// same document as Word) for the 0.3 smoke list with -smokedir=DIR.
func TestSmokeFiles(t *testing.T) {
	odt, ods := writeODT(t, testDocument(t)), writeODS(t, testSheet())
	var dx bytes.Buffer
	if err := testDocument(t).Write(&dx); err != nil {
		t.Fatal(err)
	}
	if *smokeDir == "" {
		t.Skip("-smokedir not set")
	}
	for name, data := range map[string][]byte{"report.odt": odt, "table.ods": ods, "report.docx": dx.Bytes()} {
		if err := os.WriteFile(filepath.Join(*smokeDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTextWriterSpaces(t *testing.T) {
	for in, want := range map[string]string{
		"a b":       "a b",
		" a":        `<text:s/>a`,
		"a  b":      `a <text:s/>b`,
		"a   ":      `a <text:s text:c="2"/>`,
		"a\tb\nc":   `a<text:tab/>b<text:line-break/>c`,
		"a \t b":    `a <text:tab/> b`,
		"x<&>\x01y": `x&lt;&amp;&gt;y`,
	} {
		var b strings.Builder
		tw := textWriter{b: &b, space: true}
		tw.text(in)
		if b.String() != want {
			t.Errorf("%q: %s, want %s", in, b.String(), want)
		}
	}
}

func TestXSDDouble(t *testing.T) {
	for s, want := range map[string]bool{"1": true, "-1.5": true, "+.5": true, "5.": true, "1e10": true, "1.5E-3": true, "-0": true,
		"": false, ".": false, "e5": false, "1e+": false, "0x10": false, "1_0": false, "Inf": false, "--1": false} {
		if xsdDouble(s) != want {
			t.Errorf("%q: %v", s, !want)
		}
	}
}

// Review cases: style names that clash with automatic ones, bold in a
// heading with its own style, CR LF, negative margins, notes numbered
// per class, one-sided image sizes, fonts with quotes.
func TestWriteTextEdges(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)
	d := &docx.Document{
		Section:   &docx.Section{Page: docx.PageSetup{Margins: docx.PageMargins{Top: -36, Bottom: -10, Left: 50, Right: 50}}},
		Footnotes: map[int][]docx.Block{1: {para("f1")}, 2: {para("f2")}},
		Endnotes:  map[int][]docx.Block{1: {para("e1")}},
		Blocks: []docx.Block{
			&docx.Paragraph{Style: "Normal", Align: "center", Runs: []docx.Run{{Text: "centred"}}},
			&docx.Paragraph{Style: "P1", Runs: []docx.Run{{Text: "named P1"}}},
			&docx.Paragraph{Heading: 1, Style: "Title", Runs: []docx.Run{{Text: "Bold title", Bold: true}, {Text: " plain"}}},
			&docx.Paragraph{Heading: 2, Runs: []docx.Run{{Text: "Bold heading", Bold: true}, {Text: " plain"}}},
			&docx.Paragraph{Runs: []docx.Run{{Text: "a\r\nb\rc"}, {Footnote: 1}, {Footnote: 2}, {Endnote: 1}}},
			&docx.Paragraph{Runs: []docx.Run{{Image: &docx.Image{Data: svg, ContentType: "image/svg+xml", Width: 300}}}},
			&docx.Paragraph{Runs: []docx.Run{{Text: "quoted font", Font: "O'Reilly \"Sans\""}}},
			&docx.Paragraph{Runs: []docx.Run{{Text: " 1 ", Field: "PAGE"}, {Text: "2", Field: "PAGE", TextBox: &docx.TextBox{Blocks: []docx.Block{para("boxed")}}}}},
		},
	}
	data := writeODT(t, d)
	got := readODT(t, data)
	ps := func(i int) *docx.Paragraph { return got.Blocks[i].(*docx.Paragraph) }
	if ps(0).Style != "Normal" || ps(0).Align != "center" || ps(1).Style != "P1" || ps(1).Align != "" {
		t.Errorf("styles: %q %q, %q %q", ps(0).Style, ps(0).Align, ps(1).Style, ps(1).Align)
	}
	if !ps(2).Runs[0].Bold || ps(2).Runs[1].Bold || !ps(3).Runs[0].Bold || ps(3).Runs[1].Bold {
		t.Errorf("bold: %+v %+v", ps(2).Runs, ps(3).Runs)
	}
	if ps(4).Runs[0].Text != "a\nb\nc" {
		t.Errorf("line breaks %q", ps(4).Runs[0].Text)
	}
	if img := ps(5).Runs[0].Image; img == nil || img.Width != 300 || img.Height != 300 {
		t.Errorf("image %+v", img)
	}
	c := content(t, data)
	for _, want := range []string{`<text:note-citation>1</text:note-citation><text:note-body><text:p text:style-name="Standard">e1`,
		`<text:page-number text:select-page="current"> 1 2</text:page-number>`, `svg:font-family="&quot;O&apos;Reilly Sans&quot;"`} {
		if !strings.Contains(c, want) {
			t.Errorf("content has no %s", want)
		}
	}
	if !strings.Contains(got.Text(), "boxed") {
		t.Error("text box in a field run lost")
	}
	z, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	for _, f := range z.File {
		if f.Name == "styles.xml" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			if strings.Contains(string(b), `"-`) {
				t.Error("negative length in styles.xml")
			}
			if !strings.Contains(string(b), `fo:margin-top="36pt"`) || !strings.Contains(string(b), `fo:margin-bottom="10pt"`) {
				t.Error("negative Word margins not kept as their size")
			}
		}
	}
	if got.Margins != 50 {
		t.Errorf("margins %v", got.Margins)
	}
}

// Whole-feature review cases: notes referred to more than once or by
// themselves, many style names, and section margins from Read.
func TestWriteTextNotesOnce(t *testing.T) {
	self := []docx.Block{&docx.Paragraph{Runs: []docx.Run{{Text: "loop"}, {Footnote: 1}, {Footnote: 1}}}}
	d := &docx.Document{
		Footnotes: map[int][]docx.Block{1: self},
		Blocks:    []docx.Block{&docx.Paragraph{Runs: []docx.Run{{Text: "a"}, {Footnote: 1}, {Text: "b"}, {Footnote: 1}}}},
	}
	c := content(t, writeODT(t, d))
	if strings.Count(c, "<text:note ") != 1 || strings.Count(c, "<text:note-ref ") != 3 {
		t.Errorf("notes:\n%s", c)
	}
	got := readODT(t, writeODT(t, d))
	if len(got.Footnotes) != 1 {
		t.Errorf("%d footnotes", len(got.Footnotes))
	}
}

func TestWriteTextManyStyles(t *testing.T) {
	var blocks []docx.Block
	for i := range 20000 {
		blocks = append(blocks, &docx.Paragraph{Style: "s" + strconv.Itoa(i), Runs: []docx.Run{{Text: "x"}}})
	}
	// Names that collide after encoding, and names of WriteText's own
	// styles used for other paragraphs.
	blocks = append(blocks, &docx.Paragraph{Style: "Heading 1"}, &docx.Paragraph{Style: "Standard"}, &docx.Paragraph{Style: "P7", Heading: 2},
		&docx.Paragraph{Style: "a b"}, &docx.Paragraph{Style: "a_20_b"}, &docx.Paragraph{Style: "a_20_b_2"})
	start := time.Now()
	got := readODT(t, writeODT(t, &docx.Document{Blocks: blocks}))
	if d := time.Since(start); d > testutil.Scale(20*time.Second) {
		t.Errorf("took %v", d)
	}
	n := len(got.Blocks)
	for i, want := range []string{"Heading 1", "Standard", "P7", "a b", "a_20_b", "a_20_b_2"} {
		if s := got.Blocks[n-6+i].(*docx.Paragraph).Style; s != want {
			t.Errorf("style %q, want %q", s, want)
		}
	}
	if h := got.Blocks[n-6].(*docx.Paragraph).Heading; h != 1 {
		t.Errorf("a Heading 1 paragraph reads as heading %d", h)
	}
	mixed := readODT(t, writeODT(t, &docx.Document{Blocks: []docx.Block{
		&docx.Paragraph{Style: "Heading 3", Heading: 2, Runs: []docx.Run{{Text: "h"}}},
		&docx.Paragraph{Style: "Heading 1", List: &docx.List{}, Runs: []docx.Run{{Text: "l"}}},
	}}))
	p0, p1 := mixed.Blocks[0].(*docx.Paragraph), mixed.Blocks[1].(*docx.Paragraph)
	if p0.Style != "Heading 3" || p0.Heading != 2 || p1.Style != "Heading 1" || p1.Heading != 1 || p1.List != nil {
		t.Errorf("heading styles: %+v %+v", p0, p1)
	}
	// A numbered heading is written in its list, so applications number
	// it.
	c := content(t, writeODT(t, &docx.Document{Blocks: []docx.Block{&docx.Paragraph{Heading: 1, List: &docx.List{Ordered: true}, Runs: []docx.Run{{Text: "h"}}}}}))
	if !strings.Contains(c, `<text:list-item><text:h`) {
		t.Errorf("numbered heading not in a list: %s", c)
	}
	styles := partOf(t, writeODT(t, &docx.Document{Blocks: blocks[len(blocks)-6:]}), "styles.xml")
	for _, dup := range []string{`style:display-name="Standard"`, `style:display-name="Heading 1" style:family="paragraph" style:parent-style-name="Standard" style:class`} {
		if strings.Contains(styles, dup) {
			t.Errorf("a second style shows %s", dup)
		}
	}
}

func TestWriteTextSectionMargins(t *testing.T) {
	// As Read gives it: Margins is the section's left margin.
	d := &docx.Document{PageSize: docx.PageSize{Width: 612, Height: 792}, Margins: 90,
		Section: &docx.Section{Page: docx.PageSetup{Size: docx.PageSize{Width: 612, Height: 792}, Margins: docx.PageMargins{Top: 72, Right: 60, Bottom: 54, Left: 90}}}}
	data := writeODT(t, d)
	z, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	for _, f := range z.File {
		if f.Name != "styles.xml" {
			continue
		}
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		if !strings.Contains(string(b), `fo:margin-top="72pt" fo:margin-right="60pt" fo:margin-bottom="54pt" fo:margin-left="90pt"`) {
			t.Errorf("page layout: %s", b)
		}
	}
	// Margins set to something else wins, as in Document.Write.
	d.Margins = 36
	if got := readODT(t, writeODT(t, d)); got.Margins != 36 {
		t.Errorf("margins %v", got.Margins)
	}
}

// Numbered headings resumed after body text keep their numbers in
// LibreOffice: 1, 1.1, 1.2, 2.
func TestWriteTextNumberingLibreOffice(t *testing.T) {
	h := func(level, depth int, text string) *docx.Paragraph {
		return &docx.Paragraph{Heading: level, List: &docx.List{Ordered: true, ID: 1, Level: depth}, Runs: []docx.Run{{Text: text}}}
	}
	d := &docx.Document{Blocks: []docx.Block{
		h(1, 0, "Intro"), para("body"), h(2, 1, "Scope"), para("body"), h(2, 1, "Terms"), h(1, 0, "Method"),
	}}
	// List 2: plain numbered items under a heading keep their own
	// numbers; list 3 starts at a deeper level.
	item := func(id, depth int, text string) *docx.Paragraph {
		return &docx.Paragraph{List: &docx.List{Ordered: true, ID: id, Level: depth}, Runs: []docx.Run{{Text: text}}}
	}
	d.Blocks = append(d.Blocks, &docx.Paragraph{Heading: 1, List: &docx.List{Ordered: true, ID: 2}, Runs: []docx.Run{{Text: "Plan"}}},
		item(2, 1, "first step"), item(2, 1, "second step"),
		&docx.Paragraph{Heading: 2, List: &docx.List{Ordered: true, ID: 3, Level: 1}, Runs: []docx.Run{{Text: "Deep start"}}},
		para("gap"), item(3, 0, "Top after deep"),
		// List 4 skips a heading level; list 5 skips an item level.
		&docx.Paragraph{Heading: 1, List: &docx.List{Ordered: true, ID: 4}, Runs: []docx.Run{{Text: "Part"}}},
		&docx.Paragraph{Heading: 3, List: &docx.List{Ordered: true, ID: 4, Level: 2}, Runs: []docx.Run{{Text: "Skipped"}}},
		item(5, 0, "A"), item(5, 2, "x"), item(5, 1, "y"))
	txt := string(soffice.Convert(t, "numbered.odt", writeODT(t, d), "txt:Text (encoded):UTF8"))
	// A list whose parent level never had a numbered item shows only
	// its own number.
	for _, want := range []string{"1. Intro", "1.1. Scope", "1.2. Terms", "2. Method", "1. Plan", "1. first step", "2. second step", "1.1. Deep start", "1. Top after deep", "1.1.1. Skipped", "1. y"} {
		if !strings.Contains(txt, want) {
			t.Errorf("LibreOffice text has no %q:\n%s", want, txt)
		}
	}
}
