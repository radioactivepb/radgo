package width_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/unicode/width"
)

// Measure text for a terminal: ASCII is 1 cell, CJK is 2, combining marks
// are 0, and an emoji sequence is 2 however many code points it has.
func Example() {
	family := string([]rune{0x1F468, 0x200D, 0x1F469, 0x200D, 0x1F467})
	fmt.Println(width.String("abc"), width.String("\u65e5\u672c"), width.String("e\u0301"))
	fmt.Println(width.String(family), width.Runes(family))
	// Output:
	// 3 4 1
	// 2 6
}

func ExampleRune() {
	fmt.Println(width.Rune('a'), width.Rune(0x4E00), width.Rune(0x0301), width.Rune('\t'))
	// Output: 1 2 0 0
}

// A variation selector changes a cluster's width: VS16 asks for the colour
// emoji (2 cells), VS15 for the text form (1 cell).
func ExampleCluster() {
	heart := string(rune(0x2764))
	fmt.Println(width.Cluster(heart), width.Cluster(heart+string(rune(width.EmojiSelector))))
	fmt.Println(width.Cluster(string(rune(0x231A))), width.Cluster(string([]rune{0x231A, width.TextSelector})))
	// Output:
	// 1 2
	// 2 1
}
