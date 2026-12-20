package icon_test

import (
	"fmt"
	"slices"

	"git.radon.win/radon/radgo/radui/widget/icon"
)

// Names lists every icon, so a settings screen can offer them as a picker.
func ExampleNames() {
	names := icon.Names()
	fmt.Println(slices.Contains(names, "search"), slices.Contains(names, "nope"))
	// Output: true false
}
