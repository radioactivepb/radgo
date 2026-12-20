package xlsx

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// sparseWorkbook builds a workbook whose sheet has one cell in column
// XFD on each of n rows: a small file describing a huge grid.
func sparseWorkbook(t testing.TB, n int) []byte {
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&sheet, `<row r="%d"><c r="XFD%d"><v>1</v></c></row>`, i, i)
	}
	sheet.WriteString(`</sheetData></worksheet>`)
	files := map[string]string{
		"[Content_Types].xml":        `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`,
		"_rels/.rels":                `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="r1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml":            `<?xml version="1.0"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml":   sheet.String(),
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range files {
		w, _ := z.Create(name)
		w.Write([]byte(body))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestReadAllBudget: 20,000 rows with one cell in column XFD once made
// ReadAll allocate 327 million cells.
func TestReadAllBudget(t *testing.T) {
	data := sparseWorkbook(t, 20000)
	wb, err := Open(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wb.Sheets[0].ReadAll(); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ReadAll: %v, want ErrTooLarge", err)
	}
	// Rows still reads it.
	rows, err := wb.Sheets[0].Rows()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		if c := rows.Row().Cells; len(c) != 1 || c[0].Col != 16383 {
			t.Fatalf("row %d: %+v", n, c)
		}
		n++
	}
	rows.Close()
	if err := rows.Err(); err != nil || n != 20000 {
		t.Fatalf("Rows: %d rows, %v", n, err)
	}
	// A sheet within the budget still reads whole.
	data = sparseWorkbook(t, 100)
	wb, _ = Open(bytes.NewReader(data), int64(len(data)), nil)
	all, err := wb.Sheets[0].ReadAll()
	if err != nil || len(all) != 100 || len(all[99]) != 16384 || all[99][16383] != "1" {
		t.Fatalf("small sparse sheet: %v %d", err, len(all))
	}
}
