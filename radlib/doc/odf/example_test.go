package odf_test

import (
	"bytes"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/doc/docx"
	"git.radon.win/radon/radgo/radlib/doc/odf"
)

func ExampleReadTextFile() {
	d, err := odf.ReadTextFile("testdata/sample.odt", nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(d.Title)
	fmt.Println(d.Blocks[0].(interface{ PlainText() string }).PlainText())
	// Output:
	// ODF sample
	// Title words
}

func ExampleReadSpreadsheetFile() {
	ss, err := odf.ReadSpreadsheetFile("testdata/formats.ods", nil)
	if err != nil {
		log.Fatal(err)
	}
	sh := ss.Sheets[0]
	c := sh.Rows[1][1]
	v, _ := c.Float()
	fmt.Printf("%s: %q is %s %v\n", sh.Name, c.Text, c.Type, v)
	// Output: Formats: "1.00" is float 1
}

func ExampleWriteText() {
	d := &docx.Document{Title: "Notes", Blocks: []docx.Block{
		&docx.Paragraph{Heading: 1, Runs: []docx.Run{{Text: "Notes"}}},
		&docx.Paragraph{Runs: []docx.Run{{Text: "Plain and "}, {Text: "bold", Bold: true}}},
		&docx.Paragraph{List: &docx.List{Ordered: true}, Runs: []docx.Run{{Text: "First"}}},
	}}
	var b bytes.Buffer // or an *os.File
	if err := odf.WriteText(&b, d); err != nil {
		log.Fatal(err)
	}
	back, err := odf.ReadText(bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(back.Markdown(nil))
	// Output:
	// # Notes
	//
	// Plain and **bold**
	//
	// 1. First
}

func ExampleSpreadsheet_Write() {
	ss := &odf.Spreadsheet{Sheets: []*odf.Sheet{{Name: "Prices", Rows: [][]odf.Cell{
		{{Type: "string", Text: "Item"}, {Type: "string", Text: "Price"}},
		{{Type: "string", Text: "Tea"}, {Type: "currency", Value: "3.5", Currency: "USD"}},
	}}}}
	var b bytes.Buffer // or an *os.File
	if err := ss.Write(&b); err != nil {
		log.Fatal(err)
	}
	back, err := odf.ReadSpreadsheet(bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(back.Sheets[0].Strings())
	// Output: [[Item Price] [Tea $3.50]]
}
