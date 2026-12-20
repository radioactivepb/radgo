package plural_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/intl/plural"
)

// Select takes operands that are already parsed, such as an int64 from a
// database row, so no string conversion is needed.
func ExampleRules_Select() {
	en := plural.Cardinal("en")
	for _, n := range []int64{0, 1, 2} {
		fmt.Println(n, en.Select(plural.FromInt(n)))
	}
	// Output:
	// 0 other
	// 1 one
	// 2 other
}
