package xlsx

import (
	"archive/zip"
	"bytes"
	"testing"
)

const mfSheetHead = `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`

// mfBook builds a one-sheet workbook; styles is the optional styles part.
func mfBook(t testing.TB, sheet, styles string) []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	add := func(n, c string) {
		w, _ := zw.Create(n)
		w.Write([]byte(c))
	}
	add("[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`)
	add("_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="r1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`)
	add("xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets></workbook>`)
	rels := `<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>`
	if styles != "" {
		rels += `<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`
		add("xl/styles.xml", styles)
	}
	add("xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`+rels+`</Relationships>`)
	add("xl/worksheets/sheet1.xml", sheet)
	zw.Close()
	return b.Bytes()
}

func mfOpen(t testing.TB, data []byte) *Workbook {
	wb, err := Open(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	return wb
}

func TestCellsOutOfOrder(t *testing.T) {
	data := mfBook(t, mfSheetHead+`<row r="1"><c r="C1" t="inlineStr"><is><t>x</t></is></c><c r="A1" t="inlineStr"><is><t>y</t></is></c></row></sheetData></worksheet>`, "")
	rows, err := mfOpen(t, data).Sheets[0].ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || len(rows[0]) != 3 || rows[0][0] != "y" || rows[0][2] != "x" {
		t.Errorf("got %q", rows)
	}
}

func TestCellsOutOfOrderBudget(t *testing.T) {
	// A far column first and a near one last must still count the far one.
	data := mfBook(t, mfSheetHead+`<row r="1"><c r="XFD1" t="inlineStr"><is><t>x</t></is></c><c r="A1" t="inlineStr"><is><t>y</t></is></c></row></sheetData></worksheet>`, "")
	rows, err := mfOpen(t, data).Sheets[0].ReadAll()
	if err != nil || len(rows[0]) != 16384 {
		t.Fatalf("len %d, err %v", len(rows[0]), err)
	}
}

