package dict_test

import (
	"fmt"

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
