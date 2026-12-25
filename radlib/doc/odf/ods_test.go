package odf

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// formats.ods is LibreOffice's conversion of doc/xlsx's formats.xlsx;
// formats.csv is LibreOffice's CSV of that workbook as shown.
func TestReadSpreadsheet(t *testing.T) {
	ss, err := ReadSpreadsheetFile("testdata/formats.ods", nil)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open("testdata/formats.csv")
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	want, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	got := ss.Sheets[0].Strings()
	bad := 0
	for i, row := range want {
		for j, w := range row {
			g := ""
			if i < len(got) && j < len(got[i]) {
				g = got[i][j]
			}
			if g != w {
				if bad++; bad < 5 {
					t.Errorf("cell %d,%d: %q, want %q", i+1, j+1, g, w)
				}
			}
		}
	}
}

func flatODS(body string) []byte {
	return []byte(`<?xml version="1.0"?><office:document xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" office:mimetype="application/vnd.oasis.opendocument.spreadsheet"><office:body><office:spreadsheet><table:table table:name="S">` + body + `</table:table></office:spreadsheet></office:body></office:document>`)
}

func TestCells(t *testing.T) {
	data := flatODS(`<table:table-row>` +
		`<table:table-cell office:value-type="float" office:value="1.5"><text:p>1.50</text:p></table:table-cell>` +
		`<table:table-cell table:number-columns-repeated="2"/>` +
		`<table:table-cell office:value-type="date" office:date-value="2024-03-01T12:00:00"><text:p>03/01/24</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="time" office:time-value="PT12H30M00S"><text:p>12:30</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="boolean" office:boolean-value="true" table:formula="of:=TRUE()"><text:p>TRUE</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="string" table:number-columns-spanned="2"><text:p>a</text:p><text:p>b<text:s text:c="2"/>c</text:p></table:table-cell>` +
		`<table:covered-table-cell/><table:table-cell table:number-columns-repeated="16000"/></table:table-row>` +
		`<table:table-row table:number-rows-repeated="3"><table:table-cell/></table:table-row>` +
		`<table:table-row table:number-rows-repeated="2"><table:table-cell office:value-type="string"><text:p>x</text:p></table:table-cell></table:table-row>` +
		`<table:table-row table:number-rows-repeated="1048000"><table:table-cell table:number-columns-repeated="1024"/></table:table-row>`)
	ss, err := ReadSpreadsheet(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	rows := ss.Sheets[0].Rows
	if len(rows) != 6 || len(rows[0]) != 8 || rows[1] != nil || len(rows[4]) != 1 || rows[5][0].Text != "x" {
		t.Fatalf("shape: %d rows, %d cells", len(rows), len(rows[0]))
	}
	c := rows[0]
	if v, ok := c[0].Float(); !ok || v != 1.5 || c[0].Text != "1.50" {
		t.Errorf("float: %+v", c[0])
	}
	if tm, ok := c[3].Time(); !ok || !tm.Equal(time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("date: %+v %v", c[3], tm)
	}
	if d, ok := c[4].Duration(); !ok || d != 12*time.Hour+30*time.Minute {
		t.Errorf("time: %v", d)
	}
	if b, ok := c[5].Bool(); !ok || !b || c[5].Formula != "of:=TRUE()" {
		t.Errorf("bool: %+v", c[5])
	}
	if c[6].Text != "a\nb  c" || c[6].SpanCols != 2 || !c[7].Covered {
		t.Errorf("merged: %+v %+v", c[6], c[7])
	}
}

// TestRepeatBomb: repeat counts make tiny files describe huge grids.
func TestRepeatBomb(t *testing.T) {
	row := `<table:table-row><table:table-cell table:number-columns-repeated="16000"/><table:table-cell office:value-type="float" office:value="1"><text:p>1</text:p></table:table-cell></table:table-row>`
	data := flatODS(`<table:table-row table:number-rows-repeated="5000">` + strings.TrimPrefix(row, "<table:table-row>"))
	if _, err := ReadSpreadsheet(bytes.NewReader(data), int64(len(data)), nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("repeated rows: %v, want ErrTooLarge", err)
	}
	data = flatODS(strings.Repeat(row, 2000))
	if _, err := ReadSpreadsheet(bytes.NewReader(data), int64(len(data)), nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("wide rows: %v, want ErrTooLarge", err)
	}
	data = flatODS(fmt.Sprintf(`<table:table-row table:number-rows-repeated="%d"><table:table-cell/></table:table-row>`, 1<<30))
	if _, err := ReadSpreadsheet(bytes.NewReader(data), int64(len(data)), nil); err != nil {
		t.Errorf("empty repeated rows: %v", err)
	}
}

func FuzzReadSpreadsheet(f *testing.F) {
	if b, err := os.ReadFile("testdata/formats.ods"); err == nil {
		f.Add(b)
	}
	f.Add(flatODS(`<table:table-row><table:table-cell office:value-type="float" office:value="2"><text:p>2</text:p></table:table-cell></table:table-row>`))
	var styled bytes.Buffer
	if err := styledSheet().WriteFlat(&styled); err != nil {
		f.Fatal(err)
	}
	f.Add(styled.Bytes())
	f.Add(flatStyled(xmlColumns(3, "red"),
		xmlRows(1, textCell, blanks("blue", maxSheetCols))+xmlRows(9, blanks("", 5))+xmlRows(maxSheetRows, blanks("green", 2))))
	f.Fuzz(func(t *testing.T, data []byte) {
		ss, err := ReadSpreadsheet(bytes.NewReader(data), int64(len(data)), &Options{MaxPartSize: 1 << 20})
		if err != nil {
			return
		}
		for _, s := range ss.Sheets {
			s.Strings()
		}
		// What was read can be written, as well-formed XML, with its
		// looks.
		var b bytes.Buffer
		if err := ss.WriteFlat(&b); err == nil {
			wellFormed(t, b.Bytes())
		}
	})
}
