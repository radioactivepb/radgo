package icon_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/icon"
)

// Lookup finds icons by name, for toolbars configured in a settings
// file.
func ExampleLookup() {
	var buttons []*widget.Button
	for _, name := range []string{"bold", "italic", "nope"} {
		ic, ok := icon.Lookup(name)
		if !ok {
			fmt.Println("no icon", name)
			continue
		}
		buttons = append(buttons, widget.NewIconButton(ic, name, nil))
	}
	fmt.Println(len(buttons), "buttons")
	// Output:
	// no icon nope
	// 2 buttons
}
