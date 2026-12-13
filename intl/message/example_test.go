package message_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/intl/message"
)

func ExampleFormatter_Format() {
	f, err := message.New("en", message.Options{})
	if err != nil {
		panic(err)
	}
	const pattern = "{name} has {n, plural, =0 {no files} one {# file} other {# files}}."
	for _, n := range []int{0, 1, 1234} {
		s, err := f.Format(pattern, message.Args{"name": "Ada", "n": n})
		if err != nil {
			panic(err)
		}
		fmt.Println(s)
	}
	// Output:
	// Ada has no files.
	// Ada has 1 file.
	// Ada has 1,234 files.
}

func ExampleCatalog() {
	c, err := message.NewCatalog("en")
	if err != nil {
		panic(err)
	}
	c.Add("en", map[string]string{"greet": "Hello, {name}!", "bye": "Goodbye."})
	c.Add("de", map[string]string{"greet": "Hallo, {name}!"})

	// A user who prefers Austrian German gets German where there is a
	// translation, and the default locale's text where there is none.
	p := c.Printer("de-AT")
	fmt.Println(p.T("greet", message.Args{"name": "Ada"}))
	fmt.Println(p.T("bye", nil))
	// Output:
	// Hallo, Ada!
	// Goodbye.
}
