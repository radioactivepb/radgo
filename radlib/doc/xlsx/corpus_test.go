package xlsx

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCorpusLibreOffice compares every sheet of the XLSX files in
// $XLSX_CORPUS with LibreOffice's CSV export of them ("as shown"), which
// must sit in $XLSX_CORPUS/csv as <file>-<sheet>.csv:
//
//	soffice --headless --convert-to 'csv:Text - txt - csv (StarCalc):44,34,76,1,,1033,false,true,true,false,false,-1' --outdir csv *.xlsx
func TestCorpusLibreOffice(t *testing.T) {
	dir := os.Getenv("XLSX_CORPUS")
	if dir == "" {
		t.Skip("XLSX_CORPUS not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.xlsx"))
	total, same := 0, 0
	for _, path := range files {
		wb, err := OpenFile(path, nil)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		base := strings.TrimSuffix(filepath.Base(path), ".xlsx")
		for _, s := range wb.Sheets {
			f, err := os.Open(filepath.Join(dir, "csv", base+"-"+s.Name+".csv"))
			if err != nil {
				continue
			}
			r := csv.NewReader(f)
			r.FieldsPerRecord = -1
			want, _ := r.ReadAll()
			f.Close()
			rows, err := s.Rows()
			if err != nil {
				t.Errorf("%s/%s: %v", base, s.Name, err)
				continue
			}
			for rows.Next() {
				for _, c := range rows.Row().Cells {
					w := ""
					if c.Row < len(want) && c.Col < len(want[c.Row]) {
						w = want[c.Row][c.Col]
					}
					got := c.String()
					if c.Formula != "" {
						continue // LibreOffice recalculates formulas
					}
					total++
					if got == w || knownLibreOfficeDiff(c, got, w) {
						same++
						continue
					}
					if testing.Verbose() {
						t.Logf("%s/%s!%s value %q type %d format %q formula %q: got %q, LibreOffice %q", base, s.Name, c.Name(), c.Value, c.Type, c.Format, c.Formula, got, w)
					}
				}
			}
			if err := rows.Err(); err != nil {
				t.Errorf("%s/%s: %v", base, s.Name, err)
			}
			rows.Close()
		}
		wb.Close()
	}
	t.Logf("%d of %d cells agree", same, total)
}
