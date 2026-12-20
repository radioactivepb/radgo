package ansi_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/text/ansi"
)

// Measure and cut coloured text: the colour codes take no cells, and a
// cut inside the colour ends with a reset so later output is not red.
func Example() {
	s := "\x1b[31mwarning:\x1b[0m disk 日本 is full"
	fmt.Println(ansi.Width(s, ansi.Runes))
	fmt.Printf("%q\n", ansi.Truncate(s, 6, "…", ansi.Runes))
	fmt.Printf("%q\n", ansi.Strip(s))
	// Output:
	// 26
	// "\x1b[31mwarni\x1b[0m…"
	// "warning: disk 日本 is full"
}

// Wrap carries the colour to the next line, so each line can be printed
// on its own (for example below a prompt, or in a column).
func ExampleWrap() {
	for _, line := range ansi.Wrap("\x1b[1mbold words that wrap\x1b[0m", 10, ansi.Runes) {
		fmt.Printf("%q\n", line)
	}
	// Output:
	// "\x1b[1mbold words\x1b[0m"
	// "\x1b[1mthat wrap\x1b[0m"
}

// The two models differ on emoji sequences: a family emoji is three
// people joined by zero width joiners.
func ExampleModel() {
	family := "\U0001F468\u200D\U0001F469\u200D\U0001F467"
	fmt.Println(ansi.Width(family, ansi.Runes), ansi.Width(family, ansi.Clusters))
	// Output:
	// 6 2
}
