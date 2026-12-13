package odf_test

import (
	"fmt"
	"log"

	"git.radon.win/radon/radlib-go/v2/doc/odf"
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
