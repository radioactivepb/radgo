package odf

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

func styledSheet() *Spreadsheet {
	head := &CellStyle{Bold: true, Color: "FFFFFF", Fill: "1F4E79", Align: "center", VAlign: "middle", Border: "000000"}
	money := &CellStyle{Italic: true, Font: "Liberation Serif", Size: 14, Color: "C00000"}
	wrap := &CellStyle{Underline: true, Strike: true, Wrap: true, VAlign: "top", Align: "right"}
	return &Spreadsheet{Sheets: []*Sheet{{Name: "Styled", Rows: [][]Cell{
		{{Type: "string", Text: "Item", Style: head}, {Type: "string", Text: "Cost", Style: head}, {Style: &CellStyle{Fill: "FFFF00"}}},
		{{Type: "string", Text: "Rent", Style: wrap}, {Type: "currency", Value: "1200.5", Currency: "USD", Style: money}},
		{{Type: "string", Text: "Plain", Style: &CellStyle{}}, {Type: "currency", Value: "7", Currency: "USD"}},
		{{Type: "string", Text: "Just", Style: &CellStyle{Align: "justify", VAlign: "bottom"}}, {Type: "date", Value: "2024-03-01", Style: head}},
		{{Type: "string", Text: "Total", Style: &CellStyle{BorderTop: "000000", BorderBottom: "000000"}}, {Type: "float", Value: "9", Style: &CellStyle{BorderTop: "FF0000", BorderLeft: "0000FF"}}},
	}}}}
}

// wantStyles checks the looks of styledSheet's cells with content.
func wantStyles(t *testing.T, got *Spreadsheet) {
	t.Helper()
	want := styledSheet().Sheets[0].Rows
	want[2][0].Style = nil
	rows := got.Sheets[0].Rows
	for r, row := range want {
		for c, w := range row {
			if w.Type == "" {
				continue
			}
			if r >= len(rows) || c >= len(rows[r]) {
				t.Fatalf("no cell %d,%d", r, c)
			}
			if g := rows[r][c].Style; !reflect.DeepEqual(g, w.Style) {
				t.Errorf("cell %d,%d style %+v, want %+v", r, c, g, w.Style)
			}
		}
	}
}

func TestCellStyles(t *testing.T) {
	data := writeODS(t, styledSheet())
	keep(t, "styled.ods", data)
	got := readODS(t, data)
	wantStyles(t, got)
	rows := got.Sheets[0].Rows
	if rows[0][0].Style != rows[0][1].Style {
		t.Error("equal looks are not shared")
	}
	// The cell with a fill and nothing in it is read back too.
	if len(rows[0]) != 3 || rows[0][2].Style == nil || rows[0][2] != (Cell{Style: rows[0][2].Style}) {
		t.Errorf("row %+v", rows[0])
	}
	c := content(t, data)
	wellFormed(t, []byte(c))
	if !strings.Contains(c, `fo:background-color="#ffff00"`) || strings.Count(c, `fo:background-color="#1f4e79"`) != 2 {
		t.Errorf("content %s", c)
	}
	// And again, from what was read.
	wantStyles(t, readODS(t, writeODS(t, got)))
	var flat bytes.Buffer
	if err := styledSheet().WriteFlat(&flat); err != nil {
		t.Fatal(err)
	}
	wantStyles(t, readODS(t, flat.Bytes()))
}

func TestCellStyleErrors(t *testing.T) {
	for _, s := range []CellStyle{
		{Color: "red"}, {Fill: "#FF0000"}, {Border: "FF00"}, {Align: "start"}, {VAlign: "center"},
		{Size: -1}, {Size: 1e9}, {Font: `a"b`}, {Font: "it's"},
	} {
		ss := &Spreadsheet{Sheets: []*Sheet{{Name: "S", Rows: [][]Cell{{{Type: "string", Text: "x", Style: &s}}}}}}
		if err := ss.Write(new(bytes.Buffer)); err == nil {
			t.Errorf("%+v written", s)
		}
	}
	s := &CellStyle{Font: `<a & b>`}
	ss := &Spreadsheet{Sheets: []*Sheet{{Name: "S", Rows: [][]Cell{{{Type: "string", Text: "x", Style: s}}}}}}
	data := writeODS(t, ss)
	wellFormed(t, []byte(content(t, data)))
	if got := readODS(t, data).Sheets[0].Rows[0][0].Style; got == nil || got.Font != s.Font {
		t.Errorf("font %+v", got)
	}
}

// Looks come through parent styles, and the column's and row's defaults.
func TestReadCellStyleDefaults(t *testing.T) {
	src := `<?xml version="1.0"?><office:document ` + xmlns + ` office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.spreadsheet">` +
		`<office:font-face-decls><style:font-face style:name="F" svg:font-family="'Some Font'"/></office:font-face-decls>` +
		`<office:styles><style:default-style style:family="table-cell"><style:text-properties fo:font-size="10pt"/></style:default-style>` +
		`<style:style style:name="Default" style:family="table-cell"><style:text-properties fo:font-weight="bold"/></style:style>` +
		`<style:style style:name="Base" style:family="table-cell" style:parent-style-name="Default"><style:table-cell-properties fo:background-color="#00ff00" fo:border-bottom="1pt solid #112233"/><style:text-properties style:font-name="F" fo:font-style="italic"/></style:style>` +
		`</office:styles><office:automatic-styles>` +
		`<style:style style:name="a" style:family="table-cell" style:parent-style-name="Base"><style:table-cell-properties fo:background-color="transparent" style:text-align-source="value-type"/><style:paragraph-properties fo:text-align="center"/></style:style>` +
		`<style:style style:name="b" style:family="table-cell" style:parent-style-name="Default"><style:text-properties fo:font-weight="700"/></style:style>` +
		`<style:style style:name="loop" style:family="table-cell" style:parent-style-name="loop"/>` +
		`</office:automatic-styles><office:body><office:spreadsheet><table:table table:name="S">` +
		`<table:table-column-group><table:table-column table:default-cell-style-name="Base"/></table:table-column-group>` +
		`<table:table-column table:number-columns-repeated="2" table:default-cell-style-name="b"/>` +
		`<table:table-column table:number-columns-repeated="9223372036854775807" table:default-cell-style-name="loop"/>` +
		`<table:table-row>` + strings.Repeat(`<table:table-cell table:number-columns-repeated="2" office:value-type="string"><text:p>x</text:p></table:table-cell>`, 2) +
		`<table:table-cell table:style-name="a" office:value-type="string"><text:p>y</text:p></table:table-cell></table:table-row>` +
		`<table:table-row table:default-cell-style-name="b"><table:table-cell office:value-type="string"><text:p>z</text:p></table:table-cell></table:table-row>` +
		`</table:table></office:spreadsheet></office:body></office:document>`
	rows := readODS(t, []byte(src)).Sheets[0].Rows
	base := &CellStyle{Italic: true, Font: "Some Font", Fill: "00FF00", BorderBottom: "112233"}
	bold := &CellStyle{Bold: true}
	clear := &CellStyle{Italic: true, Font: "Some Font", BorderBottom: "112233"}
	for i, want := range []*CellStyle{base, bold, bold, nil, clear} {
		if got := rows[0][i].Style; !reflect.DeepEqual(got, want) {
			t.Errorf("cell %d: %+v, want %+v", i, got, want)
		}
	}
	if got := rows[1][0].Style; !reflect.DeepEqual(got, bold) {
		t.Errorf("row default: %+v", got)
	}
}

// A font family list gives its first name, which can be written again.
func TestFirstFamily(t *testing.T) {
	for in, want := range map[string]string{
		"Arial": "Arial", "'Times New Roman', serif": "Times New Roman", `"A, B"`: "A, B",
		"a, b": "a", " it's ": "its", "": "", "'": "",
	} {
		if got := firstFamily(in); got != want {
			t.Errorf("firstFamily(%q) = %q, want %q", in, got, want)
		}
	}
}

// LibreOffice keeps the looks.
func TestCellStylesLibreOffice(t *testing.T) {
	re := soffice.Convert(t, "styled.ods", writeODS(t, styledSheet()), "ods")
	keep(t, "styled-lo.ods", re)
	wantStyles(t, readODS(t, re))
}
