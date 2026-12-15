package xlsx

import (
	"strings"
	"testing"
)

func TestHugeFormatCodeIgnored(t *testing.T) {
	styles := `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><numFmts count="1"><numFmt numFmtId="164" formatCode="0.` + strings.Repeat("0", 1<<16) + `"/></numFmts><cellXfs count="1"><xf numFmtId="164"/></cellXfs></styleSheet>`
	data := mfBook(t, mfSheetHead+`<row r="1"><c r="A1" s="0"><v>1234.5678</v></c></row></sheetData></worksheet>`, styles)
	rows, err := mfOpen(t, data).Sheets[0].ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if rows[0][0] != "1234.5678" {
		t.Errorf("got %q, want the General rendering", rows[0][0])
	}
}
