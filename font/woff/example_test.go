package woff_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/font/sfnt"
	"git.radon.win/radon/radlib-go/font/woff"
)

// Web fonts come as WOFF or WOFF2; Decode gives back the TrueType or
// OpenType bytes that font/sfnt parses.
func Example() {
	b, err := os.ReadFile("testdata/sub.woff2")
	if err != nil {
		panic(err)
	}
	fmt.Println(woff.IsWOFF(b))
	ttf, err := woff.Decode(b, 0)
	if err != nil {
		panic(err)
	}
	f, err := sfnt.Parse(ttf)
	fmt.Println(f.NumGlyphs() > 0, err)
	// Output:
	// true
	// true <nil>
}
