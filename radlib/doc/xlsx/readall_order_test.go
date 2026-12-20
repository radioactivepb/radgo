package xlsx

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func outOfOrderBook(sheet string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, c := range map[string]string{
		"[Content_Types].xml":        `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/></Types>`,
		"_rels/.rels":                `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="r1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml":            `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="S" sheetId="1" r:id="r1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="r1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml":   `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` + sheet + `</sheetData></worksheet>`,
	} {
		f, _ := w.Create(n)
		f.Write([]byte(c))
	}
	w.Close()
	return b.Bytes()
}

// Rows whose index goes backwards must not earn ReadAll budget back,
// and land on the row they name.
func TestReadAllOutOfOrder(t *testing.T) {
	b := outOfOrderBook(`<row r="3"><c r="A3"><v>3</v></c></row><row r="1"><c r="B1"><v>1</v></c></row>`)
	wb, err := Open(bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if rows, err := wb.Sheets[0].ReadAll(); err != nil || len(rows) != 3 || len(rows[0]) != 2 || rows[0][1] != "1" || rows[2][0] != "3" {
		t.Fatalf("out of order rows: %q, %v", rows, err)
	}
	for name, sheet := range map[string]string{
		"back":   strings.Repeat(`<row><c><v>1</v></c></row>`, 100000) + strings.Repeat(`<row r="1"><c r="XFD1"><v>1</v></c></row>`, 5000),
		"same":   strings.Repeat(`<row r="5"><c r="XFD5"><v>1</v></c></row>`, 5000),
		"zigzag": strings.Repeat(`<row r="40000"><c r="A40000"><v>1</v></c></row><row r="1"><c r="XFD1"><v>1</v></c></row>`, 3000),
	} {
		b := outOfOrderBook(sheet)
		wb, err := Open(bytes.NewReader(b), int64(len(b)), nil)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := wb.Sheets[0].ReadAll()
		n := 0
		for _, r := range rows {
			n += len(r)
		}
		t.Logf("%s: %d rows, %d cells, err %v", name, len(rows), n, err)
		if n > MaxReadAllCells {
			t.Errorf("%s: %d cells returned, over the limit", name, n)
		}
	}
}
