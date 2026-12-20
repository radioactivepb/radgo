package docx_test

import (
	"bytes"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/doc/docx"
)

func Example() {
	d := &docx.Document{Title: "Report"}
	d.Add(
		docx.Heading(1, "Summary"),
		docx.Para(docx.Text("Sales rose "), docx.Bold("12%"), docx.Text(" this quarter.")),
		docx.ListItem(0, false, docx.Text("North")),
		docx.ListItem(0, false, docx.Text("South")),
		docx.SimpleTable([][]string{{"Region", "Sales"}, {"North", "40"}, {"South", "35"}}, true),
	)
	var buf bytes.Buffer
	if err := d.Write(&buf); err != nil {
		log.Fatal(err)
	}

	// Read it back.
	r, err := docx.Read(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(r.Title)
	fmt.Print(r.Markdown(nil))
	// Output:
	// Report
	// # Summary
	//
	// Sales rose **12%** this quarter.
	//
	// - North
	// - South
	//
	// | Region | Sales |
	// | --- | --- |
	// | North | 40 |
	// | South | 35 |
}

func ExampleReadFile() {
	d, err := docx.ReadFile("testdata/footnotes.docx", nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(d.Text())
	// Output:
	// Eto ochen prostoy[1] text so snoskoy
	// [1] snoska
}

func ExampleFromMarkdown() {
	md := "# Notes\n\nSee the [docs](https://example.com) and `main.go`.[^1]\n\n1. one\n2. two\n\n[^1]: Footnotes work too.\n"
	d := docx.FromMarkdown([]byte(md), nil)
	var buf bytes.Buffer
	if err := d.Write(&buf); err != nil {
		log.Fatal(err)
	}
	r, _ := docx.Read(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	fmt.Print(r.Markdown(nil))
	// Output:
	// # Notes
	//
	// See the [docs](https://example.com) and `main.go`.[^1]
	//
	// 1. one
	// 2. two
	//
	// [^1]: Footnotes work too.
}

func ExampleDocument_Text() {
	d := &docx.Document{}
	d.Add(
		docx.Heading(2, "Shopping"),
		docx.Para(docx.Text("Milk"), docx.Run{Footnote: 1}),
	)
	d.Footnotes = map[int][]docx.Block{1: {docx.Para(docx.Text("Oat milk is fine."))}}
	fmt.Print(d.Text())
	// Output:
	// Shopping
	// Milk[1]
	// [1] Oat milk is fine.
}

func ExamplePicture() {
	png := []byte("...PNG data...") // e.g. from os.ReadFile
	d := &docx.Document{}
	// Width and height are in points; 0 sizes the image from its pixels
	// at 96 dpi when it can be decoded.
	d.Add(docx.Para(docx.Picture(png, "image/png", 144, 72, "Company logo")))
	fmt.Println(d.Blocks[0].(*docx.Paragraph).Runs[0].Image.AltText)
	// Output: Company logo
}
