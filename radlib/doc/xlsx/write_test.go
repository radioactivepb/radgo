package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"image/color"
	"io"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

// sampleWorkbook writes a workbook using every writer feature.
func sampleWorkbook(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := NewWriter(&buf, &WriterOptions{Title: "Sales", Author: "Test"})
	s, err := w.NewSheet("Data")
	if err != nil {
		t.Fatal(err)
	}
	header := &Style{Bold: true, Fill: color.RGBA{0xDD, 0xEE, 0xFF, 0xFF}, Border: color.Black, Align: AlignCenter}
	s.WriteStyledRow(header, "Item", "Qty", "Price", "Total", "Date", "Paid", "Note")
	day := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	money := &Style{NumFormat: "#,##0.00"}
	items := []struct {
		name  string
		qty   int
		price float64
	}{{"Apple", 3, 0.5}, {"Bread", 1, 2.25}, {"Cheese & <wine>", 2, 12.75}}
	for i, it := range items {
		r := s.NextRow() + 1
		s.WriteRow(it.name, it.qty, Styled{it.price, money},
			Styled{Formula("B" + itoa(r) + "*C" + itoa(r)), money},
			day.AddDate(0, 0, i), i%2 == 0, nil)
	}
	s.WriteRow("Total", Formula("SUM(B2:B4)"), nil, Styled{Formula("SUM(D2:D4)"), &Style{Bold: true, NumFormat: "#,##0.00"}})
	s.SkipRows(1)
	s.WriteRow("Time", time.Date(2026, 12, 8, 14, 30, 15, 0, time.UTC), Styled{0.256, &Style{NumFormat: "0.0%"}}, math.NaN(), int64(-7), uint8(9), "line one\nline two")
	s.WriteRow(Link{"radlib", "https://example.com/radlib"}, "  spaced  ", "_x0041_ literal", "tab\there", "\x01ctl")
	s.Merge(Range{0, 7, 2, 7})
	s.FreezePanes(1, 0)
	s.AutoFilter(Range{0, 0, 6, 0})
	s.SetColWidth(6, 30)
	s.AutoFit()
	s2, _ := w.NewSheet("Ünïcode 日本")
	s2.WriteRow("こんにちは", 1e15, 1.5e-7, true)
	h, _ := w.NewSheet("Hidden")
	h.Hide()
	h.WriteRow("secret")
	if _, err := w.NewSheet("data"); err == nil {
		t.Error("duplicate sheet name accepted")
	}
	if _, err := w.NewSheet("a/b"); err == nil {
		t.Error("bad sheet name accepted")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func itoa(i int) string { return CellName(0, i-1)[1:] }

func TestWriteReadBack(t *testing.T) {
	data := sampleWorkbook(t)
	if out := os.Getenv("XLSX_WRITER_OUT"); out != "" {
		os.WriteFile(out, data, 0o644)
	}
	wb, err := Open(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(wb.Sheets) != 3 || wb.Sheets[1].Name != "Ünïcode 日本" || !wb.Sheets[2].Hidden {
		t.Fatalf("sheets %+v", wb.Sheets)
	}
	got, err := wb.Sheet("data").ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"Item", "Qty", "Price", "Total", "Date", "Paid", "Note"},
		{"Apple", "3", "0.50", "", "2026-12-08", "TRUE"},
		{"Bread", "1", "2.25", "", "2026-12-09", "FALSE"},
		{"Cheese & <wine>", "2", "12.75", "", "2026-12-10", "TRUE"},
		{"Total", "", "", ""}, // formula cells without a calculated value
		nil,
		{"Time", "2026-12-08 14:30:15", "25.6%", "#NUM!", "-7", "9", "line one\nline two"},
		{"radlib", "  spaced  ", "_x0041_ literal", "tab\there", "\x01ctl"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("read back:\n got %q\nwant %q", got, want)
	}
	rows, _ := wb.Sheets[0].Rows()
	var formulas []string
	for rows.Next() {
		for _, c := range rows.Row().Cells {
			if c.Formula != "" {
				formulas = append(formulas, c.Name()+"="+c.Formula)
			}
		}
	}
	if f := strings.Join(formulas, " "); f != "D2=B2*C2 D3=B3*C3 D4=B4*C4 B5=SUM(B2:B4) D5=SUM(D2:D4)" {
		t.Errorf("formulas %s", f)
	}
	if m := rows.Merged(); len(m) != 1 || m[0].String() != "A8:C8" {
		t.Errorf("merged %v", m)
	}
	u, _ := wb.Sheets[1].ReadAll()
	if !reflect.DeepEqual(u, [][]string{{"こんにちは", "1000000000000000", "1.5E-07", "TRUE"}}) {
		t.Errorf("unicode sheet %q", u)
	}
}

// TestWriteLibreOffice opens the sample in LibreOffice (when SOFFICE
// names it), which calculates the formulas, and checks its CSV output.
func TestWriteLibreOffice(t *testing.T) {
	out := soffice.Convert(t, "sample.xlsx", sampleWorkbook(t), "csv:Text - txt - csv (StarCalc):44,34,76,1,,1033,false,true,true")
	f := bytes.NewReader(out)
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	rec, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	check := func(row, col int, want string) {
		t.Helper()
		if row >= len(rec) || col >= len(rec[row]) || rec[row][col] != want {
			got := "(missing)"
			if row < len(rec) && col < len(rec[row]) {
				got = rec[row][col]
			}
			t.Errorf("LibreOffice %s = %q, want %q", CellName(col, row), got, want)
		}
	}
	check(1, 3, "1.50")
	check(3, 3, "25.50")
	check(4, 1, "6")
	check(4, 3, "29.25")
	check(1, 4, "2026-12-08")
	check(6, 1, "2026-12-08 14:30:15")
	check(6, 2, "25.6%")
	check(7, 0, "radlib")
}

// Validation prompts, comment authors and person names are ST_Xstring:
// the file holds characters XML cannot as _xHHHH_.
func TestEscapedTexts(t *testing.T) {
	const text, author = "a_x0041_\x01\nb", "Bo _x000a_\x02"
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, err := w.NewSheet("S")
	if err != nil {
		t.Fatal(err)
	}
	r := []Range{{0, 0, 0, 0}}
	v := Validation{Ranges: r, Type: "custom", Formula1: "1", PromptTitle: text, Prompt: text, ErrorTitle: text, Error: text}
	for _, err := range []error{
		s.AddValidation(v),
		s.AddComment(Comment{Col: 1, Author: author, Text: "n"}),
		s.AddThread(Thread{Col: 2, Posts: []Post{{Author: author, Text: "t"}}}),
		w.Close(),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	sheet := openBytes(t, b.Bytes()).Sheets[0]
	vals, err := sheet.Validations()
	if err != nil || len(vals) != 1 || !reflect.DeepEqual(vals[0], v) {
		t.Errorf("validations %+v, %v", vals, err)
	}
	cs, err := sheet.Comments()
	if err != nil || len(cs) != 2 || cs[0].Author != author {
		t.Errorf("comments %q, %v", cs, err)
	}
	ts, err := sheet.Threads()
	if err != nil || len(ts) != 1 || ts[0].Posts[0].Author != author {
		t.Errorf("threads %+v, %v", ts, err)
	}
	// What the file holds, for programs that read it.
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for part, want := range map[string]string{
		"xl/worksheets/sheet1.xml": `prompt="a_x005F_x0041__x0001_&#10;b"`,
		"xl/comments1.xml":         "<author>Bo _x005F_x000a__x0002_</author>",
		"xl/persons/person.xml":    `displayName="Bo _x005F_x000a__x0002_"`,
	} {
		f, err := z.Open(part)
		if err != nil {
			t.Fatal(err)
		}
		x, err := io.ReadAll(f)
		if err != nil || !strings.Contains(string(x), want) {
			t.Errorf("%s: no %s (%v)", part, want, err)
		}
	}
}
