package list_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/intl/list"
)

// New fixes a locale and options like Intl.ListFormat; Format then joins
// the elements with that locale's words and punctuation.
func Example() {
	colours := []string{"red", "green", "blue"}
	for _, c := range []struct {
		tag string
		opt list.Options
	}{
		{"en", list.Options{}},
		{"en-GB", list.Options{}},
		{"en", list.Options{Type: "disjunction"}},
	} {
		f, err := list.New(c.tag, c.opt)
		if err != nil {
			panic(err)
		}
		fmt.Println(f.Format(colours))
	}
	de, _ := list.New("de", list.Options{})
	fmt.Println(de.Format([]string{"Rot", "Grün", "Blau"}))

	// Unit lists, as for measurements, have no conjunction in English.
	units, _ := list.New("en", list.Options{Type: "unit", Style: "narrow"})
	fmt.Println(units.Format([]string{"5 ft", "2 in"}))

	// Spanish "y" becomes "e" before an /i/ sound and "o" becomes "u"
	// before an /o/ sound, as ICU does.
	es, _ := list.New("es", list.Options{})
	esOr, _ := list.New("es", list.Options{Type: "disjunction"})
	fmt.Println(es.Format([]string{"España", "Italia"}))
	fmt.Println(es.Format([]string{"agua", "hielo"}))
	fmt.Println(esOr.Format([]string{"siete", "ocho"}))
	// Output:
	// red, green, and blue
	// red, green and blue
	// red, green, or blue
	// Rot, Grün und Blau
	// 5 ft 2 in
	// España e Italia
	// agua y hielo
	// siete u ocho
}

// FormatToParts tells the elements apart from the locale's literals, for
// styling them differently.
func ExampleFormatter_FormatToParts() {
	f, _ := list.New("en", list.Options{})
	for _, p := range f.FormatToParts([]string{"a", "b"}) {
		fmt.Printf("%s %q\n", p.Type, p.Value)
	}
	// Output:
	// element "a"
	// literal " and "
	// element "b"
}
