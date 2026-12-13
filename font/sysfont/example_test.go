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
