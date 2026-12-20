package hyphen_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/text/hyphen"
	"git.radon.win/radon/radgo/radlib/text/hyphen/patterns"
)

func Example() {
	d, err := patterns.Open("en-US")
	if err != nil {
		panic(err)
	}
	fmt.Println(d.Hyphenated("Hyphenation", "-"))
	fmt.Println(d.Hyphenated("associate", "-")) // from the exception list
	for _, b := range d.Hyphenate("typesetting") {
		fmt.Println(b.Offset, "typesetting"[:b.Offset]+"-")
	}
	// Output:
	// Hy-phen-ation
	// as-so-ciate
	// 4 type-
	// 7 typeset-
}

// Installed LibreOffice dictionaries, falling back to the bundled
// patterns when the language has none.
func ExampleOpenLang() {
	d, err := hyphen.OpenLang("de_DE")
	if err != nil {
		d, err = patterns.Open("de-DE")
	}
	if err != nil {
		panic(err)
	}
	fmt.Println(d.Hyphenated("Silbentrennung", "-")) // Sil-ben-tren-nung
}

// Non-standard breaks replace letters around the hyphen.
func ExampleDict_Hyphenate() {
	d, err := hyphen.Parse([]byte("UTF-8\nff1a/ff=f,1,2\nc1k/k=k,1,2\n"))
	if err != nil {
		panic(err)
	}
	for _, w := range []string{"Schiffahrt", "Zucker"} {
		for _, b := range d.Hyphenate(w) {
			fmt.Printf("%s: %q+%q- / %q+%q\n", w, w[:b.Start], b.Before, b.After, w[b.End:])
		}
		fmt.Println(d.Hyphenated(w, "-"))
	}
	// Output:
	// Schiffahrt: "Schi"+"ff"- / "f"+"ahrt"
	// Schiff-fahrt
	// Zucker: "Zu"+"k"- / "k"+"er"
	// Zuk-ker
}

// Liang patterns and exceptions can be given directly.
func ExampleParsePatterns() {
	d, err := hyphen.ParsePatterns(".hy3p he2n hena4 hen5at 1na n2at 1tio 2io o2n", "ta-ble", 2, 3)
	if err != nil {
		panic(err)
	}
	fmt.Println(d.Hyphenated("hyphenation", "-"))
	fmt.Println(d.Hyphenated("table", "-"))
	// Output:
	// hy-phen-ation
	// ta-ble
}

func ExampleDict_WithMin() {
	d, err := patterns.Open("en-GB")
	if err != nil {
		panic(err)
	}
	fmt.Println(d.Hyphenated("hyphenation", "-"))
	fmt.Println(d.WithMin(3, 4).Hyphenated("hyphenation", "-"))
	// Output:
	// hy-phen-a-tion
	// hyphen-a-tion
}
