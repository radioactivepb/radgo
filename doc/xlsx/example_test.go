package xlsx_test

import (
	"bytes"
	"fmt"
	"log"
	"time"

	"git.radon.win/radon/radlib-go/v2/doc/xlsx"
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
