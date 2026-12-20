package odf

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCorpusLibreOffice compares the cells of each .ods in $ODS_CORPUS
// with LibreOffice's CSV export of it, written as shown into
// $ODS_CORPUS/csv/<name>-<sheet>.csv by
//
//	soffice --headless --convert-to 'csv:Text - txt - csv (StarCalc):44,34,76,1,,1033,false,true,true,false,false,-1' --outdir csv *.ods
//
// Formula cells are skipped: LibreOffice recalculates them.
func TestCorpusLibreOffice(t *testing.T) {
	dir := os.Getenv("ODS_CORPUS")
	if dir == "" {
		t.Skip("ODS_CORPUS not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.ods"))
	same, all := 0, 0
	for _, f := range files {
		ss, err := ReadSpreadsheetFile(f, nil)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		base := strings.TrimSuffix(filepath.Base(f), ".ods")
		for _, sh := range ss.Sheets {
			fh, err := os.Open(filepath.Join(dir, "csv", base+"-"+sh.Name+".csv"))
			if err != nil {
				t.Logf("%s/%s: no CSV", base, sh.Name)
				continue
			}
			r := csv.NewReader(fh)
			r.FieldsPerRecord = -1
			want, err := r.ReadAll()
			fh.Close()
			if err != nil {
				t.Errorf("%s: %v", base, err)
				continue
			}
			bad := 0
			for i, row := range want {
				for j, w := range row {
					var c Cell
					if i < len(sh.Rows) && j < len(sh.Rows[i]) {
						c = sh.Rows[i][j]
					}
					if c.Formula != "" {
						continue
					}
					all++
					if c.Text == w {
						same++
					} else if bad++; bad <= 3 {
						t.Logf("%s/%s %d,%d: got %q, LibreOffice %q", base, sh.Name, i+1, j+1, c.Text, w)
					}
				}
			}
		}
	}
	t.Logf("%d of %d cells agree", same, all)
	if same != all {
		t.Errorf("%d cells differ", all-same)
	}
}
