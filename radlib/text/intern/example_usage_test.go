package intern_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/text/intern"
)

// InternBytes avoids allocating a string when the name is already known,
// and returns the same atom as Intern.
func ExampleTable_InternBytes() {
	t := intern.NewTable("href", "src")
	a := t.InternBytes([]byte("src"))
	fmt.Println(a == t.Lookup("src"), t.String(a), t.IsFixed(a))
	// Output: true src true
}
