package xlsx_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/xlsx"
)

// Write a small workbook and read it back.
func Example() {
	var buf bytes.Buffer // or an *os.File
	w := xlsx.NewWriter(&buf, nil)
	s, err := w.NewSheet("Sales")
	if err != nil {
		log.Fatal(err)
	}
	money := &xlsx.Style{NumFormat: "$#,##0.00"}
	s.WriteStyledRow(&xlsx.Style{Bold: true}, "Item", "Qty", "Price", "Sold")
	s.WriteRow("Apple", 3, xlsx.Styled{Value: 0.5, Style: money}, time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC))
	s.WriteRow("Cheese", 2, xlsx.Styled{Value: 1234.5, Style: money}, time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC))
	s.WriteRow("Total", xlsx.Formula("SUM(B2:B3)"))
	s.FreezePanes(1, 0)
	s.AutoFit()
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}

	wb, err := xlsx.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		log.Fatal(err)
	}
	rows, err := wb.Sheet("Sales").ReadAll()
	if err != nil {
		log.Fatal(err)
	}
	for _, r := range rows[:3] {
		fmt.Println(r)
	}
	// Output:
	// [Item Qty Price Sold]
	// [Apple 3 $0.50 2026-12-08]
	// [Cheese 2 $1,234.50 2026-12-09]
}

// Read a sheet row by row, looking at each cell's type and formula.
func ExampleSheet_Rows() {
	wb, err := xlsx.OpenFile("testdata/InlineStrings.xlsx", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer wb.Close()
	rows, err := wb.Sheets[0].Rows()
	if err != nil {
		log.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		row := rows.Row()
		if row.Index != 2 {
			continue
		}
		for _, c := range row.Cells {
			fmt.Printf("%s %q formula=%q\n", c.Name(), c.String(), c.Formula)
		}
	}
	if err := rows.Err(); err != nil {
		log.Fatal(err)
	}
	// Output:
	// A3 "32" formula=""
	// B3 "B" formula=""
	// C3 "2nd Inline String" formula=""
	// D3 "44" formula="A3+A2"
}

// Format numbers the way Excel shows them.
func ExampleFormatNumber() {
	fmt.Println(xlsx.FormatNumber(1234.5678, "#,##0.00", false))
	fmt.Println(xlsx.FormatNumber(-1234.5, "#,##0;(#,##0)", false))
	fmt.Println(xlsx.FormatNumber(0.256, "0.0%", false))
	fmt.Println(xlsx.FormatNumber(0.75, "# ?/?", false))
	fmt.Println(xlsx.FormatNumber(46000.5, "dddd, mmmm d, yyyy h:mm AM/PM", false))
	fmt.Println(xlsx.FormatNumber(1.5, "[h]:mm", false))
	// Output:
	// 1,234.57
	// (1,235)
	// 25.6%
	//  3/4
	// Tuesday, December 9, 2025 12:00 PM
	// 36:00
}

// Highlight values and limit input to a list.
func ExampleSheetWriter_AddConditionalFormat() {
	var b bytes.Buffer
	w := xlsx.NewWriter(&b, nil)
	s, _ := w.NewSheet("Scores")
	for _, v := range []int{3, 8, -1, 6} {
		s.WriteRow(v, "")
	}
	s.AddConditionalFormat(xlsx.ConditionalFormat{
		Ranges: []xlsx.Range{{FromCol: 0, FromRow: 0, ToCol: 0, ToRow: 3}},
		Rules: []xlsx.Rule{{
			Type: xlsx.RuleCellIs, Operator: "greaterThan", Formulas: []string{"5"},
			Style: &xlsx.Style{Bold: true, Fill: color.NRGBA{0xC6, 0xEF, 0xCE, 0xFF}},
		}},
	})
	s.AddValidation(xlsx.Validation{
		Ranges: []xlsx.Range{{FromCol: 1, FromRow: 0, ToCol: 1, ToRow: 3}},
		Type:   "list", List: []string{"pass", "fail"},
	})
	if err := w.Close(); err != nil {
		panic(err)
	}
	wb, _ := xlsx.Open(bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
	cfs, _ := wb.Sheets[0].ConditionalFormats()
	vals, _ := wb.Sheets[0].Validations()
	fmt.Println(cfs[0].Ranges[0], cfs[0].Rules[0].Operator, cfs[0].Rules[0].Formulas[0])
	fmt.Println(vals[0].Ranges[0], vals[0].List)
	// Output:
	// A1:A4 greaterThan 5
	// B1:B4 [pass fail]
}

func ExampleSheetWriter_AddImage() {
	// A 2x1 pixel PNG; usually os.ReadFile("logo.png").
	img := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	var pic bytes.Buffer
	png.Encode(&pic, img)

	var b bytes.Buffer
	w := xlsx.NewWriter(&b, nil)
	s, _ := w.NewSheet("Report")
	s.WriteRow("Total", 42)
	// At C2, 32 points wide; the height follows the aspect ratio.
	s.AddImage(xlsx.Image{
		Anchor:  xlsx.Anchor{From: xlsx.Marker{Col: 2, Row: 1}, Width: 32},
		Data:    pic.Bytes(),
		AltText: "Logo",
	})
	s.AddComment(xlsx.Comment{Col: 1, Row: 0, Author: "Ann", Text: "Checked"})
	if err := w.Close(); err != nil {
		panic(err)
	}
	wb, _ := xlsx.Open(bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
	imgs, _ := wb.Sheets[0].Images()
	notes, _ := wb.Sheets[0].Comments()
	a := imgs[0].Anchor
	fmt.Println(xlsx.CellName(a.From.Col, a.From.Row), a.Width, a.Height, imgs[0].ContentType)
	fmt.Println(xlsx.CellName(notes[0].Col, notes[0].Row), notes[0].Author, notes[0].Text)
	// Output:
	// C2 32 16 image/png
	// B1 Ann Checked
}
