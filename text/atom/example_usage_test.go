package atom_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/text/atom"
)

// InternBytes avoids allocating a string when the name is already known,
// and returns the same atom as Intern.
func ExampleTable_InternBytes() {
	t := atom.NewTable("href", "src")
	a := t.InternBytes([]byte("src"))
	fmt.Println(a == t.Lookup("src"), t.String(a), t.IsFixed(a))
	// Output: true src true
}
