package odf

import (
	"bytes"
	"errors"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

// Issue #503: a coloured cell without content was written but not read
// back, so reading, changing and writing a spreadsheet dropped its colour.
func TestEmptyCellColourSurvivesRewrite(t *testing.T) {
	src := flatStyled(`<table:table-column table:number-columns-repeated="3"/>`,
		`<table:table-row><table:table-cell table:style-name="red"/>`+textCell+`<table:table-cell table:style-name="blue"/></table:table-row>`+
			`<table:table-row><table:table-cell table:style-name="green"/></table:table-row>`)
	ss := readODS(t, src)
	ss.Sheets[0].Rows[0][1] = Cell{Type: "string", Text: "changed"}
	c := content(t, writeODS(t, ss))
	for _, colour := range []string{"#ff0000", "#00ff00", "#0000ff"} {
		if !strings.Contains(c, `fo:background-color="`+colour+`"`) {
			t.Errorf("%s was dropped: %s", colour, c)
		}
	}
}

const textCell = `<table:table-cell office:value-type="string"><text:p>x</text:p></table:table-cell>`

// flatStyled returns a flat spreadsheet of one sheet with cell styles red,
// green and blue, which fill the cell with their colour.
func flatStyled(columns, rows string) []byte {
	style := func(name, colour string) string {
		return `<style:style style:name="` + name + `" style:family="table-cell"><style:table-cell-properties fo:background-color="` + colour + `"/></style:style>`
	}
	return []byte(`<?xml version="1.0"?><office:document ` + xmlns + ` office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.spreadsheet">` +
		`<office:automatic-styles>` + style("red", "#ff0000") + style("green", "#00ff00") + style("blue", "#0000ff") +
		`</office:automatic-styles><office:body><office:spreadsheet><table:table table:name="S">` +
		columns + rows + `</table:table></office:spreadsheet></office:body></office:document>`)
}

// blanks are n cells without content of a style, "" for none.
func blanks(style string, n int) string {
	if style != "" {
		style = ` table:style-name="` + style + `"`
	}
	return `<table:table-cell` + style + ` table:number-columns-repeated="` + strconv.Itoa(n) + `"/>`
}

// xmlRows is a row element that stands for n rows.
func xmlRows(n int, cells ...string) string {
	return `<table:table-row table:number-rows-repeated="` + strconv.Itoa(n) + `">` + strings.Join(cells, "") + `</table:table-row>`
}

func xmlColumns(n int, style string) string {
	return `<table:table-column table:number-columns-repeated="` + strconv.Itoa(n) + `" table:default-cell-style-name="` + style + `"/>`
}

// picture draws a sheet's Rows, a letter a cell: x for content, r, g or b
// for an empty cell of that colour and . for a plain one.
func picture(sh *Sheet) []string {
	var out []string
	for _, row := range sh.Rows {
		var b strings.Builder
		for _, c := range row {
			switch {
			case c.Type != "":
				b.WriteByte('x')
			case c.Style == nil:
				b.WriteByte('.')
			default:
				b.WriteByte(map[string]byte{"FF0000": 'r', "00FF00": 'g', "0000FF": 'b'}[c.Style.Fill])
			}
		}
		out = append(out, b.String())
	}
	return out
}

func TestReadEmptyLooks(t *testing.T) {
	const all, down = maxSheetCols, maxSheetRows
	x := textCell
	filler := func(n int) string { return xmlRows(n, blanks("", all)) }
	for name, tc := range map[string]struct {
		columns, rows string
		want          []string
	}{
		"before, between and after content": {"",
			xmlRows(1, blanks("red", 1), x, blanks("blue", 1), blanks("", 1), blanks("green", 1), blanks("", 4)) +
				xmlRows(2, blanks("red", 2)) + xmlRows(1) + xmlRows(1, blanks("blue", 1)) + filler(down-5),
			[]string{"rxb.g", "rr", "rr", "", "b"}},
		"a column's default": {xmlColumns(1, "") + xmlColumns(1, "red") + xmlColumns(2, ""),
			xmlRows(1, blanks("", 3), x) + xmlRows(1, x, x) + xmlRows(1, blanks("", 4)),
			[]string{".r.x", "xx", ".r"}},
		// A row's default wins over the column's, and the cell's own
		// style over both, also when it is plain.
		"a row's default": {xmlColumns(4, "red"),
			`<table:table-row table:default-cell-style-name="green">` + blanks("", 2) + blanks("blue", 2) + `</table:table-row>` +
				xmlRows(1, blanks("Default", 2), blanks("", 2)),
			[]string{"ggbb", "..rr"}},
		// Fills to the edge stop where the rest of the sheet does.
		"whole rows": {"",
			xmlRows(1, x, blanks("", 1), x, blanks("", all-3)) + xmlRows(1, blanks("red", all)) +
				xmlRows(1, x, blanks("green", all-1)) + xmlRows(1, blanks("blue", all)) + filler(down-4),
			[]string{"x.x", "rrr", "xgg", "bbb"}},
		"a whole column": {xmlColumns(1, "") + xmlColumns(1, "red") + xmlColumns(all-2, ""),
			xmlRows(2, x, blanks("", all-1)) + filler(down-3) + filler(1),
			[]string{"xr", "xr"}},
		"a whole sheet": {xmlColumns(all, "red"),
			xmlRows(1, x, blanks("", all-1)) + filler(1) + xmlRows(1, blanks("", 2), x, blanks("", all-3)) + filler(down-3),
			[]string{"xrr", "rrr", "rrx"}},
		"a whole sheet and nothing": {xmlColumns(all, "red"), filler(down), nil},
		"a whole row and nothing":   {"", xmlRows(1, blanks("red", all)), nil},
		// A whole row is coloured to the width of the other looks too.
		"a coloured block and a row": {"",
			xmlRows(1, blanks("blue", 3)) + xmlRows(1, blanks("red", all)),
			[]string{"bbb", "rrr"}},
		// Column 1,023 is not yet the edge.
		"short of the column edge": {"", xmlRows(1, x, blanks("red", edgeCol-2)),
			[]string{"x" + strings.Repeat("r", edgeCol-2)}},
		"at the column edge": {"", xmlRows(1, x, blanks("red", edgeCol-1)), []string{"x"}},
		// One colour to the edge is one fill, however it is split.
		"a column fill in pieces": {"",
			xmlRows(1, x) + xmlRows(10, blanks("red", 1)) + xmlRows(down-11, blanks("red", 1)),
			[]string{"x"}},
		"beyond the grid": {"",
			xmlRows(1, x, blanks("red", math.MaxInt), blanks("blue", math.MaxInt)) +
				xmlRows(math.MaxInt, blanks("green", 1)) + xmlRows(math.MaxInt, blanks("red", 1)),
			[]string{"x"}},
	} {
		sh := readODS(t, flatStyled(tc.columns, tc.rows)).Sheets[0]
		if got := picture(sh); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
		// Writing and reading again gives the same, in little space.
		data := writeODS(t, &Spreadsheet{Sheets: []*Sheet{sh}})
		if len(data) > 8<<10 {
			t.Errorf("%s: written %d bytes", name, len(data))
		}
		wellFormed(t, []byte(content(t, data)))
		if got := readODS(t, data).Sheets[0]; !reflect.DeepEqual(got, sh) {
			t.Errorf("%s: read again %q, was %q", name, picture(got), picture(sh))
		}
	}
}

// Row 65,535 is not yet the edge.
func TestReadEmptyLooksRowEdge(t *testing.T) {
	for n, want := range map[int]int{edgeRow - 2: edgeRow - 1, edgeRow - 1: 1} {
		sh := readODS(t, flatStyled("", xmlRows(1, textCell)+xmlRows(n, blanks("red", 1)))).Sheets[0]
		if len(sh.Rows) != want {
			t.Errorf("%d coloured rows: %d rows, want %d", n, len(sh.Rows), want)
		}
		if got := readODS(t, writeODS(t, &Spreadsheet{Sheets: []*Sheet{sh}})).Sheets[0]; !reflect.DeepEqual(got, sh) {
			t.Errorf("%d coloured rows: read again %d rows", n, len(got.Rows))
		}
	}
}

// Looks never make a spreadsheet too large: they get what the content
// leaves, counted as Write counts.
func TestEmptyLooksMaxCells(t *testing.T) {
	data := flatStyled(xmlColumns(1, "")+xmlColumns(3, "blue"),
		xmlRows(3, blanks("red", 1), textCell, blanks("", 2))+xmlRows(2, blanks("", 4))+
			xmlRows(1, textCell)+xmlRows(4, blanks("green", 9))+xmlRows(2, blanks("", 3)))
	full := readODS(t, data).Sheets[0]
	want := []string{"rxbb", "rxbb", "rxbb", ".bbb", ".bbb", "x", "ggggggggg", "ggggggggg", "ggggggggg", "ggggggggg", ".bb", ".bb"}
	if got := picture(full); !slices.Equal(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
	// What the content needs: three rows of two cells, two empty rows and
	// one cell, and the two row elements' cells while they are read.
	const contentCells = 12
	for max := range 80 {
		ss, err := readSpreadsheet(bytes.NewReader(data), int64(len(data)), nil, max)
		if max < contentCells {
			if !errors.Is(err, ErrTooLarge) {
				t.Fatalf("max %d: %v", max, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("max %d: %v", max, err)
		}
		sh := ss.Sheets[0]
		cells := 0
		for i, r := range sh.Rows {
			cells += len(r)
			if len(r) == 0 {
				cells++
			}
			for j, c := range r {
				if c != (Cell{}) && !reflect.DeepEqual(c, full.Rows[i][j]) {
					t.Fatalf("max %d cell %d,%d: %+v", max, j, i, c)
				}
			}
		}
		if cells > max {
			t.Errorf("max %d: %d cells %q", max, cells, picture(sh))
		}
		if len(sh.Rows) < 6 || sh.Rows[5][0].Type != "string" || sh.Rows[0][0].Style == nil {
			t.Errorf("max %d: %q", max, picture(sh))
		}
	}
}

// A small file can cross thousands of column defaults with thousands of
// row elements. What is recorded of them is bounded.
func TestEmptyLooksWork(t *testing.T) {
	columns := strings.Repeat(xmlColumns(1, "red")+xmlColumns(1, "blue"), maxSheetCols/2)
	data := flatStyled(columns, strings.Repeat(xmlRows(1, blanks("", maxSheetCols))+xmlRows(1, textCell), 2000))
	const max = 1 << 16
	ss, err := readSpreadsheet(bytes.NewReader(data), int64(len(data)), nil, max)
	if err != nil {
		t.Fatal(err)
	}
	cells := 0
	for _, r := range ss.Sheets[0].Rows {
		cells += len(r)
	}
	if len(ss.Sheets[0].Rows) != 4000 || cells > max {
		t.Errorf("%d rows, %d cells", len(ss.Sheets[0].Rows), cells)
	}
	work := 100
	e := emptyLooks{columns: []lookRun{{0, 1, &CellStyle{}}, {1, 2, &CellStyle{}}}, work: &work}
	for range 1000 {
		e.blank(0, 2, false, nil)
		e.endRow(1, true)
	}
	if work != 0 || len(e.rows) != 50 {
		t.Errorf("work %d, %d rows", work, len(e.rows))
	}
}

// Random sheets keep every cell and its look through Write and
// ReadSpreadsheet, and end with their last content or look.
func TestEmptyLooksRandom(t *testing.T) {
	looks := []*CellStyle{{Fill: "FF0000"}, {Fill: "00FF00"}, {Bold: true}}
	r := rand.New(rand.NewPCG(503, 1))
	for i := range 2000 {
		sh := &Sheet{Name: "S", Rows: make([][]Cell, r.IntN(8))}
		for y := range sh.Rows {
			sh.Rows[y] = make([]Cell, r.IntN(8))
			fill := looks[r.IntN(len(looks))]
			for x := range sh.Rows[y] {
				switch r.IntN(8) {
				case 0:
					sh.Rows[y][x] = Cell{Type: "string", Value: "x", Text: "x"}
				case 1:
					sh.Rows[y][x] = Cell{Type: "string", Value: "y", Text: "y", Style: fill}
				case 2, 3, 4:
					sh.Rows[y][x] = Cell{Style: fill}
				case 5:
					sh.Rows[y][x] = Cell{Style: looks[r.IntN(len(looks))]}
				}
			}
		}
		var want [][]Cell
		for y, row := range sh.Rows {
			n := len(row)
			for n > 0 && row[n-1] == (Cell{}) {
				n--
			}
			if n > 0 {
				for len(want) < y {
					want = append(want, nil)
				}
				want = append(want, row[:n])
			}
		}
		data := writeODS(t, &Spreadsheet{Sheets: []*Sheet{sh}})
		got := readODS(t, data).Sheets[0].Rows
		if len(got) != len(want) {
			t.Fatalf("sheet %d: %d rows, want %d\n%s", i, len(got), len(want), content(t, data))
		}
		for y := range want {
			if len(got[y]) != len(want[y]) || len(want[y]) > 0 && !reflect.DeepEqual(got[y], want[y]) {
				t.Fatalf("sheet %d row %d: %+v, want %+v\n%s", i, y, got[y], want[y], content(t, data))
			}
		}
	}
}

// What LibreOffice writes for coloured rows, columns, blocks and sheets
// reads as far as the data does, and stays so through writing it and
// LibreOffice reading that.
func TestEmptyLooksLibreOffice(t *testing.T) {
	const all, down = maxSheetCols, maxSheetRows
	x := textCell
	for name, tc := range map[string]struct {
		columns, rows string
		want          []string
	}{
		"rows-columns": {xmlColumns(3, "") + xmlColumns(1, "blue") + xmlColumns(all-4, ""),
			// A header row, a block, and a column, each coloured
			// without content.
			xmlRows(1, blanks("red", all)) + xmlRows(1, x, blanks("", 2), blanks("", all-3)) +
				xmlRows(2, blanks("", 1), blanks("green", 2), blanks("", all-3)) +
				xmlRows(1, x, blanks("", all-1)) + xmlRows(down-5, blanks("", all)),
			[]string{"rrrr", "x..b", ".ggb", ".ggb", "x..b"}},
		"sheet": {xmlColumns(all, "red"),
			xmlRows(1, x, blanks("", all-1)) + xmlRows(1, blanks("", all)) +
				xmlRows(1, blanks("", 2), x, blanks("", all-3)) + xmlRows(down-3, blanks("", all)),
			[]string{"xrr", "rrr", "rrx"}},
	} {
		re := soffice.Convert(t, name+".fods", flatStyled(tc.columns, tc.rows), "ods")
		keep(t, name+"-lo.ods", re)
		sh := readODS(t, re).Sheets[0]
		if got := picture(sh); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q\n%s", name, got, tc.want, content(t, re))
		}
		again := soffice.Convert(t, name+".ods", writeODS(t, &Spreadsheet{Sheets: []*Sheet{sh}}), "ods")
		keep(t, name+"-again.ods", again)
		if got := picture(readODS(t, again).Sheets[0]); !slices.Equal(got, tc.want) {
			t.Errorf("%s written and read by LibreOffice: %q, want %q\n%s", name, got, tc.want, content(t, again))
		}
	}
}
