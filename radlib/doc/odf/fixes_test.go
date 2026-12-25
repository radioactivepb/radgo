package odf

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/docx"
	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// flatSheet is a flat spreadsheet with the given font faces, automatic
// styles and table content.
func flatSheet(faces, styles, table string) []byte {
	return []byte(`<?xml version="1.0"?><office:document ` + xmlns + ` office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.spreadsheet">` +
		`<office:font-face-decls>` + faces + `</office:font-face-decls><office:automatic-styles>` + styles + `</office:automatic-styles>` +
		`<office:body><office:spreadsheet><table:table table:name="S">` + table + `</table:table></office:spreadsheet></office:body></office:document>`)
}

// Style and font names have no length limit and compress to nothing, so
// no work may be done on one for each cell, repeated cell or child
// style. Each part of this takes many times the limit when it is.
func TestLongStyleNames(t *testing.T) {
	long := func(c string) string { return strings.Repeat(c, 4<<20) }
	rep := func(attrs string) string {
		return `<table:table-cell ` + attrs + ` table:number-columns-repeated="32000" office:value-type="string"><text:p>x</text:p></table:table-cell>`
	}
	const children = 20000
	var styles, cells strings.Builder
	// A parent whose own parent has a long name, and whose font has a
	// long one.
	styles.WriteString(`<style:style style:name="p" style:family="table-cell" style:parent-style-name="` + long("P") + `"><style:text-properties style:font-name="f" fo:font-style="italic"/></style:style>`)
	for i := range children {
		fmt.Fprintf(&styles, `<style:style style:name="c%d" style:family="table-cell" style:parent-style-name="p"/>`, i)
		fmt.Fprintf(&cells, `<table:table-cell table:style-name="c%d" office:value-type="string"><text:p>x</text:p></table:table-cell>`, i)
		if i%1000 == 999 {
			cells.WriteString(`</table:table-row><table:table-row>`)
		}
	}
	data := flatSheet(`<style:font-face style:name="f" svg:font-family="`+long("F")+`"/>`, styles.String(),
		`<table:table-column table:number-columns-repeated="32000" table:default-cell-style-name="`+long("C")+`"/>`+
			`<table:table-row>`+rep("")+`</table:table-row>`+
			`<table:table-row table:default-cell-style-name="`+long("R")+`">`+rep("")+`</table:table-row>`+
			`<table:table-row>`+rep(`table:style-name="`+long("N")+`"`)+`</table:table-row>`+
			`<table:table-row>`+cells.String()+`</table:table-row>`)
	start := time.Now()
	ss := readODS(t, data)
	if d := time.Since(start); d > testutil.Scale(15*time.Second) {
		t.Errorf("reading took %v", d)
	}
	rows := ss.Sheets[0].Rows
	last := rows[len(rows)-2]
	if got, want := last[len(last)-1].Style, (&CellStyle{Italic: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("inherited style %+.80v, want %+v", got, want)
	}
}

// A font name too long to be one is dropped, not carried to every cell,
// where writing would hash it each time.
func TestLongFontName(t *testing.T) {
	long := strings.Repeat("A", maxFontNameScan+1)
	ok := strings.Repeat("B", maxFontNameScan)
	cell := func(style string) string {
		return `<table:table-cell table:style-name="` + style + `" office:value-type="string"><text:p>x</text:p></table:table-cell>`
	}
	data := flatSheet(``,
		`<style:style style:name="a" style:family="table-cell"><style:text-properties fo:font-family="`+long+`" fo:font-weight="bold"/></style:style>`+
			`<style:style style:name="b" style:family="table-cell"><style:text-properties fo:font-family="'`+ok+`', serif"/></style:style>`,
		`<table:table-row>`+cell("a")+cell("b")+`</table:table-row>`)
	row := readODS(t, data).Sheets[0].Rows[0]
	if s := row[0].Style; s == nil || s.Font != "" || !s.Bold {
		t.Errorf("long font: %+v", s)
	}
	if s := row[1].Style; s == nil || s.Font != ok {
		t.Errorf("longest font: %+v", s)
	}
}

// The height of a header includes its spacing to the text, as
// LibreOffice writes it and lays it out.
func TestReadHeaderSpacing(t *testing.T) {
	for _, c := range []struct {
		props string
		top   float64 // from a margin of 72pt to the header
	}{
		{`fo:min-height="1in" fo:margin-%s="0.5in"`, 144},
		{`svg:height="1in" fo:margin-%s="0.5in"`, 144},
		{`svg:height="0.5in" fo:margin-%s="1in"`, 108},
		{`fo:min-height="0in" fo:margin-%s="0.5in"`, 108},
		{`fo:min-height="1in" fo:margin-%s="0in"`, 144},
	} {
		src := `<?xml version="1.0"?><office:document ` + xmlns + ` office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.text">` +
			`<office:automatic-styles><style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="8.5in" fo:page-height="11in" fo:margin="1in"/>` +
			`<style:header-style><style:header-footer-properties ` + fmt.Sprintf(c.props, "bottom") + `/></style:header-style>` +
			`<style:footer-style><style:header-footer-properties ` + fmt.Sprintf(c.props, "top") + `/></style:footer-style></style:page-layout></office:automatic-styles>` +
			`<office:master-styles><style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header><text:p>H</text:p></style:header><style:footer><text:p>F</text:p></style:footer></style:master-page></office:master-styles>` +
			`<office:body><office:text><text:p>Body</text:p></office:text></office:body></office:document>`
		p := readODT(t, []byte(src)).Section.Page
		if p.Header != 72 || p.Footer != 72 || p.Margins.Top != c.top || p.Margins.Bottom != c.top {
			t.Errorf("%s: header %v, footer %v, margins %+v, want 72, 72 and %v", c.props, p.Header, p.Footer, p.Margins, c.top)
		}
	}
}

// A flat file keeps the types of its pictures, which their data alone
// does not tell.
func TestWriteFlatPictureTypes(t *testing.T) {
	types := []string{"image/x-emf", "image/x-wmf", "image/bmp", "image/tiff", "image/svg+xml"}
	d := &docx.Document{}
	for i, ct := range types {
		data := []byte(strings.Repeat(" ", 600) + fmt.Sprint("<svg/>", i))
		d.Add(&docx.Paragraph{Runs: []docx.Run{{Image: &docx.Image{Data: data, ContentType: ct, Width: 10, Height: 10}}}})
	}
	var b bytes.Buffer
	if err := WriteFlatText(&b, d); err != nil {
		t.Fatal(err)
	}
	got := readODT(t, b.Bytes())
	for i, want := range types {
		if ct := got.Blocks[i].(*docx.Paragraph).Runs[0].Image.ContentType; ct != want {
			t.Errorf("%s read back as %s", want, ct)
		}
	}
}

// A line on one side of a cell stays on that side.
func TestCellBorderSides(t *testing.T) {
	cell := func(style string) string {
		return `<table:table-cell table:style-name="` + style + `" office:value-type="string"><text:p>x</text:p></table:table-cell>`
	}
	st := func(name, parent, attrs string) string {
		return `<style:style style:name="` + name + `" style:family="table-cell" style:parent-style-name="` + parent + `"><style:table-cell-properties ` + attrs + `/></style:style>`
	}
	data := flatSheet(``,
		st("bottom", "", `fo:border-bottom="2pt solid #000000" fo:border-top="none"`)+
			st("box", "", `fo:border="1pt solid #112233"`)+
			st("open", "box", `fo:border-top="none"`)+
			st("two", "box", `fo:border-left="1pt solid #ff0000" fo:border="1pt solid #0000ff"`)+
			st("same", "", `fo:border-top="1pt solid #000000" fo:border-right="1pt solid #000000" fo:border-bottom="1pt solid #000000" fo:border-left="1pt solid #000000"`)+
			st("none", "box", `fo:border="none"`),
		`<table:table-row>`+cell("bottom")+cell("box")+cell("open")+cell("two")+cell("same")+cell("none")+`</table:table-row>`)
	want := []*CellStyle{
		{BorderBottom: "000000"},
		{Border: "112233"},
		{BorderRight: "112233", BorderBottom: "112233", BorderLeft: "112233"},
		{BorderTop: "0000FF", BorderRight: "0000FF", BorderBottom: "0000FF", BorderLeft: "FF0000"},
		{Border: "000000"},
		nil,
	}
	check := func(what string, s *Spreadsheet) {
		t.Helper()
		for i, w := range want {
			if g := s.Sheets[0].Rows[0][i].Style; !reflect.DeepEqual(g, w) {
				t.Errorf("%s: cell %d %+v, want %+v", what, i, g, w)
			}
		}
	}
	got := readODS(t, data)
	check("read", got)
	written := writeODS(t, got)
	check("written", readODS(t, written))
	c := content(t, written)
	if !strings.Contains(c, `<style:table-cell-properties fo:border-bottom="0.75pt solid #000000"/>`) {
		t.Errorf("content %s", c)
	}
	// A side of its own goes over Border.
	over := &CellStyle{Border: "000000", BorderTop: "FF0000"}
	s := &Spreadsheet{Sheets: []*Sheet{{Name: "S", Rows: [][]Cell{{{Type: "string", Text: "x", Style: over}}}}}}
	w := &CellStyle{BorderTop: "FF0000", BorderRight: "000000", BorderBottom: "000000", BorderLeft: "000000"}
	if g := readODS(t, writeODS(t, s)).Sheets[0].Rows[0][0].Style; !reflect.DeepEqual(g, w) {
		t.Errorf("override: %+v", g)
	}
	over.BorderLeft = "red"
	if err := s.Write(io.Discard); err == nil {
		t.Error("a side that is not a colour written")
	}
}

// A flat file over a reader's limit is written, being a good file, and the
// reader says which limit to raise. Only the pictures written are limited.
func TestWriteFlatTooLarge(t *testing.T) {
	pic := &docx.Image{Data: make([]byte, 10<<10), ContentType: "image/png", Width: 10, Height: 10}
	doc := func(pictures int) *docx.Document {
		d := &docx.Document{}
		for range pictures {
			d.Add(&docx.Paragraph{Runs: []docx.Run{{Image: pic}}})
		}
		return d
	}
	var b bytes.Buffer
	if err := WriteFlatText(&b, doc(5)); err != nil {
		t.Fatal(err)
	}
	data := bytes.NewReader(b.Bytes())
	_, err := ReadText(data, data.Size(), &Options{MaxPartSize: 64 << 10})
	if !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrFormat) ||
		!strings.Contains(err.Error(), "MaxPartSize (65536)") || strings.Contains(err.Error(), "not a valid") {
		t.Errorf("reading past the limit: %v", err)
	}
	if _, err := ReadText(data, data.Size(), &Options{MaxPartSize: data.Size()}); err != nil {
		t.Errorf("reading with a larger limit: %v", err)
	}
	defer func(n int) { maxInline = n }(maxInline)
	maxInline = 40 << 10
	b.Reset()
	if err := WriteFlatText(&b, doc(5)); !errors.Is(err, ErrTooLarge) || b.Len() != 0 {
		t.Errorf("pictures: %d bytes, %v", b.Len(), err)
	}
	if err := WriteFlatText(io.Discard, doc(4)); err != nil {
		t.Errorf("pictures at the limit: %v", err)
	}
	// The zip form holds the picture once.
	writeODT(t, doc(5))
}

// LibreOffice states a type of its own for BMP in flat files; docx would
// take it for PNG.
func TestReadFlatBMPType(t *testing.T) {
	d := &docx.Document{}
	d.Add(&docx.Paragraph{Runs: []docx.Run{{Image: &docx.Image{Data: []byte("BM0000"), ContentType: "image/x-MS-bmp", Width: 10, Height: 10}}}})
	var b bytes.Buffer
	if err := WriteFlatText(&b, d); err != nil {
		t.Fatal(err)
	}
	for _, opt := range []*Options{nil, {NoImages: true}} {
		got, err := ReadText(bytes.NewReader(b.Bytes()), int64(b.Len()), opt)
		if err != nil {
			t.Fatal(err)
		}
		if ct := got.Blocks[0].(*docx.Paragraph).Runs[0].Image.ContentType; ct != "image/bmp" {
			t.Errorf("%+v: type %q", opt, ct)
		}
	}
}

// sameNames is a document whose pictures share a name, in the text, a
// comment and the header.
func sameNames(t testing.TB) *docx.Document {
	pic := func(name string) *docx.Paragraph {
		return &docx.Paragraph{Runs: []docx.Run{{Image: &docx.Image{Name: name, Data: testPNG(t), ContentType: "image/png", Width: 20, Height: 20}}}}
	}
	d := &docx.Document{
		Comments: map[int]*docx.Comment{1: {Author: "a", Blocks: []docx.Block{pic("Picture 1")}}},
		Section:  &docx.Section{Header: docx.HeaderFooter{Default: []docx.Block{pic("Picture 1")}}},
	}
	body := pic("Picture 1")
	body.Runs = append([]docx.Run{{CommentStart: 1}, {Text: "a"}}, append(body.Runs, docx.Run{CommentEnd: 1})...)
	d.Add(body, pic("Picture 1 2"), pic("Image6"), pic(""), pic("Picture 1"))
	return d
}

// Pictures of one name get names of their own: LibreOffice can otherwise
// drop one.
func TestWritePictureNames(t *testing.T) {
	data := writeODT(t, sameNames(t))
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`draw:name="([^"]*)"`).FindAllStringSubmatch(content(t, data)+partOf(t, data, "styles.xml"), -1) {
		if seen[m[1]] {
			t.Errorf("two pictures named %q", m[1])
		}
		seen[m[1]] = true
	}
	if len(seen) != 7 || !seen["Picture 1"] {
		t.Errorf("names %v", seen)
	}
}

func TestPictureNamesLibreOffice(t *testing.T) {
	got := readODT(t, soffice.Convert(t, "names.odt", writeODT(t, sameNames(t)), "odt"))
	n := 0
	for _, r := range got.Blocks[0].(*docx.Paragraph).Runs {
		if r.Image != nil {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d pictures in the commented paragraph after LibreOffice", n)
	}
}

// A string cell with Text and no Value has its text as its value.
func TestWriteStringWithoutValue(t *testing.T) {
	data := writeODS(t, &Spreadsheet{Sheets: []*Sheet{{Name: "S", Rows: [][]Cell{{{Type: "string", Text: "x"}}}}}})
	if c := content(t, data); strings.Contains(c, "office:string-value") {
		t.Errorf("content %s", c)
	}
	if got := readODS(t, data).Sheets[0].Rows[0][0]; got.Value != "x" || got.Text != "x" {
		t.Errorf("cell %+v", got)
	}
}

// A style's text properties and a list style's levels are parsed once, not
// for each paragraph: one long attribute, or many, compress to nothing.
func TestLongTextStyles(t *testing.T) {
	const n = 1 << 20
	var attrs strings.Builder
	for i := range 50000 {
		fmt.Fprintf(&attrs, ` a%d=""`, i)
	}
	styles := `<style:style style:name="p" style:family="paragraph" style:list-style-name="L"><style:text-properties fo:font-weight="bold" style:text-position="` + strings.Repeat("a ", n) + `"/></style:style>` +
		`<style:style style:name="s" style:family="text"><style:text-properties fo:font-style="italic" fo:font-family="` + strings.Repeat("'", n) + `"` + attrs.String() + `/></style:style>` +
		`<text:list-style style:name="L">` + strings.Repeat(`<text:list-level-style-bullet text:level="9"/>`, 50000) +
		`<text:list-level-style-number text:level="1" style:num-format="1" text:start-value="4"/></text:list-style>`
	const items = 5000
	body := `<text:list>` + strings.Repeat(`<text:list-item><text:p text:style-name="p"><text:span text:style-name="s">x</text:span></text:p></text:list-item>`, items) + `</text:list>`
	data := []byte(`<office:document ` + xmlns + ` office:mimetype="application/vnd.oasis.opendocument.text"><office:automatic-styles>` + styles +
		`</office:automatic-styles><office:body><office:text>` + body + `</office:text></office:body></office:document>`)
	start := time.Now()
	d := readODT(t, data)
	// Parsing them each time takes over a minute.
	if took := time.Since(start); took > testutil.Scale(15*time.Second) {
		t.Errorf("reading took %v", took)
	}
	if len(d.Blocks) != items {
		t.Fatalf("%d blocks", len(d.Blocks))
	}
	p := d.Blocks[items-1].(*docx.Paragraph)
	if r := p.Runs[0]; !r.Bold || !r.Italic || r.Superscript || p.List == nil || !p.List.Ordered || p.List.Start != 4 {
		t.Errorf("%+v, list %+v", r, p.List)
	}
}

// A comment whose end was deleted with change tracking still ends: Word
// shows no comment without an end.
func TestReadCommentEndDeleted(t *testing.T) {
	d, err := mfRead(t, mfODT(t, "", `<text:tracked-changes><text:changed-region text:id="c"><text:deletion><text:p>x<office:annotation-end office:name="A"/></text:p></text:deletion></text:changed-region></text:tracked-changes>`+
		`<text:p>a<office:annotation office:name="A"><text:p>note</text:p></office:annotation>b<text:change text:change-id="c"/></text:p>`, nil))
	if err != nil {
		t.Fatal(err)
	}
	ends := 0
	for _, r := range d.Blocks[0].(*docx.Paragraph).Runs {
		if r.CommentEnd == 1 {
			ends++
		}
	}
	if len(d.Comments) != 1 || ends != 1 {
		t.Errorf("%d comments, %d ends", len(d.Comments), ends)
	}
}
