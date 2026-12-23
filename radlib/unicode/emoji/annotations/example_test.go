package annotations_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/unicode/emoji"
	"git.radon.win/radon/radgo/radlib/unicode/emoji/annotations"
)

func ExampleLoad() {
	de, err := annotations.Load("de-AT") // no data of its own: uses de
	if err != nil {
		panic(err)
	}
	fmt.Println(de.Locale())
	for _, e := range de.Search("katze", 2) {
		fmt.Println(e, de.Name(e))
	}
	fmt.Println(de.Name(emoji.Lookup("👍").WithTone(emoji.Dark)))
	// Output:
	// de
	// 🐈 Katze
	// 😺 grinsende Katze
	// Daumen hoch: dunkle Hautfarbe
}
