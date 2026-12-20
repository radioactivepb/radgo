package plural_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/intl/plural"
)

// Cardinal and Ordinal return the CLDR rules of a locale; SelectString
// picks the category of a number written in decimal form (trailing zeros
// count, so "1.0" is not "one" in English).
func Example() {
	en := plural.Cardinal("en")
	for _, n := range []string{"1", "2", "1.0"} {
		fmt.Println("en cardinal", n, en.SelectString(n))
	}
	ru := plural.Cardinal("ru")
	for _, n := range []string{"1", "3", "5", "21"} {
		fmt.Println("ru cardinal", n, ru.SelectString(n))
	}
	ord := plural.Ordinal("en")
	for _, n := range []string{"1", "2", "3", "4", "11", "21"} {
		fmt.Println("en ordinal", n, ord.SelectString(n))
	}
	// Output:
	// en cardinal 1 one
	// en cardinal 2 other
	// en cardinal 1.0 other
	// ru cardinal 1 one
	// ru cardinal 3 few
	// ru cardinal 5 many
	// ru cardinal 21 one
	// en ordinal 1 one
	// en ordinal 2 two
	// en ordinal 3 few
	// en ordinal 4 other
	// en ordinal 11 other
	// en ordinal 21 one
}
