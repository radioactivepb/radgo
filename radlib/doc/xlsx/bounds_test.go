package xlsx

import (
	"bytes"
	"errors"
	"runtime"
	"strings"
	"testing"
)

func readRowsErr(t *testing.T, sheet string) error {
	b := outOfOrderBook(sheet)
	wb, err := Open(bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := wb.Sheet("S").Rows()
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
	}
	return rows.Err()
}

// A shared formula is copied into each referencing cell; over-long ones
// must be charged to a total budget (bughunt2 H4).
func TestSharedFormulaBounded(t *testing.T) {
	f := strings.Repeat("A1+", 7_000) + "A1" // 21 KB, above Excel's limit
	var s strings.Builder
	s.WriteString(`<row r="1"><c r="A1"><f t="shared" si="0" ref="A1:XFD1">` + f + `</f></c>`)
	for i := 1; i < 4000; i++ {
		s.WriteString(`<c r="` + CellName(i, 0) + `"><f t="shared" si="0"/></c>`)
	}
	s.WriteString(`</row>`)
	if err := readRowsErr(t, s.String()); !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v, want ErrTooLarge", err)
	}
}

// Formula text split into many tokens by comments must build linearly
// (bughunt2 M3).
func TestFormulaConcatLinear(t *testing.T) {
	sheet := `<row r="1"><c r="A1"><f>` + strings.Repeat("x<!---->", 100_000) + `</f></c></row>`
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	if err := readRowsErr(t, sheet); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&m1)
	if a := m1.TotalAlloc - m0.TotalAlloc; a > 200<<20 {
		t.Errorf("allocated %d MiB for a 100 KB formula", a>>20)
	}
}

// ErrTooLarge is also returned by Rows, so its text must not tell the
// caller to use Rows.
func TestErrTooLargeText(t *testing.T) {
	if strings.Contains(ErrTooLarge.Error(), "Sheet.Rows") {
		t.Errorf("ErrTooLarge text %q mentions Sheet.Rows", ErrTooLarge)
	}
}
