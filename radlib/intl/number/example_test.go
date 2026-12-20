package number_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/intl/number"
)

// New fixes a locale and options like Intl.NumberFormat; Format then
// renders values with that locale's separators, symbols and placement.
func Example() {
	for _, tag := range []string{"en-US", "de-DE", "fr-FR", "en-IN"} {
		f, err := number.New(tag, number.Options{Style: "currency", Currency: "EUR"})
		if err != nil {
			panic(err)
		}
		fmt.Println(tag, f.Format(1234567.891))
	}

	compact, _ := number.New("en", number.Options{Notation: "compact", CompactDisplay: "short"})
	fmt.Println(compact.Format(1234567))

	pct, _ := number.New("en", number.Options{Style: "percent", MaximumFractionDigits: number.Int(1)})
	fmt.Println(pct.Format(0.4567))
	// Output:
	// en-US €1,234,567.89
	// de-DE 1.234.567,89 €
	// fr-FR 1 234 567,89 €
	// en-IN €12,34,567.89
	// 1.2M
	// 45.7%
}
