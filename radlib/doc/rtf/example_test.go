package rtf_test

import (
	"fmt"
	"log"
	"strings"

	"git.radon.win/radon/radlib-go/v2/doc/rtf"
)

func ExampleRead() {
	src := `{\rtf1\ansi{\fonttbl{\f0 Arial;}}
{\pard\outlinelevel0\b Notes\par}
\pard Caf\'e9 is {\i open} until 9.\par
{\field{\*\fldinst HYPERLINK "https://example.com"}{\fldrslt Menu}}\par}`
	d, err := rtf.Read(strings.NewReader(src), nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(d.Markdown(nil))
	// Output:
	// # Notes
	//
	// Café is *open* until 9.
	//
	// [Menu](https://example.com)
}

func ExampleReadFile() {
	d, err := rtf.ReadFile("testdata/legacy.rtf", nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(d.Title)
	fmt.Print(d.Text())
	// Output:
	// Легаси legacy
	// Заголовок
	// Привет, 日本語 žąč é €
	// Old Word 95 list:
	// first
	// second
	// bullet
	// after
}
