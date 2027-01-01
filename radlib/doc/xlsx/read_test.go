package xlsx

import (
	"bytes"
	"encoding/csv"
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestFormatsLibreOffice compares formatted cells with LibreOffice's
// display of the same file (testdata/formats.csv; gen_formats.py).
func TestFormatsLibreOffice(t *testing.T) {
	wb, err := OpenFile("testdata/formats.xlsx", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Close()
	f, err := os.Open("testdata/formats.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := wb.Sheets[0].Rows()
	if err != nil {
		t.Fatal(err)
	}
	bad := 0
	for rows.Next() {
		r := rows.Row()
		for _, c := range r.Cells {
			w := want[c.Row][c.Col]
			got := c.String()
			if got == w || knownLibreOfficeDiff(c, got, w) {
				continue
			}
			bad++
			t.Errorf("%s value %s format %q: got %q, LibreOffice %q", c.Name(), c.Value, c.Format, got, w)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d differences", bad)
}

// knownLibreOfficeDiff lists where LibreOffice and Excel disagree, and we
// follow Excel.
func knownLibreOfficeDiff(c Cell, got, lo string) bool {
	v, _ := c.Float()
	// LibreOffice has no fictional 1900-02-29: dates before March 1900
	// differ by a day.
	if c.IsDate() && v < 61 && !strings.HasPrefix(c.Format, "[") && strings.ContainsAny(c.Format, "dmy") {
		return true
	}
	switch {
	case strings.TrimSuffix(got, ".") == lo || got == "." && lo == "":
		// Excel keeps a decimal point with no digits after it ("#.##"
		// shows 1 as "1."); LibreOffice drops it.
		return true
	case got == "########" && (v < 0 || v >= 2958466):
		// Excel shows hashes for dates and times before 1900 or after
		// 9999; LibreOffice shows negative times or #FMT.
		return true
	case c.Format == "General" && closeFloats(got, lo):
		// LibreOffice sometimes rounds the 15th digit differently.
		return true
	case lo == "#FMT":
		// LibreOffice's own range limit for elapsed times.
		return true
	case c.IsDate() && strings.Contains(c.Format, "ss") && !strings.ContainsAny(c.Format, "[.") && len(got) == len(lo):
		// LibreOffice truncates fractional seconds in clock formats;
		// Excel rounds (13:37:37.9 shows 13:37:38).
		return true
	}
	return false
}

func closeFloats(a, b string) bool {
	x, err1 := strconv.ParseFloat(a, 64)
	y, err2 := strconv.ParseFloat(b, 64)
	return err1 == nil && err2 == nil && math.Abs(x-y) <= 1e-13*math.Abs(x)
}

func TestCellNames(t *testing.T) {
	for _, c := range []struct {
		col  int
		name string
	}{{0, "A"}, {25, "Z"}, {26, "AA"}, {51, "AZ"}, {52, "BA"}, {701, "ZZ"}, {702, "AAA"}, {16383, "XFD"}} {
		if got := ColumnName(c.col); got != c.name {
			t.Errorf("ColumnName(%d) = %s, want %s", c.col, got, c.name)
		}
		col, row, err := ParseCell("$" + c.name + "$7")
		if err != nil || col != c.col || row != 6 {
			t.Errorf("ParseCell(%s7) = %d, %d, %v", c.name, col, row, err)
		}
	}
	for _, bad := range []string{"", "A", "7", "A0", "XFE1", "A1048577", "A-1", "A+1", "ABCDE1", "1A"} {
		if _, _, err := ParseCell(bad); err == nil {
			t.Errorf("ParseCell(%q) succeeded", bad)
		}
	}
	r, err := ParseRange("C3:A1")
	if err != nil || r.String() != "A1:C3" || !r.Contains(1, 1) || r.Contains(3, 0) {
		t.Errorf("ParseRange: %v %v", r, err)
	}
}

func TestShiftFormula(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"A1+B2", "B3+C4"},
		{"$A$1+A$1+$A1", "$A$1+B$1+$A3"},
		{"SUM(A1:A10)*LOG10(2)", "SUM(B3:B12)*LOG10(2)"},
		{`"A1"&A1`, `"A1"&B3`},
		{"'My Sheet'!A1+Sheet2!B1", "'My Sheet'!B3+Sheet2!C3"},
		{"ATAN2(A1,1)", "ATAN2(B3,1)"},
		{`"say ""A1"" to "&A1&"A1`, `"say ""A1"" to "&B3&"A1`},
		{"XFD1048576+$XFD$1048576", "#REF!+$XFD$1048576"},
		{"x_A1+A1B+ABCD1+A0+É1+A1.B1", "x_A1+A1B+ABCD1+A0+É1+A1.B1"},
	} {
		if got := shiftFormula(c.in, 1, 2); got != c.want {
			t.Errorf("shiftFormula(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := shiftFormula("A1", -1, 0); got != "#REF!" {
		t.Errorf("shift off the sheet = %q", got)
	}
}

func TestSerialTime(t *testing.T) {
	for _, c := range []struct {
		serial float64
		want   string
	}{{1, "1900-01-01 00:00"}, {59, "1900-02-28 00:00"}, {61, "1900-03-01 00:00"}, {45999.5, "2025-12-08 12:00"}, {0.75, "1899-12-30 18:00"}} {
		got := SerialTime(c.serial, false).Format("2006-01-02 15:04")
		if got != c.want {
			t.Errorf("SerialTime(%v) = %s, want %s", c.serial, got, c.want)
		}
		if c.serial >= 1 {
			if back := TimeSerial(SerialTime(c.serial, false)); math.Abs(back-c.serial) > 1e-9 {
				t.Errorf("TimeSerial round trip %v -> %v", c.serial, back)
			}
		}
	}
	if got := SerialTime(0, true).Format("2006-01-02"); got != "1904-01-01" {
		t.Errorf("1904 system: %s", got)
	}
}

func TestPOIFiles(t *testing.T) {
	wb, err := OpenFile("testdata/shared_formulas.xlsx", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Close()
	rows, _ := wb.Sheets[0].Rows()
	n := 0
	for rows.Next() {
		for _, c := range rows.Row().Cells {
			if c.Col == 0 && c.Row > 0 && c.Formula != "B"+strconv.Itoa(c.Row+1) {
				t.Errorf("%s formula %q", c.Name(), c.Formula)
			}
			n++
		}
	}
	if n == 0 {
		t.Error("no cells")
	}
	wb2, err := OpenFile("testdata/InlineStrings.xlsx", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer wb2.Close()
	all, _ := wb2.Sheets[0].ReadAll()
	if len(all) < 3 || all[1][2] != "1st Inline String" || all[2][3] != "44" {
		t.Errorf("inline strings %q", all)
	}
	wb3, err := OpenFile("testdata/Booleans.xlsx", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer wb3.Close()
	rows3, _ := wb3.Sheets[0].Rows()
	rows3.Next()
	if c := rows3.Row().Cells[0]; c.Type != Bool || !c.Bool() || c.Formula != "TRUE()" {
		t.Errorf("boolean cell %+v", c)
	}
}

func TestEscapeRoundTrip(t *testing.T) {
	for _, s := range []string{"plain", "_x0041_", "\x01\x1f", "a_xZZZZ_b", "_x00"} {
		if got := unescapeX(escapeCellText(s)); got != s {
			t.Errorf("%q -> %q -> %q", s, escapeCellText(s), got)
		}
	}
}

func FuzzFormatNumber(f *testing.F) {
	for _, c := range []string{"0.00", "#,##0;(#,##0)", "yyyy-mm-dd hh:mm:ss.000", "[h]:mm", "# ??/??", "0.0E+00", "[>100][Red]0;[Blue]0.0", `"x"@`, "General", "\\"} {
		f.Add(1234.5678, c)
	}
	f.Fuzz(func(t *testing.T, v float64, code string) {
		if len(code) > 200 {
			return
		}
		FormatNumber(v, code, false)
		FormatNumber(v, code, true)
		formatText("text", code)
	})
}

func FuzzOpen(f *testing.F) {
	for _, p := range []string{"testdata/Booleans.xlsx", "testdata/InlineStrings.xlsx"} {
		b, _ := os.ReadFile(p)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		wb, err := Open(bytes.NewReader(b), int64(len(b)), &Options{MaxPartSize: 1 << 20})
		if err != nil {
			return
		}
		for _, s := range wb.Sheets {
			rows, err := s.Rows()
			if err != nil {
				continue
			}
			for i := 0; rows.Next() && i < 1000; i++ {
				for _, c := range rows.Row().Cells {
					_ = c.String()
				}
			}
			rows.Close()
		}
	})
}

// A part past MaxPartSize is ErrTooLarge wherever it is met, and still
// ErrFormat from Open, Rows and ReadAll, as before.
func TestPartOverLimit(t *testing.T) {
	long := strings.Repeat("x", 2000)
	both := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v", what, err)
		}
	}
	b := ampBook(t, ampSheet, "", `<si><t>`+long+`</t></si>`, "0")
	for what, limit := range map[string]int64{"relationships": 10, "shared strings": 1000} {
		_, err := Open(bytes.NewReader(b), int64(len(b)), &Options{MaxPartSize: limit})
		both(what, err)
	}
	for what, data := range map[string]string{
		"between rows": strings.Repeat(" ", 2000) + `<row/>`,
		"in a row":     `<row><c t="inlineStr"><is><t>` + long + `</t></is></c></row>`,
	} {
		b := ampBook(t, ampSheet, data, "", "0")
		wb, err := Open(bytes.NewReader(b), int64(len(b)), &Options{MaxPartSize: 1000})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := wb.Sheets[0].Rows()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
		}
		both(what, rows.Err())
		rows.Close()
		_, err = wb.Sheets[0].ReadAll()
		both(what+", ReadAll", err)
	}
}

func TestEscapedUTF16Pair(t *testing.T) {
	for src, want := range map[string]string{
		"a_xD83D__xDE03_b":           "a😃b",
		"_xd83d__xde03_":             "😃",
		"_xD83D__x0041_":             "\uFFFDA",
		"_xDE03_":                    "\uFFFD",
		"_x005F_xD83D__x005F_xDE03_": "_xD83D__xDE03_",
	} {
		if got := unescapeX(src); got != want {
			t.Errorf("%q decoded as %q, want %q", src, got, want)
		}
	}
}
