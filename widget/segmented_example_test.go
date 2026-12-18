package widget_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/v2/widget"
)

// A settings page's theme choice: three segments, the current one
// selected, and OnChange applying the user's pick.
func ExampleNewSegmentedControl() {
	themes := []string{"light", "dark", "system"}
	current := "system"
	seg := widget.NewSegmentedControl(func(i int) {
		current = themes[i]
	}, "Light", "Dark", "System")
	seg.Select(2) // show the saved setting; OnChange is not called
	// The form's label also names the group for screen readers.
	_ = widget.Form("Theme", seg)

	// What a click on "Dark" does:
	seg.Select(1)
	seg.OnChange(1)
	fmt.Println(current, seg.SegmentLabel(seg.Selected()))
	// Output: dark Dark
}

// A chat list row: the contact's avatar with their presence, beside
// their name.
func ExampleNewAvatar() {
	av := widget.NewAvatar("Ada Lovelace")
	av.Status = widget.AvatarOnline
	av.Size = 40
	// av.SetImage(img) once the contact's picture is decoded.
	_ = widget.Row(av, widget.NewLabel("Ada Lovelace"))
	fmt.Println(widget.Initials(av.Name()), av.HasImage())
	// Output: AL false
}

func ExampleInitials() {
	for _, n := range []string{"Grace Brewster Hopper", "linus", "@josh", "émile zola"} {
		fmt.Println(widget.Initials(n))
	}
	// Output:
	// GH
	// L
	// J
	// ÉZ
}
