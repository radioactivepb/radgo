package dict_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/unicode/linebreak"
	"git.radon.win/radon/radgo/radlib/unicode/linebreak/dict"
)

func ExampleDictionary_Contains() {
	d := dict.Default()
	fmt.Println(d.Contains("ภาษา"), d.Contains("ภาษาไทย"), d.Contains("hello"))
	// Output: true false false
}

func ExampleScripts() {
	fmt.Println(dict.Scripts())
	// Output: [Khmr Laoo Mymr Thai]
}

// Wrap Thai text: the dictionary finds where words start, so a line may
// end between them.
func Example() {
	o := &linebreak.Options{Dictionary: dict.Default()}
	for seg := range linebreak.SegmentsOptions("ภาษาไทยง่ายนิดเดียว", o) {
		fmt.Printf("%q\n", seg.Text)
	}
	// Output:
	// "ภาษา"
	// "ไทย"
	// "ง่าย"
	// "นิด"
	// "เดียว"
}

func ExampleDictionary_WordBreaks() {
	run := []rune("ພາສາລາວງ່າຍ") // Lao: "the Lao language is easy"
	fmt.Println(dict.Default().WordBreaks(nil, run))
	// Output: [4 7]
}
