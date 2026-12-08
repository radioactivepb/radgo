package pdf_test

import (
	"fmt"
	"log"

	"git.radon.win/radon/radlib-go/doc/pdf"
)

// Open a file, read its metadata and extract the text of every page.
func Example() {
	r, err := pdf.OpenFile("testdata/text/lo-writer.pdf", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	fmt.Println(r.NumPages(), "page")
	p, err := r.Page(0)
	if err != nil {
		log.Fatal(err)
	}
	w, h := p.Size()
	fmt.Printf("%.0f x %.0f points\n", w, h)
	text, err := p.Text()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(text[:16])
	// Output:
	// 1 page
	// 612 x 792 points
	// Quarterly report
}

// Open an encrypted file with its password.
func ExampleOpenFile_password() {
	r, err := pdf.OpenFile("testdata/enc/r6.pdf", &pdf.Options{Password: "user"})
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	fmt.Println(r.Encrypted(), pdf.TextString(r.Info()["Title"]))
	// Output: true Secret title
}

// Find where a word is on a page, for highlighting search results.
func ExamplePage_Chars() {
	r, err := pdf.OpenFile("testdata/text/lo-writer.pdf", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	p, _ := r.Page(0)
	chars, _ := p.Chars()
	for _, c := range chars {
		if c.Text == "Q" {
			fmt.Printf("%q at x=%.0f y=%.0f, %.0fpt %s\n", c.Text, c.X0, c.Y0, c.Size, c.Font)
			break
		}
	}
	// Output: "Q" at x=90 y=72, 26pt Carlito-Regular
}
