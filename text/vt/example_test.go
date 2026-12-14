package vt_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radlib-go/v2/text/vt"
)

// Feed a screen what a program writes and read back its first line.
func Example() {
	s := vt.NewScreen(20, 3, func([]byte) {})
	s.Write([]byte("hello\r\n\x1b[1mworld\x1b[m"))
	var b strings.Builder
	for _, c := range s.Line(0) {
		if c.Width != 0 {
			b.WriteRune(c.Rune)
		}
	}
	fmt.Printf("%q\n", strings.TrimRight(b.String(), " "))
	// Output: "hello"
}
