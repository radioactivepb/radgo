package sysfont_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/font/sysfont"
)

// Find the installed sans-serif font closest to bold upright, the way a
// UI toolkit picks its default face. Results depend on the system.
func Example() {
	fonts := sysfont.Scan() // the system's font directories
	f, ok := sysfont.Match(fonts, sysfont.SansSerif(), 700, false)
	if !ok {
		fmt.Println("no fonts installed")
		return
	}
	fmt.Println(f.Path)
}

// Find a fallback font for a character the chosen font lacks, the way a
// terminal does: prefer the monospace families, then any installed font
// that has it. Results depend on the system.
func ExampleIndex() {
	idx := sysfont.NewIndex(sysfont.Scan(), nil) // keep it: lookups are cached
	f, ok := idx.Match('☃', sysfont.Monospace(), 400, false)
	if !ok {
		fmt.Println("no installed font has U+2603")
		return
	}
	fmt.Println(f.Family, f.Path)
}

// Pick the UI font for Japanese text the way the user configured it: on
// Linux the desktop's chosen font and fontconfig's order come first.
// Results depend on the system.
func ExamplePreferred() {
	fonts := sysfont.Scan()
	f, ok := sysfont.Match(fonts, sysfont.Preferred("sans-serif", "ja"), 400, false)
	if !ok {
		fmt.Println("no fonts installed")
		return
	}
	fmt.Println(f.Family)
}
