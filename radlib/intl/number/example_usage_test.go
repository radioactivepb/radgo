package number_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/intl/number"
)

// FormatRange renders a span the way a UI shows a price range.
func ExampleFormatter_FormatRange() {
	f, err := number.New("en", number.Options{Style: "currency", Currency: "USD"})
	if err != nil {
		panic(err)
	}
	s, err := f.FormatRange(3, 5)
	fmt.Println(s, err)
	s, _ = f.FormatRange(4.999, 5)
	fmt.Println(s)
	// Output:
	// $3.00 – $5.00 <nil>
	// ~$5.00
}
