package displaynames_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/intl/displaynames"
)

func Example() {
	d, _ := displaynames.New("en", displaynames.Options{Type: "region"})
	name, _, _ := d.Of("JP")
	fmt.Println(name)
	// Output: Japan
}

// Dialect handling gives "Canadian French" rather than "French (Canada)".
func ExampleOptions_languageDisplay() {
	for _, ld := range []string{"dialect", "standard"} {
		d, _ := displaynames.New("en", displaynames.Options{Type: "language", LanguageDisplay: ld})
		name, _, _ := d.Of("fr-CA")
		fmt.Println(name)
	}
	// Output:
	// Canadian French
	// French (Canada)
}

// With Fallback "none", an unknown code reports ok == false.
func ExampleDisplayNames_Of() {
	d, _ := displaynames.New("fr", displaynames.Options{Type: "currency", Fallback: "none"})
	name, ok, _ := d.Of("USD")
	fmt.Println(name, ok)
	_, ok, _ = d.Of("XYZ")
	fmt.Println(ok)
	// Output:
	// dollar des États-Unis true
	// false
}
