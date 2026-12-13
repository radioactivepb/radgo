package woff_test

import (
	"errors"
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/v2/font/sfnt"
	"git.radon.win/radon/radlib-go/v2/font/woff"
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

// DecodeOptions sets the limit with Options and also returns the
// metadata blocks.
func ExampleDecodeOptions() {
	b, err := os.ReadFile("testdata/sub.woff")
	if err != nil {
		panic(err)
	}
	_, _, err = woff.DecodeOptions(b, &woff.Options{MaxSize: 1 << 10})
	fmt.Println(errors.Is(err, woff.ErrTooLarge))
	ttf, md, err := woff.DecodeOptions(b, nil)
	fmt.Println(len(ttf) > 0, md != nil, err)
	// Output:
	// true
	// true true <nil>
}
